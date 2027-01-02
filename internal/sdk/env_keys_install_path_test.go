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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
)

// installPathPlugin is a real Lua plugin, so that the name of the key the
// plugin reads is part of what the tests check. EnvKeys writes what it sees
// into the file named by VFOX_LOG, one line per value, and nil when the key is
// absent.
const installPathPlugin = `PLUGIN = {name = "test-sdk", version = "0.0.1"}
function PLUGIN:Available(ctx) return {{version = "1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx)
  local f = assert(io.open(os.getenv("VFOX_LOG"), "w"))
  f:write("main=", tostring(ctx.main.installPath), "\n")
  for key, info in pairs(ctx.sdkInfo) do
    f:write("sdk:", key, "=", tostring(info.installPath), "\n")
  end
  f:close()
  return {{key = "PATH", value = ctx.path .. "/bin"}}
end
`

// newInstallPathSDK returns an SDK run by the Lua plugin above, and the file
// the plugin logs into.
func newInstallPathSDK(t *testing.T) (*impl, string) {
	t.Helper()
	s := newTestSDK(t, &testPlugin{})
	dir := filepath.Join(t.TempDir(), "test-sdk")
	writePlugin(t, dir, installPathPlugin)
	wrapper, err := plugin.NewLuaPlugin(dir, s.envContext)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wrapper.Close)
	s.plugin = wrapper
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("VFOX_LOG", log)
	return s, log
}

func readHookLog(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEnvKeysGetsTheRealInstallPathNotTheScopeLink(t *testing.T) {
	s, log := newInstallPathSDK(t)

	// The scope link still points at 1.0.0 while 2.0.0 is requested.
	oldDir := s.mainRuntimePath("1.0.0")
	if err := os.MkdirAll(oldDir, 0755); err != nil {
		t.Fatal(err)
	}
	scopeLink := filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk")
	if err := os.MkdirAll(filepath.Dir(scopeLink), 0755); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(oldDir, scopeLink); err != nil {
		t.Fatal(err)
	}

	pkgPath := s.packagePath("2.0.0")
	// As in `vfox use`, the additions carry the path of their scope link.
	linkDir := s.envContext.PathMeta.Working.GlobalSdkDir
	pkg := &RuntimePackage{
		Runtime:     &Runtime{Name: "test-sdk", Version: "2.0.0", Path: scopeLink},
		PackagePath: linkDir,
		Additions: []*Runtime{
			{Name: "add-jre", Version: "8.1", Path: filepath.Join(linkDir, "add-jre")},
			{Name: "add-tool", Path: filepath.Join(linkDir, "add-tool")},
		},
	}
	if _, err := s.EnvKeys(pkg, nil); err != nil {
		t.Fatal(err)
	}
	got := readHookLog(t, log)

	for _, want := range []string{
		"main=" + s.mainRuntimePath("2.0.0") + "\n",
		"=" + filepath.Join(pkgPath, "add-jre-8.1") + "\n",
		"=" + filepath.Join(pkgPath, "add-tool") + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("hook log does not contain %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "nil") || strings.Contains(got, oldDir) || strings.Contains(got, linkDir) {
		t.Errorf("hook log has a missing, old or scope link directory:\n%s", got)
	}
}

const preUninstallPlugin = `PLUGIN = {name = "test-sdk", version = "0.0.1"}
function PLUGIN:Available(ctx) return {{version = "1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:PreUninstall(ctx)
  local f = assert(io.open(os.getenv("VFOX_LOG"), "w"))
  f:write("main=", tostring(ctx.main.installPath), "\n")
  for key, info in pairs(ctx.sdkInfo) do
    f:write("sdk:", key, "=", tostring(info.installPath), "\n")
  end
  f:close()
end
`

func TestOtherHooksDoNotGetInstallPath(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	dir := filepath.Join(t.TempDir(), "test-sdk")
	writePlugin(t, dir, preUninstallPlugin)
	wrapper, err := plugin.NewLuaPlugin(dir, s.envContext)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(wrapper.Close)
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("VFOX_LOG", log)

	pkgPath := s.packagePath("2.0.0")
	pkg := &RuntimePackage{
		Runtime:     &Runtime{Name: "test-sdk", Version: "2.0.0", Path: s.mainRuntimePath("2.0.0")},
		PackagePath: pkgPath,
		Additions: []*Runtime{
			{Name: "add-jre", Version: "8.1", Path: filepath.Join(pkgPath, "add-jre-8.1")},
		},
	}
	err = wrapper.PreUninstall(&plugin.PreUninstallHookCtx{
		Main:    convertRuntime2InstalledPackageItem(pkg.Runtime),
		SdkInfo: sdkInfoOf(pkg),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := readHookLog(t, log)
	if !strings.Contains(got, "main=nil\n") || !strings.Contains(got, "sdk:add-jre=nil\n") {
		t.Errorf("installPath should be nil outside EnvKeys:\n%s", got)
	}
	if strings.Count(got, "=nil\n") != strings.Count(got, "\n") {
		t.Errorf("some entry has an installPath:\n%s", got)
	}
}

func TestLinkGivesTheDirectoryBeingLinkedToEnvKeys(t *testing.T) {
	s, log := newInstallPathSDK(t)
	first := newExternalSDK(t, "tool")
	second := newExternalSDK(t, "tool")

	mustLink(t, s, "17-system", first)
	if got := readHookLog(t, log); !strings.Contains(got, "main="+first+"\n") {
		t.Errorf("link: hook log = %q, want main=%s", got, first)
	}

	if err := s.Link("17-system", second, LinkOptions{Force: true}); err != nil {
		t.Fatal(err)
	}
	if got := readHookLog(t, log); !strings.Contains(got, "main="+second+"\n") {
		t.Errorf("link --force: hook log = %q, want main=%s", got, second)
	}
}
