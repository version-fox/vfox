/*
 *    Copyright 2027 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 */

package sdk

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
)

// installerSDK returns an SDK whose plugin can skip its installer cleanup, as on
// Windows, and records what each call of PreUninstall was asked for.
func installerSDK(t *testing.T) (*impl, *[]bool) {
	t.Helper()
	old := installerCleanupEnabled
	installerCleanupEnabled = true
	t.Cleanup(func() { installerCleanupEnabled = old })
	var skipped []bool
	p := &testPlugin{preUninstall: func(ctx *plugin.PreUninstallHookCtx) error {
		skipped = append(skipped, ctx.SkipInstallerCleanup)
		return nil
	}}
	s := newTestSDK(t, p)
	s.plugin.CanSkipInstallerCleanup = true
	stubShellAndRegistry(t)
	capturePterm(t)
	return s, &skipped
}

// filesBelow lists everything in dir, with where its links point.
func filesBelow(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && env.IsDirSymlink(path) {
			var target string
			target, err = env.ReadDirSymlink(path)
			path += " -> " + target
		}
		files = append(files, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestUninstallSkipsTheInstallerCleanupOnlyWhenAsked(t *testing.T) {
	s, skipped := installerSDK(t)
	mustInstall(t, s, "1.0.0")
	mustInstall(t, s, "2.0.0")
	if _, err := s.InstallAs("2.0.0", "workcopy"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		version Version
		skip    bool
	}{{"1.0.0", false}, {"2.0.0", true}, {"workcopy", true}} {
		*skipped = nil
		path := s.packagePath(tc.version)
		var warnings bytes.Buffer
		if err := s.UninstallWithOptions(tc.version, UninstallOptions{SkipInstallerCleanup: tc.skip, Warnings: &warnings}); err != nil {
			t.Fatalf("UninstallWithOptions(%s): %v", tc.version, err)
		}
		if !slices.Equal(*skipped, []bool{tc.skip}) {
			t.Errorf("%s: PreUninstall got skipInstallerCleanup %v, want one call with %t", tc.version, *skipped, tc.skip)
		}
		if exists(path) {
			t.Errorf("%s is still installed", tc.version)
		}
		if !tc.skip {
			if warnings.Len() > 0 {
				t.Errorf("%s: unexpected warning %q", tc.version, warnings.String())
			}
			continue
		}
		for _, want := range []string{s.Label(tc.version), path, "may be left behind"} {
			if !strings.Contains(warnings.String(), want) {
				t.Errorf("%s: warning %q does not have %q", tc.version, warnings.String(), want)
			}
		}
	}
}

// A version that the option is not for is refused before the global version, its
// links or any file changes, and without running the hook.
func TestSkipInstallerCleanupIsRefusedBeforeAnythingChanges(t *testing.T) {
	const installed = Version("2.0.0-rc1")
	for _, tc := range []struct {
		name    string
		version Version
		change  func(*testing.T, *impl)
		want    string
	}{
		{"not on Windows", installed, func(*testing.T, *impl) { installerCleanupEnabled = false }, "outside of Windows"},
		{"plugin does not declare it", installed, func(_ *testing.T, s *impl) { s.plugin.CanSkipInstallerCleanup = false }, "does not support it"},
		{"plugin without the hook", installed, func(_ *testing.T, s *impl) { s.plugin.Plugin.(*testPlugin).preUninstall = nil }, "does not support it"},
		{"prefix", "2.0", nil, "exact name"},
		{"other case", "2.0.0-RC1", nil, "exact name"},
		{"latest", "latest", nil, "exact name"},
		{"not installed", "3.0.0", nil, "exact name"},
		{"linked", "jdk", func(t *testing.T, s *impl) { mustLink(t, s, "jdk", newExternalSDK(t, "tool")) }, "linked version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, skipped := installerSDK(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, installed)
			mustMakeGlobal(t, s, installed)
			if tc.change != nil {
				tc.change(t, s)
			}
			root := filepath.Dir(s.envContext.PathMeta.User.Home)
			before := filesBelow(t, root)

			err := s.UninstallWithOptions(tc.version, UninstallOptions{SkipInstallerCleanup: true}, "1.0.0")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("UninstallWithOptions(%s) = %v, want a refusal with %q", tc.version, err, tc.want)
			}
			if got := s.globalVersion(); got != installed {
				t.Errorf("global version = %q, want %s", got, installed)
			}
			if after := filesBelow(t, root); !slices.Equal(before, after) {
				t.Errorf("files changed:\n%s\nwant\n%s", strings.Join(after, "\n"), strings.Join(before, "\n"))
			}
			if len(*skipped) != 0 {
				t.Error("PreUninstall ran")
			}
		})
	}
}

func TestSkipInstallerCleanupNeedsAPluginThatLoads(t *testing.T) {
	s, _ := installerSDK(t)
	mustInstall(t, s, "1.0.0")
	unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), s.Name))
	err := unloaded.UninstallWithOptions("1.0.0", UninstallOptions{SkipInstallerCleanup: true})
	if err == nil || !strings.Contains(err.Error(), "does not load") {
		t.Errorf("UninstallWithOptions = %v, want a refusal because the plugin does not load", err)
	}
	if !s.CheckRuntimeExist("1.0.0") {
		t.Error("the version is gone")
	}
}

// Without the option a failed cleanup stays a failure: vfox does not try again with
// it. With the option, an error of the hook still keeps the version and the global one.
func TestAFailedPreUninstallIsNotRetried(t *testing.T) {
	for _, skip := range []bool{false, true} {
		s, _ := installerSDK(t)
		p := s.plugin.Plugin.(*testPlugin)
		p.preUninstall = func(*plugin.PreUninstallHookCtx) error { return errors.New("cleanup blocked") }
		mustInstall(t, s, "1.0.0")
		mustInstall(t, s, "2.0.0")
		mustMakeGlobal(t, s, "2.0.0")

		err := s.UninstallWithOptions("2.0.0", UninstallOptions{SkipInstallerCleanup: skip, Warnings: &bytes.Buffer{}}, "1.0.0")
		if err == nil || !strings.Contains(err.Error(), "cleanup blocked") {
			t.Errorf("skip %t: UninstallWithOptions = %v, want the error of the hook", skip, err)
		}
		if p.preUninstallCall != 1 {
			t.Errorf("skip %t: PreUninstall ran %d time(s), want once", skip, p.preUninstallCall)
		}
		if got := s.globalVersion(); got != "2.0.0" || !s.CheckRuntimeExist("2.0.0") {
			t.Errorf("skip %t: global version = %q, want 2.0.0, still installed", skip, got)
		}
	}
}
