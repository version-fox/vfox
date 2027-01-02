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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
)

type installTestPlugin struct {
	plugin.Plugin
	preInstall      func(*plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error)
	postInstall     func(*plugin.PostInstallHookCtx) error
	rollbackInstall func(*plugin.RollbackInstallHookCtx) error
	rollbackCalls   int
}

func (p *installTestPlugin) PreInstall(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
	if p.preInstall != nil {
		return p.preInstall(ctx)
	}
	return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ctx.Version}}, nil
}

func (p *installTestPlugin) AvailableEnv() []string { return nil }

func (p *installTestPlugin) HasFunction(name string) bool {
	switch name {
	case "PostInstall":
		return true
	case "RollbackInstall":
		return p.rollbackInstall != nil
	}
	return false
}

func (p *installTestPlugin) PostInstall(ctx *plugin.PostInstallHookCtx) error {
	if p.postInstall != nil {
		return p.postInstall(ctx)
	}
	return nil
}

func (p *installTestPlugin) RollbackInstall(ctx *plugin.RollbackInstallHookCtx) error {
	p.rollbackCalls++
	if p.rollbackInstall != nil {
		return p.rollbackInstall(ctx)
	}
	return nil
}

func newInstallTestSDK(root string, post func(*plugin.PostInstallHookCtx) error) *impl {
	return &impl{
		Name: "test-sdk", InstallPath: root,
		envContext: &env.RuntimeEnvContext{
			// The root whose lock an install and a migration take.
			PathMeta: &pathmeta.PathMeta{Shared: pathmeta.SharedPaths{Installs: filepath.Dir(root)}},
		},
		plugin: &plugin.Wrapper{
			Metadata: &plugin.Metadata{Name: "test-sdk"},
			Plugin:   &installTestPlugin{postInstall: post},
		},
	}
}

func TestInstallRejectsIncompleteRuntimes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload bool
		pending bool
		want    bool
	}{
		{name: "empty version directory"},
		{name: "unfinished payload", payload: true, pending: true},
		{name: "legacy installation", payload: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newInstallTestSDK(t.TempDir(), nil)
			path := s.packagePath("1.0")
			if tc.payload {
				path = filepath.Join(path, "test-sdk-1.0")
			}
			if err := os.MkdirAll(path, 0755); err != nil {
				t.Fatal(err)
			}
			if tc.pending {
				if err := os.WriteFile(filepath.Join(s.InstallPath, ".v-1.0.installing"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got := s.CheckRuntimeExist("1.0"); got != tc.want {
				t.Errorf("CheckRuntimeExist = %v, want %v", got, tc.want)
			}
			if got := len(s.InstalledList()) > 0; got != tc.want {
				t.Errorf("listed installation = %v, want %v", got, tc.want)
			}
			_, err := s.GetRuntimePackage("1.0")
			if (err == nil) != tc.want {
				t.Errorf("GetRuntimePackage error = %v, want installed %v", err, tc.want)
			}
		})
	}
}

// A PreInstall result without a version (`return {}`) is a plugin error: the
// install must fail before anything is written, not succeed as version "".
func TestInstallRejectsAPreInstallResultWithoutAVersion(t *testing.T) {
	s := newInstallTestSDK(t.TempDir(), nil)
	s.plugin.Plugin = &installTestPlugin{preInstall: func(*plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{}}, nil
	}}

	err := s.Install("1.0.0")
	if err == nil || !strings.Contains(err.Error(), "no version number provided") {
		t.Fatalf("Install = %v, want the missing version reported", err)
	}
	entries, readErr := os.ReadDir(s.InstallPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	// It fails before any lock is taken, so not even a lock file is left.
	for _, entry := range entries {
		t.Errorf("a failed install left %s behind", entry.Name())
	}
	if installed := s.InstalledList(); len(installed) != 0 {
		t.Errorf("InstalledList = %v, want nothing", installed)
	}
}

func TestInstallBecomesAvailableAfterPostInstall(t *testing.T) {
	var s *impl
	s = newInstallTestSDK(t.TempDir(), func(ctx *plugin.PostInstallHookCtx) error {
		if s.CheckRuntimeExist("1.0") || len(s.InstalledList()) != 0 {
			t.Error("runtime is exposed before PostInstall completes")
		}
		if _, err := s.GetRuntimePackage("1.0"); !errors.Is(err, ErrRuntimeNotFound) {
			t.Errorf("unfinished runtime lookup error = %v", err)
		}
		want := filepath.Join(s.packagePath("1.0"), "test-sdk-1.0")
		if ctx.SdkInfo["test-sdk"].Path != want {
			t.Fatal("PostInstall must receive the final path for embedded paths/shebangs")
		}
		return os.WriteFile(filepath.Join(want, "installed"), []byte(want), 0600)
	})
	if err := s.Install("1.0"); err != nil {
		t.Fatal(err)
	}
	if !s.CheckRuntimeExist("1.0") || len(s.InstalledList()) != 1 {
		t.Fatal("completed installation is not available")
	}
}

func TestInstallFailureCanRetry(t *testing.T) {
	wantErr := errors.New("post-install failed")
	s := newInstallTestSDK(t.TempDir(), func(ctx *plugin.PostInstallHookCtx) error { return wantErr })
	if err := s.Install("1.0"); !errors.Is(err, wantErr) {
		t.Fatalf("Install error = %v, want wrapped hook error", err)
	}
	if _, err := os.Stat(s.packagePath("1.0")); !os.IsNotExist(err) {
		t.Fatalf("failed installation was not removed: %v", err)
	}
	s.plugin.Plugin.(*installTestPlugin).postInstall = nil
	if err := s.Install("1.0"); err != nil {
		t.Fatal(err)
	}
	if !s.CheckRuntimeExist("1.0") {
		t.Fatal("retry did not finish installation")
	}
}

// RollbackInstall runs once, before the failed payload is deleted, and only
// after PostInstall started. The original install error stays, and a rollback
// error is reported beside it.
func TestRollbackInstallRunsBeforeTheFailedPayloadIsDeleted(t *testing.T) {
	wantErr := errors.New("post-install failed")
	rollbackErr := errors.New("undo failed")
	var seen *plugin.RollbackInstallHookCtx
	var payloadExisted bool
	s := newInstallTestSDK(t.TempDir(), func(*plugin.PostInstallHookCtx) error { return wantErr })
	p := s.plugin.Plugin.(*installTestPlugin)
	p.rollbackInstall = func(ctx *plugin.RollbackInstallHookCtx) error {
		seen = ctx
		_, err := os.Stat(ctx.SdkInfo["test-sdk"].Path)
		payloadExisted = err == nil
		return rollbackErr
	}

	err := s.Install("1.0")
	if !errors.Is(err, wantErr) {
		t.Fatalf("Install error = %v, want the original PostInstall error", err)
	}
	if !errors.Is(err, rollbackErr) || !strings.Contains(err.Error(), "plugin [RollbackInstall] method error") {
		t.Fatalf("Install error = %v, want the rollback error reported beside it", err)
	}
	if p.rollbackCalls != 1 {
		t.Fatalf("RollbackInstall ran %d times, want 1", p.rollbackCalls)
	}
	if !payloadExisted {
		t.Fatal("RollbackInstall ran after the payload was deleted")
	}
	if seen == nil || seen.Version != "1.0" || seen.Stage != plugin.RollbackStagePostInstall {
		t.Fatalf("RollbackInstall got %+v, want version 1.0 at stage %s", seen, plugin.RollbackStagePostInstall)
	}
	if seen.RootPath != s.packagePath("1.0") || seen.SdkInfo["test-sdk"].Path != filepath.Join(s.packagePath("1.0"), "test-sdk-1.0") {
		t.Fatalf("RollbackInstall paths = root %q, sdk %q", seen.RootPath, seen.SdkInfo["test-sdk"].Path)
	}
	if !strings.Contains(seen.Error, "post-install failed") {
		t.Fatalf("RollbackInstall error = %q, want the PostInstall failure", seen.Error)
	}
	if _, statErr := os.Stat(s.packagePath("1.0")); !os.IsNotExist(statErr) {
		t.Fatalf("failed installation was not removed: %v", statErr)
	}
}

// A failure after PostInstall returns, such as the marker that cannot be
// removed, is the same one chance, at the finalize stage.
func TestRollbackInstallRunsWhenFinalizingFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop its owner from removing a file")
	}
	var seen *plugin.RollbackInstallHookCtx
	var payloadExisted bool
	s := newInstallTestSDK(t.TempDir(), func(ctx *plugin.PostInstallHookCtx) error {
		// The marker sits beside the version directory. Closing that directory
		// makes removing the marker fail after this hook has returned.
		return os.Chmod(filepath.Dir(ctx.RootPath), 0555)
	})
	t.Cleanup(func() { _ = os.Chmod(s.InstallPath, 0755) })
	p := s.plugin.Plugin.(*installTestPlugin)
	p.rollbackInstall = func(ctx *plugin.RollbackInstallHookCtx) error {
		seen = ctx
		_, err := os.Stat(ctx.SdkInfo["test-sdk"].Path)
		payloadExisted = err == nil
		// The directory was closed so the marker could not be removed. Open it
		// again here, which also shows the hook still runs before that cleanup.
		return os.Chmod(filepath.Dir(ctx.RootPath), 0755)
	}

	err := s.Install("1.0")
	_ = os.Chmod(s.InstallPath, 0755)
	if err == nil || !strings.Contains(err.Error(), "finish installation") {
		t.Fatalf("Install error = %v, want the failure to finish the installation", err)
	}
	if p.rollbackCalls != 1 {
		t.Fatalf("RollbackInstall ran %d times, want 1", p.rollbackCalls)
	}
	if !payloadExisted {
		t.Fatal("RollbackInstall ran after the payload was deleted")
	}
	if seen == nil || seen.Version != "1.0" || seen.Stage != plugin.RollbackStageFinalize {
		t.Fatalf("RollbackInstall got %+v, want version 1.0 at stage %s", seen, plugin.RollbackStageFinalize)
	}
	if !strings.Contains(seen.Error, "finish installation") {
		t.Fatalf("RollbackInstall error = %q, want the finalize failure", seen.Error)
	}
	if _, statErr := os.Stat(s.packagePath("1.0")); !os.IsNotExist(statErr) {
		t.Fatalf("failed installation was not removed: %v", statErr)
	}
}

// A plugin that does not implement the hook is cleaned up as before, and the
// hook is not called when PostInstall never started.
func TestInstallWithoutRollbackInstallIsUnchanged(t *testing.T) {
	wantErr := errors.New("post-install failed")
	s := newInstallTestSDK(t.TempDir(), func(*plugin.PostInstallHookCtx) error { return wantErr })
	p := s.plugin.Plugin.(*installTestPlugin)
	p.rollbackInstall = nil

	err := s.Install("1.0")
	if !errors.Is(err, wantErr) {
		t.Fatalf("Install error = %v, want the PostInstall error alone", err)
	}
	if strings.Contains(err.Error(), "RollbackInstall") {
		t.Fatalf("Install error = %v, want no rollback error", err)
	}
	if p.rollbackCalls != 0 {
		t.Fatalf("RollbackInstall ran %d times for a plugin without the hook", p.rollbackCalls)
	}
	if _, statErr := os.Stat(s.packagePath("1.0")); !os.IsNotExist(statErr) {
		t.Fatalf("failed installation was not removed: %v", statErr)
	}

	// A failure before PostInstall, here a resolved version that is a path, never
	// reaches the hook even when the plugin defines it.
	root, notes := pathVersionHome(t)
	early := newInstallTestSDK(root, nil)
	earlyPlugin := early.plugin.Plugin.(*installTestPlugin)
	earlyPlugin.preInstall = func(*plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: "x/../../../../Documents"}}, nil
	}
	earlyPlugin.rollbackInstall = func(*plugin.RollbackInstallHookCtx) error { return nil }
	err = early.Install("1.0")
	if err == nil {
		t.Fatal("Install accepted a resolved version that is a path")
	}
	if earlyPlugin.rollbackCalls != 0 {
		t.Fatalf("RollbackInstall ran %d times before PostInstall", earlyPlugin.rollbackCalls)
	}
	if _, statErr := os.Stat(notes); statErr != nil {
		t.Errorf("a folder outside the SDK is gone: %v", statErr)
	}
}

func TestInstallSerializesSameVersion(t *testing.T) {
	root := t.TempDir()
	started, finish := make(chan struct{}), make(chan struct{})
	first := newInstallTestSDK(root, func(ctx *plugin.PostInstallHookCtx) error {
		close(started)
		<-finish
		return nil
	})
	done := make(chan error, 1)
	go func() { done <- first.Install("1.0") }()
	<-started
	second := newInstallTestSDK(root, nil)
	err := second.Install("1.0")
	close(finish)
	if firstErr := <-done; firstErr != nil {
		t.Fatal(firstErr)
	}
	if err == nil {
		t.Fatal("second install must report the active installation, not claim success")
	}
	if err := second.Install("1.0"); err != nil {
		t.Fatalf("completed installation should be reusable: %v", err)
	}
}

// The helper is a separate process so abrupt termination skips all install defers.
func TestInstallInterruptedHelper(t *testing.T) {
	root := os.Getenv("VFOX_INSTALL_INTERRUPTION_TEST")
	if root == "" {
		return
	}
	s := newInstallTestSDK(root, func(ctx *plugin.PostInstallHookCtx) error {
		if err := os.WriteFile(filepath.Join(ctx.SdkInfo["test-sdk"].Path, "partial"), nil, 0600); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(root, "ready"), nil, 0600); err != nil {
			return err
		}
		time.Sleep(time.Hour)
		return nil
	})
	if err := s.Install("1.0"); err != nil {
		t.Fatal(err)
	}
}

func TestInstallRecoversAfterProcessTermination(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestInstallInterruptedHelper$")
	cmd.Env = append(os.Environ(), "VFOX_INSTALL_INTERRUPTION_TEST="+root)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatal("child did not reach PostInstall")
		}
		time.Sleep(10 * time.Millisecond)
	}
	active := newInstallTestSDK(root, nil)
	if err := active.Install("1.0"); err == nil {
		t.Error("second process did not reject an active installation")
	}
	if _, err := os.Stat(filepath.Join(active.packagePath("1.0"), "test-sdk-1.0", "partial")); err != nil {
		t.Errorf("second process disturbed the active payload: %v", err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("terminated install unexpectedly succeeded")
	}
	called := false
	s := newInstallTestSDK(root, func(ctx *plugin.PostInstallHookCtx) error {
		called = true
		_, err := os.Stat(filepath.Join(ctx.SdkInfo["test-sdk"].Path, "partial"))
		if !os.IsNotExist(err) {
			t.Fatalf("retry kept interrupted payload: %v", err)
		}
		return nil
	})
	if s.CheckRuntimeExist("1.0") {
		t.Error("terminated install is marked installed")
	}
	if err := s.Install("1.0"); err != nil {
		t.Fatal(err)
	}
	if !called || !s.CheckRuntimeExist("1.0") {
		t.Fatal("interrupted install was not retried successfully")
	}
}

// pathVersionHome lays out a home whose Documents folder holds a file, with the
// SDK deep enough under it that nothing a version reaches leaves the temporary
// directory. It returns the install path of the SDK and the file.
func pathVersionHome(t *testing.T) (root, notes string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "a", "home")
	root = filepath.Join(home, ".vfox", "cache", "test-sdk")
	notes = filepath.Join(home, "Documents", "notes.txt")
	for _, dir := range []string{root, filepath.Dir(notes)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(notes, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, notes
}

func TestInstallRefusesAVersionThatIsAPath(t *testing.T) {
	for _, version := range []string{
		"x/../../../../Documents",
		"..",
		".",
		`x\..\..\..\..\Documents`,
		"x\x00y",
	} {
		t.Run(version, func(t *testing.T) {
			root, notes := pathVersionHome(t)
			_, err := newInstallTestSDK(root, nil).install(Version(version), "", InstallOptions{})
			if err == nil {
				t.Error("Install accepted a version that is a path")
			}
			if _, statErr := os.Stat(notes); statErr != nil {
				t.Errorf("a folder outside the SDK is gone: %v (Install returned %v)", statErr, err)
			}
			if entries, _ := os.ReadDir(root); len(entries) != 0 {
				t.Errorf("Install left %d entries in the SDK directory", len(entries))
			}
		})
	}
}

func TestInstallRefusesAPreInstallResultThatIsAPath(t *testing.T) {
	for _, tc := range []struct {
		name     string
		version  string
		addition *plugin.PreInstallPackageItem
	}{
		{name: "resolved version", version: "x/../../../../Documents"},
		{name: "resolved version with backslash", version: `x\..\Documents`},
		{name: "resolved version ..", version: ".."},
		{name: "addition version", version: "1.0", addition: &plugin.PreInstallPackageItem{Name: "tool", Version: "x/../../../../../Documents"}},
		{name: "addition name", version: "1.0", addition: &plugin.PreInstallPackageItem{Name: "../../../../Documents", Version: "1.0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, notes := pathVersionHome(t)
			s := newInstallTestSDK(root, nil)
			s.plugin.Plugin.(*installTestPlugin).preInstall = func(*plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				result := &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: tc.version}}
				if tc.addition != nil {
					result.Addition = []*plugin.PreInstallPackageItem{tc.addition}
				}
				return result, nil
			}
			err := s.Install("1.0")
			if err == nil || !strings.Contains(err.Error(), "plugin [PreInstall] method error: invalid") {
				t.Errorf("Install returned %v, want an error about the invalid result", err)
			}
			if _, statErr := os.Stat(notes); statErr != nil {
				t.Errorf("a folder outside the SDK is gone: %v", statErr)
			}
			if entries, _ := os.ReadDir(root); len(entries) != 0 {
				t.Errorf("Install left %d entries in the SDK directory", len(entries))
			}
		})
	}
}

func TestCheckPathElementAcceptsVersions(t *testing.T) {
	for _, value := range []string{"", "1.0.0", "21.0.5+11-tem", "3.12.0-rc.1", "v1..2", "latest"} {
		if err := CheckPathElement("version", value); err != nil {
			t.Errorf("CheckPathElement(%q) = %v, want nil", value, err)
		}
	}
}

func TestIsDirectChild(t *testing.T) {
	dir := filepath.Join("home", "u", ".vfox", "cache", "sdk")
	for _, tc := range []struct {
		path string
		want bool
	}{
		{filepath.Join(dir, "v-1.0"), true},
		{dir + string(filepath.Separator), false},
		{dir, false},
		{filepath.Join(dir, "v-1.0", "sdk-1.0"), false},
		{filepath.Join(dir, "v-x", "..", "..", "..", "..", "Documents"), false},
		{filepath.Join("home", "u", "Documents"), false},
	} {
		if got := isDirectChild(dir, tc.path); got != tc.want {
			t.Errorf("isDirectChild(%q, %q) = %v, want %v", dir, tc.path, got, tc.want)
		}
	}
}

// A request that is not a version, such as nvm's lts/*, is for PreInstall to
// resolve, so only the version it resolves to has to name a directory.
func TestInstallResolvesARequestWithASlash(t *testing.T) {
	root, notes := pathVersionHome(t)
	s := newInstallTestSDK(root, nil)
	s.plugin.Plugin.(*installTestPlugin).preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		if ctx.Version != "lts/*" {
			t.Errorf("PreInstall was asked for %q, want lts/*", ctx.Version)
		}
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: "1.0"}}, nil
	}
	installed, err := s.install("lts/*", "", InstallOptions{})
	if err != nil || installed != "1.0" {
		t.Fatalf("install(lts/*) = %q, %v, want 1.0", installed, err)
	}
	if !s.CheckRuntimeExist("1.0") {
		t.Error("1.0 is not installed")
	}
	if _, err := os.Stat(notes); err != nil {
		t.Errorf("a folder outside the SDK is gone: %v", err)
	}
}

// pathTo is a version that, joined to any directory of the SDK, reaches dir.
func pathTo(dir string) Version {
	return Version("x" + strings.Repeat("/..", 64) + filepath.ToSlash(strings.TrimPrefix(dir, filepath.VolumeName(dir))))
}

// A request that is not a plain name is only resolved by PreInstall: the lookups
// install makes under it before that are skipped, so a path that reaches something
// that looks like an installation, a running install, a link or a copy is still
// refused as an invalid version.
func TestInstallLooksNothingUpUnderAPathRequest(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reinstall bool
		// setup lays out what the version reaches and returns it.
		setup func(t *testing.T, s *impl, documents string) string
		check func(t *testing.T, documents string)
	}{
		{
			name: "already installed",
			setup: func(t *testing.T, s *impl, documents string) string {
				if !s.CheckRuntimeExist(pathTo(documents)) {
					t.Fatalf("%s does not look installed, so the test proves nothing", documents)
				}
				return documents
			},
		},
		{
			name: "pending install",
			setup: func(t *testing.T, s *impl, documents string) string {
				if err := os.WriteFile(documents+".installing", nil, 0o644); err != nil {
					t.Fatal(err)
				}
				if !s.hasPendingInstall(pathTo(documents)) {
					t.Fatalf("%s does not look pending, so the test proves nothing", documents)
				}
				return documents
			},
			check: func(t *testing.T, documents string) {
				if _, err := os.Lstat(documents + ".lock"); err == nil {
					t.Errorf("Install created a lock outside the SDK: %s.lock", documents)
				}
			},
		},
		{
			name:      "reinstall of a link",
			reinstall: true,
			setup: func(t *testing.T, s *impl, documents string) string {
				link := filepath.Join(filepath.Dir(documents), "linked")
				if err := env.CreateDirSymlink(documents, link); err != nil {
					t.Fatal(err)
				}
				if _, linked := s.linkedTarget(pathTo(link)); !linked {
					t.Fatalf("%s does not look linked, so the test proves nothing", link)
				}
				return link
			},
		},
		{
			name:      "reinstall of a copy",
			reinstall: true,
			setup: func(t *testing.T, s *impl, documents string) string {
				if err := writeReceipt(documents, &Receipt{Schema: receiptSchema, Version: "copy", Requested: "1.0", Resolved: "1.0", Origin: OriginInstalled}); err != nil {
					t.Fatal(err)
				}
				if s.copyReceipt(pathTo(documents)) == nil {
					t.Fatalf("%s does not look like a copy, so the test proves nothing", documents)
				}
				return documents
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, notes := pathVersionHome(t)
			documents := filepath.Dir(notes)
			s := newInstallTestSDK(root, nil)
			version := pathTo(tc.setup(t, s, documents))
			_, err := s.install(version, "", InstallOptions{Reinstall: tc.reinstall})
			if err == nil || !strings.Contains(err.Error(), "invalid version") {
				t.Errorf("install = %v, want an error about the invalid version", err)
			}
			if _, statErr := os.Stat(notes); statErr != nil {
				t.Errorf("a folder outside the SDK is gone: %v", statErr)
			}
			if tc.check != nil {
				tc.check(t, documents)
			}
		})
	}
}

// An addition that is not there before the unpack is let through only when it is
// inside the version directory, whichever of the two paths leads over a link.
func TestIsWithinDir(t *testing.T) {
	root := t.TempDir()
	at := func(names ...string) string { return filepath.Join(append([]string{root}, names...)...) }
	for _, dir := range []string{at("real", "v-1.0.0"), at("real", "v-1.0.0-other"), at("later")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []struct{ target, link string }{
		{at("real"), at("link")},
		{at("link"), at("link-to-link")},
		{at("later"), at("link-to-later")},
		{at("real", "v-1.0.0-other"), at("real", "v-1.0.0", "out")},
		{at("loop-b"), at("loop-a")},
		{at("loop-a"), at("loop-b")},
	} {
		if err := env.CreateDirSymlink(link.target, link.link); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(at("later")); err != nil {
		t.Fatal(err)
	}

	type test struct {
		name, path, dir string
		want            bool
	}
	tests := []test{
		{"the directory itself", at("real", "v-1.0.0"), at("real", "v-1.0.0"), true},
		{"missing file inside", at("real", "v-1.0.0", "extras", "extra.bin"), at("real", "v-1.0.0"), true},
		{"parent", at("real"), at("real", "v-1.0.0"), false},
		{"name with the same start", at("real", "v-1.0.0-other", "extra.bin"), at("real", "v-1.0.0"), false},
		{"path behind a link", at("link", "v-1.0.0", "extra.bin"), at("real", "v-1.0.0"), true},
		{"path behind a link to a link", at("link-to-link", "v-1.0.0", "extra.bin"), at("real", "v-1.0.0"), true},
		{"directory behind a link", at("real", "v-1.0.0", "extra.bin"), at("link", "v-1.0.0"), true},
		{"directory behind a link to a link", at("real", "v-1.0.0", "extra.bin"), at("link-to-link", "v-1.0.0"), true},
		{"both behind different links", at("link", "v-1.0.0", "extra.bin"), at("link-to-link", "v-1.0.0"), true},
		{"path behind a link to a directory that does not exist yet", at("link-to-later", "extra.bin"), at("later"), true},
		{"directory behind a link that does not exist yet", at("later", "extra.bin"), at("link-to-later"), true},
		{"link to another directory", at("link", "v-1.0.0-other", "extra.bin"), at("real", "v-1.0.0"), false},
		{"inside as written, behind a link that leads out", at("real", "v-1.0.0", "out", "extra.bin"), at("real", "v-1.0.0"), true},
		{"links in a circle", at("loop-a", "extra.bin"), at("real", "v-1.0.0"), false},
	}
	if runtime.GOOS != "windows" { // A junction has no relative target.
		if err := os.Symlink("real", at("relative")); err != nil {
			t.Fatal(err)
		}
		tests = append(tests, test{"path behind a relative link", at("relative", "v-1.0.0", "extra.bin"), at("real", "v-1.0.0"), true})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWithinDir(tt.path, tt.dir); got != tt.want {
				t.Errorf("isWithinDir(%q, %q) = %v, want %v", tt.path, tt.dir, got, tt.want)
			}
		})
	}
}

func TestLeadsThrough(t *testing.T) {
	root := t.TempDir()
	at := func(names ...string) string { return filepath.Join(append([]string{root}, names...)...) }
	for _, dir := range []string{at("real", "v-1.0.0"), at("real", "v-1.0.0-other")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []struct{ target, link string }{
		{at("real"), at("link")},
		{at("link"), at("link-to-link")},
		{at("real", "v-1.0.0-other"), at("real", "v-1.0.0", "out")},
		{at("loop-b"), at("loop-a")},
		{at("loop-a"), at("loop-b")},
	} {
		if err := env.CreateDirSymlink(link.target, link.link); err != nil {
			t.Fatal(err)
		}
	}

	target := at("real", "v-1.0.0")
	type test struct {
		name, path, dir string
		want            bool
	}
	tests := []test{
		{"the directory itself", target, target, true},
		{"file inside", at("real", "v-1.0.0", "extra.bin"), target, true},
		{"parent", at("real"), target, false},
		{"name with the same start", at("real", "v-1.0.0-other", "extra.bin"), target, false},
		{"path behind a link", at("link", "v-1.0.0", "extra.bin"), target, true},
		{"path behind a link to a link", at("link-to-link", "v-1.0.0", "extra.bin"), target, true},
		{"inside as written, behind a link that leads out", at("real", "v-1.0.0", "out", "extra.bin"), target, true},
		{"link to another directory", at("link", "v-1.0.0-other", "extra.bin"), target, false},
		{"missing directory", at("real", "v-1.0.0", "extra.bin"), at("missing"), false},
		{"links in a circle", at("loop-a", "extra.bin"), target, false},
	}
	if runtime.GOOS != "windows" { // A junction has no relative target.
		if err := os.Symlink("real", at("relative")); err != nil {
			t.Fatal(err)
		}
		tests = append(tests, test{"path behind a relative link", at("relative", "v-1.0.0", "extra.bin"), target, true})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := leadsThrough(tt.path, tt.dir); got != tt.want {
				t.Errorf("leadsThrough(%q, %q) = %v, want %v", tt.path, tt.dir, got, tt.want)
			}
		})
	}
}
