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
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
)

// stubShellAndRegistry keeps a test from opening a shell and from writing the
// Windows registry of whoever runs it. It returns how many shells were opened.
func stubShellAndRegistry(t *testing.T) *int {
	t.Helper()
	opened := 0
	oldOpen, oldApply, oldRemove := openShell, env.ApplyEnvsToRegistry, env.RemoveEnvsFromRegistry
	oldRead, oldWrite := env.ReadRegistry, env.WriteRegistry
	openShell = func(int) error { opened++; return nil }
	env.ApplyEnvsToRegistry = func(*env.Envs) error { return nil }
	env.RemoveEnvsFromRegistry = func(*env.Envs) error { return nil }
	env.ReadRegistry = func() (env.RegistryState, error) { return nil, nil }
	env.WriteRegistry = func(env.RegistryState) error { return nil }
	t.Cleanup(func() {
		openShell, env.ApplyEnvsToRegistry, env.RemoveEnvsFromRegistry = oldOpen, oldApply, oldRemove
		env.ReadRegistry, env.WriteRegistry = oldRead, oldWrite
	})
	return &opened
}

// Uninstall moves the global version with or without the hook, and never hands
// off to a new shell.
func TestUninstallOpensNoShell(t *testing.T) {
	for _, hook := range []string{"", "bash"} {
		t.Run("hook="+hook, func(t *testing.T) {
			s := installedSDK(t)
			opened := stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")
			t.Setenv(env.HookFlag, hook)

			if err := s.Uninstall("2.0.0", "1.0.0"); err != nil {
				t.Fatalf("Uninstall(2.0.0): %v", err)
			}
			if got := s.globalVersion(); got != "1.0.0" {
				t.Errorf("global version = %q, want 1.0.0", got)
			}
			if *opened != 0 {
				t.Errorf("opened %d shells, want none", *opened)
			}
		})
	}
}

// mustMakeGlobal makes version the global one, as vfox use -g does in a shell with the hook.
func mustMakeGlobal(t *testing.T, s *impl, version Version) {
	t.Helper()
	t.Setenv(env.HookFlag, "bash")
	if err := s.UseWithConfig(version, env.Global, false); err != nil {
		t.Fatalf("UseWithConfig(%s, global): %v", version, err)
	}
}

// use -g in a Windows shell without the hook still hands off to a new shell, so
// that the user gets the new version right away. It warns of a switch to the
// global scope only when another scope was asked for.
func TestUseWithoutTheHookOpensAShellOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows falls back to the global scope without the hook")
	}
	for _, scope := range []env.UseScope{env.Global, env.Session} {
		t.Run(scope.String(), func(t *testing.T) {
			s := installedSDK(t)
			opened := stubShellAndRegistry(t)
			t.Setenv(env.HookFlag, "")
			out := capturePterm(t)

			if err := s.UseWithConfig("1.0.0", scope, false); err != nil {
				t.Fatalf("UseWithConfig(1.0.0, %s): %v", scope, err)
			}
			if *opened != 1 {
				t.Errorf("opened %d shells, want 1", *opened)
			}
			if got := s.globalVersion(); got != "1.0.0" {
				t.Errorf("global version = %q, want 1.0.0", got)
			}
			warned := strings.Contains(out.String(), "Switching to global scope")
			if want := scope != env.Global; warned != want {
				t.Errorf("warned of a switch to the global scope = %v, want %v\n%s", warned, want, out.String())
			}
		})
	}
}

// An error from the plugin's EnvKeys hook stops use, and the global config keeps
// the version it had.
func TestUseReturnsTheEnvKeysError(t *testing.T) {
	boom := false
	s := installedSDK(t, func(p *testPlugin) {
		p.envKeys = func(ctx *plugin.EnvKeysHookCtx) ([]*plugin.EnvKeysHookResultItem, error) {
			if boom {
				return nil, errors.New("EnvKeys exploded")
			}
			return []*plugin.EnvKeysHookResultItem{{Key: "PATH", Value: filepath.Join(ctx.Path, "bin")}}, nil
		}
	})
	opened := stubShellAndRegistry(t)
	t.Setenv(env.HookFlag, "bash")
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	if err := s.UseWithConfig("1.0.0", env.Global, false); err != nil {
		t.Fatalf("UseWithConfig(1.0.0, global): %v", err)
	}

	boom = true
	err := s.UseWithConfig("2.0.0", env.Global, false)
	if err == nil || !strings.Contains(err.Error(), "EnvKeys exploded") {
		t.Fatalf("UseWithConfig(2.0.0, global) = %v, want the EnvKeys error", err)
	}
	if got := s.globalVersion(); got != "1.0.0" {
		t.Errorf("global version = %q, want 1.0.0 unchanged", got)
	}
	if *opened != 0 {
		t.Errorf("opened %d shells, want none", *opened)
	}
}

// A version that is not installed is refused, and the global config keeps the
// version it had.
func TestUseRefusesAVersionThatIsNotInstalled(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)

	mustMakeGlobal(t, s, "1.0.0")
	err := s.UseWithConfig("2.0.0", env.Global, false)
	var notExists *VersionNotExistsError
	if !errors.As(err, &notExists) {
		t.Fatalf("UseWithConfig(2.0.0, global) = %v, want a VersionNotExistsError", err)
	}
	if got := s.globalVersion(); got != "1.0.0" {
		t.Errorf("global version = %q, want 1.0.0 unchanged", got)
	}
}

const failingPreUsePlugin = `PLUGIN = {name="delta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:PreUse(ctx) error("no version for you") end
`

// An error from the plugin's PreUse hook is returned, by use and by an uninstall
// that needs a version to take over, and the global config is not written.
func TestPreUseErrorLeavesTheGlobalVersionAlone(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	dir := filepath.Join(t.TempDir(), "delta")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(failingPreUsePlugin), 0644); err != nil {
		t.Fatal(err)
	}
	plug, err := plugin.CreatePlugin(dir, s.envContext)
	if err != nil {
		t.Fatalf("CreatePlugin: %v", err)
	}
	defer plug.Close()
	s.plugin = plug
	s.Name = "delta"
	stubShellAndRegistry(t)
	t.Setenv(env.HookFlag, "bash")
	capturePterm(t)
	mustInstall(t, s, "1.0.0")
	mustInstall(t, s, "2.0.0")

	err = s.UseWithConfig("1.0.0", env.Global, false)
	if err == nil || !strings.Contains(err.Error(), "no version for you") {
		t.Fatalf("UseWithConfig(1.0.0, global) = %v, want the PreUse error", err)
	}
	if got := s.globalVersion(); got != "" {
		t.Errorf("global version = %q, want none", got)
	}

	// apply does not call PreUse.
	if _, err := s.apply("2.0.0", env.Global, nil, false); err != nil {
		t.Fatal(err)
	}
	err = s.Uninstall("2.0.0", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "no version for you") {
		t.Fatalf("Uninstall(2.0.0) = %v, want the PreUse error", err)
	}
	if got := s.globalVersion(); got != "2.0.0" || !s.CheckRuntimeExist("2.0.0") {
		t.Errorf("global version = %q, installed = %v, want 2.0.0 untouched", got, s.CheckRuntimeExist("2.0.0"))
	}
}

// When the config cannot be written, the links go back to the version it asks for.
func TestUseRevertsTheLinksWhenTheConfigCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only file does not stop the write")
	}
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	mustMakeGlobal(t, s, "1.0.0")
	home := s.envContext.PathMeta.User.Home
	config := filepath.Join(home, ".vfox.toml")
	for _, path := range []string{config, home} {
		if err := os.Chmod(path, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0755) })
	}

	if err := s.UseWithConfig("2.0.0", env.Global, false); err == nil {
		t.Fatal("UseWithConfig(2.0.0, global) succeeded, want an error from the config")
	}
	if got := s.globalVersion(); got != "1.0.0" {
		t.Errorf("global version = %q, want 1.0.0 unchanged", got)
	}
	target, err := os.Readlink(filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(target, "1.0.0") {
		t.Errorf("the link points at %s, want 1.0.0", target)
	}
}

// The PreUninstall hook runs only for a version that is going to be removed: not
// when no fallback can take over.
func TestUninstallChecksTheFallbacksBeforePreUninstall(t *testing.T) {
	boom := false
	p := &testPlugin{
		preUninstall: func(*plugin.PreUninstallHookCtx) error { return nil },
		envKeys: func(ctx *plugin.EnvKeysHookCtx) ([]*plugin.EnvKeysHookResultItem, error) {
			if boom && ctx.Main.Version == "1.0.0" {
				return nil, errors.New("EnvKeys exploded")
			}
			return []*plugin.EnvKeysHookResultItem{{Key: "PATH", Value: filepath.Join(ctx.Path, "bin")}}, nil
		},
	}
	s := newTestSDK(t, p)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "1.0.0")
	mustInstall(t, s, "2.0.0")
	mustMakeGlobal(t, s, "2.0.0")

	boom = true
	if err := s.Uninstall("2.0.0", "1.0.0"); err == nil || !strings.Contains(err.Error(), "EnvKeys exploded") {
		t.Fatalf("Uninstall(2.0.0) = %v, want the EnvKeys error", err)
	}
	if p.preUninstallCall != 0 {
		t.Errorf("PreUninstall ran %d times for a version that stays installed", p.preUninstallCall)
	}
	if !s.CheckRuntimeExist("2.0.0") || s.globalVersion() != "2.0.0" {
		t.Errorf("2.0.0 installed = %v, global version = %q, want it untouched", s.CheckRuntimeExist("2.0.0"), s.globalVersion())
	}

	boom = false
	if err := s.Uninstall("2.0.0", "1.0.0"); err != nil {
		t.Fatalf("Uninstall(2.0.0): %v", err)
	}
	if p.preUninstallCall != 1 {
		t.Errorf("PreUninstall ran %d times, want 1", p.preUninstallCall)
	}
	if got := s.globalVersion(); got != "1.0.0" {
		t.Errorf("global version = %q, want 1.0.0", got)
	}
}

// PreUninstall does not run when the global setting cannot be changed, and it runs
// once when a retry can change it. The registry is not touched before the config.
func TestUninstallWithAnUnwritableConfig(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only file does not stop the write")
	}
	for _, tc := range []struct {
		name      string
		fallbacks []Version
		want      Version
	}{
		{"with a fallback", []Version{"1.0.0"}, "1.0.0"},
		{"without a fallback", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &testPlugin{preUninstall: func(*plugin.PreUninstallHookCtx) error { return nil }}
			s := newTestSDK(t, p)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")
			registry := 0
			env.ApplyEnvsToRegistry = func(*env.Envs) error { registry++; return nil }
			env.RemoveEnvsFromRegistry = func(*env.Envs) error { registry++; return nil }
			home := s.envContext.PathMeta.User.Home
			config := filepath.Join(home, ".vfox.toml")
			for _, path := range []string{config, home} {
				if err := os.Chmod(path, 0555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0755) })
			}

			if err := s.Uninstall("2.0.0", tc.fallbacks...); err == nil || !strings.Contains(err.Error(), "nothing was removed") {
				t.Fatalf("Uninstall(2.0.0) = %v, want an error from the config", err)
			}
			if p.preUninstallCall != 0 {
				t.Errorf("PreUninstall ran %d times for a version that stays installed", p.preUninstallCall)
			}
			if registry != 0 {
				t.Errorf("the registry was changed %d times, want none before the config is saved", registry)
			}
			if !s.CheckRuntimeExist("2.0.0") || s.globalVersion() != "2.0.0" {
				t.Errorf("2.0.0 installed = %v, global version = %q, want it untouched", s.CheckRuntimeExist("2.0.0"), s.globalVersion())
			}

			_ = os.Chmod(home, 0755)
			_ = os.Chmod(config, 0644)
			if err := s.Uninstall("2.0.0", tc.fallbacks...); err != nil {
				t.Fatalf("Uninstall(2.0.0) again: %v", err)
			}
			if p.preUninstallCall != 1 {
				t.Errorf("PreUninstall ran %d times, want 1", p.preUninstallCall)
			}
			if got := s.globalVersion(); got != tc.want {
				t.Errorf("global version = %q, want %q", got, tc.want)
			}
		})
	}
}

// When PreUninstall fails, the global setting and the links go back to the version.
func TestUninstallRestoresTheGlobalVersionWhenPreUninstallFails(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fallbacks []Version
	}{
		{"with a fallback", []Version{"1.0.0"}},
		{"without a fallback", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boom := true
			p := &testPlugin{preUninstall: func(*plugin.PreUninstallHookCtx) error {
				if boom {
					return errors.New("PreUninstall refused")
				}
				return nil
			}}
			s := newTestSDK(t, p)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")
			link := filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk")

			if err := s.Uninstall("2.0.0", tc.fallbacks...); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
				t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
			}
			if got := s.globalVersion(); got != "2.0.0" {
				t.Errorf("global version = %q, want 2.0.0 again", got)
			}
			if target, err := env.ReadDirSymlink(link); err != nil || !strings.Contains(target, "2.0.0") {
				t.Errorf("the link points at %q (%v), want 2.0.0", target, err)
			}

			boom = false
			if err := s.Uninstall("2.0.0", tc.fallbacks...); err != nil {
				t.Fatalf("Uninstall(2.0.0) again: %v", err)
			}
			if got := s.globalVersion(); got == "2.0.0" {
				t.Error("the global version still names the removed version")
			}
		})
	}
}

// When the global setting cannot be set back either, the error says what it is
// and how to fix it, and the links agree with the config.
func TestUninstallSaysWhatTheGlobalVersionIsWhenItCannotBeRestored(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the write")
	}
	for _, tc := range []struct {
		name      string
		fallbacks []Version
		lockLinks bool
		global    Version
		says      string
		link      string
	}{
		{"the config, with a fallback", []Version{"1.0.0"}, false, "1.0.0", "the global version is test-sdk@1.0.0 now", "1.0.0"},
		{"the config, without a fallback", nil, false, "", "there is no global version now", ""},
		{"the links, with a fallback", []Version{"1.0.0"}, true, "1.0.0", "the global version is test-sdk@1.0.0 now", "1.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s *impl
			p := &testPlugin{preUninstall: func(*plugin.PreUninstallHookCtx) error {
				home := s.envContext.PathMeta.User.Home
				paths := []string{filepath.Join(home, ".vfox.toml"), home, s.InstallPath}
				if tc.lockLinks {
					paths = []string{s.envContext.PathMeta.Working.GlobalSdkDir, s.InstallPath}
				}
				for _, path := range paths {
					if err := os.Chmod(path, 0555); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(path, 0755) })
				}
				return nil
			}}
			s = newTestSDK(t, p)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")

			err := s.Uninstall("2.0.0", tc.fallbacks...)
			if err == nil {
				t.Fatal("Uninstall(2.0.0) succeeded, want the error of the rename")
			}
			for _, want := range []string{"its PreUninstall hook has already run", tc.says, "vfox use -g test-sdk@2.0.0"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("Uninstall(2.0.0) = %v, want it to say %q", err, want)
				}
			}
			if got := s.globalVersion(); got != tc.global {
				t.Errorf("global version = %q, want %q", got, tc.global)
			}
			if !s.CheckRuntimeExist("2.0.0") {
				t.Error("2.0.0 is gone")
			}
			target, err := env.ReadDirSymlink(filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk"))
			if tc.link == "" {
				if !os.IsNotExist(err) {
					t.Errorf("the link points at %q (%v), want no link", target, err)
				}
			} else if err != nil || !strings.Contains(target, tc.link) {
				t.Errorf("the link points at %q (%v), want %s", target, err, tc.link)
			}
		})
	}
}

// The global entry comes back with its attributes when the version stays
// installed, and the links of the scope are those from before: the ones the
// fallback replaced, and none of the ones only the fallback has. What another SDK
// does to its links stays.
func TestUninstallRestoresTheAttributesAndTheLinks(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fallbacks []Version
	}{
		{"with a fallback", []Version{"1.0.0"}},
		{"without a fallback", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			moved := t.TempDir()
			var s *impl
			p := &testPlugin{preUninstall: func(*plugin.PreUninstallHookCtx) error {
				// Another SDK moves its link in the meantime.
				if err := env.CreateDirSymlink(moved, filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "another")); err != nil {
					t.Error(err)
				}
				return errors.New("PreUninstall refused")
			}}
			s = newTestSDK(t, p)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, "2.0.0")
			for _, addition := range []string{"v-1.0.0/only-old-1.0.0", "v-1.0.0/both-1.0.0", "v-1.0.0/other-1.0.0", "v-2.0.0/both-2.0.0", "v-2.0.0/only-new-2.0.0"} {
				if err := os.MkdirAll(filepath.Join(s.InstallPath, filepath.FromSlash(addition)), 0755); err != nil {
					t.Fatal(err)
				}
			}
			mustMakeGlobal(t, s, "2.0.0")
			linkDir := s.envContext.PathMeta.Working.GlobalSdkDir
			elsewhere := t.TempDir()
			for _, name := range []string{"other", "another"} { // "other" is also an addition of the fallback
				if err := env.CreateDirSymlink(elsewhere, filepath.Join(linkDir, name)); err != nil {
					t.Fatal(err)
				}
			}
			config := filepath.Join(s.envContext.PathMeta.User.Home, ".vfox.toml")
			if err := os.WriteFile(config, []byte("[tools]\ntest-sdk = { version = \"2.0.0\", vendor = \"openjdk\" }\n"), 0644); err != nil {
				t.Fatal(err)
			}
			links, err := s.linksOfScope(env.Global)
			if err != nil {
				t.Fatal(err)
			}
			if len(links) != 5 {
				t.Fatalf("the links are %v, want test-sdk, both, only-new, other and another", links)
			}
			links["another"] = moved

			if err := s.Uninstall("2.0.0", tc.fallbacks...); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
				t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
			}
			global, err := s.envContext.LoadVfoxTomlByScope(env.Global)
			if err != nil {
				t.Fatal(err)
			}
			if entry, ok := global.GetToolConfig("test-sdk"); !ok || entry.Version != "2.0.0" || entry.Attr["vendor"] != "openjdk" {
				t.Errorf("the global entry is %+v, want 2.0.0 with its vendor", entry)
			}
			after, err := s.linksOfScope(env.Global)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(after, links) {
				t.Errorf("the links are\n%v\nwant\n%v", after, links)
			}
		})
	}
}

// The global version is linked and its target is gone, so it has no runtime
// package to make links from. Its global link comes back all the same when the
// version cannot be removed, when the fallback cannot be written to the config, and
// when a use cannot be.
func TestTheLinkOfABrokenVersionIsRestored(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the write")
	}
	for _, tc := range []struct {
		name string
		lock func(s *impl) []string
		run  func(s *impl) error
	}{
		{
			"the removal fails",
			func(s *impl) []string { return []string{s.InstallPath} },
			func(s *impl) error { return s.Uninstall("sys", "1.0.0") },
		},
		{
			"the switch fails",
			func(s *impl) []string {
				return []string{filepath.Join(s.envContext.PathMeta.User.Home, ".vfox.toml"), s.envContext.PathMeta.User.Home}
			},
			func(s *impl) error { return s.Uninstall("sys", "1.0.0") },
		},
		{
			"a use fails",
			func(s *impl) []string {
				return []string{filepath.Join(s.envContext.PathMeta.User.Home, ".vfox.toml"), s.envContext.PathMeta.User.Home}
			},
			func(s *impl) error { return s.UseWithConfig("1.0.0", env.Global, false) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, external := newLinkTestSDK(t)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustLink(t, s, "sys", external)
			mustMakeGlobal(t, s, "sys")
			link := filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk")
			before, err := env.ReadDirSymlink(link)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(external); err != nil {
				t.Fatal(err)
			}
			for _, path := range tc.lock(s) {
				if err := os.Chmod(path, 0555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0755) })
			}

			err = tc.run(s)
			if err == nil {
				t.Fatal("it succeeded, want an error")
			}
			if strings.Contains(err.Error(), "restore") || strings.Contains(err.Error(), "could not be set back") {
				t.Errorf("the error says the old state did not come back: %v", err)
			}
			if got := s.globalVersion(); got != "sys" {
				t.Errorf("global version = %q, want sys", got)
			}
			if after, err := env.ReadDirSymlink(link); err != nil || after != before {
				t.Errorf("the link points at %q (%v), want %q", after, err, before)
			}
		})
	}
}

// A fallback that PreUse resolves to the version being removed cannot take over,
// and PreUninstall does not run.
func TestUninstallRefusesAFallbackThatResolvesToTheRemovedVersion(t *testing.T) {
	p := &testPlugin{
		preUninstall: func(*plugin.PreUninstallHookCtx) error { return nil },
		preUse: func(*plugin.PreUseHookCtx) (*plugin.PreUseHookResult, error) {
			return &plugin.PreUseHookResult{Version: "2.0.0"}, nil
		},
	}
	s := newTestSDK(t, p)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "1.0.0")
	mustInstall(t, s, "2.0.0")
	mustMakeGlobal(t, s, "2.0.0")

	err := s.Uninstall("2.0.0", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "resolves to the version that is being removed") {
		t.Fatalf("Uninstall(2.0.0) = %v, want the fallback to be refused", err)
	}
	if p.preUninstallCall != 0 {
		t.Errorf("PreUninstall ran %d times for a version that stays installed", p.preUninstallCall)
	}
	if !s.CheckRuntimeExist("2.0.0") || s.globalVersion() != "2.0.0" {
		t.Errorf("2.0.0 installed = %v, global version = %q, want it untouched", s.CheckRuntimeExist("2.0.0"), s.globalVersion())
	}
}

// PreUninstall is given the main runtime and the additions.
func TestUninstallGivesPreUninstallTheAdditions(t *testing.T) {
	var got map[string]*plugin.InstalledPackageItem
	p := &testPlugin{preUninstall: func(ctx *plugin.PreUninstallHookCtx) error {
		got = ctx.SdkInfo
		return nil
	}}
	s := newTestSDK(t, p)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "1.0.0")
	extra := filepath.Join(s.packagePath("1.0.0"), "extra-1.0.0")
	if err := os.MkdirAll(extra, 0755); err != nil {
		t.Fatal(err)
	}

	if err := s.Uninstall("1.0.0"); err != nil {
		t.Fatalf("Uninstall(1.0.0): %v", err)
	}
	if len(got) != 2 || got["test-sdk"] == nil || got["extra"] == nil || got["extra"].Path != extra {
		t.Errorf("PreUninstall got %v, want test-sdk and extra", got)
	}
}

// dependentSetups make x depend on the directory of 2.0.0 in different ways.
var dependentSetups = []struct {
	name  string
	setup func(t *testing.T, s *impl)
}{
	{"linked to the main runtime", func(t *testing.T, s *impl) {
		writeTestCommand(t, filepath.Join(s.mainRuntimePath("2.0.0"), "bin"), "tool")
		mustLink(t, s, "x", s.mainRuntimePath("2.0.0"))
	}},
	{"linked through a link that leads out again", func(t *testing.T, s *impl) {
		out := newExternalSDK(t, "tool")
		through := filepath.Join(s.packagePath("2.0.0"), "out")
		if err := env.CreateDirSymlink(out, through); err != nil {
			t.Fatal(err)
		}
		mustLink(t, s, "x", through)
	}},
	{"linked over another link", func(t *testing.T, s *impl) {
		writeTestCommand(t, filepath.Join(s.mainRuntimePath("2.0.0"), "bin"), "tool")
		first := filepath.Join(t.TempDir(), "first")
		if err := env.CreateDirSymlink(s.mainRuntimePath("2.0.0"), first); err != nil {
			t.Fatal(err)
		}
		mustLink(t, s, "x", first)
	}},
	{"linked below another link", func(t *testing.T, s *impl) {
		writeTestCommand(t, filepath.Join(s.mainRuntimePath("2.0.0"), "bin"), "tool")
		first := filepath.Join(t.TempDir(), "first")
		if err := env.CreateDirSymlink(s.InstallPath, first); err != nil {
			t.Fatal(err)
		}
		mustLink(t, s, "x", filepath.Join(first, "v-2.0.0", "test-sdk-2.0.0"))
	}},
	{"linked over a relative link", func(t *testing.T, s *impl) {
		if runtime.GOOS == "windows" {
			t.Skip("a junction cannot be relative")
		}
		writeTestCommand(t, filepath.Join(s.mainRuntimePath("2.0.0"), "bin"), "tool")
		first := filepath.Join(filepath.Dir(s.InstallPath), "first")
		if err := os.Symlink(filepath.Join("test-sdk", "v-2.0.0", "test-sdk-2.0.0"), first); err != nil {
			t.Fatal(err)
		}
		mustLink(t, s, "x", first)
	}},
	{"an addition is in there", func(t *testing.T, s *impl) {
		mustInstall(t, s, "x")
		if err := env.CreateDirSymlink(s.mainRuntimePath("2.0.0"), filepath.Join(s.packagePath("x"), "extra-x")); err != nil {
			t.Fatal(err)
		}
	}},
}

// A fallback that is reached through the directory of the removed version breaks
// when that directory is moved, so it cannot take over. It does not matter whether
// it ends in there or only passes through.
func TestUninstallRefusesAFallbackInTheRemovedDirectory(t *testing.T) {
	for _, tc := range dependentSetups {
		for _, next := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{true: ", another one is left"}[next], func(t *testing.T) {
				p := &testPlugin{preUninstall: func(*plugin.PreUninstallHookCtx) error { return nil }}
				s := newTestSDK(t, p)
				stubShellAndRegistry(t)
				capturePterm(t)
				mustInstall(t, s, "2.0.0")
				tc.setup(t, s)
				fallbacks := []Version{"x"}
				if next {
					mustInstall(t, s, "1.0.0")
					fallbacks = append(fallbacks, "1.0.0")
				}
				mustMakeGlobal(t, s, "2.0.0")

				err := s.Uninstall("2.0.0", fallbacks...)
				if next {
					if err != nil {
						t.Fatalf("Uninstall(2.0.0): %v", err)
					}
					if got := s.globalVersion(); got != "1.0.0" || s.CheckRuntimeExist("2.0.0") {
						t.Errorf("global version = %q, 2.0.0 installed = %v, want 1.0.0 and false", got, s.CheckRuntimeExist("2.0.0"))
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), "linked into the directory of") {
					t.Fatalf("Uninstall(2.0.0) = %v, want the fallback to be refused", err)
				}
				if p.preUninstallCall != 0 {
					t.Errorf("PreUninstall ran %d times for a version that stays installed", p.preUninstallCall)
				}
				if !s.CheckRuntimeExist("2.0.0") || s.globalVersion() != "2.0.0" {
					t.Errorf("2.0.0 installed = %v, global version = %q, want it untouched", s.CheckRuntimeExist("2.0.0"), s.globalVersion())
				}
			})
		}
	}
}

// The global version must not break because another version is uninstalled.
func TestUninstallRefusesAVersionTheGlobalOneDependsOn(t *testing.T) {
	for _, tc := range dependentSetups {
		t.Run(tc.name, func(t *testing.T) {
			p := &testPlugin{preUninstall: func(*plugin.PreUninstallHookCtx) error { return nil }}
			s := newTestSDK(t, p)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "2.0.0")
			mustInstall(t, s, "1.0.0")
			tc.setup(t, s)
			mustMakeGlobal(t, s, "x")
			links, err := s.linksOfScope(env.Global)
			if err != nil || len(links) == 0 {
				t.Fatalf("links = %v, %v", links, err)
			}

			err = s.Uninstall("2.0.0", "x", "1.0.0")
			if err == nil || !strings.Contains(err.Error(), "the global version test-sdk@x is linked into the directory of") ||
				!strings.Contains(err.Error(), "nothing was removed") {
				t.Fatalf("Uninstall(2.0.0) = %v, want it refused for the global version", err)
			}
			if p.preUninstallCall != 0 {
				t.Errorf("PreUninstall ran %d times for a version that stays installed", p.preUninstallCall)
			}
			if !s.CheckRuntimeExist("2.0.0") || !s.CheckRuntimeExist("x") || s.globalVersion() != "x" {
				t.Errorf("2.0.0 installed = %v, x installed = %v, global version = %q, want it untouched",
					s.CheckRuntimeExist("2.0.0"), s.CheckRuntimeExist("x"), s.globalVersion())
			}
			if got, err := s.linksOfScope(env.Global); err != nil || !reflect.DeepEqual(got, links) {
				t.Errorf("global links = %v, %v, want %v", got, err, links)
			}

			// It can go once the global version is another one.
			mustMakeGlobal(t, s, "1.0.0")
			if err := s.Uninstall("2.0.0", "1.0.0"); err != nil || s.CheckRuntimeExist("2.0.0") {
				t.Errorf("Uninstall(2.0.0) after the switch: %v, installed = %v", err, s.CheckRuntimeExist("2.0.0"))
			}
		})
	}
}

// A version that is not global does not stop the uninstall, but it does not break
// silently either.
func TestUninstallWarnsOfTheVersionsThatBreak(t *testing.T) {
	for _, tc := range dependentSetups {
		for _, global := range []Version{"", "1.0.0", "2.0.0"} {
			t.Run(tc.name+", global version "+string(global), func(t *testing.T) {
				s := newTestSDK(t, &testPlugin{})
				stubShellAndRegistry(t)
				out := capturePterm(t)
				mustInstall(t, s, "2.0.0")
				mustInstall(t, s, "1.0.0")
				mustLink(t, s, "y", newExternalSDK(t, "tool"))
				tc.setup(t, s)
				if global != "" {
					mustMakeGlobal(t, s, global)
				}

				if err := s.Uninstall("2.0.0", "1.0.0"); err != nil {
					t.Fatalf("Uninstall(2.0.0): %v", err)
				}
				if got := strings.Count(out.String(), "no longer works"); got != 1 || !strings.Contains(out.String(), "test-sdk@x no longer works") {
					t.Errorf("output = %q, want one warning, for x", out.String())
				}
			})
		}
	}
}

// Two versions linked to the same directory do not depend on each other.
func TestUninstallTakesAFallbackLinkedToTheSameDirectory(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	stubShellAndRegistry(t)
	capturePterm(t)
	external := newExternalSDK(t, "tool")
	mustLink(t, s, "a", external)
	mustLink(t, s, "b", external)
	mustMakeGlobal(t, s, "a")

	if err := s.Uninstall("a", "b"); err != nil {
		t.Fatalf("Uninstall(a): %v", err)
	}
	if got := s.globalVersion(); got != "b" {
		t.Errorf("global version = %q, want b", got)
	}
}

// Links into a version that is gone are what an uninstall left, unless the global
// config still names the version or its directory is there.
func TestUninstallLeavesTheLinksOfAVersionItDidNotRemove(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, s *impl)
	}{
		{"the config names it", func(t *testing.T, s *impl) {
			if err := os.RemoveAll(s.packagePath("2.0.0")); err != nil {
				t.Fatal(err)
			}
		}},
		{"its directory is there", func(t *testing.T, s *impl) {
			if err := os.RemoveAll(s.mainRuntimePath("2.0.0")); err != nil {
				t.Fatal(err)
			}
			vfoxToml, err := s.envContext.LoadVfoxTomlByScope(env.Global)
			if err != nil {
				t.Fatal(err)
			}
			vfoxToml.RemoveTool(s.Name)
			if err := vfoxToml.Save(); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSDK(t, &testPlugin{})
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")
			tc.damage(t, s)

			if left, _ := s.HasLeftovers("2.0.0"); left {
				t.Error("HasLeftovers(2.0.0) = true, want false")
			}
			err := s.Uninstall("2.0.0")
			if err == nil || !strings.Contains(err.Error(), "is not installed") {
				t.Errorf("Uninstall(2.0.0) = %v, want it to be not installed", err)
			}
			if link := filepath.Join(s.envContext.GetLinkDirPathByScope(env.Global), "test-sdk"); !env.IsDirSymlink(link) {
				t.Error("the global link is gone")
			}
		})
	}
}

// A global config that spells the SDK in several ways is left as it was when the
// version stays installed, whether an uninstall or the removal of the plugin
// gives up half way.
func TestRollbackKeepsEverySpellingOfTheGlobalEntry(t *testing.T) {
	const original = "[tools]\nTest-SDK = {version = \"9.9.9\", vendor = \"x\"}\ntest-sdk = \"2.0.0\"\n"
	for _, tc := range []struct {
		name      string
		fallbacks []Version
	}{
		{"uninstall without a fallback", nil},
		{"uninstall with a fallback", []Version{"1.0.0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &testPlugin{preUninstall: func(*plugin.PreUninstallHookCtx) error {
				return errors.New("PreUninstall refused")
			}}
			s := newTestSDK(t, p)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")
			config := filepath.Join(s.envContext.PathMeta.User.Home, ".vfox.toml")
			if err := os.WriteFile(config, []byte(original), 0644); err != nil {
				t.Fatal(err)
			}

			if err := s.Uninstall("2.0.0", tc.fallbacks...); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
				t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
			}
			if data, err := os.ReadFile(config); err != nil || string(data) != original {
				t.Errorf("global config = %q (%v), want it as it was", data, err)
			}
		})
	}

	t.Run("removing the plugin", func(t *testing.T) {
		s := newTestSDK(t, &testPlugin{})
		stubShellAndRegistry(t)
		capturePterm(t)
		config := filepath.Join(s.envContext.PathMeta.User.Home, ".vfox.toml")
		if err := os.WriteFile(config, []byte(original), 0644); err != nil {
			t.Fatal(err)
		}
		prepared, err := s.PrepareUnuse(env.Global)
		if err != nil {
			t.Fatal(err)
		}
		if err := prepared.ClearConfig(); err != nil {
			t.Fatal(err)
		}
		if err := prepared.RestoreConfig(); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(config); err != nil || string(data) != original {
			t.Errorf("global config = %q (%v), want it as it was", data, err)
		}
	})
}

// A version that is a path resolves to a directory outside the SDK. When its
// runtime path is a link whose target is gone, Uninstall would take it for a
// broken link and remove that directory, so it refuses the version first.
func TestUninstallRefusesAPathVersionBehindABrokenLink(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	documents := filepath.Join(filepath.Dir(filepath.Dir(s.InstallPath)), "Documents")
	notes := filepath.Join(documents, "notes.txt")
	if err := os.MkdirAll(documents, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notes, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	version := Version("x/../../../Documents")
	// The runtime path the version resolves to is a link whose target is gone.
	if err := env.CreateDirSymlink(filepath.Join(t.TempDir(), "nowhere"), s.mainRuntimePath(version)); err != nil {
		t.Fatal(err)
	}
	if !s.brokenLink(version) {
		t.Fatalf("%s is not taken for a broken link, so the test proves nothing", s.mainRuntimePath(version))
	}
	err := s.Uninstall(version)
	if err == nil || !strings.Contains(err.Error(), "invalid version") {
		t.Errorf("Uninstall(%s) = %v, want an error about the invalid version", version, err)
	}
	if _, statErr := os.Stat(notes); statErr != nil {
		t.Errorf("a folder outside the SDK is gone: %v", statErr)
	}
}

// Uninstalling the sole global version of an unloaded SDK warns that registry
// entries could not be removed, because only the plugin's EnvKeys knows them.
// A non-global version prints no registry warning, and uninstalling a global
// version while another version is installed refuses without changing anything.
func TestUninstallOfAnUnloadedSdkWarnsAboutTheRegistry(t *testing.T) {
	t.Run("sole global version warns about registry and PreUninstall", func(t *testing.T) {
		s := installedSDK(t)
		removedFromRegistry(t)
		out := capturePterm(t)
		mustInstall(t, s, "1.0.0")
		mustMakeGlobal(t, s, "1.0.0")

		unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), s.Name))
		if err := unloaded.Uninstall("1.0.0"); err != nil {
			t.Fatalf("Uninstall(1.0.0) = %v", err)
		}
		if got := s.globalVersion(); got != "" {
			t.Errorf("global version = %q, want empty", got)
		}
		if got := out.String(); !strings.Contains(got, "were left there") || !strings.Contains(got, "PreUninstall hook was skipped") {
			t.Errorf("output = %q, want registry and PreUninstall warnings", got)
		}
	})

	t.Run("sole global version without registry does not warn about registry", func(t *testing.T) {
		s := installedSDK(t)
		stubShellAndRegistry(t)
		oldEnabled := registryEnabled
		registryEnabled = false
		t.Cleanup(func() { registryEnabled = oldEnabled })
		out := capturePterm(t)
		mustInstall(t, s, "1.0.0")
		mustMakeGlobal(t, s, "1.0.0")

		unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), s.Name))
		if err := unloaded.Uninstall("1.0.0"); err != nil {
			t.Fatalf("Uninstall(1.0.0) = %v", err)
		}
		if got := s.globalVersion(); got != "" {
			t.Errorf("global version = %q, want empty", got)
		}
		if got := out.String(); strings.Contains(got, "were left there") || strings.Contains(got, "registry") {
			t.Errorf("output = %q, want no registry warning when registryEnabled is false", got)
		}
		if got := out.String(); !strings.Contains(got, "PreUninstall hook was skipped") {
			t.Errorf("output = %q, want PreUninstall skipped warning", got)
		}
	})

	t.Run("non-global version does not warn about registry", func(t *testing.T) {
		s := installedSDK(t)
		removedFromRegistry(t)
		out := capturePterm(t)
		mustInstall(t, s, "1.0.0")

		unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), s.Name))
		if err := unloaded.Uninstall("1.0.0"); err != nil {
			t.Fatalf("Uninstall(1.0.0) = %v", err)
		}
		if got := out.String(); strings.Contains(got, "were left there") {
			t.Errorf("non-global uninstall warned about registry: %q", got)
		}
		if got := out.String(); !strings.Contains(got, "PreUninstall hook was skipped") {
			t.Errorf("output = %q, want PreUninstall skipped warning", got)
		}
	})

	t.Run("global version with fallback refuses without changes", func(t *testing.T) {
		s := installedSDK(t)
		removedFromRegistry(t)
		capturePterm(t)
		mustInstall(t, s, "1.0.0")
		mustInstall(t, s, "2.0.0")
		mustMakeGlobal(t, s, "2.0.0")

		unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), s.Name))
		err := unloaded.Uninstall("2.0.0", "1.0.0")
		if err == nil || !strings.Contains(err.Error(), "vfox unuse -g "+strings.ToLower(s.Name)) {
			t.Fatalf("Uninstall(2.0.0, 1.0.0) = %v, want refusal naming vfox unuse -g", err)
		}
		if got := s.globalVersion(); got != "2.0.0" {
			t.Errorf("global version = %q, want 2.0.0 unchanged", got)
		}
		if !s.CheckRuntimeExist("2.0.0") {
			t.Error("2.0.0 was removed despite refusal")
		}
	})
}

// An unloaded SDK only knows its lower-case directory name, while the runtime
// directory on disk keeps the spelling of PLUGIN.name (which may have capital
// letters or differ from an alias). mainRuntimeName must return the on-disk
// spelling so GetRuntimePackage and Uninstall succeed on case-insensitive file
// systems as well as case-sensitive ones.
func TestUninstallOfAnUnloadedSdkFindsRuntimeDirectory(t *testing.T) {
	newNamedSDK := func(t *testing.T, sdkName, pluginName string) *impl {
		t.Helper()
		p := &testPlugin{
			postInstall: func(ctx *plugin.PostInstallHookCtx) error {
				return writeTestCommandAt(filepath.Join(ctx.SdkInfo[pluginName].Path, "bin"), "tool")
			},
		}
		s := newTestSDK(t, p)
		s.Name = sdkName
		s.InstallPath = filepath.Join(s.envContext.PathMeta.Shared.Installs, sdkName)
		s.plugin.Name = pluginName
		stubShellAndRegistry(t)
		capturePterm(t)
		return s
	}

	for _, withReceipt := range []bool{true, false} {
		label := "capitalised PLUGIN.name with receipt"
		if !withReceipt {
			label = "capitalised PLUGIN.name without receipt"
		}
		t.Run(label, func(t *testing.T) {
			s := newNamedSDK(t, "mytool", "MyTool")
			mustInstall(t, s, "1.0.0")
			mustMakeGlobal(t, s, "1.0.0")
			pkgDir := s.packagePath("1.0.0")
			if !withReceipt {
				if err := os.Remove(receiptPath(pkgDir)); err != nil {
					t.Fatal(err)
				}
			}
			// Plant an addition and an earlier-sorting directory so the lookup
			// must prefer the case-folded SDK name rather than the first entry.
			for _, extra := range []string{"add-extra-1.0.0", "Aaa-1.0.0"} {
				if err := os.MkdirAll(filepath.Join(pkgDir, extra), 0755); err != nil {
					t.Fatal(err)
				}
			}

			unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), "mytool"))
			inst, err := unloaded.Installation("1.0.0")
			if err != nil {
				t.Fatalf("Installation(1.0.0) = %v", err)
			}
			if inst.Name != "MyTool" {
				t.Errorf("Installation(1.0.0).Name = %q, want MyTool", inst.Name)
			}
			if err := unloaded.Uninstall("1.0.0"); err != nil {
				t.Fatalf("Uninstall(1.0.0) = %v", err)
			}
			if got := s.globalVersion(); got != "" {
				t.Errorf("global version = %q, want empty", got)
			}
			if s.CheckRuntimeExist("1.0.0") {
				t.Error("1.0.0 is still installed")
			}
			if env.IsDirSymlink(filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "MyTool")) {
				t.Error("global link MyTool is still present")
			}
		})
	}

	for _, withReceipt := range []bool{true, false} {
		label := "aliased plugin with receipt"
		if !withReceipt {
			label = "aliased plugin without receipt"
		}
		t.Run(label, func(t *testing.T) {
			s := newNamedSDK(t, "myalias", "Demo")
			mustInstall(t, s, "1.0.0")
			pkgDir := s.packagePath("1.0.0")
			if withReceipt {
				// Earlier-sorting directory verifies the receipt name is preferred.
				if err := os.MkdirAll(filepath.Join(pkgDir, "Aaa-1.0.0"), 0755); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(receiptPath(pkgDir)); err != nil {
					t.Fatal(err)
				}
			}

			unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), "myalias"))
			inst, err := unloaded.Installation("1.0.0")
			if err != nil {
				t.Fatalf("Installation(1.0.0) = %v", err)
			}
			if inst.Name != "Demo" {
				t.Errorf("Installation(1.0.0).Name = %q, want Demo", inst.Name)
			}
			if err := unloaded.Uninstall("1.0.0"); err != nil {
				t.Fatalf("Uninstall(1.0.0) = %v", err)
			}
			if s.CheckRuntimeExist("1.0.0") {
				t.Error("1.0.0 is still installed")
			}
		})
	}

	t.Run("missing or empty version directory falls back to SDK name", func(t *testing.T) {
		s := newNamedSDK(t, "mytool", "MyTool")
		unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), "mytool")).(*impl)
		if got := unloaded.mainRuntimeName("9.9.9"); got != "mytool" {
			t.Errorf("mainRuntimeName(missing) = %q, want mytool", got)
		}
		emptyDir := unloaded.packagePath("8.8.8")
		if err := os.MkdirAll(filepath.Join(emptyDir, "add-extra-8.8.8"), 0755); err != nil {
			t.Fatal(err)
		}
		if got := unloaded.mainRuntimeName("8.8.8"); got != "mytool" {
			t.Errorf("mainRuntimeName(no candidates) = %q, want mytool", got)
		}
	})
}

// Without the hook, use opens a new shell on Windows and waits for it. A caller
// that uses several SDKs opens it itself, after the last one.
func TestUseWithoutShellLeavesTheShellToTheCaller(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("use needs the hook on this system")
	}
	s := installedSDK(t)
	opened := stubShellAndRegistry(t)
	capturePterm(t)
	t.Setenv(env.HookFlag, "")

	for _, version := range []Version{"1.0.0", SystemVersion} {
		*opened = 0
		if err := s.UseWithoutShell(version, env.Global, false); err != nil {
			t.Fatalf("UseWithoutShell(%s, global): %v", version, err)
		}
		if *opened != 0 {
			t.Errorf("UseWithoutShell(%s) opened %d shells, want none", version, *opened)
		}
		if err := s.UseWithConfig(version, env.Global, false); err != nil {
			t.Fatalf("UseWithConfig(%s, global): %v", version, err)
		}
		if *opened != 1 {
			t.Errorf("UseWithConfig(%s) opened %d shells, want one", version, *opened)
		}
	}
}

// leaveLinks makes version the global one and leaves only its global links, as an
// uninstall does that could not remove them.
func leaveLinks(t *testing.T, s *impl, version Version) {
	t.Helper()
	mustMakeGlobal(t, s, version)
	vfoxToml, err := s.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatal(err)
	}
	vfoxToml.RemoveTool(s.Name)
	if err := vfoxToml.Save(); err != nil {
		t.Fatal(err)
	}
	mustRemove(t, s.packagePath(version))
}

func TestUnfinishedUninstalls(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "5.0.0")
	if got, err := s.UnfinishedUninstalls(); len(got) != 0 || err != nil {
		t.Errorf("UnfinishedUninstalls = %q, %v, want none", got, err)
	}

	leaveLinks(t, s, "5.0.0")
	if err := env.CreateDirSymlink(newExternalSDK(t), filepath.Join(s.envContext.GetLinkDirPathByScope(env.Global), "another")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{
		s.leftoverPath("4.0.0", 0),
		s.leftoverPath("3.0.0", 12),
		s.leftoverPath("1.0.0", 0),            // installed again since
		s.leftoverPath("2.0.0", 0) + "-later", // not one that uninstall makes
		s.leftoverPath("", 0),
	} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.UnfinishedUninstalls(); !slices.Equal(got, []Version{"3.0.0", "4.0.0", "5.0.0"}) || err != nil {
		t.Errorf("UnfinishedUninstalls = %q, %v, want 3.0.0, 4.0.0 and 5.0.0", got, err)
	}

	mustInstall(t, s, "5.0.0") // the links work again
	if got, err := s.UnfinishedUninstalls(); !slices.Equal(got, []Version{"3.0.0", "4.0.0"}) || err != nil {
		t.Errorf("UnfinishedUninstalls = %q, %v, want 3.0.0 and 4.0.0", got, err)
	}
}

// The global links are left even when the directory of the SDK is gone.
func TestUnfinishedUninstallsWithoutTheSDKDirectory(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	leaveLinks(t, s, "1.0.0")
	mustRemove(t, s.InstallPath)
	if got, err := s.UnfinishedUninstalls(); !slices.Equal(got, []Version{"1.0.0"}) || err != nil {
		t.Errorf("UnfinishedUninstalls = %q, %v, want 1.0.0", got, err)
	}
}

// What cannot be read may hide what an uninstall left, so it is not taken for nothing.
func TestLeftoversThatCannotBeRead(t *testing.T) {
	for _, tt := range []struct {
		name, want string
		damage     func(t *testing.T, s *impl)
	}{
		{"the global version", "could not read the global version, so nothing was removed: ", func(t *testing.T, s *impl) {
			mustWrite(t, filepath.Join(s.envContext.PathMeta.User.Home, ".vfox.toml"), "[tools")
		}},
		{"the global links", "could not read the global links: ", func(t *testing.T, s *impl) {
			links := s.envContext.GetLinkDirPathByScope(env.Global)
			if runtime.GOOS == "windows" {
				t.Skip("Windows says that a directory which is a file does not exist")
			}
			mustRemove(t, links)
			mustWrite(t, links, "not a directory")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := installedSDK(t)
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "2.0.0")
			leaveLinks(t, s, "2.0.0")
			if left, err := s.HasLeftovers("2.0.0"); !left || err != nil {
				t.Fatalf("HasLeftovers(2.0.0) = %v, %v, want true", left, err)
			}
			tt.damage(t, s)

			if left, err := s.HasLeftovers("2.0.0"); left || err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("HasLeftovers(2.0.0) = %v, %v, want the error %q", left, err, tt.want)
			}
			if got, err := s.UnfinishedUninstalls(); got != nil || err == nil || !strings.HasPrefix(err.Error(), tt.want) {
				t.Errorf("UnfinishedUninstalls = %q, %v, want the error %q", got, err, tt.want)
			}
		})
	}

	t.Run("the SDK directory", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows says that a directory which is a file does not exist")
		}
		s := installedSDK(t)
		mustRemove(t, s.InstallPath)
		mustWrite(t, s.InstallPath, "not a directory")
		if got, err := s.UnfinishedUninstalls(); got != nil || err == nil {
			t.Errorf("UnfinishedUninstalls = %q, %v, want an error", got, err)
		}
	})
}

// When nothing is installed under the version, use takes the newest one that was
// installed as one of the names it is given, and says what it could not find out.
func TestUseTakesAVersionInstalledAsTheName(t *testing.T) {
	damaged := func(version Version) func(t *testing.T, s channelSDK) {
		return func(t *testing.T, s channelSDK) {
			mustWrite(t, receiptPath(s.packagePath(version)), "{")
		}
	}
	for _, tt := range []struct {
		name        string
		version     Version
		installedAs []Version
		setup       func(t *testing.T, s channelSDK)
		want        string // the global version after it
		printed     string
		err         string
	}{
		{name: "the newest", version: "stable", installedAs: []Version{"stable"}, want: "3.3.0"},
		{name: "a name other than the version", version: "vstable", installedAs: []Version{"vstable", "stable"}, want: "3.3.0"},
		{name: "an installed version", version: "3.2.0", installedAs: []Version{"stable"}, want: "3.2.0"},
		{name: "no names", version: "stable", want: "1.0.0", err: "test-sdk@stable is not installed"},
		{name: "a name nothing was installed as", version: "beta", installedAs: []Version{"beta"}, want: "1.0.0", err: "test-sdk@beta is not installed"},
		{name: "a damaged receipt beside a match", version: "stable", installedAs: []Version{"stable"}, setup: damaged("3.3.0"), want: "3.2.0",
			printed: "Using test-sdk@3.2.0, although vfox cannot tell what every version of test-sdk was installed as: cannot read the receipt of test-sdk@3.3.0: "},
		{name: "a damaged receipt and no match", version: "beta", installedAs: []Version{"beta"}, setup: damaged("3.3.0"), want: "1.0.0",
			err: "test-sdk@beta is not installed; vfox cannot tell what every version of test-sdk was installed as: cannot read the receipt of test-sdk@3.3.0: "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newChannelSDK(t)
			s.installAs(t, "stable", "3.3.0")
			mustInstall(t, s.impl, "1.0.0")
			stubShellAndRegistry(t)
			out := capturePterm(t)
			mustMakeGlobal(t, s.impl, "1.0.0")
			if tt.setup != nil {
				tt.setup(t, s)
			}

			err := s.UseWithConfig(tt.version, env.Global, false, tt.installedAs...)
			if tt.err == "" {
				if err != nil {
					t.Errorf("UseWithConfig(%s): %v", tt.version, err)
				}
			} else if notExists := (*VersionNotExistsError)(nil); !errors.As(err, &notExists) || !strings.HasPrefix(err.Error(), tt.err) {
				t.Errorf("UseWithConfig(%s): %v, want a VersionNotExistsError that says %q", tt.version, err, tt.err)
			}
			if got := s.globalVersion(); string(got) != tt.want {
				t.Errorf("global version = %q, want %q", got, tt.want)
			}
			printed := pterm.RemoveColorFromString(out.String())
			if !strings.Contains(printed, tt.printed) || tt.printed == "" && strings.Contains(printed, "although") {
				t.Errorf("use printed %q, want %q", printed, tt.printed)
			}
		})
	}

	t.Run("PreUse fails", func(t *testing.T) {
		s := newChannelSDK(t)
		stubShellAndRegistry(t)
		t.Setenv(env.HookFlag, "bash")
		refused := errors.New("the channel list is damaged")
		s.plugin.Plugin.(*testPlugin).preUse = func(*plugin.PreUseHookCtx) (*plugin.PreUseHookResult, error) { return nil, refused }
		if err := s.UseWithConfig("stable", env.Global, false, "stable"); !errors.Is(err, refused) {
			t.Errorf("UseWithConfig(stable): %v, want the error of PreUse", err)
		}
		if got := s.globalVersion(); got != "" {
			t.Errorf("global version = %q, want none", got)
		}
	})
}

// failReinstall makes a reinstall of version fail over an interrupted installation. There
// is nothing to go back to then, so it leaves only the receipt it kept.
func failReinstall(t *testing.T, s channelSDK, version Version) {
	t.Helper()
	mustWrite(t, s.installMarkerPath(version), "")
	p := s.plugin.Plugin.(*testPlugin)
	postInstall := p.postInstall
	p.postInstall = func(*plugin.PostInstallHookCtx) error { return errors.New("no space left") }
	defer func() { p.postInstall = postInstall }()
	if _, err := s.InstallResolvedWithOptions(version, InstallOptions{Reinstall: true}); err == nil {
		t.Fatalf("the reinstallation of %s did not fail", version)
	}
	if s.HasVersion(version) || !exists(s.keptReceiptPath(version)) {
		t.Fatalf("the failed reinstallation of %s did not leave its receipt alone", version)
	}
}

// The receipt kept of 3.3.0 makes it one that may have been installed as stable, until
// uninstall deletes it. The receipts and the local files kept of others stay.
func TestUninstallDeletesTheReceiptOfAFailedReinstall(t *testing.T) {
	s := newChannelSDK(t)
	s.installAs(t, "stable", "3.3.0")
	s.installAs(t, "stable", "3.4.0")
	stubShellAndRegistry(t)
	failReinstall(t, s, "3.3.0")
	failReinstall(t, s, "3.4.0")
	local := filepath.Join(s.InstallPath, keptPrefix+"3.3.0-1", "v-3.3.0")
	if err := os.MkdirAll(local, 0755); err != nil {
		t.Fatal(err)
	}

	if left, err := s.HasLeftovers("3.3.0"); !left || err != nil {
		t.Errorf("HasLeftovers(3.3.0) = %v, %v, want true", left, err)
	}
	if got, err := s.UnfinishedUninstalls(); len(got) != 0 || err != nil {
		t.Errorf("UnfinishedUninstalls = %q, %v, want none: nothing was uninstalled", got, err)
	}
	out := capturePterm(t)
	if err := s.Uninstall("3.3.0"); err != nil {
		t.Fatalf("Uninstall(3.3.0): %v", err)
	}
	if want := "Removed what was left of test-sdk@3.3.0."; !strings.Contains(out.String(), want) {
		t.Errorf("Uninstall(3.3.0) printed %q, want %q", out, want)
	}
	if exists(s.keptReceiptPath("3.3.0")) || !exists(s.keptReceiptPath("3.4.0")) || !exists(local) {
		t.Error("Uninstall(3.3.0) must delete the receipt kept of 3.3.0 and nothing else")
	}
	if err := s.Uninstall("3.3.0"); err == nil || !strings.Contains(err.Error(), "is not installed") {
		t.Errorf("a second Uninstall(3.3.0): %v, want it to be not installed", err)
	}

	if err := s.Uninstall("3.4.0"); err != nil {
		t.Fatalf("Uninstall(3.4.0): %v", err)
	}
	if got, err := s.InstalledAs("stable"); !slices.Equal(got, []Version{"3.2.0"}) || err != nil {
		t.Errorf("InstalledAs(stable) = %q, %v, want 3.2.0", got, err)
	}
}

// A reinstallation needs the receipt it kept, so one that runs keeps it.
func TestUninstallLeavesTheReceiptToARunningReinstall(t *testing.T) {
	stubShellAndRegistry(t)
	capturePterm(t)
	hold := func(t *testing.T, s channelSDK) {
		t.Helper()
		lock, err := acquireInstallLock(s.versionLockPath("3.2.0"), exclusiveLock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lock.Close() })
	}
	check := func(t *testing.T, s channelSDK) {
		t.Helper()
		if !exists(s.keptReceiptPath("3.2.0")) {
			t.Error("Uninstall deleted the receipt that the reinstallation kept")
		}
	}

	t.Run("before its marker is written", func(t *testing.T) {
		s := newChannelSDK(t)
		failReinstall(t, s, "3.2.0")
		hold(t, s)
		if err := s.Uninstall("3.2.0"); !IsInstallLockHeld(err) {
			t.Errorf("Uninstall(3.2.0): %v, want a refusal because of the lock", err)
		}
		check(t, s)
	})
	t.Run("while the old version is still there", func(t *testing.T) {
		s := newChannelSDK(t)
		mustWrite(t, s.keptReceiptPath("3.2.0"), "{}")
		hold(t, s)
		if err := s.Uninstall("3.2.0"); !IsInstallLockHeld(err) {
			t.Errorf("Uninstall(3.2.0): %v, want a refusal because of the lock", err)
		}
		check(t, s)
	})
	t.Run("in PostInstall", func(t *testing.T) {
		s := newChannelSDK(t)
		failReinstall(t, s, "3.2.0")
		p := s.plugin.Plugin.(*testPlugin)
		postInstall := p.postInstall
		p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
			if left, err := s.HasLeftovers("3.2.0"); left || err != nil {
				t.Errorf("HasLeftovers(3.2.0) = %v, %v, want false", left, err)
			}
			if err := s.Uninstall("3.2.0"); err == nil {
				t.Error("Uninstall(3.2.0) succeeded during its reinstallation")
			}
			check(t, s)
			return postInstall(ctx)
		}
		if _, err := s.InstallResolvedWithOptions("3.2.0", InstallOptions{Reinstall: true}); err != nil {
			t.Fatalf("the reinstallation failed: %v", err)
		}
		if exists(s.keptReceiptPath("3.2.0")) {
			t.Error("the reinstallation left the receipt it kept")
		}
	})
}

// A reinstallation that ended before it touched the installed version can leave the
// receipt too, and it goes with the version.
func TestUninstallDeletesAReceiptKeptOfAnInstalledVersion(t *testing.T) {
	stubShellAndRegistry(t)
	capturePterm(t)
	s := newChannelSDK(t)
	mustWrite(t, s.keptReceiptPath("3.2.0"), "{}")
	if left, err := s.HasLeftovers("3.2.0"); left || err != nil {
		t.Errorf("HasLeftovers(3.2.0) = %v, %v, want false for an installed version", left, err)
	}
	if err := s.Uninstall("3.2.0"); err != nil {
		t.Errorf("Uninstall(3.2.0): %v", err)
	}
	if exists(s.keptReceiptPath("3.2.0")) {
		t.Error("Uninstall left the receipt kept of the version")
	}

	// One that cannot be deleted is reported, as other files are.
	s.installAs(t, "stable", "3.2.0")
	if err := os.MkdirAll(filepath.Join(s.keptReceiptPath("3.2.0"), "file"), 0755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Uninstall("3.2.0"); !errors.Is(err, ErrFilesLeft) || !strings.Contains(err.Error(), s.keptReceiptPath("3.2.0")) {
			t.Errorf("Uninstall(3.2.0): %v, want the receipt that is left", err)
		}
	}
}

// interrupt makes version look like an installation that was killed.
func interrupt(t *testing.T, s *impl, version Version) {
	t.Helper()
	if err := os.WriteFile(s.installMarkerPath(version), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestUninstallRemovesAnInterruptedInstallation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setUp func(t *testing.T, s *impl)
	}{
		{"with its directory", func(t *testing.T, s *impl) { mustInstall(t, s, "2.0.0") }},
		{"before it made the directory", func(*testing.T, *impl) {}},
		{"of a copy", func(t *testing.T, s *impl) {
			if err := os.WriteFile(s.copyMarkerPath("2.0.0"), nil, 0644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := installedSDK(t, func(p *testPlugin) {
				p.preUninstall = func(*plugin.PreUninstallHookCtx) error {
					t.Error("PreUninstall ran for a version that was never installed")
					return nil
				}
			})
			stubShellAndRegistry(t)
			out := capturePterm(t)
			tc.setUp(t, s)
			interrupt(t, s, "2.0.0")

			if err := s.Uninstall("2.0.0", "1.0.0"); err != nil {
				t.Fatalf("Uninstall(2.0.0): %v", err)
			}
			if !strings.Contains(out.String(), "Uninstalled test-sdk@2.0.0 successfully!") {
				t.Errorf("output = %q", out)
			}
			for _, path := range []string{s.packagePath("2.0.0"), s.installMarkerPath("2.0.0"), s.copyMarkerPath("2.0.0"), s.leftoverPath("2.0.0", 0)} {
				if exists(path) {
					t.Errorf("%s was left", path)
				}
			}
			if !s.CheckRuntimeExist("1.0.0") {
				t.Error("1.0.0 is no longer installed")
			}
			// The lock is free again.
			mustInstall(t, s, "2.0.0")
		})
	}
}

// An interrupted reinstall of the global version hands the global scope over, as
// the uninstall of an installed version does.
func TestUninstallOfAnInterruptedReinstallSwitchesTheGlobalVersion(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	mustMakeGlobal(t, s, "2.0.0")
	interrupt(t, s, "2.0.0")

	if err := s.Uninstall("2.0.0", "1.0.0"); err != nil {
		t.Fatalf("Uninstall(2.0.0): %v", err)
	}
	if got := s.globalVersion(); got != "1.0.0" {
		t.Errorf("global version = %q, want 1.0.0", got)
	}
}

func TestUninstallRefusesAVersionThatIsBeingInstalled(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	mustMakeGlobal(t, s, "2.0.0")
	interrupt(t, s, "2.0.0")
	lock, err := AcquireInstallLock(s.versionLockPath("2.0.0"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()

	err = s.Uninstall("2.0.0", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "cannot uninstall test-sdk@2.0.0: installation is in progress") {
		t.Fatalf("Uninstall(2.0.0) = %v, want an error about the running installation", err)
	}
	for _, path := range []string{s.mainRuntimePath("2.0.0"), s.installMarkerPath("2.0.0")} {
		if !exists(path) {
			t.Errorf("%s was removed", path)
		}
	}
	if entry, err := s.globalEntry(); err != nil || entry == nil || entry.Version != "2.0.0" {
		t.Errorf("global entry = %+v, %v, want 2.0.0", entry, err)
	}
}

// Without the lock of the version nothing says that no installation is running.
func TestUninstallKeepsAnInterruptedInstallationItCannotLock(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	interrupt(t, s, "2.0.0")
	// A directory in place of the lock file cannot be opened for writing.
	if err := os.Mkdir(s.versionLockPath("2.0.0"), 0755); err != nil {
		t.Fatal(err)
	}

	err := s.Uninstall("2.0.0", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "cannot uninstall test-sdk@2.0.0: open installation lock") {
		t.Fatalf("Uninstall(2.0.0) = %v, want an error about the lock", err)
	}
	if !exists(s.installMarkerPath("2.0.0")) {
		t.Error("the installation marker was removed")
	}
}

func TestUninstallReportsAnInstallationMarkerItCannotRemove(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	// A directory that is not empty cannot be removed as a file.
	if err := os.MkdirAll(filepath.Join(s.installMarkerPath("2.0.0"), "file"), 0755); err != nil {
		t.Fatal(err)
	}

	err := s.Uninstall("2.0.0", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "remove installation marker") {
		t.Fatalf("Uninstall(2.0.0) = %v, want an error about the marker", err)
	}
	if exists(s.packagePath("2.0.0")) {
		t.Error("the directory of the version was left")
	}
}

func TestUninstallReportsAnInterruptedInstallationItCannotRemove(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the rename")
	}
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	interrupt(t, s, "2.0.0")
	if err := os.Chmod(s.InstallPath, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.InstallPath, 0755) })

	err := s.Uninstall("2.0.0", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "could not remove test-sdk@2.0.0, it is still an interrupted installation") {
		t.Fatalf("Uninstall(2.0.0) = %v, want an error about the removal", err)
	}
	for _, path := range []string{s.packagePath("2.0.0"), s.installMarkerPath("2.0.0")} {
		if !exists(path) {
			t.Errorf("%s was removed", path)
		}
	}
}

// The version lock is held until the files are gone: when the success line is
// printed, no installation of the version can start yet.
func TestUninstallHoldsTheVersionLockWhileItRemovesAnInterruptedInstallation(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	interrupt(t, s, "2.0.0")

	printed := false
	var lockErr error
	pterm.SetDefaultOutput(writerFunc(func(p []byte) (int, error) {
		if !printed && strings.Contains(string(p), "Uninstalled test-sdk@2.0.0 successfully!") {
			printed = true
			var lock *os.File
			if lock, lockErr = AcquireInstallLock(s.versionLockPath("2.0.0")); lockErr == nil {
				_ = lock.Close()
			}
		}
		return len(p), nil
	}))

	if err := s.Uninstall("2.0.0", "1.0.0"); err != nil {
		t.Fatalf("Uninstall(2.0.0): %v", err)
	}
	if !printed {
		t.Fatal("the success line was not printed")
	}
	if !IsInstallLockHeld(lockErr) {
		t.Errorf("AcquireInstallLock during the uninstall = %v, want a lock that is held", lockErr)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// The marker goes after the directory: when the directory cannot be moved, what is
// left must still count as an interrupted installation.
func TestUninstallKeepsTheMarkerOfADirectoryItCannotMove(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows refuses to rename a directory with an open file in it")
	}
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "2.0.0")
	interrupt(t, s, "2.0.0")
	held, err := os.Create(filepath.Join(s.packagePath("2.0.0"), "held"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()

	err = s.Uninstall("2.0.0", "1.0.0")
	if err == nil || !strings.Contains(err.Error(), "could not remove test-sdk@2.0.0, it is still an interrupted installation") {
		t.Fatalf("Uninstall(2.0.0) = %v, want an error about the removal", err)
	}
	if !exists(s.installMarkerPath("2.0.0")) {
		t.Error("the installation marker was removed")
	}
	if s.CheckRuntimeExist("2.0.0") {
		t.Error("the half installed version counts as installed")
	}
}

// A name that no file can have has no marker, so it is simply not installed.
func TestUninstallOfANameWithoutAPossibleMarkerSaysItIsNotInstalled(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "1.0.0")

	for _, version := range []Version{"*", "a?b", "a<b", "a|b", Version(strings.Repeat("a", 245))} {
		err := s.Uninstall(version)
		if err == nil || !strings.Contains(err.Error(), "is not installed") {
			t.Errorf("Uninstall(%s) = %v, want not installed", version, err)
		}
	}
}

// The marker must not keep the registry entries of the global version in place,
// whether or not the installation got as far as its directory.
func TestUninstallOfAnInterruptedGlobalVersionRemovesItsRegistryEntries(t *testing.T) {
	for _, directory := range []bool{true, false} {
		t.Run(fmt.Sprintf("directory=%v", directory), func(t *testing.T) {
			s := installedSDK(t)
			removed := removedFromRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")
			interrupt(t, s, "2.0.0")
			if !directory {
				if err := os.RemoveAll(s.packagePath("2.0.0")); err != nil {
					t.Fatal(err)
				}
			}
			*removed = nil

			if err := s.Uninstall("2.0.0"); err != nil {
				t.Fatalf("Uninstall(2.0.0): %v", err)
			}
			link := filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, s.Name)
			if !slices.ContainsFunc(*removed, func(path string) bool { return isInside(link, path) }) {
				t.Errorf("removed from the registry = %q, want an entry in %s", *removed, link)
			}
		})
	}
}
