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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/plugin"
)

func TestLuaRollbackInstallBeforeLocalFilesMoveBack(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	dir := t.TempDir()
	hooks := filepath.Join(dir, "hooks")
	if err := os.Mkdir(hooks, 0755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(dir, "installer")
	mustWrite(t, source, "payload")
	mustWrite(t, filepath.Join(dir, "metadata.lua"), `PLUGIN = {name="test-sdk", version="0.0.1"}`)
	mustWrite(t, filepath.Join(hooks, "available.lua"), `function PLUGIN:Available(ctx) return {} end`)
	mustWrite(t, filepath.Join(hooks, "env_keys.lua"), `function PLUGIN:EnvKeys(ctx) return {} end`)
	mustWrite(t, filepath.Join(hooks, "pre_install.lua"), `
function PLUGIN:PreInstall(ctx)
  return {version="1.2.3", url=RUNTIME.pluginDirPath.."/installer", note="release",
          addition={{name="extra", version="2", note="tools"}}}
end`)
	mustWrite(t, filepath.Join(hooks, "post_install.lua"), `
function PLUGIN:PostInstall(ctx)
  self.root = ctx.rootPath
  ctx.rootPath, ctx.sdkInfo[PLUGIN.name].path, ctx.options.flavor = "", "", ""
  ctx.sdkInfo.extra = nil
  error({message="installer failed"})
end`)
	mustWrite(t, filepath.Join(hooks, "rollback_install.lua"), `
function PLUGIN:RollbackInstall(ctx)
  assert(ctx.rootPath == self.root and ctx.options.flavor == "debug" and ctx.restoresPrevious == false)
  local main = ctx.sdkInfo[PLUGIN.name]
  assert(main.version == "1.2.3" and main.note == "release")
  assert(ctx.sdkInfo.extra.note == "tools" and ctx.sdkInfo["add-extra"].version == "2")
  local f = assert(io.open(main.path.."/installer", "r"))
  assert(f:read("*a") == "payload")
  f:close()
  local log = assert(io.open(RUNTIME.pluginDirPath.."/log", "a"))
  log:write(ctx.stage, " ", ctx.rootPath, " ", main.path, " ", ctx.sdkInfo.extra.path)
  log:close()
end`)
	plug, err := plugin.CreatePlugin(dir, s.envContext)
	if err != nil {
		t.Fatal(err)
	}
	defer plug.Close()
	s.plugin = plug

	_, err = s.InstallResolvedWithOptions("stable", InstallOptions{ToolOptions: map[string]string{"flavor": "debug"}})
	var refusal *plugin.RefusalError
	if !errors.As(err, &refusal) || err.Error() != "installer failed" {
		t.Fatalf("want only the original PostInstall refusal, got %v", err)
	}
	root := s.packagePath("1.2.3")
	want := "PostInstall " + root + " " + s.mainRuntimePath("1.2.3") + " " + filepath.Join(root, "add-extra-2")
	if got := readHookLog(t, filepath.Join(dir, "log")); got != want {
		t.Errorf("RollbackInstall log = %q, want %q once", got, want)
	}
	if readHookLog(t, source) != "payload" || len(entriesOf(t, s)) != 0 {
		t.Error("failed install did not return the local file and clean up")
	}
}

// A non-empty directory cannot be removed by os.Remove, even when running as root.
func blockInstallMarkerRemoval(t *testing.T, marker string) {
	t.Helper()
	mustRemove(t, marker)
	if err := os.Mkdir(marker, 0755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(marker, "blocker"), "")
}

func TestRollbackInstallOnFinalizeFailure(t *testing.T) {
	s, p := newCopyTestSDK(t)
	marker := s.installMarkerPath("3.12.7")
	rollbackErr := errors.New("registry cleanup failed")
	p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
		mustWrite(t, filepath.Join(ctx.SdkInfo["test-sdk"].Path, "new"), "payload")
		blockInstallMarkerRemoval(t, marker)
		ctx.RootPath = "changed"
		ctx.SdkInfo["test-sdk"].Path = "changed"
		delete(ctx.SdkInfo, "test-sdk")
		ctx.Options["flavor"] = "changed"
		return nil
	}
	calls := 0
	p.rollbackInstall = func(ctx *plugin.RollbackInstallHookCtx) error {
		calls++
		main := ctx.SdkInfo["test-sdk"]
		if ctx.Stage != "finalize" || ctx.RestoresPrevious || ctx.RootPath != s.packagePath("3.12.7") || ctx.Options["flavor"] != "debug" ||
			main == nil || main.Version != "3.12.7" || main.Path != s.mainRuntimePath("3.12.7") {
			t.Fatalf("wrong rollback context: %+v, main = %+v", ctx, main)
		}
		if !exists(filepath.Join(main.Path, "new")) || !exists(filepath.Join(ctx.RootPath, receiptFilename)) {
			t.Error("expected the new payload and receipt before cleanup")
		}
		return rollbackErr
	}
	_, err := s.InstallResolvedWithOptions("3.12", InstallOptions{ToolOptions: map[string]string{"flavor": "debug"}})
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != marker || !errors.Is(err, rollbackErr) {
		t.Fatalf("want marker and rollback errors, got %v", err)
	}
	want := "finish installation: " + pathErr.Error() + "\nplugin [RollbackInstall] method error: " + rollbackErr.Error() +
		"\nTo let the plugin clean up what it registered, run `vfox install test-sdk@3.12.7` and then `vfox uninstall test-sdk@3.12.7`\nremove installation marker: "
	if !strings.HasPrefix(err.Error(), want) {
		t.Errorf("want the original error first, recovery instructions and the cleanup error, got %v", err)
	}
	if calls != 1 || exists(s.packagePath("3.12.7")) {
		t.Errorf("RollbackInstall calls = %d, remaining entries = %v", calls, entriesOf(t, s))
	}
}

func TestFailedInstallWithoutRollbackInstall(t *testing.T) {
	boom := errors.New("installer failed")
	p := &testPlugin{postInstall: func(*plugin.PostInstallHookCtx) error { return boom }}
	p.preUninstall = func(*plugin.PreUninstallHookCtx) error {
		t.Fatal("PreUninstall must not run on a partial installation")
		return nil
	}
	s := newTestSDK(t, p)
	if err := s.Install("1"); !errors.Is(err, boom) || err.Error() != "plugin [PostInstall] method error: installer failed" {
		t.Fatalf("want the unchanged PostInstall error, got %v", err)
	}
	if got := entriesOf(t, s); len(got) != 0 {
		t.Errorf("failed installation left %v", got)
	}
}

func TestRollbackInstallRequiresFailedInstallAndStartedPostInstall(t *testing.T) {
	p := &testPlugin{rollbackInstall: func(*plugin.RollbackInstallHookCtx) error {
		t.Fatal("unexpected RollbackInstall")
		return nil
	}}
	s := newTestSDK(t, p)
	p.withCommand(t, "tool")
	mustInstall(t, s, "1")

	missing := filepath.Join(t.TempDir(), "missing")
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ctx.Version, Path: missing}}, nil
	}
	if err := s.Install("2"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("want a missing source before PostInstall, got %v", err)
	}

	// Without PostInstall, even a failure at the very last step must skip rollback.
	p.preInstall, p.postInstall = nil, nil
	p.fingerprint = func(*plugin.FingerprintHookCtx) (*plugin.FingerprintHookResult, error) {
		blockInstallMarkerRemoval(t, s.installMarkerPath("3"))
		return &plugin.FingerprintHookResult{}, nil
	}
	if err := s.Install("3"); err == nil || !strings.HasPrefix(err.Error(), "finish installation:") {
		t.Fatalf("want a finalization error without PostInstall, got %v", err)
	}
}

func TestRollbackInstallBeforeRestoringPrevious(t *testing.T) {
	p := (&testPlugin{}).withCommand(t, "tool")
	s := newTestSDK(t, p)
	note := installWithNote(t, s, "1.0")
	before := filesOf(t, s)
	postErr := errors.New("installer failed")
	rollbackErr := &plugin.RefusalError{Message: "could not unregister"}
	p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
		mustWrite(t, filepath.Join(ctx.SdkInfo["test-sdk"].Path, "note"), "replacement")
		return postErr
	}
	calls := 0
	p.rollbackInstall = func(ctx *plugin.RollbackInstallHookCtx) error {
		calls++
		if ctx.Stage != "PostInstall" || !ctx.RestoresPrevious || ctx.RootPath != s.packagePath("1.0") || !s.hasPrevious("1.0") ||
			readHookLog(t, note) != "replacement" {
			t.Error("rollback did not see the failed replacement with the previous version set aside")
		}
		return rollbackErr
	}
	err := s.Reinstall("1.0")
	want := "plugin [PostInstall] method error: installer failed\ncould not unregister\nTo register the version again, run `vfox install --reinstall test-sdk@1.0`"
	if !errors.Is(err, postErr) || !errors.Is(err, rollbackErr) || err.Error() != want {
		t.Fatalf("want both hook errors in order, got %v", err)
	}
	if calls != 1 {
		t.Errorf("RollbackInstall called %d times, want once", calls)
	}
	mustLeaveFiles(t, s, before)
}

func TestRollbackInstallRecoveryAdvice(t *testing.T) {
	s, p := newCopyTestSDK(t)
	postInstall := p.postInstall
	fail := func(*plugin.PostInstallHookCtx) error { return errors.New("install failed") }
	p.postInstall = fail
	p.rollbackInstall = func(*plugin.RollbackInstallHookCtx) error { return errors.New("rollback failed") }
	check := func(err error, advice string) {
		t.Helper()
		want := "plugin [PostInstall] method error: install failed\nplugin [RollbackInstall] method error: rollback failed\n" + advice
		if err == nil || err.Error() != want {
			t.Fatalf("got %v, want %s", err, want)
		}
	}

	// --reinstall also accepts a missing version. Nothing will be put back.
	check(s.Reinstall("3.12.7"), "To let the plugin clean up what it registered, run `vfox install test-sdk@3.12.7` and then `vfox uninstall test-sdk@3.12.7`")

	const copyAdvice = "To let the plugin clean up what it registered, run `vfox install test-sdk@3.12 --as mine` and then `vfox uninstall test-sdk@mine`"
	_, err := s.InstallAs("3.12", "mine")
	check(err, copyAdvice)

	p.postInstall = postInstall
	if _, err := s.InstallAs("3.12", "mine"); err != nil {
		t.Fatal(err)
	}
	p.postInstall = fail
	check(s.Reinstall("mine"), "To register the version again, run `vfox install --reinstall test-sdk@mine`")

	// An incomplete copy has a receipt but no installation to restore.
	mustWrite(t, s.installMarkerPath("mine"), "")
	check(s.Reinstall("mine"), copyAdvice)
}

func TestRollbackInstallOnFinalizeFailureOfCopyReinstall(t *testing.T) {
	s, p := newCopyTestSDK(t)
	if _, err := s.InstallAs("3.12", "mine"); err != nil {
		t.Fatal(err)
	}
	before := filesOf(t, s)
	marker := s.installMarkerPath("mine")
	p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
		mustWrite(t, filepath.Join(ctx.RootPath, "replacement"), "new")
		blockInstallMarkerRemoval(t, marker)
		return nil
	}
	calls := 0
	p.rollbackInstall = func(ctx *plugin.RollbackInstallHookCtx) error {
		calls++
		if ctx.Stage != "finalize" || !ctx.RestoresPrevious || ctx.SdkInfo["test-sdk"].Version != "mine" || !s.hasPrevious("mine") ||
			!exists(filepath.Join(ctx.RootPath, "replacement")) || !exists(s.copyMarkerPath("mine")) {
			t.Error("rollback did not see the failed replacement under the copy's name")
		}
		// Let restorePrevious remove the marker on its second try.
		return os.Remove(filepath.Join(marker, "blocker"))
	}
	err := s.Reinstall("mine")
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != marker || err.Error() != "finish installation: "+pathErr.Error() || calls != 1 {
		t.Fatalf("want just the marker error and one rollback, got %v and %d calls", err, calls)
	}
	mustLeaveFiles(t, s, before)
}

func TestRollbackInstallCanInstallAnotherVersion(t *testing.T) {
	t.Setenv(postInstallLocksEnv, "")
	wait := installLockWait
	installLockWait = 5 * time.Second
	t.Cleanup(func() { installLockWait = wait })
	p := &testPlugin{preInstall: renamedRelease}
	s := newTestSDK(t, p)
	boom := errors.New("installer failed")
	p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
		if ctx.SdkInfo["test-sdk"].Version == "OTP-29.1.2" {
			return boom
		}
		return nil
	}
	p.rollbackInstall = func(*plugin.RollbackInstallHookCtx) error {
		if !inPostInstallOf(s.versionLockPath("OTP-29.1.2")) {
			t.Fatal("nested commands would not inherit the version lock")
		}
		if err := s.Install("29.1.2"); err == nil || !strings.Contains(err.Error(), "would wait for itself") {
			t.Errorf("nested install mapped to its own version: %v", err)
		}
		return s.Install("28.1")
	}
	if err := s.Install("OTP-29.1.2"); !errors.Is(err, boom) || err.Error() != "plugin [PostInstall] method error: installer failed" {
		t.Fatalf("want only the original failure, got %v", err)
	}
	if !s.CheckRuntimeExist("28.1") || os.Getenv(postInstallLocksEnv) != "" {
		t.Error("nested installation missing or lock environment leaked")
	}
}
