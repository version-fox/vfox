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
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/version-fox/vfox/internal/plugin"
)

// filesOf returns what is on disk around the SDK: the user's home, the installation root,
// the project and the session directory. Files are listed with their content.
func filesOf(t *testing.T, s *impl) map[string]string {
	t.Helper()
	root := filepath.Dir(s.envContext.PathMeta.User.Home)
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		files[path] = entry.Type().String()
		if entry.Type().IsRegular() {
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] += string(content)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// mustLeaveFiles fails the test if anything on disk differs from before.
func mustLeaveFiles(t *testing.T, s *impl, before map[string]string) {
	t.Helper()
	if after := filesOf(t, s); !maps.Equal(before, after) {
		t.Errorf("files on disk changed from %q to %q", before, after)
	}
}

// ResolveRequest returns the version PreInstall resolves a request to, whether or not it is
// installed, and leaves the disk alone, the directory of the SDK and its locks included.
func TestResolveRequestReturnsTheVersionWithoutInstallingIt(t *testing.T) {
	requests := []struct{ request, want Version }{
		{"latest", "2.0.0"},
		{"lts/*", "1.1.0"},
		{"1", "1.1.0"},
		{"1.1.0", "1.1.0"},
	}
	for _, installed := range []bool{false, true} {
		name := "nothing installed"
		if installed {
			name = "installed"
		}
		t.Run(name, func(t *testing.T) {
			p := (&testPlugin{}).withCommand(t, "tool")
			s := newTestSDK(t, p)
			if installed {
				mustInstall(t, s, "1.1.0")
			}
			p.postInstall = func(*plugin.PostInstallHookCtx) error {
				t.Error("ResolveRequest called PostInstall")
				return nil
			}
			var seen *plugin.PreInstallHookCtx
			p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				seen = ctx
				version := ctx.Version
				for _, r := range requests {
					if version == string(r.request) {
						version = string(r.want)
					}
				}
				return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{
					Version: version,
					Path:    "https://vfox.invalid/tool.tar.gz", // an install would download it
				}}, nil
			}
			before := filesOf(t, s)
			for _, r := range requests {
				seen, p.preInstallCalls = nil, 0
				got, err := s.ResolveRequest(r.request, nil)
				if err != nil || got != r.want {
					t.Errorf("ResolveRequest(%s) = %q, %v; want %s", r.request, got, err, r.want)
				}
				if p.preInstallCalls != 1 {
					t.Fatalf("ResolveRequest(%s) called PreInstall %d times, want once", r.request, p.preInstallCalls)
				}
				if seen.Version != string(r.request) {
					t.Errorf("PreInstall was asked for %q, want %q as it was typed", seen.Version, r.request)
				}
				if seen.InstalledSdks == nil || len(seen.InstalledSdks) != 0 {
					t.Errorf("PreInstall was given %v, want an empty map", seen.InstalledSdks)
				}
			}
			mustLeaveFiles(t, s, before)
		})
	}
}

// PreInstall can ask where a version would be installed, as during an install.
func TestResolveRequestPredictsTheInstallPath(t *testing.T) {
	p := (&testPlugin{}).withCommand(t, "tool")
	s := newTestSDK(t, p)
	var path string
	var pathErr, invalidErr error
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		path, pathErr = ctx.InstallPathFor("1.1.0")
		_, invalidErr = ctx.InstallPathFor(ctx.Version)
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: "1.1.0"}}, nil
	}
	if _, err := s.ResolveRequest("lts/*", nil); err != nil {
		t.Fatalf("ResolveRequest(lts/*): %v", err)
	}
	if invalidErr == nil {
		t.Error("installPathFor accepted lts/*, want the error an install gives")
	}
	mustInstall(t, s, "lts/*")
	pkg, err := s.GetRuntimePackage("1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if pathErr != nil || path != pkg.Path {
		t.Errorf("installPathFor(1.1.0) = %q, %v; want %s, where the install put it", path, pathErr, pkg.Path)
	}
}

// ResolveRequest fails with the error an install of the same request fails with.
func TestResolveRequestFailsAsInstallDoes(t *testing.T) {
	refused := errors.New("no such release")
	result := func(version string, additions ...*plugin.PreInstallPackageItem) *plugin.PreInstallHookResult {
		return &plugin.PreInstallHookResult{
			PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: version},
			Addition:              additions,
		}
	}
	tests := []struct {
		name       string
		result     *plugin.PreInstallHookResult
		err        error
		want       string
		unresolved bool // the plugin did not say which version it is
	}{
		{"the hook fails", nil, refused, "plugin [PreInstall] method error: no such release", true},
		{"the hook returns nothing", nil, plugin.ErrNoResultProvide, "no installable runtime provided", true},
		{"no result", nil, nil, "no information about the current version", true},
		{"no package", &plugin.PreInstallHookResult{}, nil, "no information about the current version", true},
		{"no version", result(""), nil, "plugin [PreInstall] method error: no version number provided", true},
		{"a version that is a path", result("x/.."), nil,
			`plugin [PreInstall] method error: invalid version "x/..": it must not be ".", ".." or contain '/' or '\'`, false},
		{"an addition that is a path", result("1.1.0", &plugin.PreInstallPackageItem{Name: "..", Version: "1"}), nil,
			`plugin [PreInstall] method error: invalid addition name "..": it must not be ".", ".." or contain '/' or '\'`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &testPlugin{preInstall: func(*plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				return tt.result, tt.err
			}}
			s := newTestSDK(t, p)
			before := filesOf(t, s)
			got, err := s.ResolveRequest("1", nil)
			if err == nil || err.Error() != tt.want || got != "" {
				t.Fatalf("ResolveRequest(1) = %q, %v; want the error %s", got, err, tt.want)
			}
			if tt.err == refused && !errors.Is(err, refused) {
				t.Errorf("ResolveRequest(1): %v does not wrap the error of the hook", err)
			}
			mustLeaveFiles(t, s, before)
			err = s.Install("1")
			if err == nil || err.Error() != tt.want {
				t.Errorf("Install(1): %v; want the error %s", err, tt.want)
			}
			if unresolved := (*UnresolvedRequestError)(nil); errors.As(err, &unresolved) != tt.unresolved {
				t.Errorf("Install(1): %T; want an UnresolvedRequestError: %v", err, tt.unresolved)
			}
		})
	}
}

// A plugin that maps a request to an installation under another name does so only for a
// plain install. ResolveRequest asks what the request stands for without it.
func TestResolveRequestIsNotMappedToAnInstallation(t *testing.T) {
	p := (&testPlugin{}).withCommand(t, "erl")
	s := newTestSDK(t, p)
	mustInstall(t, s, "OTP-29.1.2")
	p.preInstall = renamedRelease
	if got, err := s.InstallResolved("29.1.2", false); err != nil || got != "OTP-29.1.2" {
		t.Fatalf("InstallResolved(29.1.2) = %q, %v; want OTP-29.1.2", got, err)
	}
	if got, err := s.ResolveRequest("29.1.2", nil); err != nil || got != "29.1.2" {
		t.Errorf("ResolveRequest(29.1.2) = %q, %v; want 29.1.2", got, err)
	}
}

// The request a copy was made from resolves as for any version, also once it means a newer
// version than the copy has, and the copy stays as it is.
func TestResolveRequestOfACopy(t *testing.T) {
	s, p := newCopyTestSDK(t)
	if _, err := s.InstallAs("3.12", "3.12-db"); err != nil {
		t.Fatalf("InstallAs: %v", err)
	}
	var seen *plugin.PreInstallHookCtx
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		seen = ctx
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: "3.12.8"}}, nil
	}
	before := filesOf(t, s)
	got, err := s.ResolveRequest(Version(s.copyReceipt("3.12-db").Requested), nil)
	if err != nil || got != "3.12.8" {
		t.Errorf("ResolveRequest = %q, %v; want 3.12.8", got, err)
	}
	if seen.Version != "3.12" || len(seen.InstalledSdks) != 0 {
		t.Errorf("PreInstall was asked for %q with %v installed, want 3.12 and an empty map", seen.Version, seen.InstalledSdks)
	}
	mustLeaveFiles(t, s, before)
}

// ResolveRequest takes no lock, so it neither waits for an installation or a migration that
// is running nor is refused because of one.
func TestResolveRequestTakesNoLock(t *testing.T) {
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
	mustInstall(t, s, "1.0.0")
	if err := os.WriteFile(s.installMarkerPath("1.1.0"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(s.envContext.PathMeta.Shared.Installs, SdkRootLockName),
		filepath.Join(s.InstallPath, sdkInstallLockName),
		s.versionLockPath("1.1.0"),
	} {
		lock, err := acquireInstallLock(path, exclusiveLock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lock.Close() })
	}
	if err := s.Install("1.1.0"); !IsInstallLockHeld(err) {
		t.Fatalf("Install(1.1.0) = %v, want it refused because of a lock", err)
	}
	if got, err := s.ResolveRequest("1.1.0", nil); err != nil || got != "1.1.0" {
		t.Errorf("ResolveRequest(1.1.0) = %q, %v; want 1.1.0", got, err)
	}
}

// ResolveRequest gives the plugin the options it is called with, as ctx.options.
func TestResolveRequestPassesTheOptions(t *testing.T) {
	p := (&testPlugin{}).withCommand(t, "tool")
	s := newTestSDK(t, p)
	var seen map[string]string
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		seen = ctx.Options
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: "1.1.0"}}, nil
	}
	if _, err := s.ResolveRequest("1", map[string]string{"flavor": "zts"}); err != nil {
		t.Fatalf("ResolveRequest(1): %v", err)
	}
	if seen["flavor"] != "zts" {
		t.Errorf("PreInstall was given options %v, want flavor=zts", seen)
	}
}
