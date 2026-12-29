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
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// newLegacyCurrentFixture adds the legacy plugin, with its legacy file switched
// on, and sets the global version of it.
func newLegacyCurrentFixture(t *testing.T, global string) *cliFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.writePlugin(t, "legacy", legacyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nlegacy = \""+global+"\"\n"), 0644))
	return f
}

func stringPointer(s string) *string { return &s }

// currentJSON runs `vfox current [<sdk>] --json` and returns its entries by SDK
// name, with the exit status.
func currentJSON(t *testing.T, f *cliFixture, args ...string) (map[string]currentVersion, int) {
	t.Helper()
	r := f.run(t, append(append([]string{"current"}, args...), "--json")...)
	var data struct {
		SDKs []currentVersion `json:"sdks"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &data); err != nil || data.SDKs == nil {
		t.Fatalf("current %v --json = %q (%v), want an sdks list\nstderr: %s", args, r.stdout, err, r.stderr)
	}
	entries := map[string]currentVersion{}
	for _, entry := range data.SDKs {
		entries[entry.SDK] = entry
	}
	return entries, r.code
}

func mustReport(t *testing.T, what string, got currentVersion, want currentVersion) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Errorf("%s: %s, want %s", what, gotJSON, wantJSON)
	}
}

func TestCurrentLoadsEachLegacyPluginOnce(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	f.writePlugin(t, "legacy", legacyPlugin+`
local file = assert(io.open("loads", "a"))
file:write("x")
file:close()
`)
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0"), 0644))
	f.installOnDisk(t, "legacy", "1.0.0", "legacytool")

	all, code := currentJSON(t, f)
	if code != 0 {
		t.Fatalf("current exited with %d", code)
	}
	mustReport(t, "current", all["legacy"], currentVersion{
		SDK: "legacy", Required: stringPointer("1.0.0"), Scope: stringPointer("project"), Source: stringPointer(filepath.Join(f.work, ".legacy-version")),
		Installed: true, Active: stringPointer("1.0.0"),
	})
	if got := readFile(t, filepath.Join(f.work, "loads")); got != "x" {
		t.Fatalf("legacy plugin initialized %d times, want once", len(got))
	}
}

func TestCurrentLoadsOnlyTheRequestedLegacyPlugin(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "plain", "1.0.0", "plaintool")
	f.writePlugin(t, "plain", plainPlugin+`
PLUGIN.legacyFilenames = {".plain-version"}
function PLUGIN:ParseLegacyFile(ctx) return {version="1.0.0"} end
`)
	must(t, os.WriteFile(filepath.Join(f.work, ".plain-version"), []byte("1.0.0"), 0644))
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\nplain true\n"), 0644))

	// Record plugin initialization even when there is no legacy file to parse.
	marker := filepath.Join(f.work, "legacy-loaded")
	f.writePlugin(t, "legacy", legacyPlugin+`assert(io.open("legacy-loaded", "w")):close()`)

	// LookupSdk lowercases the dotted capital I to i. EqualFold would miss it.
	entries, code := currentJSON(t, f, "plaİn")
	if code != 0 || len(entries) != 1 {
		t.Fatalf("current plaİn returned %v, exit %d", entries, code)
	}
	mustReport(t, "current plaİn", entries["plain"], currentVersion{
		SDK: "plain", Required: stringPointer("1.0.0"), Scope: stringPointer("project"), Source: stringPointer(filepath.Join(f.work, ".plain-version")),
		Installed: true, Active: stringPointer("1.0.0"),
	})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unrelated plugin should not have loaded: stat error = %v", err)
	}

	all, code := currentJSON(t, f)
	if _, ok := all["legacy"]; !ok || code != 0 {
		t.Fatalf("current returned %v, exit %d", all, code)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("current should still load legacy: %v", err)
	}
}

// A legacy version file that asks for an installed version wins over the global
// version, in the text, in the JSON and in env, which all read it the same way.
func TestCurrentFollowsAnInstalledLegacyVersion(t *testing.T) {
	f := newLegacyCurrentFixture(t, "2.0.0")
	f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	legacy := f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))

	out := colorSequence.ReplaceAllString(f.run(t, "current", "legacy").mustSucceed(t, "current legacy").output(), "")
	mustContain(t, "current legacy", out, "-> 1.0.0")
	out = colorSequence.ReplaceAllString(f.run(t, "current").mustSucceed(t, "current").output(), "")
	mustContain(t, "current", out, "legacy -> 1.0.0")

	entries, code := currentJSON(t, f, "legacy")
	if code != 0 {
		t.Errorf("current legacy --json exited with %d, want 0", code)
	}
	mustReport(t, "current legacy --json", entries["legacy"], currentVersion{
		SDK: "legacy", Required: stringPointer("1.0.0"), Scope: stringPointer("project"), Source: stringPointer(filepath.Join(f.work, ".legacy-version")), Installed: true, Active: stringPointer("1.0.0"),
	})
	mustContain(t, "env --json", f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout,
		mustJSONString(t, filepath.Join(legacy, "bin")))
}

// A legacy version file that asks for a version that is not installed makes the
// SDK not current, with the reason, while env falls back to the global version.
func TestCurrentNamesALegacyVersionThatIsNotInstalled(t *testing.T) {
	f := newLegacyCurrentFixture(t, "2.0.0")
	f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))

	out := colorSequence.ReplaceAllString(f.run(t, "current").mustSucceed(t, "current").output(), "")
	mustContain(t, "current", out, "legacy -> N/A (3.0.0 in project scope, not installed)")
	out = f.run(t, "current", "legacy").mustFail(t, "current legacy").output()
	mustContain(t, "current legacy", out, "no current version of legacy (3.0.0 in project scope, not installed)")

	entries, code := currentJSON(t, f, "legacy")
	if code != 1 {
		t.Errorf("current legacy --json exited with %d, want 1: the required version is not installed", code)
	}
	want := currentVersion{
		SDK: "legacy", Required: stringPointer("3.0.0"), Scope: stringPointer("project"), Source: stringPointer(filepath.Join(f.work, ".legacy-version")), Installed: false, Active: stringPointer("2.0.0"),
	}
	mustReport(t, "current legacy --json", entries["legacy"], want)

	entries, code = currentJSON(t, f)
	if code != 0 {
		t.Errorf("current --json exited with %d, want 0: listing every SDK does not fail", code)
	}
	mustReport(t, "current --json", entries["legacy"], want)
}

// A version is installed only under its own name: "1" is not 1.0.0, for current
// as for env, which puts no path of the SDK on PATH for it.
func TestCurrentDoesNotTakeAPrefixForAnInstalledVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1\"\n"), 0644))

	out := f.run(t, "current", "alpha").mustFail(t, "current alpha").output()
	mustContain(t, "current alpha", out, "no current version of alpha (1 in project scope, not installed)")
	entries, code := currentJSON(t, f, "alpha")
	if code != 1 {
		t.Errorf("current alpha --json exited with %d, want 1", code)
	}
	mustReport(t, "current alpha --json", entries["alpha"], currentVersion{
		SDK: "alpha", Required: stringPointer("1"), Scope: stringPointer("project"), Source: stringPointer(filepath.Join(f.work, ".vfox.toml")), Installed: false,
	})
	mustNotContain(t, "env --json", f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout, `"alpha"`)
}

// currentText is the output of `vfox current`, without colors.
func currentText(t *testing.T, f *cliFixture, args ...string) string {
	t.Helper()
	r := f.run(t, append([]string{"current"}, args...)...)
	return colorSequence.ReplaceAllString(r.output(), "")
}

// --long and --json name the file the version comes from. Without --long the text
// does not.
func TestCurrentNamesTheFileOfTheVersion(t *testing.T) {
	session := func(f *cliFixture) string { return filepath.Join(f.userHome, "tmp", "test-session") }
	for name, test := range map[string]struct {
		dir     func(f *cliFixture) string
		file    string
		content string
		sdk     string
		scope   string
	}{
		".vfox.toml": {func(f *cliFixture) string { return f.work }, ".vfox.toml", "[tools]\nalpha = \"1.0.0\"\n", "alpha", "project"},
		"vfox.toml":  {func(f *cliFixture) string { return f.work }, "vfox.toml", "[tools]\nalpha = \"1.0.0\"\n", "alpha", "project"},
		"global":     {func(f *cliFixture) string { return f.userHome }, ".vfox.toml", "[tools]\nalpha = \"1.0.0\"\n", "alpha", "global"},
		"session":    {session, ".vfox.toml", "[tools]\nalpha = \"1.0.0\"\n", "alpha", "session"},
		"legacy":     {func(f *cliFixture) string { return f.work }, ".legacy-version", "1.0.0\n", "legacy", "project"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.writePlugin(t, "legacy", legacyPlugin)
			must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
			source := filepath.Join(test.dir(f), test.file)
			must(t, os.MkdirAll(filepath.Dir(source), 0755))
			must(t, os.WriteFile(source, []byte(test.content), 0644))

			missing := fmt.Sprintf("(1.0.0 in %s scope, not installed", test.scope)
			mustContain(t, "current --long", currentText(t, f, "--long"), fmt.Sprintf("%s -> N/A %s, %s)", test.sdk, missing, source))
			mustContain(t, "current --long <sdk>", currentText(t, f, "--long", test.sdk), fmt.Sprintf("no current version of %s %s, %s)", test.sdk, missing, source))
			mustContain(t, "current", currentText(t, f), fmt.Sprintf("%s -> N/A %s)", test.sdk, missing))
			mustContain(t, "current <sdk>", currentText(t, f, test.sdk), missing+")")

			f.installOnDisk(t, test.sdk, "1.0.0", test.sdk+"tool")
			mustContain(t, "current --long", currentText(t, f, "--long"),
				fmt.Sprintf("%s -> 1.0.0 (%s, %s)\n", test.sdk, test.scope, source), "plain -> N/A \n")
			mustContain(t, "current --long <sdk>", currentText(t, f, "--long", test.sdk), fmt.Sprintf("-> 1.0.0 (%s, %s)\n", test.scope, source))
			mustContain(t, "current", currentText(t, f), test.sdk+" -> 1.0.0\n")
			mustContain(t, "current <sdk>", currentText(t, f, test.sdk), "-> 1.0.0\n")

			entries, _ := currentJSON(t, f)
			mustReport(t, "current --json", entries[test.sdk], currentVersion{
				SDK: test.sdk, Required: stringPointer("1.0.0"), Scope: stringPointer(test.scope), Source: stringPointer(source),
				Installed: true, Active: stringPointer("1.0.0"),
			})
			mustReport(t, "current --json", entries["plain"], currentVersion{SDK: "plain"})
		})
	}
}

// A .tool-versions is the source as long as it is the file that was read: once
// when it is migrated to .vfox.toml, and always when that cannot be written.
func TestCurrentNamesTheToolVersionsThatWasRead(t *testing.T) {
	source := func(t *testing.T, f *cliFixture) string {
		t.Helper()
		entries, _ := currentJSON(t, f, "alpha")
		if entries["alpha"].Source == nil {
			t.Fatalf("alpha = %+v, want a source", entries["alpha"])
		}
		return *entries["alpha"].Source
	}
	t.Run("migrated", func(t *testing.T) {
		f := newCLIFixture(t, false)
		must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))
		for _, want := range []string{".tool-versions", ".vfox.toml"} {
			if got := source(t, f); got != filepath.Join(f.work, want) {
				t.Errorf("source = %q, want the %s of the project", got, want)
			}
		}
	})
	t.Run("read-only directory", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
		}
		f := newCLIFixture(t, false)
		must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))
		must(t, os.Chmod(f.work, 0555))
		t.Cleanup(func() { _ = os.Chmod(f.work, 0755) })
		for range 2 {
			if got := source(t, f); got != filepath.Join(f.work, ".tool-versions") {
				t.Errorf("source = %q, want the .tool-versions of the project", got)
			}
		}
	})
}

// Every key is there, null when there is nothing to report, and an empty list
// when no SDK is added.
func TestCurrentJSONSchema(t *testing.T) {
	f := newCLIFixture(t, false)
	r := f.run(t, "current", "--json").mustSucceed(t, "current --json")
	var data map[string][]map[string]any
	must(t, json.Unmarshal([]byte(r.stdout), &data))
	want := map[string]any{"sdk": "alpha", "required": nil, "scope": nil, "source": nil, "installed": false, "active": nil}
	found := false
	for _, entry := range data["sdks"] {
		if entry["sdk"] == "alpha" {
			found = true
			if !reflect.DeepEqual(entry, want) {
				t.Errorf("alpha, which nothing configures: %v, want %v", entry, want)
			}
		}
	}
	if !found {
		t.Errorf("current --json = %s, want an entry for every added SDK", r.stdout)
	}
	out := f.run(t, "current", "alpha").mustFail(t, "current alpha").output()
	mustContain(t, "current alpha", out, "no current version of alpha")
	mustNotContain(t, "current alpha", out, "not installed")

	must(t, os.RemoveAll(filepath.Join(f.shared, "plugin")))
	r = f.run(t, "current", "--json").mustSucceed(t, "current --json without SDKs")
	var empty map[string]any
	must(t, json.Unmarshal([]byte(r.stdout), &empty))
	if !reflect.DeepEqual(empty, map[string]any{"sdks": []any{}}) {
		t.Errorf("current --json without SDKs = %s, want {\"sdks\": []}", r.stdout)
	}
}

// mustJSONString is how a path appears inside a JSON document.
func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	data, err := json.Marshal(s)
	must(t, err)
	return string(data)
}

// Version files that cannot be read configure nothing, as before: the listing
// still shows every SDK and exits with 0.
func TestCurrentTreatsUnreadableVersionFilesAsNoConfiguration(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha =\n"), 0644))

	out := colorSequence.ReplaceAllString(f.run(t, "current").mustSucceed(t, "current").output(), "")
	mustContain(t, "current", out, "alpha -> N/A", "plain -> N/A")
	mustNotContain(t, "current", out, "not installed")
	out = f.run(t, "current", "alpha").mustFail(t, "current alpha").output()
	mustContain(t, "current alpha", out, "no current version of alpha")
	mustNotContain(t, "current alpha", out, "not installed", ".vfox.toml")

	entries, code := currentJSON(t, f)
	if code != 0 {
		t.Errorf("current --json exited with %d, want 0", code)
	}
	mustReport(t, "current --json", entries["alpha"], currentVersion{SDK: "alpha"})
	if _, code = currentJSON(t, f, "alpha"); code != 1 {
		t.Errorf("current alpha --json exited with %d, want 1", code)
	}
}

// An empty version configures nothing: it is not named as a version that is not
// installed.
func TestCurrentTreatsAnEmptyVersionAsNotConfigured(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"\"\n"), 0644))

	out := colorSequence.ReplaceAllString(f.run(t, "current").mustSucceed(t, "current").output(), "")
	mustContain(t, "current", out, "alpha -> N/A")
	mustNotContain(t, "current", out, "not installed")
	out = f.run(t, "current", "alpha").mustFail(t, "current alpha").output()
	mustContain(t, "current alpha", out, "no current version of alpha")
	mustNotContain(t, "current alpha", out, "not installed")

	entries, _ := currentJSON(t, f, "alpha")
	mustReport(t, "current alpha --json", entries["alpha"], currentVersion{SDK: "alpha"})
}

// A blank version in a higher scope configures nothing, so the version below it
// is the one asked for, as env sees it too.
func TestCurrentSkipsABlankVersionForTheOneBelow(t *testing.T) {
	for name, blank := range map[string]string{"empty": `""`, "whitespace": `" "`} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			alpha := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = "+blank+"\n"), 0644))

			out := colorSequence.ReplaceAllString(f.run(t, "current").mustSucceed(t, "current").output(), "")
			mustContain(t, "current", out, "alpha -> 1.0.0")
			out = colorSequence.ReplaceAllString(f.run(t, "current", "alpha").mustSucceed(t, "current alpha").output(), "")
			mustContain(t, "current alpha", out, "-> 1.0.0")

			entries, code := currentJSON(t, f, "alpha")
			if code != 0 {
				t.Errorf("current alpha --json exited with %d, want 0", code)
			}
			mustReport(t, "current alpha --json", entries["alpha"], currentVersion{
				SDK: "alpha", Required: stringPointer("1.0.0"), Scope: stringPointer("global"), Source: stringPointer(filepath.Join(f.userHome, ".vfox.toml")), Installed: true, Active: stringPointer("1.0.0"),
			})
			mustContain(t, "env --json", f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout,
				mustJSONString(t, filepath.Join(alpha, "bin")))
		})
	}
}

// With a shared VFOX_HOME the plugin can come from another user, and then this
// user's .legacy_filenames does not name it.
func TestLegacyFilesWorkForAPluginAnotherUserAdded(t *testing.T) {
	for layout, files := range map[string]map[string]string{
		"main.lua": {"main.lua": legacyPlugin},
		"metadata.lua and hooks": {
			"metadata.lua":          `PLUGIN = {name="legacy", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".legacy-version"}}`,
			"hooks/available.lua":   `function PLUGIN:Available(ctx) return {{version="1.0.0"}} end`,
			"hooks/pre_install.lua": `function PLUGIN:PreInstall(ctx) return {version=ctx.version} end`,
			"hooks/env_keys.lua":    `function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end`,
			"hooks/parse_legacy_file.lua": `function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local version = f:read("*l")
  f:close()
  return {version=version}
end`,
		},
	} {
		t.Run(layout, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, true)
			source := filepath.Join(f.root, "legacy.zip")
			writePluginZip(t, source, files)
			other := *f
			other.root = filepath.Join(f.root, "other")
			other.userHome = filepath.Join(other.root, ".vfox")
			must(t, os.MkdirAll(other.userHome, 0755))
			other.run(t, "add", "--source", source, "legacy").mustSucceed(t, "add as the other user")

			f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
			legacy := f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nlegacy = \"1.0.0\"\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("2.0.0\n"), 0644))

			for _, user := range []*cliFixture{f, &other} {
				for _, args := range [][]string{nil, {"legacy"}} {
					entries, code := currentJSON(t, user, args...)
					if code != 0 {
						t.Fatalf("current %v exited with %d", args, code)
					}
					mustReport(t, fmt.Sprintf("current %v", args), entries["legacy"], currentVersion{
						SDK: "legacy", Required: stringPointer("2.0.0"), Scope: stringPointer("project"), Source: stringPointer(filepath.Join(f.work, ".legacy-version")),
						Installed: true, Active: stringPointer("2.0.0"),
					})
				}
				mustContain(t, "env --json", user.run(t, "env", "--json").mustSucceed(t, "env --json").stdout,
					mustJSONString(t, filepath.Join(legacy, "bin")))
			}
		})
	}
}

// Looking for the plugins of other users must not run one that has no legacy
// files, nor take the old copy of a replaced plugin for an SDK of its own.
func TestLegacyFilesAskOnlyThePluginsThatHaveThem(t *testing.T) {
	quiet := strings.Replace(legacyPlugin, `, legacyFilenames={".legacy-version"}`, "", 1)
	newFixture := func(t *testing.T) *cliFixture {
		f := newCLIFixtureWithoutRegistryGuard(t, true)
		f.writePlugin(t, "legacy", legacyPlugin)
		f.writePlugin(t, "legacy-bak", legacyPlugin)
		f.writePlugin(t, "talkative", "print(\"noise: loading\")\n"+quiet)
		must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("2.0.0\n"), 0644))
		return f
	}

	t.Run("separate VFOX_HOME", func(t *testing.T) {
		f := newFixture(t)
		mustNotContain(t, "env stderr", f.run(t, "env", "-s", "bash").mustSucceed(t, "env").stderr, "noise:")
		entries, _ := currentJSON(t, f)
		mustReport(t, "current", entries["legacy"], currentVersion{
			SDK: "legacy", Required: stringPointer("2.0.0"), Scope: stringPointer("project"), Source: stringPointer(filepath.Join(f.work, ".legacy-version")),
		})
		mustReport(t, "current", entries["legacy-bak"], currentVersion{SDK: "legacy-bak"})
	})

	t.Run("VFOX_HOME is another spelling of the user root", func(t *testing.T) {
		f := newFixture(t)
		must(t, os.RemoveAll(f.userHome))
		if err := os.Symlink(f.shared, f.userHome); err != nil {
			t.Skipf("cannot make a symlink: %v", err)
		}
		entries, _ := currentJSON(t, f)
		mustReport(t, "current", entries["legacy"], currentVersion{SDK: "legacy"})
	})
}

// BenchmarkCurrent measures a fresh command and SDK manager on a warm filesystem.
// All plugins register legacy filenames, but the project selects just one tool.
func BenchmarkCurrent(b *testing.B) {
	for _, count := range []int{1, 16, 32, 64} {
		b.Run(fmt.Sprintf("plugins=%d", count), func(b *testing.B) {
			f := newEmptyCLIFixture(b, false)
			var record strings.Builder
			for i := 0; i < count; i++ {
				name := fmt.Sprintf("tool%d", i)
				f.writePlugin(b, name, strings.Replace(legacyPlugin, `name="legacy"`, `name="`+name+`"`, 1))
				fmt.Fprintf(&record, "%s true\n", name)
			}
			must(b, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte(record.String()), 0644))
			must(b, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\ntool0 = \"1.0.0\"\n"), 0644))
			must(b, os.MkdirAll(filepath.Join(f.shared, "cache", "tool0", "v-1.0.0", "tool0-1.0.0"), 0755))
			f.enter(b)
			for _, query := range []struct {
				name string
				args []string
			}{
				{"named", []string{"vfox", "current", "tool0", "--json"}},
				{"all", []string{"vfox", "current", "--json"}},
			} {
				b.Run(query.name, func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						app := newTestApp()
						useStreams(app, io.Discard, io.Discard)
						if err := app.Run(context.Background(), query.args); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
