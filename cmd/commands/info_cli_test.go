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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pterm/pterm"
)

type infoJSON struct {
	Name        string
	Version     string
	Installed   bool
	Origin      string
	Target      string
	Home        string
	PackagePath string
	Additions   []struct{ Name, Version, Path string }
	Env         *struct {
		Paths     []string
		Variables map[string]string
	}
	Receipt *struct {
		Origin, Target, SDK, Version, Requested string
	}
}

func parseInfo(t *testing.T, r cliResult) infoJSON {
	t.Helper()
	var info infoJSON
	if err := json.Unmarshal([]byte(r.stdout), &info); err != nil {
		t.Fatalf("info --json printed %q: %v", r.stdout, err)
	}
	return info
}

func TestInfoForAVersionThatIsNotThere(t *testing.T) {
	f := newCLIFixture(t, false)
	if out := strings.TrimSpace(f.run(t, "info", "alpha@nope").mustSucceed(t, "info").stdout); out != "notfound" {
		t.Errorf("info = %q, want the 'notfound' it always printed", out)
	}
	if out := f.run(t, "info", "--format", "{{.Home}}|{{.Path}}", "alpha@nope").mustSucceed(t, "info --format").stdout; out != "notfound|notfound" {
		t.Errorf("info --format = %q", out)
	}
	info := parseInfo(t, f.run(t, "info", "--json", "alpha@nope").mustSucceed(t, "info --json"))
	if info.Installed || info.Name != "alpha" || info.Version != "nope" {
		t.Errorf("info = %+v", info)
	}
	if out := strings.TrimSpace(f.run(t, "info", "nosuch@1").mustSucceed(t, "info").stdout); out != "notfound" {
		t.Errorf("an SDK without a plugin: %q", out)
	}
	if out := f.run(t, "info", "--format", "{{.Name}}|{{.Home}}|{{.Path}}", "nosuch@1").mustSucceed(t, "info --format").stdout; out != "nosuch|notfound|notfound" {
		t.Errorf("an SDK without a plugin, as a template: %q", out)
	}
	if info := parseInfo(t, f.run(t, "info", "--json", "nosuch@1").mustSucceed(t, "info --json")); info.Installed || info.Name != "nosuch" || info.Version != "1" {
		t.Errorf("an SDK without a plugin, as JSON: %+v", info)
	}
	f.run(t, "info", "--json", "--format", "{{.Home}}", "alpha@1").mustFail(t, "info with both --json and --format")
}

func TestInfoJSONOfAPlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	var plugin struct{ Name, Version, Description, InstallPath string }
	r := f.run(t, "info", "--json", "alpha").mustSucceed(t, "info --json alpha")
	if err := json.Unmarshal([]byte(r.stdout), &plugin); err != nil {
		t.Fatalf("%q: %v", r.stdout, err)
	}
	if plugin.Name != "alpha" || plugin.Version != "0.0.1" || plugin.Description != "test" {
		t.Errorf("plugin = %+v", plugin)
	}
}

const fullPlugin = `PLUGIN = {name="full", version="0.0.1", description="test", license="MIT", minRuntimeVersion="0.1.0"}
PLUGIN.legacyFilenames = {".fullrc", ".full-version"}
PLUGIN.notes = {"Needs alpha"}
PLUGIN.shadowHints = {{match="pnpm", message="pnpm comes first.", url="https://example.com/pnpm"}}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:Paths(ctx) return {} end
function PLUGIN:Detect(ctx) return {} end
function PLUGIN:Fingerprint(ctx) return {facts={}} end
function PLUGIN:PreUninstall(ctx) end
function PLUGIN:ParseLegacyFile(ctx) return {} end
function PLUGIN:PreUse(ctx) return {} end
function PLUGIN:PostInstall(ctx) end
function PLUGIN:PostMigrate(ctx) end
function PLUGIN:RollbackInstall(ctx) end
`

const allOptionalHooks = "PostInstall PreUse ParseLegacyFile PreUninstall Fingerprint Detect Paths PostMigrate RollbackInstall"

func TestInfoShowsWhatAPluginDeclares(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "full", fullPlugin)

	text := pterm.RemoveColorFromString(f.run(t, "info", "full").mustSucceed(t, "info full").stdout)
	for _, line := range []string{
		"License  -> MIT",
		"Min vfox -> 0.1.0",
		"Legacy   -> .fullrc .full-version",
		"Hooks    -> " + allOptionalHooks,
		"Needs alpha",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("info full lacks %q:\n%s", line, text)
		}
	}

	var info pluginData
	r := f.run(t, "info", "--json", "full").mustSucceed(t, "info --json full")
	if err := json.Unmarshal([]byte(r.stdout), &info); err != nil {
		t.Fatalf("%q: %v", r.stdout, err)
	}
	if info.License != "MIT" || info.MinRuntimeVersion != "0.1.0" ||
		strings.Join(info.LegacyFilenames, " ") != ".fullrc .full-version" ||
		strings.Join(info.Notes, " ") != "Needs alpha" ||
		len(info.ShadowHints) != 1 || info.ShadowHints[0].Match != "pnpm" ||
		strings.Join(info.Hooks, " ") != allOptionalHooks {
		t.Errorf("plugin = %+v", info)
	}

	format := "{{.License}}|{{.MinRuntimeVersion}}|{{.LegacyFilenames}}|{{.Notes}}|{{len .ShadowHints}}|{{.Hooks}}"
	out := f.run(t, "info", "--format", format, "full").mustSucceed(t, "info --format").stdout
	if want := "MIT|0.1.0|[.fullrc .full-version]|[Needs alpha]|1|[" + allOptionalHooks + "]"; out != want {
		t.Errorf("info --format = %q, want %q", out, want)
	}
}

// A plugin with only the required hooks and no optional metadata adds no lines,
// and its lists are empty in JSON rather than null.
func TestInfoOfAPluginThatDeclaresLittle(t *testing.T) {
	f := newCLIFixture(t, false)

	text := pterm.RemoveColorFromString(f.run(t, "info", "plain").mustSucceed(t, "info plain").stdout)
	for _, label := range []string{"License", "Legacy", "Hooks", "Notes"} {
		if strings.Contains(text, label) {
			t.Errorf("info plain has a %s line:\n%s", label, text)
		}
	}

	out := f.run(t, "info", "--json", "plain").mustSucceed(t, "info --json plain").stdout
	for _, field := range []string{`"legacyFilenames": []`, `"notes": []`, `"shadowHints": []`, `"hooks": []`} {
		if !strings.Contains(out, field) {
			t.Errorf("info --json plain lacks %s:\n%s", field, out)
		}
	}
}

// Loading a plugin and looking for its Paths hook run plugin code; what that
// code prints or writes must not end up in the JSON. It runs in a process of its
// own, where io.write goes to the stdout that is checked.
func TestInfoKeepsPluginOutputOutOfJSON(t *testing.T) {
	f := newCLIFixture(t, false)
	dir := filepath.Join(f.shared, "plugin", "noisy")
	must(t, os.MkdirAll(filepath.Join(dir, "hooks"), 0755))
	for name, source := range map[string]string{
		"metadata.lua":          "io.write('loading plugin\\n')\nPLUGIN = {name=\"noisy\", version=\"0.0.1\"}",
		"hooks/available.lua":   `function PLUGIN:Available(ctx) return {} end`,
		"hooks/pre_install.lua": `function PLUGIN:PreInstall(ctx) return {version=ctx.version} end`,
		"hooks/env_keys.lua":    `function PLUGIN:EnvKeys(ctx) return {} end`,
		"hooks/paths.lua":       "print('loading paths')\nio.write('written\\n')\nfunction PLUGIN:Paths(ctx) return {} end",
	} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(source), 0644))
	}

	r := f.runProcess(t, "info", "--json", "noisy").mustSucceed(t, "info --json noisy")
	var info pluginData
	if err := json.Unmarshal([]byte(r.stdout), &info); err != nil {
		t.Fatalf("%q: %v", r.stdout, err)
	}
	if strings.Join(info.Hooks, " ") != "Paths" {
		t.Errorf("hooks = %v, want Paths", info.Hooks)
	}
	for _, output := range []string{"loading plugin", "loading paths", "written"} {
		if !strings.Contains(r.stderr, output) {
			t.Errorf("stderr lacks %q: %q", output, r.stderr)
		}
	}
}

func TestInfoKeepsPluginOutputOutOfVersionPaths(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "noisy", noisyPlugin)
	home := f.installOnDisk(t, "noisy", "1.0.0")

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"info", "noisy@1.0.0"}, filepath.Dir(home) + "\n"},
		{[]string{"info", "--format", "{{.Home}}", "noisy@1.0.0"}, home},
		{[]string{"info", "noisy@missing"}, "notfound\n"},
	} {
		r := f.runProcess(t, tt.args...).mustSucceed(t, strings.Join(tt.args, " "))
		if r.stdout != tt.want {
			t.Errorf("%v stdout = %q, want %q", tt.args, r.stdout, tt.want)
		}
		mustContain(t, "stderr", r.stderr, "load print", "load io.write")
	}
}

func TestInfoOfAnInstalledVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	pkg := filepath.Dir(home)

	// Without options it prints the version directory, as it always did.
	if out := strings.TrimSpace(f.run(t, "info", "alpha@1.0.0").mustSucceed(t, "info").stdout); out != pkg {
		t.Errorf("info = %q, want the version directory %q", out, pkg)
	}
	// Home is the main runtime directory, the one JAVA_HOME and the like want.
	out := f.run(t, "info", "--format", "{{.Home}}|{{.Path}}", "alpha@1.0.0").mustSucceed(t, "info --format").stdout
	if want := home + "|" + pkg; out != want {
		t.Errorf("info --format = %q, want %q", out, want)
	}

	info := parseInfo(t, f.run(t, "info", "--json", "alpha@1.0.0").mustSucceed(t, "info --json"))
	if !info.Installed || info.Name != "alpha" || info.Version != "1.0.0" || info.Home != home || info.PackagePath != pkg {
		t.Errorf("info = %+v", info)
	}
	if info.Env == nil || len(info.Env.Paths) != 1 || info.Env.Paths[0] != filepath.Join(home, "bin") {
		t.Errorf("env = %+v, want what the plugin puts on PATH", info.Env)
	}
}

// What #669 describes: an SDK that was linked into the install directory by
// hand. `list` used to show it while `info` and `use` said it was not there.
func TestAHandMadeLinkIsFoundByEveryCommand(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	pkg := filepath.Join(f.shared, "cache", "alpha", "v-ext")
	home := filepath.Join(pkg, "alpha-ext")
	must(t, os.MkdirAll(pkg, 0755))
	linkDirectory(t, external, home)

	mustContain(t, "list", f.run(t, "list", "alpha").mustSucceed(t, "list").output(), "ext")
	if out := strings.TrimSpace(f.run(t, "info", "alpha@ext").mustSucceed(t, "info").stdout); out != pkg {
		t.Errorf("info = %q, want the version directory %q", out, pkg)
	}
	if out := f.run(t, "info", "--format", "{{.Home}}", "alpha@ext").mustSucceed(t, "info --format").stdout; out != home {
		t.Errorf("info --format = %q, want %q", out, home)
	}

	out := f.run(t, "use", "-g", "alpha@ext").mustSucceed(t, "use").output()
	mustContain(t, "use", out, "Now using", "alpha@ext")
	mustContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `alpha = "ext"`)
	if !exists(filepath.Join(f.userHome, "sdks", "alpha", "bin", commandFile("alphatool"))) {
		t.Error("the global link does not reach the linked SDK")
	}
}

// richPlugin puts a variable in the environment next to PATH.
const richPlugin = `PLUGIN = {name="rich", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}, {key="RICH_HOME", value=ctx.path}} end
`

func TestInfoJSONListsTheAdditionalRuntimesAndTheVariables(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "rich", richPlugin)
	home := f.installOnDisk(t, "rich", "1.0.0", "richtool")
	extra := filepath.Join(filepath.Dir(home), "add-extra-1.0.0")
	must(t, os.MkdirAll(extra, 0755))

	info := parseInfo(t, f.run(t, "info", "--json", "rich@1.0.0").mustSucceed(t, "info --json"))
	if len(info.Additions) != 1 || info.Additions[0].Path != extra {
		t.Errorf("additions = %+v, want the directory of the additional runtime", info.Additions)
	}
	if info.Env == nil || info.Env.Variables["RICH_HOME"] != home || len(info.Env.Paths) != 1 || info.Env.Paths[0] != filepath.Join(home, "bin") {
		t.Errorf("env = %+v, want the PATH entry and the variable the plugin sets", info.Env)
	}
}

func TestInfoAcceptsConventionalVersionPrefix(t *testing.T) {
	f := newCLIFixture(t, false)
	home := f.installOnDisk(t, "alpha", "21.0.2+13", "alphatool")
	pkg := filepath.Dir(home)

	if out := strings.TrimSpace(f.run(t, "info", "alpha@v21.0.2+13").mustSucceed(t, "info").stdout); out != pkg {
		t.Errorf("info = %q, want the version directory %q", out, pkg)
	}
	out := f.run(t, "info", "--format", "{{.Version}}|{{.Home}}", "alpha@v21.0.2+13").mustSucceed(t, "info --format").stdout
	if want := "21.0.2+13|" + home; out != want {
		t.Errorf("info --format = %q, want %q", out, want)
	}
	info := parseInfo(t, f.run(t, "info", "--json", "alpha@v21.0.2+13").mustSucceed(t, "info --json"))
	if !info.Installed || info.Version != "21.0.2+13" || info.PackagePath != pkg {
		t.Errorf("info = %+v, want the installed version under the name without the v", info)
	}
	if out := strings.TrimSpace(f.run(t, "info", "alpha@v9.9.9").mustSucceed(t, "info").stdout); out != "notfound" {
		t.Errorf("info of an unknown version = %q, want notfound", out)
	}
}

func TestInfoTakesTheNameAsTypedBeforeDroppingAV(t *testing.T) {
	for _, tt := range []struct{ typed, shown string }{
		{"v1", "2.0.0"},
		{"vendor", "vendor"},
		{"v1.0.0", "v1.0.0"},
	} {
		t.Run(tt.typed, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
			switch tt.typed {
			case "v1":
				f.run(t, "alias", "set", "alpha", "v1", "2.0.0").mustSucceed(t, "alias set")
			case "vendor":
				f.run(t, "link", "alpha@vendor", f.external(t, "alphatool")).mustSucceed(t, "link")
			case "v1.0.0":
				f.installOnDisk(t, "alpha", "v1.0.0", "alphatool")
			}
			pkg := filepath.Join(f.shared, "cache", "alpha", "v-"+tt.shown)
			if out := strings.TrimSpace(f.run(t, "info", "alpha@"+tt.typed).mustSucceed(t, "info").stdout); out != pkg {
				t.Errorf("info = %q, want the version directory %q", out, pkg)
			}
			info := parseInfo(t, f.run(t, "info", "--json", "alpha@"+tt.typed).mustSucceed(t, "info --json"))
			if !info.Installed || info.Version != tt.shown || info.PackagePath != pkg {
				t.Errorf("info = %+v, want %s in %q", info, tt.shown, pkg)
			}
		})
	}
}
