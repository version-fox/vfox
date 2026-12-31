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

package commands

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// The CLI names the SDK as it was added; hooks and additional packages keep
// the names that the plugin declared.
func TestInstallReportsPluginAlias(t *testing.T) {
	f := newCLIFixture(t, false)
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	f.writePlugin(t, "gizmo-dev", gizmoPlugin+fmt.Sprintf(`
function PLUGIN:PreInstall(ctx)
  if ctx.version == "2.0" then return {version="2.0.1", url=%q} end
  return {version="1.0.1", addition={{name="native", version="3.0"}}}
end
function PLUGIN:PostInstall(ctx)
  assert(ctx.sdkInfo.gizmo and ctx.sdkInfo.native and not ctx.sdkInfo["gizmo-dev"])
end
`, server.URL+"/missing.zip"))

	out := f.run(t, "install", "--as", "copy", "gizmo-dev@1.0").mustSucceed(t, "install aliased SDK").output()
	mustContain(t, "install", out, "Preinstalling gizmo-dev@1.0.1", "Preinstalling native@3.0", "gizmo-dev@copy")
	out = f.run(t, "install", "gizmo-dev@2.0").mustFail(t, "download aliased SDK").output()
	mustContain(t, "download", out, "failed to download gizmo-dev@2.0.1 file")
}

// removeLinks removes every global link, so that the next env run has to work
// out what to link again instead of reading its cache, which is keyed by them.
func removeLinks(t *testing.T, f *cliFixture) {
	t.Helper()
	dir := filepath.Join(f.userHome, "sdks")
	entries, err := os.ReadDir(dir)
	must(t, err)
	for _, entry := range entries {
		must(t, env.RemoveDirSymlink(filepath.Join(dir, entry.Name())))
	}
}

// A plugin added a second time under an alias (here the alpha plugin as
// alpha-dev) links its version under the alias. With both selected globally,
// every env run exports both directories, and each link leads to its own
// version, whichever of env's goroutines ran last (#873).
func TestEnvLinksAnAliasUnderItsOwnName(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha-dev", alphaPlugin)
	alpha := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	// The runtime directory is named after PLUGIN.name, the install directory
	// after the alias.
	dev := filepath.Join(f.shared, "cache", "alpha-dev", "v-2.0.0", "alpha-2.0.0")
	must(t, os.MkdirAll(filepath.Join(dev, "bin"), 0755))
	writeCommand(t, filepath.Join(dev, "bin"), "alphatool")

	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	f.run(t, "use", "-g", "alpha-dev@2.0.0").mustSucceed(t, "use -g alpha-dev@2.0.0")

	for range 5 {
		removeLinks(t, f)
		exported := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash"))
		for _, sdk := range []struct{ name, target string }{{"alpha", alpha}, {"alpha-dev", dev}} {
			link := filepath.Join(f.userHome, "sdks", sdk.name)
			linked, err := os.Stat(link)
			must(t, err)
			target, err := os.Stat(sdk.target)
			must(t, err)
			if !os.SameFile(linked, target) {
				t.Errorf("%s does not lead to %s", link, sdk.target)
			}
			if want := shellPath(filepath.Join(link, "bin")); !slices.Contains(exported, want) {
				t.Errorf("env -s bash PATH = %v, want %s in it", exported, want)
			}
		}
	}
}

// gizmoPlugin installs an addition, add-native, next to its main runtime and
// puts the bin directory of every runtime on PATH, as vfox-kotlin does for
// Kotlin/Native. Both runtimes set GIZMO_HOME to the main runtime.
const gizmoPlugin = `PLUGIN = {name="gizmo", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx)
  local keys = {{key="PATH", value=ctx.path .. "/bin"}, {key="GIZMO_HOME", value=ctx.path}}
  for name, info in pairs(ctx.sdkInfo) do
    if name ~= "gizmo" then table.insert(keys, {key="PATH", value=info.path .. "/bin"}) end
  end
  return keys
end
`

var exportedGizmoHome = regexp.MustCompile(`export GIZMO_HOME=\$'([^']*)'`)

// gizmoFixture has the gizmo plugin added as gizmo and as gizmo-dev, gizmo
// 1.0.0 and gizmo-dev 2.0.0 installed with their additions, and both selected
// globally. It returns the four runtime directories by link name.
func gizmoFixture(t *testing.T) (*cliFixture, map[string]string) {
	t.Helper()
	f := newCLIFixture(t, false)
	f.writePlugin(t, "gizmo", gizmoPlugin)
	f.writePlugin(t, "gizmo-dev", gizmoPlugin)
	dirs := map[string]string{}
	for _, sdk := range []struct{ name, version string }{{"gizmo", "1.0.0"}, {"gizmo-dev", "2.0.0"}} {
		// The runtime directories are named after PLUGIN.name and the addition,
		// the install directory after the SDK.
		version := filepath.Join(f.shared, "cache", sdk.name, "v-"+sdk.version)
		prefix := ""
		if sdk.name != "gizmo" {
			prefix = sdk.name + "."
		}
		dirs[sdk.name] = filepath.Join(version, "gizmo-"+sdk.version)
		dirs[prefix+"add-native"] = filepath.Join(version, "add-native-"+sdk.version)
	}
	for _, dir := range dirs {
		must(t, os.MkdirAll(filepath.Join(dir, "bin"), 0755))
	}
	f.run(t, "use", "-g", "gizmo@1.0.0").mustSucceed(t, "use -g gizmo@1.0.0")
	f.run(t, "use", "-g", "gizmo-dev@2.0.0").mustSucceed(t, "use -g gizmo-dev@2.0.0")
	return f, dirs
}

// leadsTo fails the test unless the global link name leads to dir.
func leadsTo(t *testing.T, f *cliFixture, name, dir string) {
	t.Helper()
	link := filepath.Join(f.userHome, "sdks", name)
	linked, err := os.Stat(link)
	if err != nil {
		t.Errorf("link %s: %v", name, err)
		return
	}
	target, err := os.Stat(dir)
	must(t, err)
	if !os.SameFile(linked, target) {
		t.Errorf("%s does not lead to %s", link, dir)
	}
}

// The additions of a plugin added under an alias get links of their own too.
// With both SDKs selected, every env run links each runtime to its own
// version and exports all four bin directories (#873).
func TestEnvLinksTheAdditionsOfAnAliasUnderItsOwnName(t *testing.T) {
	f, dirs := gizmoFixture(t)
	for range 20 {
		removeLinks(t, f)
		exported := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash"))
		for name, dir := range dirs {
			leadsTo(t, f, name, dir)
			if want := shellPath(filepath.Join(f.userHome, "sdks", name, "bin")); !slices.Contains(exported, want) {
				t.Errorf("env -s bash PATH = %v, want %s in it", exported, want)
			}
		}
	}
}

// unuse -g of the alias removes its links, the addition's included, and
// leaves those of gizmo, which is still selected.
func TestUnuseOfAnAliasKeepsTheOtherSDKsAddition(t *testing.T) {
	f, dirs := gizmoFixture(t)
	f.run(t, "unuse", "-g", "gizmo-dev").mustSucceed(t, "unuse -g gizmo-dev")
	for _, name := range []string{"gizmo-dev", "gizmo-dev.add-native"} {
		if _, err := os.Lstat(filepath.Join(f.userHome, "sdks", name)); !os.IsNotExist(err) {
			t.Errorf("the link %s is still there after unuse (err %v)", name, err)
		}
	}
	leadsTo(t, f, "gizmo", dirs["gizmo"])
	leadsTo(t, f, "add-native", dirs["add-native"])
}

// With both SDKs selected in one scope, env merges them in name order: on
// PATH gizmo comes before gizmo-dev, and GIZMO_HOME, which both set, comes
// from gizmo-dev, the last one.
func TestEnvMergesTwoSDKsOfOnePluginInNameOrder(t *testing.T) {
	f, _ := gizmoFixture(t)
	r := f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash")
	exported := pathOf(t, r)
	sdks := filepath.Join(f.userHome, "sdks")
	first := slices.Index(exported, shellPath(filepath.Join(sdks, "gizmo", "bin")))
	second := slices.Index(exported, shellPath(filepath.Join(sdks, "gizmo-dev", "bin")))
	if first < 0 || second < 0 || first > second {
		t.Errorf("env -s bash PATH = %v, want gizmo/bin before gizmo-dev/bin", exported)
	}
	match := exportedGizmoHome.FindStringSubmatch(r.stdout)
	if match == nil {
		t.Fatalf("no GIZMO_HOME export in:\n%s", r.stdout)
	}
	if !strings.HasSuffix(match[1], "gizmo-dev") {
		t.Errorf("GIZMO_HOME = %s, want the gizmo-dev link", match[1])
	}
}
