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
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/sdk"
)

// envOptionsPlugin sets ALPHA_OPTIONS to the options that EnvKeys receives, and
// puts <path>/<flavor> on PATH, or <path>/bin without a flavor. Each hook adds a
// line with its options to the file "hooks" in the project. A missing table is
// written as "nil".
const envOptionsPlugin = alphaPlugin + `
local function record(hook, options)
  local entries = {}
  for name, value in pairs(options or {}) do entries[#entries + 1] = name .. ":" .. value end
  table.sort(entries)
  local text = options == nil and "nil" or table.concat(entries, ",")
  local log = assert(io.open("hooks", "a"))
  log:write(hook, " ", text, "\n")
  log:close()
  return text
end
function PLUGIN:PreUse(ctx) record("PreUse", ctx.options) end
function PLUGIN:EnvKeys(ctx)
  return {
    {key="PATH", value=ctx.path .. "/" .. (ctx.options.flavor or "bin")},
    {key="ALPHA_OPTIONS", value="<" .. record("EnvKeys", ctx.options) .. ">"},
  }
end
`

// withEnvOptions gives f envOptionsPlugin with versions 1.0.0 and 2.0.0 installed.
func withEnvOptions(t *testing.T, f *cliFixture) *cliFixture {
	t.Helper()
	f.writePlugin(t, "alpha", envOptionsPlugin)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	return f
}

func (f *cliFixture) writeTools(t *testing.T, dir, tools string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte("[tools]\n"+tools+"\n"), 0644))
}

// hooksRun returns the lines envOptionsPlugin wrote since the last call.
func (f *cliFixture) hooksRun(t *testing.T) string {
	t.Helper()
	path := filepath.Join(f.work, "hooks")
	if !exists(path) {
		return ""
	}
	lines := readFile(t, path)
	must(t, os.Remove(path))
	return lines
}

func TestEnvPassesTheOptionsOfTheEntryInEffect(t *testing.T) {
	for _, tc := range []struct{ name, global, project, want string }{
		{"strings, without version and unlink", "", `alpha = { version = "1.0.0", flavor = "zts", jobs = 4, unlink = true }`, "<flavor:zts,jobs:4>"},
		{"a plain version", "", `alpha = "1.0.0"`, "<>"},
		{"the entry that wins, not merged", `alpha = { version = "2.0.0", mirror = "m" }`, `alpha = { version = "1.0.0", flavor = "zts" }`, "<flavor:zts>"},
		{"the entry it falls back to", `alpha = { version = "2.0.0", mirror = "m" }`, `alpha = { version = "9.9.9", flavor = "zts" }`, "<mirror:m>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := withEnvOptions(t, newCLIFixtureWithoutRegistryGuard(t, false))
			f.writeTools(t, f.userHome, tc.global)
			f.writeTools(t, f.work, tc.project)
			for _, args := range [][]string{{"env", "-s", "bash"}, {"env", "--json"}, {"activate", "bash"}} {
				out := f.run(t, args...).mustSucceed(t, strings.Join(args, " ")).stdout
				if args[1] == "--json" {
					var data struct {
						SDKs map[string]map[string]string `json:"sdks"`
					}
					must(t, json.Unmarshal([]byte(out), &data))
					out = data.SDKs["alpha"]["ALPHA_OPTIONS"]
				}
				mustContain(t, strings.Join(args, " "), out, tc.want)
			}
		})
	}
}

// The cached output is stored under a key that has the attributes in it, so it is
// used only while they stay the same.
func TestEnvCacheFollowsTheToolOptions(t *testing.T) {
	f := withEnvOptions(t, newCLIFixtureWithoutRegistryGuard(t, false))
	f.writeTools(t, f.work, `alpha = { version = "1.0.0", flavor = "zts" }`)
	mustContain(t, "env", f.run(t, "env", "-s", "bash").stdout, "<flavor:zts>")
	f.hooksRun(t)
	f.run(t, "env", "-s", "bash").mustSucceed(t, "env")
	if lines := f.hooksRun(t); lines != "" {
		t.Errorf("an unchanged project ran hooks:\n%s", lines)
	}
	f.writeTools(t, f.work, `alpha = { version = "1.0.0", flavor = "nts" }`)
	mustContain(t, "env", f.run(t, "env", "-s", "bash").stdout, "<flavor:nts>")
}

// exec passes the options of an entry only to the version that comes from it, which
// is how it finds the version of a dependency too.
func TestExecPassesToolOptions(t *testing.T) {
	f := withEnvOptions(t, newCLIFixtureWithoutRegistryGuard(t, false))
	f.writeDependentPlugin(t, "beta", `{"alpha"}`)
	f.installOnDisk(t, "beta", "1.0.0", "betatool")
	f.writeTools(t, f.work, `alpha = { version = "1.0.0", flavor = "zts" }`+"\nbeta = \"1.0.0\"")
	manager := f.manager(t)
	for _, tc := range []struct {
		spec execSDKSpec
		want string
	}{
		{execSDKSpec{Name: "alpha"}, "<flavor:zts>"},
		{execSDKSpec{Name: "beta"}, "<flavor:zts>"},
		{execSDKSpec{Name: "alpha", Version: "1.0.0"}, "<>"},
	} {
		envs, err := resolveExecCommandEnv(manager, []execSDKSpec{tc.spec}, true)
		must(t, err)
		if got := envs["ALPHA_OPTIONS"]; got != tc.want {
			t.Errorf("exec %s@%s: ALPHA_OPTIONS = %q, want %q", tc.spec.Name, tc.spec.Version, got, tc.want)
		}
	}
}

// use keeps the attributes of the entry it writes, so its hooks get those, and not
// the ones of another scope.
func TestUsePassesTheOptionsOfTheEntryItWrites(t *testing.T) {
	for _, tc := range []struct{ scope, want string }{
		{"-g", "PreUse mirror:m\nEnvKeys mirror:m\n"},
		{"-p", "PreUse flavor:zts\nEnvKeys flavor:zts\n"},
		{"-s", "PreUse \nEnvKeys \n"},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			f := withEnvOptions(t, newCLIFixture(t, false))
			f.writeUserConfig(t, "diagnostics:\n  onUse: false\n")
			f.writeTools(t, f.userHome, `alpha = { version = "1.0.0", mirror = "m" }`)
			f.writeTools(t, f.work, `alpha = { version = "1.0.0", flavor = "zts", unlink = true }`)
			f.run(t, "use", tc.scope, "alpha@2.0.0").mustSucceed(t, "use")
			// On Windows, -g also runs EnvKeys for the version it replaces.
			got := strings.Join(slices.Compact(strings.SplitAfter(f.hooksRun(t), "\n")), "")
			if got != tc.want {
				t.Errorf("hooks:\n%swant:\n%s", got, tc.want)
			}
		})
	}
}

// The version that takes over from an uninstalled global one takes its entry, and
// the attributes with it.
func TestUninstallPassesTheGlobalOptionsToTheNextVersion(t *testing.T) {
	f := withEnvOptions(t, newCLIFixture(t, false))
	f.writeTools(t, f.userHome, `alpha = { version = "2.0.0", mirror = "m" }`)
	f.run(t, "uninstall", "alpha@2.0.0").mustSucceed(t, "uninstall")
	if got := f.hooksRun(t); !strings.Contains(got, "PreUse mirror:m\nEnvKeys mirror:m\n") || strings.Contains(got, "nil") {
		t.Errorf("hooks:\n%s", got)
	}
}

// doctor and info ask the plugin about an installed version: with the options of the
// entry for the version in effect, and else with those it was installed with.
func TestDoctorAndInfoPassToolOptions(t *testing.T) {
	f := withEnvOptions(t, newCLIFixtureWithoutRegistryGuard(t, false))
	for _, version := range []string{"1.0.0", "2.0.0"} {
		dir := filepath.Join(f.shared, "cache", "alpha", "v-"+version)
		must(t, os.Rename(filepath.Join(dir, "alpha-"+version, "bin"), filepath.Join(dir, "alpha-"+version, "zts")))
		data, err := json.Marshal(sdk.Receipt{Schema: 1, SDK: "alpha", Version: version, Origin: sdk.OriginInstalled, Options: map[string]string{"flavor": "zts"}})
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, ".vfox-receipt.json"), data, 0644))
	}
	info := func(version string) string {
		var data versionJSON
		must(t, json.Unmarshal([]byte(f.run(t, "info", "--json", "alpha@"+version).mustSucceed(t, "info").stdout), &data))
		return data.Env.Variables["ALPHA_OPTIONS"]
	}

	f.writeTools(t, f.work, `alpha = { version = "1.0.0", flavor = "zts", jobs = 4 }`)
	if out := f.run(t, "doctor").stdout; strings.Contains(out, "sdk.payload-empty") {
		t.Errorf("doctor looked in the wrong directory:\n%s", out)
	}
	if got := info("1.0.0"); got != "<flavor:zts,jobs:4>" {
		t.Errorf("info of the version in effect: %q", got)
	}
	if got := info("2.0.0"); got != "<flavor:zts>" {
		t.Errorf("info of another version: %q", got)
	}

	// What the shell gets does not have the commands, whatever was installed.
	f.writeTools(t, f.work, `alpha = "1.0.0"`)
	out := f.run(t, "doctor").stdout
	mustContain(t, "doctor", out, "sdk.payload-empty  alpha@1.0.0")
	if strings.Contains(out, "alpha@2.0.0") {
		t.Errorf("doctor reports the version that is fine:\n%s", out)
	}
}

// Scripts and editors call `info --json` to read, so it must not make a .vfox.toml
// from a .tool-versions.
func TestInfoLeavesTheVersionFilesAlone(t *testing.T) {
	f := withEnvOptions(t, newCLIFixtureWithoutRegistryGuard(t, false))
	for _, dir := range []string{f.work, f.userHome} {
		must(t, os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))
	}
	f.run(t, "info", "--json", "alpha@1.0.0").mustSucceed(t, "info")
	for _, dir := range []string{f.work, f.userHome} {
		if path := filepath.Join(dir, ".vfox.toml"); exists(path) {
			t.Errorf("info created %s", path)
		}
	}
}

// A legacy version file has no options, but it decides which version is in effect, so
// the entry of a lower scope does not count, for info as for env.
func TestLegacyVersionFileHasNoToolOptions(t *testing.T) {
	for _, tc := range []struct{ legacy, want string }{
		{"1.0.0", "<>"},
		{"2.0.0", "<mirror:receipt>"}, // 1.0.0 is not in effect
	} {
		t.Run(tc.legacy, func(t *testing.T) {
			f := withEnvOptions(t, newCLIFixtureWithoutRegistryGuard(t, false))
			f.writePlugin(t, "alpha", envOptionsPlugin+`
PLUGIN.legacyFilenames = {".alpharc"}
function PLUGIN:ParseLegacyFile(ctx)
    local file = assert(io.open(ctx.filepath))
    local version = file:read("*l")
    file:close()
    return {version = version}
end
`)
			must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("alpha true\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".alpharc"), []byte(tc.legacy+"\n"), 0644))
			f.writeTools(t, f.userHome, `alpha = { version = "1.0.0", flavor = "zts" }`)
			data, err := json.Marshal(sdk.Receipt{Schema: 1, SDK: "alpha", Version: "1.0.0", Origin: sdk.OriginInstalled, Options: map[string]string{"mirror": "receipt"}})
			must(t, err)
			must(t, os.WriteFile(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", ".vfox-receipt.json"), data, 0644))

			mustContain(t, "env", f.run(t, "env", "-s", "bash").stdout, "<>")
			var info versionJSON
			must(t, json.Unmarshal([]byte(f.run(t, "info", "--json", "alpha@1.0.0").mustSucceed(t, "info").stdout), &info))
			if got := info.Env.Variables["ALPHA_OPTIONS"]; got != tc.want {
				t.Errorf("info: ALPHA_OPTIONS = %q, want %q", got, tc.want)
			}
			f.hooksRun(t)
			f.run(t, "doctor", "alpha@1.0.0")
			if got, want := f.hooksRun(t), "EnvKeys "+strings.Trim(tc.want, "<>")+"\n"; !strings.Contains(got, want) || strings.Contains(got, "zts") {
				t.Errorf("doctor hooks:\n%swant:\n%s", got, want)
			}
			if path := filepath.Join(f.work, ".vfox.toml"); exists(path) {
				t.Errorf("created %s", path)
			}
		})
	}
}
