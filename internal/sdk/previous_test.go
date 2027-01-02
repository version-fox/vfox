/*
 *    Copyright 2026 Han Li and contributors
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
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/plugin"
)

// installWithNote installs version and writes a file into it, which tells this
// installation from a later one.
func installWithNote(t *testing.T, s *impl, version Version) (note string) {
	t.Helper()
	mustInstall(t, s, version)
	note = filepath.Join(s.mainRuntimePath(version), "note")
	if err := os.WriteFile(note, []byte("first"), 0644); err != nil {
		t.Fatal(err)
	}
	return note
}

// entriesOf lists what is beside the versions of the SDK, without the lock files.
func entriesOf(t *testing.T, s *impl) []string {
	t.Helper()
	entries, err := os.ReadDir(s.InstallPath)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".lock") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// A reinstall that fails leaves the installation, its receipt and the global link as
// they were, wherever it fails after the old directory was moved aside.
func TestFailedReinstallKeepsTheInstallation(t *testing.T) {
	archive := []byte("not what the checksum says, and not an archive")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/missing.zip" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(archive)
	}))
	defer server.Close()
	boom := errors.New("post-install failed")

	for name, item := range map[string]plugin.PreInstallPackageItem{
		"download": {Path: server.URL + "/missing.zip"},
		"checksum": {Path: server.URL + "/sdk.zip", CheckSumItem: &plugin.CheckSumItem{Sha256: strings.Repeat("0", 64)}},
		"unpack":   {Path: server.URL + "/sdk.zip", CheckSumItem: &plugin.CheckSumItem{Sha256: fmt.Sprintf("%x", sha256.Sum256(archive))}},
		"hook":     {},
	} {
		t.Run(name, func(t *testing.T) {
			fail := false
			p := (&testPlugin{}).withCommand(t, "tool")
			install := p.postInstall
			p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
				if err := install(ctx); err != nil || !fail {
					return err
				}
				return boom
			}
			p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				var result plugin.PreInstallPackageItem
				if fail {
					result = item
				}
				result.Version = ctx.Version
				return &plugin.PreInstallHookResult{PreInstallPackageItem: &result}, nil
			}
			s := newTestSDK(t, p)
			s.envContext.UserConfig.Proxy = config.EmptyProxy
			note := installWithNote(t, s, "1.0.0")
			stubShellAndRegistry(t)
			mustMakeGlobal(t, s, "1.0.0")
			before, err := readReceipt(s.packagePath("1.0.0"))
			if err != nil || before == nil {
				t.Fatalf("receipt = %+v, err = %v", before, err)
			}

			fail = true
			err = s.Reinstall("1.0.0")
			if err == nil || name == "hook" && !errors.Is(err, boom) {
				t.Fatalf("Reinstall = %v, want the failure", err)
			}
			if !s.CheckRuntimeExist("1.0.0") || !exists(note) {
				t.Fatal("the failed reinstall lost the installation")
			}
			after, err := readReceipt(s.packagePath("1.0.0"))
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Errorf("receipt = %+v, err = %v; want %+v", after, err, before)
			}
			if link := filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk"); !exists(filepath.Join(link, "note")) {
				t.Error("the global link no longer leads to the installation")
			}
			if got := entriesOf(t, s); !reflect.DeepEqual(got, []string{"v-1.0.0"}) {
				t.Errorf("the failed reinstall left %v", got)
			}

			fail = false
			if err := s.Reinstall("1.0.0"); err != nil || !s.CheckRuntimeExist("1.0.0") {
				t.Fatalf("retry: %v", err)
			}
			if exists(note) {
				t.Error("the retry kept the old files")
			}
			if got := entriesOf(t, s); !reflect.DeepEqual(got, []string{"v-1.0.0"}) {
				t.Errorf("the finished reinstall left %v", got)
			}
		})
	}
}

func TestFailedReinstallOfACopyKeepsTheCopy(t *testing.T) {
	fail := false
	p := &testPlugin{postInstall: func(*plugin.PostInstallHookCtx) error {
		if fail {
			return errors.New("post-install failed")
		}
		return nil
	}}
	s := newTestSDK(t, p)
	if _, err := s.InstallAs("1.0.0", "mine"); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := s.Reinstall("mine"); err == nil {
		t.Fatal("expected the failure")
	}
	if !s.CheckRuntimeExist("mine") || !s.isCopy("mine") || !exists(s.copyMarkerPath("mine")) {
		t.Error("the copy is gone, or no longer known as one")
	}
}

// A local source that the failed reinstall had moved goes back to its place, and is
// not mixed up with the installation that is put back.
func TestFailedReinstallGivesBackLocalFiles(t *testing.T) {
	source := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(source, 0755); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(source, "local")
	if err := os.WriteFile(local, []byte("mine"), 0644); err != nil {
		t.Fatal(err)
	}
	reinstall := false
	s := newTestSDK(t, &testPlugin{
		preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			item := &plugin.PreInstallPackageItem{Version: ctx.Version}
			if reinstall {
				item.Path = source
			}
			return &plugin.PreInstallHookResult{PreInstallPackageItem: item}, nil
		},
		postInstall: func(*plugin.PostInstallHookCtx) error {
			if reinstall {
				return errors.New("post-install failed")
			}
			return nil
		},
	})
	note := installWithNote(t, s, "1.0.0")
	reinstall = true
	if err := s.Reinstall("1.0.0"); err == nil {
		t.Fatal("expected the failure")
	}
	if !exists(local) || !exists(note) || exists(filepath.Join(s.mainRuntimePath("1.0.0"), "local")) {
		t.Error("the local file or the installation is not where it was")
	}
}

// What a killed reinstall can leave, and what the next command makes of it.
func TestInterruptedReinstallIsRecovered(t *testing.T) {
	partial := func(t *testing.T, s *impl) {
		if err := os.MkdirAll(s.mainRuntimePath("1.0.0"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.mainRuntimePath("1.0.0"), "partial"), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	mark := func(t *testing.T, s *impl) {
		if err := os.WriteFile(s.installMarkerPath("1.0.0"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		leave    func(*testing.T, *impl)
		finished bool // the new installation was, only the old one was not deleted yet
	}{
		"before the marker": {leave: func(*testing.T, *impl) {}},
		"marked":            {leave: mark},
		"partial":           {leave: func(t *testing.T, s *impl) { mark(t, s); partial(t, s) }},
		"finished":          {leave: partial, finished: true},
	} {
		interrupted := func(t *testing.T) (*impl, string) {
			t.Helper()
			s := newTestSDK(t, &testPlugin{})
			note := installWithNote(t, s, "1.0.0")
			if moved, err := s.setAside("1.0.0"); err != nil || !moved {
				t.Fatalf("setAside = %v, %v", moved, err)
			}
			tc.leave(t, s)
			return s, note
		}
		t.Run(name+"/install", func(t *testing.T) {
			s, note := interrupted(t)
			calls := s.plugin.Plugin.(*testPlugin).preInstallCalls
			mustInstall(t, s, "1.0.0")
			if s.plugin.Plugin.(*testPlugin).preInstallCalls != calls {
				t.Error("the version was installed again, want the installation that was there")
			}
			if exists(note) == tc.finished {
				t.Errorf("the previous installation is back: %v, want %v", exists(note), !tc.finished)
			}
			if exists(filepath.Join(s.mainRuntimePath("1.0.0"), "partial")) != tc.finished {
				t.Error("the wrong installation was removed")
			}
			if got := entriesOf(t, s); !reflect.DeepEqual(got, []string{"v-1.0.0"}) {
				t.Errorf("left %v", got)
			}
		})
		t.Run(name+"/install of a request that resolves to it", func(t *testing.T) {
			s, note := interrupted(t)
			s.plugin.Plugin.(*testPlugin).preInstall = func(*plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: "1.0.0"}}, nil
			}
			if got, err := s.InstallResolved("latest", false); err != nil || got != "1.0.0" {
				t.Fatalf("InstallResolved = %q, %v", got, err)
			}
			if exists(note) == tc.finished || !s.CheckRuntimeExist("1.0.0") {
				t.Errorf("the previous installation is back: %v, want %v", exists(note), !tc.finished)
			}
		})
		t.Run(name+"/reinstall", func(t *testing.T) {
			s, note := interrupted(t)
			if err := s.Reinstall("1.0.0"); err != nil {
				t.Fatal(err)
			}
			if exists(note) || !s.CheckRuntimeExist("1.0.0") {
				t.Error("the version was not installed anew")
			}
			if got := entriesOf(t, s); !reflect.DeepEqual(got, []string{"v-1.0.0"}) {
				t.Errorf("left %v", got)
			}
		})
		t.Run(name+"/uninstall", func(t *testing.T) {
			s, _ := interrupted(t)
			if !s.HasVersion("1.0.0") || !s.HasVersionDirs() {
				t.Error("the interrupted version is not seen")
			}
			if err := s.Uninstall("1.0.0"); err != nil {
				t.Fatal(err)
			}
			if got := entriesOf(t, s); len(got) != 0 || s.HasVersionDirs() {
				t.Errorf("the uninstall left %v", got)
			}
		})
	}
}

// What an interrupted first installation left is not an installation to go back to: put
// back without its marker, it would count as installed.
func TestFailedReinstallOverAnInterruptedInstallLeavesNothing(t *testing.T) {
	s := newTestSDK(t, &testPlugin{postInstall: func(*plugin.PostInstallHookCtx) error {
		return errors.New("post-install failed")
	}})
	partial := filepath.Join(s.mainRuntimePath("1.0.0"), "partial")
	if err := os.MkdirAll(filepath.Dir(partial), 0755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{partial, s.installMarkerPath("1.0.0")} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Reinstall("1.0.0"); err == nil {
		t.Fatal("expected the failure")
	}
	if s.CheckRuntimeExist("1.0.0") {
		t.Error("the interrupted installation counts as installed")
	}
	if got := entriesOf(t, s); len(got) != 0 {
		t.Errorf("the failed reinstall left %v", got)
	}
}

// While the reinstall runs, its lock is held and the directory that was moved aside
// belongs to it.
func TestRunningReinstallIsNotRecovered(t *testing.T) {
	var s *impl
	reinstall := false
	p := &testPlugin{}
	p.postInstall = func(*plugin.PostInstallHookCtx) error {
		if !reinstall {
			return nil
		}
		if err := s.Uninstall("1.0.0"); err == nil {
			t.Error("a version was uninstalled while it is being reinstalled")
		}
		if err := s.Install("1.0.0"); err == nil {
			t.Error("a version was installed while it is being reinstalled")
		}
		if !s.hasPrevious("1.0.0") || !s.hasPendingInstall("1.0.0") {
			t.Error("the running reinstall was disturbed")
		}
		return nil
	}
	s = newTestSDK(t, p)
	mustInstall(t, s, "1.0.0")
	reinstall = true
	if err := s.Reinstall("1.0.0"); err != nil {
		t.Fatal(err)
	}
	if s.hasPrevious("1.0.0") || !s.CheckRuntimeExist("1.0.0") {
		t.Error("the reinstall did not finish")
	}
}

func TestRestorePreviousForMigration(t *testing.T) {
	for _, mode := range []string{"absent", "partial", "finished", "changed", "locked"} {
		t.Run(mode, func(t *testing.T) {
			sdk := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
			version := Version("1.0.0")
			mustInstall(t, sdk, version)
			pkg, previous := sdk.packagePath(version), sdk.previousPath(version)
			if err := os.Rename(pkg, previous); err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(previous)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(info, info) {
				t.Fatal("could not capture identity")
			}
			if mode == "partial" || mode == "finished" {
				if err := os.Mkdir(pkg, 0755); err != nil {
					t.Fatal(err)
				}
				if mode == "partial" {
					if err := os.WriteFile(sdk.installMarkerPath(version), nil, 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			if mode == "changed" {
				if err := os.Rename(previous, previous+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(previous, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "locked" {
				lock, err := AcquireInstallLock(sdk.versionLockPath(version), sdk.envContext.PathMeta.Shared.DirAuth())
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = lock.Close() }()
			}
			err = sdk.RestorePreviousForMigration(version, info)
			if mode == "finished" || mode == "changed" || mode == "locked" {
				if err == nil {
					t.Fatal("unsafe restore was accepted")
				}
				if !exists(previous) {
					t.Fatal("previous version was removed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if exists(previous) || !sdk.CheckRuntimeExist(version) || exists(sdk.installMarkerPath(version)) {
				t.Fatal("previous version did not recover cleanly")
			}
		})
	}
}

func TestRestorePreviousForMigrationRefusesMissingIdentityAndLocks(t *testing.T) {
	for _, mode := range []string{"invalid version", "missing identity", "missing previous", "root lock"} {
		t.Run(mode, func(t *testing.T) {
			sdk := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
			version := Version("1.0.0")
			mustInstall(t, sdk, version)
			pkg := sdk.packagePath(version)
			previous := sdk.previousPath(version)
			info, err := os.Lstat(pkg)
			if err != nil || !os.SameFile(info, info) {
				t.Fatalf("capture identity: %v", err)
			}
			if mode == "invalid version" {
				version = Version("../outside")
			}
			if mode == "missing identity" {
				info = nil
			}
			if mode == "root lock" {
				if err := os.Rename(pkg, previous); err != nil {
					t.Fatal(err)
				}
				lock, err := AcquireInstallLock(sdk.rootLockPath(), sdk.envContext.PathMeta.Shared.DirAuth())
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = lock.Close() }()
			}
			if err := sdk.RestorePreviousForMigration(version, info); err == nil {
				t.Fatal("unsafe or unavailable previous installation accepted")
			}
			if mode == "root lock" {
				if !exists(previous) || exists(pkg) {
					t.Fatal("locked installation changed")
				}
			} else if !exists(pkg) {
				t.Fatal("existing installation changed")
			}
		})
	}
}
