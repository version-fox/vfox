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
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
)

// A migration holds the lock of the installation root exclusively for its
// whole move. An installation holds it only while it claims its version and an
// uninstallation while it removes one, so one that starts while the root is
// being migrated is refused instead of writing under a root that is moving.
func TestInstallAndUninstallRefuseWhileTheRootLockIsHeld(t *testing.T) {
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
	mustInstall(t, s, "1.0")

	held, err := acquireInstallLock(s.rootLockPath(), exclusiveLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	if err := s.Install("2.0"); err == nil || !strings.Contains(err.Error(), "the installation root is locked") {
		t.Errorf("Install(2.0) while the root lock is held = %v, want the installation-root refusal", err)
	}
	if exists(s.packagePath("2.0")) {
		t.Error("2.0 was installed while the root lock was held")
	}
	if err := s.Uninstall("1.0"); err == nil || !strings.Contains(err.Error(), "the installation root is locked") {
		t.Errorf("Uninstall(1.0) while the root lock is held = %v, want the installation-root refusal", err)
	}
	if !s.CheckRuntimeExist("1.0") {
		t.Error("1.0 was removed while the root lock was held")
	}
}

// The lock of the installation root is shared by the installations and the
// uninstallations, as it was before the root had a lock: a claim of another
// SDK in the same root holds it shared, so installs and uninstalls of
// different SDKs run side by side, and only a migration, which holds it
// exclusively, keeps them out.
func TestTheRootLockKeepsOutOnlyAMigration(t *testing.T) {
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
	mustInstall(t, s, "1.0")

	// Another SDK that lives in the same installation root.
	other := &impl{
		Name:        "other-sdk",
		InstallPath: filepath.Join(filepath.Dir(s.InstallPath), "other-sdk"),
		envContext:  s.envContext,
		plugin: &plugin.Wrapper{
			Metadata: &plugin.Metadata{Name: "other-sdk"},
			Plugin:   &testPlugin{},
		},
	}

	// The claim of another installation or uninstallation in the root holds
	// the lock shared: installs and uninstalls go ahead.
	held, err := acquireInstallLock(s.rootLockPath(), sharedLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Install("2.0"); err != nil {
		t.Errorf("Install of another SDK while the root lock is held shared: %v", err)
	}
	if !other.CheckRuntimeExist("2.0") {
		t.Error("2.0 of the other SDK is not installed")
	}
	if err := s.Uninstall("1.0"); err != nil {
		t.Errorf("Uninstall while the root lock is held shared: %v", err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}

	// A migration holds the lock exclusively: an install is refused.
	migrating, err := acquireInstallLock(s.rootLockPath(), exclusiveLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	defer migrating.Close()
	if err := other.Install("3.0"); err == nil || !strings.Contains(err.Error(), "the installation root is locked") {
		t.Errorf("Install while the root lock is held exclusively = %v, want the installation-root refusal", err)
	}
	if exists(other.packagePath("3.0")) {
		t.Error("3.0 was installed under a root a migration holds")
	}
}

// A migration that finishes while PreInstall runs is caught when the root is
// claimed again: the claim is taken before the lock of the SDK is opened,
// which is what creates the directory of the SDK and its `.install.lock`
// under the root. Nothing but the lock of the root itself is left under the
// root that was moved away from.
func TestAnInstallCreatesNothingUnderARootMovedDuringPreInstall(t *testing.T) {
	p := &testPlugin{}
	s := newTestSDK(t, p)
	root := s.envContext.PathMeta.Shared.Installs
	newRoot := filepath.Join(filepath.Dir(root), "moved")
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newRoot, 0755); err != nil {
		t.Fatal(err)
	}
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		// The migration has finished and its marker names the new root, as
		// one that ran while this install was between its checks does.
		if err := os.WriteFile(filepath.Join(root, SdkRootMigratedName), []byte(newRoot+"\n"), 0666); err != nil {
			return nil, err
		}
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ctx.Version}}, nil
	}
	err := s.Install("1.0")
	if err == nil || !strings.Contains(err.Error(), newRoot) {
		t.Fatalf("Install(1.0) with the root moved during PreInstall = %v; want the refusal naming %s", err, newRoot)
	}
	if exists(s.InstallPath) {
		t.Errorf("the directory of the SDK was created under the old root at %s", s.InstallPath)
	}
	if exists(filepath.Join(s.InstallPath, sdkInstallLockName)) {
		t.Errorf("the lock of the SDK was created under the old root at %s", filepath.Join(s.InstallPath, sdkInstallLockName))
	}
	// The old root holds only what vfox leaves in it: the lock of the root and
	// the marker the migration wrote.
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{SdkRootLockName, SdkRootMigratedName}) {
		t.Fatalf("the old root holds %v, want only %s and %s", names, SdkRootLockName, SdkRootMigratedName)
	}
}

// In a VFOX_HOME shared by a group, the lock files another member created may not
// be writable. They are still opened for reading and locked, as flock and
// LockFileEx allow, so every version of the SDK can still be installed.
func TestLockFilesThatCannotBeWrittenStillLock(t *testing.T) {
	if runtime.GOOS != "windows" && os.Geteuid() == 0 {
		t.Skip("root can write any file")
	}
	p := (&testPlugin{}).withCommand(t, "tool")
	s := newTestSDK(t, p)
	mustInstall(t, s, "1.0")
	locks := []string{
		filepath.Join(s.InstallPath, sdkInstallLockName),
		filepath.Join(s.InstallPath, ".v-1.0.lock"),
	}
	for _, lock := range locks {
		if err := os.Chmod(lock, 0444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(lock, 0644) })
	}
	if err := s.Install("2.0"); err != nil {
		t.Fatalf("Install(2.0) with a read-only SDK lock: %v", err)
	}
	if _, err := s.InstallResolved("1.0", true); err != nil {
		t.Fatalf("reinstall of 1.0 with read-only locks: %v", err)
	}
	// A read-only lock still keeps a second installation out.
	held, err := acquireInstallLock(locks[0], exclusiveLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if second, err := acquireInstallLock(locks[0], exclusiveLock, 0755); err == nil {
		_ = second.Close()
		t.Fatal("a read-only lock was taken twice")
	}
}

// asSeparateProcess is called by a PostInstall that blocks to stand for another
// vfox. The test runs that vfox in a goroutine, which shares the environment, so
// this drops what its installation passes on to the commands PostInstall runs: a
// separate vfox would not inherit it.
func asSeparateProcess() {
	_ = os.Unsetenv(postInstallLocksEnv)
}

// A plain install mapped to a version whose reinstall starts during its PreInstall
// waits for the reinstall, and then finds the version installed.
func TestAMappedInstallWaitsForAReinstallThatStartedDuringPreInstall(t *testing.T) {
	shortLockWait(t)
	p := (&testPlugin{}).withCommand(t, "erl")
	s := newTestSDK(t, p)
	mustInstall(t, s, "OTP-29.1.2")

	postInstall := p.postInstall
	inPostInstall, release := make(chan struct{}), make(chan struct{})
	p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
		if filepath.Base(ctx.RootPath) == "v-OTP-29.1.2" {
			asSeparateProcess()
			close(inPostInstall)
			<-release
		}
		return postInstall(ctx)
	}
	reinstalled := make(chan error, 1)
	calls := 0
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		if ctx.Version == "29.1.2" {
			calls++
			if calls == 1 {
				// Another vfox reinstalls the version this request maps to.
				go func() {
					_, err := s.InstallResolved("OTP-29.1.2", true)
					reinstalled <- err
				}()
				<-inPostInstall
				time.AfterFunc(200*time.Millisecond, func() { close(release) })
			}
		}
		return renamedRelease(ctx)
	}
	got, err := s.InstallResolved("29.1.2", false)
	if err != nil || got != "OTP-29.1.2" {
		t.Errorf("InstallResolved(29.1.2) = %q, %v; want OTP-29.1.2, nil", got, err)
	}
	if err := <-reinstalled; err != nil {
		t.Fatalf("reinstall of OTP-29.1.2: %v", err)
	}
	if exists(s.packagePath("29.1.2")) {
		t.Error("29.1.2 was installed beside OTP-29.1.2")
	}
}

// A plain install that a plugin maps to the name of a copy that `install --as` is
// still making is refused at once, with the same reason it gets once the copy is
// made.
func TestAnInstallMappedToACopyBeingMadeIsRefusedAsACopy(t *testing.T) {
	shortLockWait(t)
	p := (&testPlugin{}).withCommand(t, "erl")
	s := newTestSDK(t, p)
	postInstall := p.postInstall
	inPostInstall, release := make(chan struct{}), make(chan struct{})
	p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
		if filepath.Base(ctx.RootPath) == "v-erl-db" {
			close(inPostInstall)
			<-release
		}
		return postInstall(ctx)
	}
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		version := ctx.Version
		if version == "31.0" {
			version = "erl-db"
		}
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: version}}, nil
	}
	copied := make(chan error, 1)
	go func() {
		_, err := s.InstallAs("30.0", "erl-db")
		copied <- err
	}()
	<-inPostInstall
	during := s.Install("31.0")
	close(release)
	if err := <-copied; err != nil {
		t.Fatalf("InstallAs(30.0, erl-db): %v", err)
	}
	after := s.Install("31.0")
	for when, err := range map[string]error{"while the copy is made": during, "after": after} {
		if err == nil || !strings.Contains(err.Error(), "is a copy made with `vfox install --as`") {
			t.Errorf("Install(31.0) %s: %v; want the copy refusal", when, err)
		}
	}
}

// Reinstalling a copy whose directory cannot be entered says so, and names the
// directory, instead of taking the copy for a plain version.
func TestReinstallOfACopyThatCannotBeEnteredNamesTheDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not keep the owner out on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can enter any directory")
	}
	p := (&testPlugin{}).withCommand(t, "erl")
	s := newTestSDK(t, p)
	if _, err := s.InstallAs("29.1.2", "erl-db"); err != nil {
		t.Fatal(err)
	}
	dir := s.packagePath("erl-db")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
	called := false
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		called = true
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ctx.Version}}, nil
	}
	_, err := s.InstallResolved("erl-db", true)
	if err == nil || !strings.Contains(err.Error(), dir) || strings.Contains(err.Error(), "was resolved to") {
		t.Fatalf("reinstall of an unreadable copy: %v; want an error that names %s", err, dir)
	}
	if called {
		t.Error("PreInstall was called for a copy whose receipt cannot be read")
	}
}

// A PostInstall that installs a version its plugin's PreInstall maps onto the
// version being installed fails at once instead of waiting for the installation
// that runs it, and the commands PostInstall starts are told which one that is.
// That holds when the installation root contains the path list separator, or a
// byte that is not valid UTF-8.
func TestAnInstallInPostInstallMappedOntoItsOwnVersionFailsAtOnce(t *testing.T) {
	for _, tc := range []struct{ name, dir string }{
		{"plain root", "installs"},
		{"root with the path list separator", "in" + string(os.PathListSeparator) + "stalls"},
		{"root that is not valid UTF-8", "in\xffstalls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wait := installLockWait
			installLockWait = 5 * time.Second
			t.Cleanup(func() { installLockWait = wait })
			p := (&testPlugin{}).withCommand(t, "erl")
			s := newTestSDK(t, p)
			s.InstallPath = filepath.Join(t.TempDir(), tc.dir, "test-sdk")
			// Some file systems refuse names that are not valid UTF-8.
			if err := os.MkdirAll(s.InstallPath, 0o755); err != nil {
				t.Skipf("cannot create %q here: %v", s.InstallPath, err)
			}
			p.preInstall = renamedRelease
			postInstall := p.postInstall
			var nested error
			var took time.Duration
			var inherited []string
			p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
				if filepath.Base(ctx.RootPath) == "v-OTP-29.1.2" {
					inherited = postInstallLocks()
					start := time.Now()
					nested = s.Install("29.1.2")
					took = time.Since(start)
				}
				return postInstall(ctx)
			}
			if err := s.Install("OTP-29.1.2"); err != nil {
				t.Fatalf("Install(OTP-29.1.2): %v", err)
			}
			if nested == nil || !strings.Contains(nested.Error(), "runs in the PostInstall of") {
				t.Errorf("Install(29.1.2) in the PostInstall of OTP-29.1.2: %v; want the PostInstall error", nested)
			}
			if took >= installLockWait {
				t.Errorf("Install(29.1.2) in the PostInstall of OTP-29.1.2 took %s; want it to fail at once", took)
			}
			if lock := s.versionLockPath("OTP-29.1.2"); !slices.Equal(inherited, []string{lock}) {
				t.Errorf("%s in PostInstall lists %q; want %q", postInstallLocksEnv, inherited, lock)
			}
			if value, set := os.LookupEnv(postInstallLocksEnv); set {
				t.Errorf("%s = %q after the installation; want it unset again", postInstallLocksEnv, value)
			}
			if exists(s.packagePath("29.1.2")) {
				t.Error("29.1.2 was installed beside OTP-29.1.2")
			}
		})
	}
}

// The locks of nested PostInstalls add up, and a value vfox did not set lists none.
func TestPostInstallLocksAddUp(t *testing.T) {
	t.Setenv(postInstallLocksEnv, "not a list")
	if locks := postInstallLocks(); locks != nil {
		t.Errorf("postInstallLocks() = %q for a value vfox did not set; want none", locks)
	}
	outer := filepath.Join(t.TempDir(), "a"+string(os.PathListSeparator)+"b", ".v-1.lock")
	inner := filepath.Join(t.TempDir(), "c\xffd", ".v-2.lock")
	t.Setenv(postInstallLocksEnv, "")
	_ = withPostInstallLock(outer, func() error {
		return withPostInstallLock(inner, func() error {
			if locks := postInstallLocks(); !slices.Equal(locks, []string{outer, inner}) {
				t.Errorf("postInstallLocks() = %q; want %q", locks, []string{outer, inner})
			}
			if !inPostInstallOf(outer) || !inPostInstallOf(inner) {
				t.Error("inPostInstallOf does not find both locks")
			}
			return nil
		})
	})
	if value := os.Getenv(postInstallLocksEnv); value != "" {
		t.Errorf("%s = %q after both PostInstalls; want it as it was", postInstallLocksEnv, value)
	}
}

// A plain install mapped onto a version that is uninstalled after the list given
// to PreInstall was checked again asks PreInstall again, instead of installing the
// answer, which names the version it was mapped onto and nothing else.
func TestAnInstallMappedOntoAVersionUninstalledMeanwhileAsksAgain(t *testing.T) {
	p := (&testPlugin{}).withCommand(t, "erl")
	s := newTestSDK(t, p)
	mustInstall(t, s, "OTP-29.1.2")
	p.preInstall = renamedRelease
	t.Cleanup(func() { afterInstallListRecheck = nil })
	afterInstallListRecheck = func() {
		afterInstallListRecheck = nil
		if err := s.Uninstall("OTP-29.1.2"); err != nil {
			t.Errorf("Uninstall(OTP-29.1.2): %v", err)
		}
	}
	p.preInstallCalls = 0
	if err := s.Install("29.1.2"); err != nil {
		t.Fatalf("Install(29.1.2): %v", err)
	}
	if p.preInstallCalls != 2 {
		t.Errorf("PreInstall was called %d times; want it asked again after the uninstall", p.preInstallCalls)
	}
	if !s.CheckRuntimeExist("29.1.2") {
		t.Error("29.1.2 is not installed")
	}
	if exists(s.packagePath("OTP-29.1.2")) {
		t.Error("the uninstalled OTP-29.1.2 was installed again from the answer given for it")
	}
}

// Lists of the same size are told apart by their versions.
func TestInstallListsOfTheSameSizeDiffer(t *testing.T) {
	item := &plugin.InstalledPackageItem{}
	if sameVersions(map[string]*plugin.InstalledPackageItem{"1.0": item}, map[string]*plugin.InstalledPackageItem{"2.0": item}) {
		t.Error("sameVersions takes 1.0 and 2.0 for the same list")
	}
	if !sameVersions(map[string]*plugin.InstalledPackageItem{"1.0": item}, map[string]*plugin.InstalledPackageItem{"1.0": {}}) {
		t.Error("sameVersions tells two lists of 1.0 apart")
	}
	if sameInstalling(map[Version]bool{"1.0": true}, map[Version]bool{"2.0": true}) {
		t.Error("sameInstalling takes 1.0 and 2.0 for the same set")
	}
	if !sameInstalling(map[Version]bool{"1.0": true}, map[Version]bool{"1.0": true}) {
		t.Error("sameInstalling tells two sets of 1.0 apart")
	}
}

// A version whose lock cannot be opened is not taken for one being installed, and
// waiting for it reports why the lock could not be opened.
func TestALockThatCannotBeOpened(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	// The installation root is under a file, so its lock files cannot be created.
	s.InstallPath = filepath.Join(file, "test-sdk")
	if s.installationRunning("1.0") {
		t.Error("installationRunning(1.0) = true for a lock that cannot be opened")
	}
	err := s.waitForInstallation("1", "1.0")
	if err == nil || !strings.Contains(err.Error(), "cannot install 1: create installation root") {
		t.Errorf("waitForInstallation = %v; want the error that kept the lock from opening", err)
	}
}

// Installing an already-installed version on a root the user cannot write must
// succeed without touching .root.lock, and installing a missing version there
// must report the permission failure rather than claiming a migration is running.
func TestInstallOfAlreadyInstalledVersionSucceedsOnReadOnlyRoot(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
	}
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
	mustInstall(t, s, "1.0")

	root := s.envContext.PathMeta.Shared.Installs
	if err := os.Remove(s.rootLockPath()); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0755) })

	if err := s.Install("1.0"); err != nil {
		t.Fatalf("Install(1.0) on read-only root = %v, want nil", err)
	}
	if exists(s.rootLockPath()) {
		t.Errorf(".root.lock was created in read-only root")
	}

	err := s.Install("2.0")
	if err == nil {
		t.Fatal("Install(2.0) on read-only root succeeded, want error")
	}
	if strings.Contains(err.Error(), "a migration of it may be running") || strings.Contains(err.Error(), "the installation root is locked") {
		t.Errorf("Install(2.0) on read-only root reported a migration lock: %v", err)
	}
}

// checkInstallRoot only reports a possible migration when the lock is actually
// held; a missing .root.lock or an EACCES/read-only open error is treated as
// not held, while .vfox-migrated is still checked.
func TestCheckInstallRootTreatsMissingAndUnwritableOpenAsNotHeld(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	root := s.envContext.PathMeta.Shared.Installs
	if err := os.MkdirAll(root, 0755); err != nil {
		t.Fatal(err)
	}

	// Missing .root.lock is treated as not held and creates nothing.
	if err := s.checkInstallRoot(); err != nil {
		t.Fatalf("checkInstallRoot with missing .root.lock = %v, want nil", err)
	}
	if exists(s.rootLockPath()) {
		t.Fatalf("checkInstallRoot created %s", s.rootLockPath())
	}

	// Permission error opening .root.lock (EACCES) is treated as not held.
	prevOpen := openRootLockForCheck
	openRootLockForCheck = func(string) (*os.File, error) {
		return nil, fs.ErrPermission
	}
	t.Cleanup(func() { openRootLockForCheck = prevOpen })
	if err := s.checkInstallRoot(); err != nil {
		t.Fatalf("checkInstallRoot with EACCES = %v, want nil", err)
	}

	// Even when .root.lock cannot be opened, a .vfox-migrated marker is still honored.
	moved := filepath.Join(filepath.Dir(root), "moved")
	if err := os.WriteFile(filepath.Join(root, SdkRootMigratedName), []byte(moved+"\n"), 0666); err != nil {
		t.Fatal(err)
	}
	if err := s.checkInstallRoot(); err == nil || !strings.Contains(err.Error(), moved) {
		t.Fatalf("checkInstallRoot with EACCES and migrated marker = %v, want refusal naming %s", err, moved)
	}
}

// Regression test for review point 5: when PreInstall resolves a requested
// version (such as "1") to an already-installed version (such as "1.0.0"),
// installing it succeeds without creating or claiming .root.lock — including
// on a read-only shared root filled by main — while a held .root.lock or a
// .vfox-migrated marker still refuses.
func TestInstallOfPreInstallResolvedAlreadyInstalledVersionSucceedsOnReadOnlyRoot(t *testing.T) {
	resolvingPlugin := func() *testPlugin {
		p := (&testPlugin{}).withCommand(t, "tool")
		p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			ver := ctx.Version
			switch ver {
			case "1":
				ver = "1.0.0"
			case "2":
				ver = "2.0.0"
			}
			return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ver}}, nil
		}
		return p
	}

	t.Run("does not create .root.lock when resolved version is already installed", func(t *testing.T) {
		s := newTestSDK(t, resolvingPlugin())
		mustInstall(t, s, "1.0.0")
		if err := os.Remove(s.rootLockPath()); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}

		got, err := s.InstallResolved("1", false)
		if err != nil || got != "1.0.0" {
			t.Fatalf("InstallResolved(1) = %q, %v; want 1.0.0, nil", got, err)
		}
		if exists(s.rootLockPath()) {
			t.Errorf(".root.lock was created when PreInstall resolved to an already-installed version")
		}
	})

	t.Run("succeeds on read-only shared root without .root.lock", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
		}
		s := newTestSDK(t, resolvingPlugin())
		mustInstall(t, s, "1.0.0")

		root := s.envContext.PathMeta.Shared.Installs
		if err := os.Remove(s.rootLockPath()); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.Chmod(root, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0755) })

		got, err := s.InstallResolved("1", false)
		if err != nil || got != "1.0.0" {
			t.Fatalf("InstallResolved(1) on read-only root = %q, %v; want 1.0.0, nil", got, err)
		}
		if exists(s.rootLockPath()) {
			t.Errorf(".root.lock was created in read-only root")
		}

		// Also succeeds when the SDK directory itself is read-only and has no lock files.
		for _, lock := range []string{
			filepath.Join(s.InstallPath, sdkInstallLockName),
			s.versionLockPath("1.0.0"),
		} {
			if err := os.Remove(lock); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(s.InstallPath, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(s.InstallPath, 0755) })

		got, err = s.InstallResolved("1", false)
		if err != nil || got != "1.0.0" {
			t.Fatalf("InstallResolved(1) on read-only root without SDK locks = %q, %v; want 1.0.0, nil", got, err)
		}

		// Installing a missing resolved version still fails with a lock/permission error, not migration.
		_, err = s.InstallResolved("2", false)
		if err == nil {
			t.Fatal("InstallResolved(2) on read-only root succeeded, want error")
		}
		if strings.Contains(err.Error(), "a migration of it may be running") || strings.Contains(err.Error(), "the installation root is locked") {
			t.Errorf("InstallResolved(2) on read-only root reported a migration lock: %v", err)
		}
	})

	t.Run("still refuses when .root.lock is held by a migration during PreInstall", func(t *testing.T) {
		p := resolvingPlugin()
		s := newTestSDK(t, p)
		mustInstall(t, s, "1.0.0")

		var held *os.File
		t.Cleanup(func() {
			if held != nil {
				_ = held.Close()
			}
		})
		basePreInstall := p.preInstall
		p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			var err error
			held, err = acquireInstallLock(s.rootLockPath(), exclusiveLock, 0755)
			if err != nil {
				return nil, err
			}
			return basePreInstall(ctx)
		}

		_, err := s.InstallResolved("1", false)
		if err == nil || !strings.Contains(err.Error(), "the installation root is locked") {
			t.Fatalf("InstallResolved(1) with .root.lock held during PreInstall = %v, want root-lock refusal", err)
		}
	})

	t.Run("still refuses when root is migrated during PreInstall", func(t *testing.T) {
		p := resolvingPlugin()
		s := newTestSDK(t, p)
		mustInstall(t, s, "1.0.0")
		root := s.envContext.PathMeta.Shared.Installs
		if err := os.Remove(s.rootLockPath()); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		moved := filepath.Join(filepath.Dir(root), "moved")
		basePreInstall := p.preInstall
		p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			if err := os.WriteFile(filepath.Join(root, SdkRootMigratedName), []byte(moved+"\n"), 0666); err != nil {
				return nil, err
			}
			return basePreInstall(ctx)
		}

		_, err := s.InstallResolved("1", false)
		if err == nil || !strings.Contains(err.Error(), moved) {
			t.Fatalf("InstallResolved(1) with root migrated during PreInstall = %v, want refusal naming %s", err, moved)
		}
	})
}

// Regression test for interrupted migration marker (.vfox-migrating-to):
// install, link, and adopt refuse to write into a root with an interrupted
// migration, naming the destination, `vfox migrate <dest>`, and how to abandon
// by removing .vfox-migrating-to, while use and uninstall remain allowed.
func TestInterruptedMigrationMarkerRefusesWritesAndAllowsUninstall(t *testing.T) {
	stubShellAndRegistry(t)
	t.Setenv(env.HookFlag, "bash")

	p := (&testPlugin{}).withCommand(t, "tool")
	s := newTestSDK(t, p)
	mustInstall(t, s, "1.0")

	root := s.envContext.PathMeta.Shared.Installs
	dest := filepath.Join(filepath.Dir(root), "new-installs")
	markerPath := filepath.Join(root, SdkRootMigratingToName)
	markerData, err := json.Marshal(struct {
		Dest string `json:"dest"`
	}{Dest: dest})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(markerPath, markerData, 0666); err != nil {
		t.Fatal(err)
	}

	assertRefused := func(op string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s succeeded on root carrying %s, want refusal", op, SdkRootMigratingToName)
		}
		for _, want := range []string{dest, "vfox migrate " + dest, markerPath, "abandon"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s error %q does not mention %q", op, err.Error(), want)
			}
		}
	}

	assertRefused("Install(2.0)", s.Install("2.0"))
	if exists(s.packagePath("2.0")) {
		t.Fatalf("2.0 was created despite %s marker", SdkRootMigratingToName)
	}

	_, err = s.InstallResolved("1.0", true)
	assertRefused("InstallResolved(1.0, reinstall)", err)

	_, err = s.InstallAs("1.0", "copy1")
	assertRefused("InstallAs(1.0, copy1)", err)
	if exists(s.packagePath("copy1")) {
		t.Fatalf("copy1 was created despite %s marker", SdkRootMigratingToName)
	}

	// Prepare a valid external directory to link so Link passes target validation
	// and hits the root marker refusal.
	extDir := filepath.Join(t.TempDir(), "ext-sdk")
	if err := os.MkdirAll(filepath.Join(extDir, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	cmdName := "tool"
	if runtime.GOOS == "windows" {
		cmdName = "tool.exe"
	}
	if err := os.WriteFile(filepath.Join(extDir, "bin", cmdName), []byte("stub"), 0755); err != nil {
		t.Fatal(err)
	}
	assertRefused("Link(ext)", s.Link("ext", extDir, LinkOptions{}))
	if exists(s.packagePath("ext")) {
		t.Fatalf("ext link was created despite %s marker", SdkRootMigratingToName)
	}

	_, err = s.Adopt("1.0")
	assertRefused("Adopt(1.0)", err)

	// Use must still succeed so versions remaining in the old root can be used.
	if err := s.UseWithConfig("1.0", env.Global, false); err != nil {
		t.Fatalf("UseWithConfig(1.0, global) on root carrying %s = %v, want nil", SdkRootMigratingToName, err)
	}

	// Uninstall must still succeed so the user can remove a conflicting entry
	// before rerunning `vfox migrate <dest>`.
	if err := s.Uninstall("1.0"); err != nil {
		t.Fatalf("Uninstall(1.0) on root carrying %s = %v, want nil", SdkRootMigratingToName, err)
	}
	if exists(s.packagePath("1.0")) {
		t.Fatalf("1.0 still exists after Uninstall")
	}
}

// installingVersions must probe only versions that have an .installing marker
// or an existing version directory, never orphaned .v-<version>.lock files of
// uninstalled versions.
func TestInstallingVersionsSkipsOrphanedLockFiles(t *testing.T) {
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
	mustInstall(t, s, "2.0.0")
	mustInstall(t, s, "4.0.0")

	// Orphaned lock file of an uninstalled version (neither v-1.0.0 nor .v-1.0.0.installing).
	orphanLock, err := acquireInstallLock(s.versionLockPath("1.0.0"), exclusiveLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	defer orphanLock.Close()

	// Intact installed version whose lock is held (as during --reinstall --locked).
	reinstallLock, err := acquireInstallLock(s.versionLockPath("2.0.0"), exclusiveLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	defer reinstallLock.Close()

	// Pending fresh install with .installing marker and held lock.
	if err := os.WriteFile(s.installMarkerPath("3.0.0"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	pendingLock, err := acquireInstallLock(s.versionLockPath("3.0.0"), exclusiveLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	defer pendingLock.Close()

	got := s.installingVersions()
	if got["1.0.0"] {
		t.Error("installingVersions() reported orphaned lock 1.0.0 as installing")
	}
	if !got["2.0.0"] {
		t.Error("installingVersions() missed installed version 2.0.0 with held lock")
	}
	if !got["3.0.0"] {
		t.Error("installingVersions() missed pending version 3.0.0 with marker and held lock")
	}
	if got["4.0.0"] {
		t.Error("installingVersions() reported idle installed version 4.0.0 as installing")
	}
}

// installationRunning probes with a shared lock so concurrent probes do not
// block each other, while non-blocking exclusive claims retry briefly past a
// transient shared probe and still fail promptly on a genuine exclusive holder.
func TestInstallationRunningSharedProbeAndTransientAcquireRetry(t *testing.T) {
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
	mustInstall(t, s, "1.0.0")
	lockPath := s.versionLockPath("1.0.0")

	// A shared lock held by another probe must not make installationRunning report busy.
	sharedHeld1, err := acquireInstallLock(lockPath, sharedLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	if s.installationRunning("1.0.0") {
		_ = sharedHeld1.Close()
		t.Fatal("installationRunning(1.0.0) = true while only a shared probe lock is held")
	}

	// Release the transient shared lock shortly; exclusive acquire must retry and succeed.
	released1 := make(chan struct{})
	time.AfterFunc(15*time.Millisecond, func() {
		_ = sharedHeld1.Close()
		close(released1)
	})
	claimed, err := acquireInstallLock(lockPath, exclusiveLock, 0755)
	<-released1
	if err != nil {
		t.Fatalf("acquireInstallLock failed on transient shared probe: %v", err)
	}
	// While exclusive lock is held, installationRunning must report true, and
	// both acquireInstallLock and tryLockVersionForUninstall must fail promptly.
	if !s.installationRunning("1.0.0") {
		_ = claimed.Close()
		t.Fatal("installationRunning(1.0.0) = false while exclusive lock is held")
	}
	if second, err := acquireInstallLock(lockPath, exclusiveLock, 0755); err == nil {
		_ = second.Close()
		_ = claimed.Close()
		t.Fatal("acquireInstallLock succeeded while exclusive lock is held")
	} else if !IsInstallLockHeld(err) {
		_ = claimed.Close()
		t.Fatalf("acquireInstallLock error = %v, want IsInstallLockHeld", err)
	}
	if ulock, err := s.tryLockVersionForUninstall("1.0.0"); err == nil {
		if ulock != nil {
			_ = ulock.Close()
		}
		_ = claimed.Close()
		t.Fatal("tryLockVersionForUninstall succeeded while exclusive lock is held")
	} else if !IsInstallLockHeld(err) {
		_ = claimed.Close()
		t.Fatalf("tryLockVersionForUninstall error = %v, want IsInstallLockHeld", err)
	}
	if err := claimed.Close(); err != nil {
		t.Fatal(err)
	}

	// tryLockVersionForUninstall must also ride out a transient shared probe.
	sharedHeld2, err := acquireInstallLock(lockPath, sharedLock, 0755)
	if err != nil {
		t.Fatal(err)
	}
	released2 := make(chan struct{})
	time.AfterFunc(15*time.Millisecond, func() {
		_ = sharedHeld2.Close()
		close(released2)
	})
	ulock, err := s.tryLockVersionForUninstall("1.0.0")
	<-released2
	if err != nil {
		t.Fatalf("tryLockVersionForUninstall failed on transient shared probe: %v", err)
	}
	if ulock != nil {
		_ = ulock.Close()
	}
}

// Parallel install/uninstall cycles across distinct versions with many other
// installed versions, leftover orphaned .v-<version>.lock files, and concurrent
// lock probes must complete with zero transient lock failures.
func TestParallelInstallUninstallWithOrphanedLocksAndProbes(t *testing.T) {
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))

	// Seed 10 baseline installed versions so installingVersions probes many
	// existing version directories on every install.
	for i := range 10 {
		mustInstall(t, s, Version(fmt.Sprintf("1.%d.0", i)))
	}
	// Seed orphaned .v-<version>.lock files from previously uninstalled versions.
	for i := range 6 {
		v := Version(fmt.Sprintf("9.%d.0", i))
		lock, err := acquireInstallLock(s.versionLockPath(v), exclusiveLock, 0755)
		if err != nil {
			t.Fatal(err)
		}
		if err := lock.Close(); err != nil {
			t.Fatal(err)
		}
	}

	const (
		workers = 4
		rounds  = 40
	)
	// Pre-create orphaned lock files for the worker versions as well.
	for w := range workers {
		v := Version(fmt.Sprintf("2.%d.0", w))
		lock, err := acquireInstallLock(s.versionLockPath(v), exclusiveLock, 0755)
		if err != nil {
			t.Fatal(err)
		}
		if err := lock.Close(); err != nil {
			t.Fatal(err)
		}
	}

	// Hammer installingVersions and HasVersionDirs concurrently throughout the run.
	var stopProbes atomic.Bool
	var probeWG sync.WaitGroup
	for range 2 {
		probeWG.Add(1)
		go func() {
			defer probeWG.Done()
			for !stopProbes.Load() {
				_ = s.installingVersions()
				_ = s.HasVersionDirs()
			}
		}()
	}

	errCh := make(chan error, workers*rounds*2)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		v := Version(fmt.Sprintf("2.%d.0", w))
		// Give each worker its own SDK/plugin instance over the same install root
		// (mirroring independent vfox processes without sharing mutable testPlugin fields).
		workerSDK := &impl{
			Name:        s.Name,
			InstallPath: s.InstallPath,
			envContext:  s.envContext,
			plugin: &plugin.Wrapper{
				Metadata: &plugin.Metadata{Name: s.Name},
				Plugin:   (&testPlugin{}).withCommand(t, "tool"),
			},
		}
		go func() {
			defer wg.Done()
			for r := range rounds {
				if err := workerSDK.Install(v); err != nil {
					errCh <- fmt.Errorf("worker %d round %d install %s: %w", w, r, v, err)
					return
				}
				if err := workerSDK.Uninstall(v); err != nil {
					errCh <- fmt.Errorf("worker %d round %d uninstall %s: %w", w, r, v, err)
					return
				}
			}
		}()
	}

	wg.Wait()
	stopProbes.Store(true)
	probeWG.Wait()
	close(errCh)

	for err := range errCh {
		t.Error(err)
	}
}
