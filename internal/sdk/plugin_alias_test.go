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
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
)

// aliasOf returns the SDK that vfox add --alias name makes of the plugin of s:
// the same PLUGIN.name, its own install directory, the same link directories.
func aliasOf(t *testing.T, s *impl, name string) *impl {
	t.Helper()
	return &impl{
		Name:        name,
		InstallPath: filepath.Join(filepath.Dir(s.InstallPath), name),
		envContext:  s.envContext,
		plugin: &plugin.Wrapper{
			Metadata: &plugin.Metadata{Name: s.plugin.Name, Version: s.plugin.Version},
			Plugin:   (&testPlugin{}).withCommand(t, "tool"),
		},
	}
}

// linkPointsAt fails the test unless the link name in dir points at version.
func linkPointsAt(t *testing.T, dir, name string, version Version) {
	t.Helper()
	target, err := env.ReadDirSymlink(filepath.Join(dir, name))
	if err != nil {
		t.Errorf("link %s: %v", name, err)
		return
	}
	if !strings.Contains(filepath.Base(target), string(version)) {
		t.Errorf("link %s points at %s, want version %s", name, target, version)
	}
}

// A plugin added a second time under an alias links its versions under the
// alias, so the two never write the same link, whatever order they are linked
// in (#873).
func TestAnAliasHasLinksOfItsOwn(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	dev := aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")

	for _, scope := range []env.UseScope{env.Global, env.Session, env.Project} {
		dir := s.envContext.GetLinkDirPathByScope(scope)
		for _, order := range [][]*impl{{s, dev}, {dev, s}} {
			for _, sdk := range order {
				version := Version("1.0.0")
				if sdk == dev {
					version = "2.0.0"
				}
				if err := sdk.CreateSymlinksForScope(version, scope); err != nil {
					t.Fatalf("CreateSymlinksForScope(%s@%s, %s): %v", sdk.Name, version, scope, err)
				}
			}
			linkPointsAt(t, dir, "test-sdk", "1.0.0")
			linkPointsAt(t, dir, "test-sdk-dev", "2.0.0")
		}

		envs, err := s.EnvKeysForScope("1.0.0", scope, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(dir, "test-sdk", "bin"); !slices.Contains(envs.Paths.Slice(), want) {
			t.Errorf("%s PATH of test-sdk = %v, want %s", scope, envs.Paths.Slice(), want)
		}
		devEnvs, err := dev.EnvKeysForScope("2.0.0", scope, nil)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(dir, "test-sdk-dev", "bin"); !slices.Contains(devEnvs.Paths.Slice(), want) {
			t.Errorf("%s PATH of test-sdk-dev = %v, want %s", scope, devEnvs.Paths.Slice(), want)
		}
	}
}

// use -g of the alias, then unuse -g of it, leaves the link of the plugin's
// own SDK alone.
func TestUnuseOfAnAliasKeepsTheOtherLink(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	dev := aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")
	mustMakeGlobal(t, s, "1.0.0")
	mustMakeGlobal(t, dev, "2.0.0")
	dir := s.envContext.PathMeta.Working.GlobalSdkDir
	linkPointsAt(t, dir, "test-sdk", "1.0.0")
	linkPointsAt(t, dir, "test-sdk-dev", "2.0.0")

	if err := dev.Unuse(env.Global); err != nil {
		t.Fatalf("Unuse(global) of the alias: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "test-sdk-dev")); !os.IsNotExist(err) {
		t.Errorf("the alias link is still there after unuse (err %v)", err)
	}
	linkPointsAt(t, dir, "test-sdk", "1.0.0")
	if got := s.globalVersion(); got != "1.0.0" {
		t.Errorf("global version of test-sdk = %q, want 1.0.0", got)
	}
}

// The plugin still finds itself under PLUGIN.name in ctx.sdkInfo, and its
// ctx.path is the alias link.
func TestAnAliasKeepsThePluginNameInTheHooks(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	dev := aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")
	var gotPath, gotMain string
	dev.plugin.Plugin.(*testPlugin).envKeys = func(ctx *plugin.EnvKeysHookCtx) ([]*plugin.EnvKeysHookResultItem, error) {
		gotPath = ctx.Path
		if info, ok := ctx.SdkInfo["test-sdk"]; ok {
			gotMain = info.Path
		}
		return []*plugin.EnvKeysHookResultItem{{Key: "PATH", Value: filepath.Join(ctx.Path, "bin")}}, nil
	}

	if _, err := dev.EnvKeysForScope("2.0.0", env.Global, nil); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk-dev")
	if gotPath != want {
		t.Errorf("ctx.path = %s, want %s", gotPath, want)
	}
	if gotMain != want {
		t.Errorf("ctx.sdkInfo[PLUGIN.name].path = %q, want %s", gotMain, want)
	}
}

// withAddition gives version of s an addition called add-native, and makes
// the plugin put the bin directory of every runtime on PATH, as vfox-kotlin
// does for Kotlin/Native. The main runtime comes first.
func withAddition(t *testing.T, s *impl, version Version) {
	t.Helper()
	addAddition(t, s, version, false)
}

// withAdditionListedFirst is withAddition with the addition on PATH before the
// main runtime.
func withAdditionListedFirst(t *testing.T, s *impl, version Version) {
	t.Helper()
	addAddition(t, s, version, true)
}

// addAddition lists the entries in a fixed order, because ctx.SdkInfo is a map.
func addAddition(t *testing.T, s *impl, version Version, additionFirst bool) {
	t.Helper()
	dir := filepath.Join(s.packagePath(version), "add-native-"+string(version), "bin")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	s.plugin.Plugin.(*testPlugin).envKeys = func(ctx *plugin.EnvKeysHookCtx) ([]*plugin.EnvKeysHookResultItem, error) {
		var main string
		var additions []string
		for _, info := range ctx.SdkInfo {
			if info.Path == ctx.Path {
				main = info.Path
			} else {
				additions = append(additions, info.Path)
			}
		}
		slices.Sort(additions)
		paths := append([]string{main}, additions...)
		if additionFirst {
			paths = append(additions, main)
		}
		var keys []*plugin.EnvKeysHookResultItem
		for _, path := range paths {
			if path != "" {
				keys = append(keys, &plugin.EnvKeysHookResultItem{Key: "PATH", Value: filepath.Join(path, "bin")})
			}
		}
		return keys, nil
	}
}

// The additions of an SDK added under an alias are linked under the alias
// too, so the plugin's own SDK keeps its addition whichever is linked last,
// and each SDK's PATH names its own addition only.
func TestAnAliasHasAdditionLinksOfItsOwn(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	dev := aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")
	withAddition(t, s, "1.0.0")
	withAddition(t, dev, "2.0.0")

	// AdditionLinkNames names the links CreateSymlinksForScope makes, which
	// vfox env checks (#944).
	for _, c := range []struct {
		sdk     *impl
		version Version
		want    []string
	}{
		{s, "1.0.0", []string{"add-native"}},
		{dev, "2.0.0", []string{"test-sdk-dev.add-native"}},
	} {
		names, err := c.sdk.AdditionLinkNames(c.version)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(names, c.want) {
			t.Errorf("AdditionLinkNames of %s@%s = %v, want %v", c.sdk.Name, c.version, names, c.want)
		}
	}

	for _, scope := range []env.UseScope{env.Global, env.Session, env.Project} {
		dir := s.envContext.GetLinkDirPathByScope(scope)
		for _, order := range [][]*impl{{s, dev}, {dev, s}} {
			for _, sdk := range order {
				version := Version("1.0.0")
				if sdk == dev {
					version = "2.0.0"
				}
				if err := sdk.CreateSymlinksForScope(version, scope); err != nil {
					t.Fatalf("CreateSymlinksForScope(%s@%s, %s): %v", sdk.Name, version, scope, err)
				}
			}
			linkPointsAt(t, dir, "add-native", "1.0.0")
			linkPointsAt(t, dir, "test-sdk-dev.add-native", "2.0.0")
		}

		for _, c := range []struct {
			sdk           *impl
			version       Version
			want, notWant string
		}{
			{s, "1.0.0", "add-native", "test-sdk-dev.add-native"},
			{dev, "2.0.0", "test-sdk-dev.add-native", "add-native"},
		} {
			envs, err := c.sdk.EnvKeysForScope(c.version, scope, nil)
			if err != nil {
				t.Fatal(err)
			}
			paths := envs.Paths.Slice()
			if want := filepath.Join(dir, c.want, "bin"); !slices.Contains(paths, want) {
				t.Errorf("%s PATH of %s = %v, want %s", scope, c.sdk.Name, paths, want)
			}
			if other := filepath.Join(dir, c.notWant, "bin"); slices.Contains(paths, other) {
				t.Errorf("%s PATH of %s = %v, has the other SDK's %s", scope, c.sdk.Name, paths, other)
			}
		}
	}
}

// unuse -g of the alias removes its own addition link and leaves the one of
// the plugin's own SDK, which is still selected.
func TestUnuseOfAnAliasKeepsTheOtherAddition(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	dev := aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")
	withAddition(t, s, "1.0.0")
	withAddition(t, dev, "2.0.0")
	mustMakeGlobal(t, s, "1.0.0")
	mustMakeGlobal(t, dev, "2.0.0")
	dir := s.envContext.PathMeta.Working.GlobalSdkDir
	linkPointsAt(t, dir, "add-native", "1.0.0")
	linkPointsAt(t, dir, "test-sdk-dev.add-native", "2.0.0")

	if err := dev.Unuse(env.Global); err != nil {
		t.Fatalf("Unuse(global) of the alias: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "test-sdk-dev.add-native")); !os.IsNotExist(err) {
		t.Errorf("the alias's addition link is still there after unuse (err %v)", err)
	}
	linkPointsAt(t, dir, "add-native", "1.0.0")
	linkPointsAt(t, dir, "test-sdk", "1.0.0")
}

// An SDK added under the plugin's own name, in any case, keeps today's link
// names: PLUGIN.name for the main runtime, the addition's name for an addition.
func TestThePluginsOwnNameKeepsItsLinkNames(t *testing.T) {
	s := installedSDK(t)
	withAddition(t, s, "1.0.0")
	for _, name := range []string{"test-sdk", "Test-SDK"} {
		s.Name = name
		if got := s.linkName(); got != "test-sdk" {
			t.Errorf("Name %s: linkName() = %s, want test-sdk", name, got)
		}
		if got := s.additionLinkName("add-native"); got != "add-native" {
			t.Errorf("Name %s: additionLinkName() = %s, want add-native", name, got)
		}
	}
	dev := aliasOf(t, s, "Test-SDK-Dev")
	if got := dev.linkName(); got != "test-sdk-dev" {
		t.Errorf("alias linkName() = %s, want test-sdk-dev", got)
	}
	if got := dev.additionLinkName("add-native"); got != "test-sdk-dev.add-native" {
		t.Errorf("alias additionLinkName() = %s, want test-sdk-dev.add-native", got)
	}
}

// plantOldLinks leaves the links of dev at version in scope as a vfox without
// #873 made them: the main runtime as PLUGIN.name and each addition under its
// own name, in place of the links named after the alias.
func plantOldLinks(t *testing.T, dev *impl, version Version, scope env.UseScope) {
	t.Helper()
	dir := dev.envContext.GetLinkDirPathByScope(scope)
	if err := dev.removeLinksInto(dev.InstallPath, scope); err != nil {
		t.Fatal(err)
	}
	pkg, err := dev.GetRuntimePackage(version)
	if err != nil {
		t.Fatal(err)
	}
	for _, runtime := range append([]*Runtime{pkg.Runtime}, pkg.Additions...) {
		if err := env.CreateDirSymlink(runtime.Path, filepath.Join(dir, runtime.Name)); err != nil {
			t.Fatal(err)
		}
	}
}

// removedFromRegistry stubs the registry and returns the PATH entries that
// were removed from it, with the Windows branches of use and unuse on.
func removedFromRegistry(t *testing.T) *[]string {
	t.Helper()
	stubShellAndRegistry(t)
	oldEnabled := registryEnabled
	registryEnabled = true
	t.Cleanup(func() { registryEnabled = oldEnabled })
	var removed []string
	env.RemoveEnvsFromRegistry = func(envs *env.Envs) error {
		if envs == nil {
			return nil
		}
		removed = append(removed, envs.Paths.Slice()...)
		return nil
	}
	return &removed
}

// aliasWithOldLinks is dev selected globally at 2.0.0 by a vfox that named its
// links after the plugin, as main leaves it: test-sdk and add-native lead to
// 2.0.0 and test-sdk-dev.* do not exist.
func aliasWithOldLinks(t *testing.T) (s, dev *impl, dir string) {
	t.Helper()
	s = installedSDK(t)
	capturePterm(t)
	dev = aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")
	mustInstall(t, dev, "3.0.0")
	withAddition(t, dev, "2.0.0")
	withAddition(t, dev, "3.0.0")
	mustMakeGlobal(t, dev, "2.0.0")
	dir = s.envContext.PathMeta.Working.GlobalSdkDir
	plantOldLinks(t, dev, "2.0.0", env.Global)
	linkPointsAt(t, dir, "test-sdk", "2.0.0")
	linkPointsAt(t, dir, "add-native", "2.0.0")
	return s, dev, dir
}

// use -g of the alias takes the links an older vfox made under the plugin's
// names away, and with them their registry entries, so nothing stays on the old
// version after the switch.
func TestUseOfAnAliasRemovesTheLinksOfAnOlderVfox(t *testing.T) {
	removed := removedFromRegistry(t)
	_, dev, dir := aliasWithOldLinks(t)

	mustMakeGlobal(t, dev, "3.0.0")

	for _, name := range []string{"test-sdk", "add-native"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("the old link %s is still there (err %v)", name, err)
		}
		if want := filepath.Join(dir, name, "bin"); !slices.Contains(*removed, want) {
			t.Errorf("registry entries removed = %v, want the old %s", *removed, want)
		}
	}
	linkPointsAt(t, dir, "test-sdk-dev", "3.0.0")
	linkPointsAt(t, dir, "test-sdk-dev.add-native", "3.0.0")
}

// unuse -g of the alias removes the links an older vfox made, and their
// registry entries.
func TestUnuseOfAnAliasRemovesTheLinksOfAnOlderVfox(t *testing.T) {
	removed := removedFromRegistry(t)
	_, dev, dir := aliasWithOldLinks(t)

	if err := dev.Unuse(env.Global); err != nil {
		t.Fatalf("Unuse(global) of the alias: %v", err)
	}

	for _, name := range []string{"test-sdk", "add-native", "test-sdk-dev", "test-sdk-dev.add-native"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("the link %s is still there (err %v)", name, err)
		}
	}
	for _, name := range []string{"test-sdk", "add-native"} {
		if want := filepath.Join(dir, name, "bin"); !slices.Contains(*removed, want) {
			t.Errorf("registry entries removed = %v, want the old %s", *removed, want)
		}
	}
}

// An old name is left alone while the SDK that owns it is selected in the scope.
func TestAnOldLinkNameOfASelectedSDKStaysAfterUseOfAnAlias(t *testing.T) {
	removed := removedFromRegistry(t)
	s, dev, dir := aliasWithOldLinks(t)
	mustMakeGlobal(t, s, "1.0.0")
	// The plugin's own SDK is selected, and its name still leads into the alias.
	if err := os.Remove(filepath.Join(dir, "test-sdk")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(filepath.Join(dev.packagePath("2.0.0"), "test-sdk-2.0.0"), filepath.Join(dir, "test-sdk")); err != nil {
		t.Fatal(err)
	}
	*removed = nil

	mustMakeGlobal(t, dev, "3.0.0")

	if _, err := os.Lstat(filepath.Join(dir, "test-sdk")); err != nil {
		t.Errorf("the link of the selected test-sdk was removed: %v", err)
	}
	if want := filepath.Join(dir, "test-sdk", "bin"); slices.Contains(*removed, want) {
		t.Errorf("registry entries removed = %v, want %s kept with its link", *removed, want)
	}
	if _, err := os.Lstat(filepath.Join(dir, "add-native")); !os.IsNotExist(err) {
		t.Errorf("the old add-native link is still there (err %v)", err)
	}
	if want := filepath.Join(dir, "add-native", "bin"); !slices.Contains(*removed, want) {
		t.Errorf("registry entries removed = %v, want the old %s", *removed, want)
	}
}

// selectedPluginSDKWithOldAddition is the state #873 leaves when both the
// plugin's own SDK and an alias are selected globally, each with the addition,
// and the alias wrote add-native last: test-sdk leads to test-sdk 1.0.0 and
// add-native into the alias's 2.0.0.
func selectedPluginSDKWithOldAddition(t *testing.T) (removed *[]string, s, dev *impl, dir string) {
	t.Helper()
	removed = removedFromRegistry(t)
	s, dev, dir = aliasWithOldLinks(t)
	withAddition(t, s, "1.0.0")
	mustMakeGlobal(t, s, "1.0.0")
	if err := os.Remove(filepath.Join(dir, "add-native")); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(filepath.Join(dev.packagePath("2.0.0"), "add-native-2.0.0"), filepath.Join(dir, "add-native")); err != nil {
		t.Fatal(err)
	}
	linkPointsAt(t, dir, "test-sdk", "1.0.0")
	linkPointsAt(t, dir, "add-native", "2.0.0")
	*removed = nil
	return removed, s, dev, dir
}

// The addition names of the plugin's own SDK are taken while it is selected,
// as its main name is: unuse -g of the alias leaves its links and its PATH
// entries alone and removes only what goes through the alias's own links.
func TestUnuseOfAnAliasKeepsTheAdditionOfTheSelectedPluginSDK(t *testing.T) {
	removed, s, dev, dir := selectedPluginSDKWithOldAddition(t)

	if err := dev.Unuse(env.Global); err != nil {
		t.Fatalf("Unuse(global) of the alias: %v", err)
	}

	global, err := s.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := global.GetToolVersion("test-sdk"); !ok || v != "1.0.0" {
		t.Errorf("global test-sdk = %q, %v, want 1.0.0", v, ok)
	}
	for _, name := range []string{"test-sdk", "add-native"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("the link %s of the selected test-sdk was removed: %v", name, err)
		}
		if p := filepath.Join(dir, name, "bin"); slices.Contains(*removed, p) {
			t.Errorf("registry entries removed = %v, want %s kept", *removed, p)
		}
	}
	for _, name := range []string{"test-sdk-dev", "test-sdk-dev.add-native"} {
		if p := filepath.Join(dir, name, "bin"); !slices.Contains(*removed, p) {
			t.Errorf("registry entries removed = %v, want %s", *removed, p)
		}
	}
}

// use -g of the alias keeps them too.
func TestUseOfAnAliasKeepsTheAdditionOfTheSelectedPluginSDK(t *testing.T) {
	removed, _, dev, dir := selectedPluginSDKWithOldAddition(t)

	mustMakeGlobal(t, dev, "3.0.0")

	for _, name := range []string{"test-sdk", "add-native"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("the link %s of the selected test-sdk was removed: %v", name, err)
		}
		if p := filepath.Join(dir, name, "bin"); slices.Contains(*removed, p) {
			t.Errorf("registry entries removed = %v, want %s kept", *removed, p)
		}
	}
	linkPointsAt(t, dir, "test-sdk-dev", "3.0.0")
	linkPointsAt(t, dir, "test-sdk-dev.add-native", "3.0.0")
}

// Reverting the links of an alias puts back its own links and the ones that
// point into its install directory, not the link of the plugin's own SDK,
// which another shell may have removed meanwhile.
func TestRevertLinksOfAnAliasLeavesTheLinkOfThePluginsOwnSDK(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	dev := aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")
	mustMakeGlobal(t, s, "1.0.0")
	dir := s.envContext.PathMeta.Working.GlobalSdkDir
	before, err := dev.linksOfScope(env.Global)
	if err != nil {
		t.Fatal(err)
	}
	mustMakeGlobal(t, dev, "2.0.0")
	// An unuse of test-sdk in another shell removes its link.
	if err := env.RemoveDirSymlink(filepath.Join(dir, "test-sdk")); err != nil {
		t.Fatal(err)
	}

	if err := dev.revertLinks(before, env.Global); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Lstat(filepath.Join(dir, "test-sdk")); !os.IsNotExist(err) {
		t.Errorf("the link of test-sdk was put back by the alias (err %v)", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "test-sdk-dev")); !os.IsNotExist(err) {
		t.Errorf("the link of the alias is still there (err %v)", err)
	}
}

// If the selected version of the plugin's own SDK cannot be read, its addition
// names are unknown, so no old link is removed on a guess.
func TestAnAliasKeepsOldLinksWhileThePluginSDKCannotBeRead(t *testing.T) {
	removed, s, dev, dir := selectedPluginSDKWithOldAddition(t)
	global, err := s.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatal(err)
	}
	global.SetTool("test-sdk", "9.9.9")
	if err := global.Save(); err != nil {
		t.Fatal(err)
	}

	if err := dev.Unuse(env.Global); err != nil {
		t.Fatalf("Unuse(global) of the alias: %v", err)
	}

	if _, err := os.Lstat(filepath.Join(dir, "add-native")); err != nil {
		t.Errorf("the old add-native link was removed: %v", err)
	}
	if p := filepath.Join(dir, "add-native", "bin"); slices.Contains(*removed, p) {
		t.Errorf("registry entries removed = %v, want %s kept", *removed, p)
	}
}

// uninstall of the global version of an alias with no other version to take
// over removes the registry entries of the links an older vfox made for it,
// which the uninstall removes.
func TestUninstallOfAnAliasRemovesTheEntriesOfTheLinksOfAnOlderVfox(t *testing.T) {
	removed := removedFromRegistry(t)
	_, dev, dir := aliasWithOldLinks(t)
	*removed = nil

	if err := dev.Uninstall("2.0.0"); err != nil {
		t.Fatalf("Uninstall(2.0.0) of the alias: %v", err)
	}

	for _, name := range []string{"test-sdk", "add-native"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("the old link %s is still there (err %v)", name, err)
		}
		if want := filepath.Join(dir, name, "bin"); !slices.Contains(*removed, want) {
			t.Errorf("registry entries removed = %v, want the old %s", *removed, want)
		}
	}
}

// When an uninstall of the global version of an alias fails after it was
// released, the rollback puts back the old links an older vfox made and the
// registry entries through them, and makes no link named after the alias.
func TestUninstallRollbackOfAnAliasRestoresTheEntriesOfTheOldLinks(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fallbacks []Version
	}{
		{"switching to another version", []Version{"3.0.0"}},
		{"with no version to take over", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registry := newFakeRegistry(t)
			_, dev, dir := aliasWithOldLinks(t)
			registry.paths = []string{filepath.Join(dir, "test-sdk", "bin"), filepath.Join(dir, "add-native", "bin")}
			wantPaths := slices.Clone(registry.paths)
			dev.plugin.Plugin.(*testPlugin).preUninstall = func(*plugin.PreUninstallHookCtx) error {
				return errors.New("PreUninstall refused")
			}

			if err := dev.Uninstall("2.0.0", tc.fallbacks...); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
				t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
			}

			linkPointsAt(t, dir, "test-sdk", "2.0.0")
			linkPointsAt(t, dir, "add-native", "2.0.0")
			for _, name := range []string{"test-sdk-dev", "test-sdk-dev.add-native"} {
				if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Errorf("the link %s is there after the rollback (err %v)", name, err)
				}
			}
			if !slices.Equal(registry.paths, wantPaths) {
				t.Errorf("registry PATH after the rollback = %v, want %v", registry.paths, wantPaths)
			}
		})
	}
}

// A failed uninstall with a version to take over leaves PATH in the registry
// in its old order, although the two versions share the entry of the main
// runtime and only the released one has the entry of its addition. Applying
// the version that takes over moves the shared entry to the front, also past
// an entry of another SDK made global later.
func TestUninstallRollbackKeepsTheOrderOfPathWhenAVersionTakesOver(t *testing.T) {
	for _, tt := range []struct {
		name          string
		additionFirst bool
		otherInFront  bool
	}{
		{"main runtime first", false, false},
		{"addition first", true, false},
		{"main runtime first, another SDK in front", false, true},
		{"addition first, another SDK in front", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			registry := newFakeRegistry(t)
			s := installedSDK(t)
			capturePterm(t)
			mustInstall(t, s, "2.0.0")
			if tt.additionFirst {
				withAdditionListedFirst(t, s, "2.0.0")
			} else {
				withAddition(t, s, "2.0.0")
			}
			tools := `C:\tools\bin`
			registry.paths = []string{tools}
			mustMakeGlobal(t, s, "2.0.0")
			if len(registry.paths) != 3 {
				t.Fatalf("use -g of 2.0.0 wrote PATH %v, want the main runtime, the addition and %s", registry.paths, tools)
			}
			if tt.otherInFront {
				// What use -g of another SDK leaves in the registry.
				registry.paths = append([]string{`C:\vfox\other\bin`}, registry.paths...)
			}
			wantPaths := slices.Clone(registry.paths)
			s.plugin.Plugin.(*testPlugin).preUninstall = func(*plugin.PreUninstallHookCtx) error {
				return errors.New("PreUninstall refused")
			}

			if err := s.Uninstall("2.0.0", "1.0.0"); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
				t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
			}
			if !slices.Equal(registry.paths, wantPaths) {
				t.Errorf("registry PATH after the rollback = %v, want %v", registry.paths, wantPaths)
			}
		})
	}
}

// fakeRegistry stands in for the user's environment in the Windows registry
// as registry_windows.go changes it: applying puts PATH entries in front once
// and sets variables, removing takes PATH entries out and deletes variables by
// name, whatever their value, and reading and writing take and set the whole
// environment. It turns the Windows branches on.
type fakeRegistry struct {
	paths []string
	vars  map[string]string
}

func newFakeRegistry(t *testing.T) *fakeRegistry {
	t.Helper()
	stubShellAndRegistry(t)
	oldEnabled := registryEnabled
	registryEnabled = true
	t.Cleanup(func() { registryEnabled = oldEnabled })
	r := &fakeRegistry{vars: map[string]string{}}
	env.ApplyEnvsToRegistry = func(envs *env.Envs) error {
		if envs == nil {
			return nil
		}
		var merged []string
		for _, p := range append(envs.Paths.Slice(), r.paths...) {
			if !slices.Contains(merged, p) {
				merged = append(merged, p)
			}
		}
		r.paths = merged
		for key, value := range envs.Variables {
			if value != nil {
				r.vars[key] = *value
			}
		}
		return nil
	}
	env.RemoveEnvsFromRegistry = func(envs *env.Envs) error {
		if envs == nil {
			return nil
		}
		r.paths = slices.DeleteFunc(r.paths, func(p string) bool { return slices.Contains(envs.Paths.Slice(), p) })
		for key := range envs.Variables {
			delete(r.vars, key)
		}
		return nil
	}
	env.ReadRegistry = func() (env.RegistryState, error) {
		state := env.RegistryState{"Path": {Data: strings.Join(r.paths, ";"), Expand: true}}
		for key, value := range r.vars {
			state[key] = env.RegistryValue{Data: value}
		}
		return state, nil
	}
	env.WriteRegistry = func(state env.RegistryState) error {
		r.paths, r.vars = nil, map[string]string{}
		for key, value := range state {
			if key != "Path" {
				r.vars[key] = value.Data
			} else if value.Data != "" {
				r.paths = strings.Split(value.Data, ";")
			}
		}
		return nil
	}
	return r
}

// withGizmoHome makes the plugin of s also set GIZMO_HOME to its main runtime.
func withGizmoHome(s *impl) {
	p := s.plugin.Plugin.(*testPlugin)
	pathKeys := p.envKeys
	p.envKeys = func(ctx *plugin.EnvKeysHookCtx) ([]*plugin.EnvKeysHookResultItem, error) {
		keys, err := pathKeys(ctx)
		if err != nil {
			return nil, err
		}
		return append(keys, &plugin.EnvKeysHookResultItem{Key: "GIZMO_HOME", Value: ctx.SdkInfo["test-sdk"].Path}), nil
	}
}

// When the plugin's own SDK is selected next to the alias, the old links an
// older vfox made keep the plugin's names, which belong to the selected SDK,
// so none of them is stale. A failed uninstall of the alias still writes no
// entry through links named after the alias, which are not there, and puts
// back GIZMO_HOME, which both SDKs set and the uninstall deleted, with the
// value it had. This holds whichever of the two SDKs wrote the links last,
// with and without a version to take over.
func TestUninstallRollbackOfAnAliasNextToThePluginSDKLeavesTheRegistryAsItWas(t *testing.T) {
	for _, last := range []string{"the plugin's own SDK", "the alias"} {
		for _, fallbacks := range [][]Version{nil, {"3.0.0"}} {
			t.Run(fmt.Sprintf("%s linked last, fallbacks %v", last, fallbacks), func(t *testing.T) {
				registry := newFakeRegistry(t)
				s, dev, dir := aliasWithOldLinks(t)
				withAddition(t, s, "1.0.0")
				withGizmoHome(s)
				withGizmoHome(dev)
				mustMakeGlobal(t, s, "1.0.0")
				if err := dev.removeLinksInto(dev.InstallPath, env.Global); err != nil {
					t.Fatal(err)
				}
				if last == "the alias" {
					for _, name := range []string{"test-sdk", "add-native"} {
						if err := env.RemoveDirSymlink(filepath.Join(dir, name)); err != nil {
							t.Fatal(err)
						}
					}
					plantOldLinks(t, dev, "2.0.0", env.Global)
				}
				// What main leaves in the registry: both SDKs write the same
				// entries through the links named after the plugin.
				registry.paths = []string{filepath.Join(dir, "test-sdk", "bin"), filepath.Join(dir, "add-native", "bin")}
				registry.vars = map[string]string{"GIZMO_HOME": filepath.Join(dir, "test-sdk")}
				wantPaths, wantVars := slices.Clone(registry.paths), maps.Clone(registry.vars)
				dev.plugin.Plugin.(*testPlugin).preUninstall = func(*plugin.PreUninstallHookCtx) error {
					return errors.New("PreUninstall refused")
				}

				if err := dev.Uninstall("2.0.0", fallbacks...); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
					t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
				}

				got := slices.Clone(registry.paths)
				slices.Sort(got)
				slices.Sort(wantPaths)
				if !slices.Equal(got, wantPaths) {
					t.Errorf("registry PATH after the rollback = %v, want %v", got, wantPaths)
				}
				if !maps.Equal(registry.vars, wantVars) {
					t.Errorf("registry variables after the rollback = %v, want %v", registry.vars, wantVars)
				}
			})
		}
	}
}

// The plugin's own SDK is found in the config whatever the case of PLUGIN.name:
// .vfox.toml lists it in lower case, and an older vfox named the link after
// PLUGIN.name. unuse of the alias leaves that link and its entry alone while
// the plugin's own SDK is selected.
func TestAnAliasKeepsTheOldLinkOfASelectedPluginSDKWithACapitalName(t *testing.T) {
	removed := removedFromRegistry(t)
	capturePterm(t)
	// The plugin writes PLUGIN.name with capitals, so its runtime is Test-SDK.
	withCapitalCommand := func() *testPlugin {
		return &testPlugin{postInstall: func(ctx *plugin.PostInstallHookCtx) error {
			return writeTestCommandAt(filepath.Join(ctx.SdkInfo["Test-SDK"].Path, "bin"), "tool")
		}}
	}
	s := newTestSDK(t, withCapitalCommand())
	s.plugin.Name = "Test-SDK"
	t.Setenv("PATH", filepath.Join(t.TempDir(), "system-bin"))
	mustInstall(t, s, "1.0.0")
	dev := aliasOf(t, s, "test-sdk-dev")
	dev.plugin.Plugin = withCapitalCommand()
	mustInstall(t, dev, "2.0.0")
	mustMakeGlobal(t, s, "1.0.0")
	mustMakeGlobal(t, dev, "2.0.0")
	dir := s.envContext.PathMeta.Working.GlobalSdkDir
	// The alias was selected last by an older vfox, so it wrote Test-SDK.
	if err := os.Remove(filepath.Join(dir, "Test-SDK")); err != nil {
		t.Fatal(err)
	}
	plantOldLinks(t, dev, "2.0.0", env.Global)
	linkPointsAt(t, dir, "Test-SDK", "2.0.0")
	*removed = nil

	if err := dev.Unuse(env.Global); err != nil {
		t.Fatalf("Unuse(global) of the alias: %v", err)
	}

	if got, _ := s.envContext.LoadVfoxTomlByScope(env.Global); got != nil {
		if cfg, ok := got.GetToolConfig("test-sdk"); !ok || cfg.Version != "1.0.0" {
			t.Errorf("global test-sdk = %v, want 1.0.0", cfg)
		}
	}
	if _, err := os.Lstat(filepath.Join(dir, "Test-SDK")); err != nil {
		t.Errorf("the link of the selected Test-SDK was removed: %v", err)
	}
	if p := filepath.Join(dir, "Test-SDK", "bin"); slices.Contains(*removed, p) {
		t.Errorf("registry entries removed = %v, want %s kept", *removed, p)
	}
}

// vfox env, which the first prompt of a new activated shell runs, makes the
// global links of the selected SDKs, the ones named after the alias too, and
// writes nothing to the registry. A failed uninstall of the alias after that
// still leaves the registry as main left it: entries through the links named
// after the plugin and GIZMO_HOME through the plugin's link, whether the alias
// is selected alone or next to the plugin's own SDK, which linked last.
func TestUninstallRollbackOfAnAliasAfterEnvLeavesTheRegistryAsItWas(t *testing.T) {
	for _, withPluginSDK := range []bool{false, true} {
		for _, fallbacks := range [][]Version{nil, {"3.0.0"}} {
			t.Run(fmt.Sprintf("plugin SDK selected %v, fallbacks %v", withPluginSDK, fallbacks), func(t *testing.T) {
				registry := newFakeRegistry(t)
				s, dev, dir := aliasWithOldLinks(t)
				withGizmoHome(dev)
				selected := []*impl{dev}
				versions := map[*impl]Version{dev: "2.0.0", s: "1.0.0"}
				if withPluginSDK {
					withAddition(t, s, "1.0.0")
					withGizmoHome(s)
					mustMakeGlobal(t, s, "1.0.0")
					selected = append(selected, s)
				}
				for _, sdk := range selected {
					if err := sdk.CreateSymlinksForScope(versions[sdk], env.Global); err != nil {
						t.Fatalf("CreateSymlinksForScope(%s): %v", sdk.Name, err)
					}
				}
				registry.paths = []string{filepath.Join(dir, "test-sdk", "bin"), filepath.Join(dir, "add-native", "bin")}
				registry.vars = map[string]string{"GIZMO_HOME": filepath.Join(dir, "test-sdk")}
				wantPaths, wantVars := slices.Clone(registry.paths), maps.Clone(registry.vars)
				dev.plugin.Plugin.(*testPlugin).preUninstall = func(*plugin.PreUninstallHookCtx) error {
					return errors.New("PreUninstall refused")
				}

				if err := dev.Uninstall("2.0.0", fallbacks...); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
					t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
				}

				if !slices.Equal(registry.paths, wantPaths) {
					t.Errorf("registry PATH after the rollback = %v, want %v", registry.paths, wantPaths)
				}
				if !maps.Equal(registry.vars, wantVars) {
					t.Errorf("registry variables after the rollback = %v, want %v", registry.vars, wantVars)
				}
			})
		}
	}
}

// A failed uninstall of the global version undoes only what the uninstall
// changed in the registry. What changed there while PreUninstall ran, another
// SDK made global, a variable added or changed, a PATH entry added, stays.
func TestUninstallRollbackKeepsRegistryChangesTheUninstallDidNotMake(t *testing.T) {
	registry := newFakeRegistry(t)
	s := installedSDK(t)
	withAddition(t, s, "1.0.0")
	withGizmoHome(s)
	registry.paths = []string{`C:\Windows\System32`}
	registry.vars = map[string]string{"EDITOR": "notepad"}
	mustMakeGlobal(t, s, "1.0.0")
	ownPaths := slices.Clone(registry.paths[:len(registry.paths)-1])
	if len(ownPaths) == 0 || registry.vars["GIZMO_HOME"] == "" {
		t.Fatalf("use -g wrote PATH %v and variables %v, want the SDK's entries and GIZMO_HOME", registry.paths, registry.vars)
	}
	gizmoHome := registry.vars["GIZMO_HOME"]
	other, tools := filepath.Join(t.TempDir(), "other", "bin"), `C:\tools\bin`
	s.plugin.Plugin.(*testPlugin).preUninstall = func(*plugin.PreUninstallHookCtx) error {
		// What use -g of a second SDK, the user or the plugin did meanwhile.
		otherHome, paths := filepath.Dir(other), env.NewPaths(env.EmptyPaths)
		paths.Add(other)
		if err := env.ApplyEnvsToRegistry(&env.Envs{Variables: env.Vars{"OTHER_HOME": &otherHome}, Paths: paths}); err != nil {
			return err
		}
		registry.paths = append(registry.paths, tools)
		registry.vars["TOOLS_HOME"] = `C:\tools`
		registry.vars["EDITOR"] = "vim"
		return errors.New("PreUninstall refused")
	}

	if err := s.Uninstall("1.0.0"); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
		t.Fatalf("Uninstall(1.0.0) = %v, want the PreUninstall error", err)
	}

	wantPaths := append(slices.Clone(ownPaths), other, `C:\Windows\System32`, tools)
	if !slices.Equal(registry.paths, wantPaths) {
		t.Errorf("registry PATH after the rollback = %v, want %v", registry.paths, wantPaths)
	}
	wantVars := map[string]string{
		"GIZMO_HOME": gizmoHome,
		"OTHER_HOME": filepath.Dir(other),
		"TOOLS_HOME": `C:\tools`,
		"EDITOR":     "vim",
	}
	if !maps.Equal(registry.vars, wantVars) {
		t.Errorf("registry variables after the rollback = %v, want %v", registry.vars, wantVars)
	}
}

// When an entry is in the registry PATH twice and the second copy is in front
// of the SDK's entry, a failed uninstall puts the SDK's entry back behind the
// entry that preceded it in the reading from before the release. The result is
// the old PATH minus the later copy, with or without a version to take over.
func TestUninstallRollbackWithARepeatedPathEntry(t *testing.T) {
	for _, tt := range []struct {
		name      string
		fallbacks []Version
	}{
		{"a version takes over", []Version{"1.0.0"}},
		{"with no version to take over", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			registry := newFakeRegistry(t)
			s := installedSDK(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, "2.0.0")
			tools, other := `C:\tools\bin`, `C:\other\bin`
			registry.paths = []string{tools}
			mustMakeGlobal(t, s, "2.0.0")
			sdk := slices.DeleteFunc(slices.Clone(registry.paths), func(p string) bool { return p == tools })
			if len(sdk) != 1 {
				t.Fatalf("use -g of 2.0.0 wrote PATH %v, want one entry of the SDK and %s", registry.paths, tools)
			}
			// Edited outside vfox: tools is in the PATH a second time, in front
			// of the SDK's entry.
			registry.paths = []string{tools, other, tools, sdk[0]}
			wantPaths := []string{tools, other, sdk[0]}
			s.plugin.Plugin.(*testPlugin).preUninstall = func(*plugin.PreUninstallHookCtx) error {
				return errors.New("PreUninstall refused")
			}

			if err := s.Uninstall("2.0.0", tt.fallbacks...); err == nil || !strings.Contains(err.Error(), "PreUninstall refused") {
				t.Fatalf("Uninstall(2.0.0) = %v, want the PreUninstall error", err)
			}
			if !slices.Equal(registry.paths, wantPaths) {
				t.Errorf("registry PATH after the rollback = %v, want %v", registry.paths, wantPaths)
			}
		})
	}
}
