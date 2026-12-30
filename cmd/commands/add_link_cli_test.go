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
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// newCheckout writes the plugin called name to a directory outside the vfox home.
func newCheckout(t *testing.T, f *cliFixture, name string) string {
	t.Helper()
	dir := filepath.Join(f.root, "vfox-gamma")
	must(t, os.MkdirAll(dir, 0755))
	must(t, os.WriteFile(filepath.Join(dir, "main.lua"), []byte(strings.Replace(alphaPlugin, `name="alpha"`, `name="`+name+`"`, 1)), 0644))
	return dir
}

func mustHaveNoPlugin(t *testing.T, f *cliFixture, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(f.shared, "plugin", name)); !os.IsNotExist(err) {
		t.Errorf("plugin %s: %v, want nothing there", name, err)
	}
}

func TestAddLinkNamesThePlugin(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"from PLUGIN.name", nil, "gamma"},
		{"from the argument", []string{"Delta"}, "delta"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			checkout := newCheckout(t, f, "Gamma")
			relative, err := filepath.Rel(f.work, checkout)
			must(t, err)

			out := f.run(t, append([]string{"add", "--link", relative}, tc.args...)...).mustSucceed(t, "add --link").output()
			resolved, err := filepath.EvalSymlinks(checkout)
			must(t, err)
			mustContain(t, "add --link", out, "Linked ", tc.want, " plugin to "+resolved)

			link := filepath.Join(f.shared, "plugin", tc.want)
			if !env.IsDirSymlink(link) {
				t.Fatalf("%s is not a link", link)
			}
			entries, err := os.ReadDir(filepath.Dir(link))
			must(t, err)
			if !slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == tc.want }) {
				t.Errorf("plugin directory holds %v, want %s in lower case", entries, tc.want)
			}
			mustContain(t, "info", f.run(t, "info", tc.want).mustSucceed(t, "info").output(), "0.0.1")
		})
	}
}

// The shell and the system take the ".." from where the symlink leads.
func TestAddLinkFromADirectoryBehindASymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows takes the .. from the path as text")
	}
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	project := filepath.Join(f.root, "real", "sub", "project")
	must(t, os.MkdirAll(project, 0755))
	must(t, os.Mkdir(filepath.Join(f.root, "other"), 0755))
	checkout := newCheckout(t, f, "gamma")
	want := filepath.Join(f.root, "real", "sub", "vfox-gamma")
	must(t, os.Rename(checkout, want))
	decoy := newCheckout(t, f, "decoy")
	must(t, os.Rename(decoy, filepath.Join(f.root, "other", "vfox-gamma")))
	f.work = filepath.Join(f.root, "other", "project")
	must(t, os.Symlink(project, f.work))
	f.env["PWD"] = f.work

	f.run(t, "add", "--link", filepath.Join("..", "vfox-gamma")).mustSucceed(t, "add --link")
	got, err := filepath.EvalSymlinks(filepath.Join(f.shared, "plugin", "gamma"))
	must(t, err)
	want, err = filepath.EvalSymlinks(want)
	must(t, err)
	if got != want {
		t.Errorf("the link leads to %s, want %s", got, want)
	}
}

func TestAddLinkRefusesANetworkLocationOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only a junction cannot lead to a network location")
	}
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	checkout := newCheckout(t, f, "gamma")
	volume := filepath.VolumeName(checkout)
	share := `\\localhost\` + strings.TrimSuffix(volume, ":") + "$" + strings.TrimPrefix(checkout, volume)
	if _, err := os.Stat(share); err != nil {
		t.Skipf("no administrative share: %v", err)
	}

	mustContain(t, "add --link", f.run(t, "add", "--link", share).mustFail(t, "add --link").output(), "cannot link", "network drive or share")
	mustHaveNoPlugin(t, f, "gamma")
	mustContain(t, "checkout", readFile(t, filepath.Join(checkout, "main.lua")), "gamma")
}

func TestAddLinkAppliesEditsAndCachesNothing(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	checkout := newCheckout(t, f, "gamma")
	f.run(t, "add", "--link", checkout).mustSucceed(t, "add --link")
	mustContain(t, "search", f.run(t, "search", "gamma", "--json").mustSucceed(t, "search").stdout, "1.0.0")

	main := filepath.Join(checkout, "main.lua")
	must(t, os.WriteFile(main, []byte(strings.Replace(readFile(t, main), `version="1.0.0"`, `version="2.0.0"`, 1)), 0644))
	mustContain(t, "search after an edit", f.run(t, "search", "gamma", "--json").mustSucceed(t, "search").stdout, "2.0.0")

	entries, err := os.ReadDir(checkout)
	must(t, err)
	if len(entries) != 1 {
		t.Errorf("checkout holds %v, want main.lua only", entries)
	}
}

func TestAddLinkReadsLegacyFilesDeclaredLater(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writeUserConfig(t, "legacyVersionFile:\n  enable: true\n")
	checkout := newCheckout(t, f, "gamma")
	f.run(t, "add", "--link", checkout).mustSucceed(t, "add --link")
	f.installOnDisk(t, "gamma", "1.0.0", "gammatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".gamma-version"), []byte("1.0.0"), 0644))

	main := filepath.Join(checkout, "main.lua")
	must(t, os.WriteFile(main, []byte(readFile(t, main)+`
PLUGIN.legacyFilenames = {".gamma-version"}
function PLUGIN:ParseLegacyFile(ctx) return {version="1.0.0"} end
`), 0644))
	mustContain(t, "current", f.run(t, "current", "gamma").mustSucceed(t, "current").stdout, "1.0.0")

	must(t, os.WriteFile(main, []byte(strings.Replace(readFile(t, main), `{".gamma-version"}`, `{}`, 1)), 0644))
	f.run(t, "remove", "-y", "gamma").mustSucceed(t, "remove")
	mustNotContain(t, ".legacy_filenames", readFile(t, filepath.Join(f.userHome, ".legacy_filenames")), "gamma")
}

func TestAddLinkRefusesAnAddedPlugin(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	checkout := newCheckout(t, f, "gamma")

	out := f.run(t, "add", "--link", checkout, "Alpha").mustFail(t, "add --link").output()
	mustContain(t, "add --link", out, "plugin named alpha already exists", "vfox remove alpha")
	if env.IsDirSymlink(filepath.Join(f.shared, "plugin", "alpha")) {
		t.Error("add --link replaced the added plugin")
	}

	f.run(t, "add", "--link", checkout).mustSucceed(t, "add --link")
	out = f.run(t, "add", "--link", checkout).mustFail(t, "add --link again").output()
	mustContain(t, "add --link again", out, "plugin named gamma already exists", "vfox remove gamma")
}

func TestAddLinkUsageErrors(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	checkout := newCheckout(t, f, "gamma")
	for _, args := range [][]string{
		{"--link", checkout, "--source", "gamma.zip"},
		{"--link", checkout, "--alias", "gamma"},
		{"--link", checkout, "--replace"},
		{"--link", checkout, "gamma", "delta"},
		{"--link", ""},
	} {
		out := f.run(t, append([]string{"add"}, args...)...).mustFail(t, strings.Join(args, " ")).output()
		mustContain(t, strings.Join(args, " "), out, "vfox add --link <dir> [<name>]")
		mustHaveNoPlugin(t, f, "gamma")
	}
	f.run(t, "add", "--link", checkout, "../gamma").mustFail(t, "invalid name")
}

func TestAddLinkCreatesNothingForAnUnusablePlugin(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"no plugin", "", "plugin not found"},
		{"does not load", "PLUGIN = {", "main.lua"},
		{"required hook missing", strings.Replace(alphaPlugin, "PLUGIN:EnvKeys", "PLUGIN:Other", 1), "EnvKeys"},
		{"needs a newer vfox", strings.NewReplacer(`"alpha"`, `"gamma"`, `minRuntimeVersion="0.0.0"`, `minRuntimeVersion="999.0.0"`).Replace(alphaPlugin), "999.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEmptyCLIFixture(t, false)
			checkout := filepath.Join(f.root, "checkout")
			must(t, os.Mkdir(checkout, 0755))
			if tc.source != "" {
				must(t, os.WriteFile(filepath.Join(checkout, "main.lua"), []byte(tc.source), 0644))
			}
			mustContain(t, "add --link", f.run(t, "add", "--link", checkout, "gamma").mustFail(t, "add --link").output(), tc.want)
			mustHaveNoPlugin(t, f, "gamma")
		})
	}
}

func TestALinkInAnotherCaseWhoseCheckoutIsGoneIsAdded(t *testing.T) {
	f := newCLIFixture(t, false)
	checkout := newCheckout(t, f, "gamma")
	link := filepath.Join(f.shared, "plugin", "Gamma")
	gone := filepath.Join(f.root, "gone")
	must(t, os.Mkdir(gone, 0755))
	linkDirectory(t, gone, link)
	must(t, os.Remove(gone))

	mustContain(t, "add --link", f.run(t, "add", "--link", checkout).mustFail(t, "add --link").output(), "already exists")
	f.run(t, "remove", "-y", "gamma").mustSucceed(t, "remove")
	mustHaveNoPlugin(t, f, "Gamma")
}

func TestAddLinkTakesTheLinkBackWhenItCannotRecordThePlugin(t *testing.T) {
	f := newEmptyCLIFixture(t, false)
	checkout := newCheckout(t, f, "gamma")
	must(t, os.Mkdir(filepath.Join(f.userHome, ".legacy_filenames"), 0755))

	mustContain(t, "add --link", f.run(t, "add", "--link", checkout).mustFail(t, "add --link").output(), ".legacy_filenames")
	mustHaveNoPlugin(t, f, "gamma")
	mustContain(t, "checkout", readFile(t, filepath.Join(checkout, "main.lua")), "gamma")
}

func TestRemoveLeavesTheCheckoutOfALinkedPlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	checkout := newCheckout(t, f, "gamma")
	must(t, os.Mkdir(filepath.Join(checkout, "lib"), 0755))
	must(t, os.WriteFile(filepath.Join(checkout, "lib", "util.lua"), []byte("return {}\n"), 0644))
	before := readFile(t, filepath.Join(checkout, "main.lua"))
	f.run(t, "add", "--link", checkout).mustSucceed(t, "add --link")
	f.installOnDisk(t, "gamma", "1.0.0", "gammatool")

	f.run(t, "remove", "-y", "gamma").mustSucceed(t, "remove")

	mustHaveNoPlugin(t, f, "gamma")
	if _, err := os.Stat(filepath.Join(f.shared, "cache", "gamma")); !os.IsNotExist(err) {
		t.Errorf("installed SDKs: %v, want them removed", err)
	}
	if after := readFile(t, filepath.Join(checkout, "main.lua")); after != before {
		t.Errorf("main.lua = %q, want it unchanged", after)
	}
	mustContain(t, "lib/util.lua", readFile(t, filepath.Join(checkout, "lib", "util.lua")), "return {}")
}

func TestLinkedPluginWhoseCheckoutIsGone(t *testing.T) {
	f := newCLIFixture(t, false)
	checkout := newCheckout(t, f, "gamma")
	f.run(t, "add", "--link", checkout).mustSucceed(t, "add --link")
	link := filepath.Join(f.shared, "plugin", "gamma")
	target, err := env.ReadDirSymlink(link)
	must(t, err)
	moved := checkout + "-moved"
	must(t, os.Rename(checkout, moved))

	report := []string{"plugin.load-failed", "The gamma plugin does not load", "put back the directory " + target + " that the link " + link + " leads to"}
	mustContain(t, "doctor without a version", f.run(t, "doctor").mustFail(t, "doctor").output(), report...)
	f.installOnDisk(t, "gamma", "1.0.0", "gammatool")
	out := f.run(t, "doctor").mustFail(t, "doctor").output()
	mustContain(t, "doctor", out, report...)
	mustNotContain(t, "doctor", out, "vfox add gamma")

	source := filepath.Join(moved, "main.lua")
	mustContain(t, "add --source", f.run(t, "add", "--source", source, "gamma").mustFail(t, "add --source").output(), "plugin named gamma already exists")
	if !env.IsDirSymlink(link) {
		t.Error("add --source replaced the link")
	}
	mustContain(t, "search", f.run(t, "search", "gamma").mustFail(t, "search").output(), "gamma not supported")
	f.mustComplete(t, []string{"remove"}, []string{"alpha", "gamma", "plain"})
	mustContain(t, "add --link", f.run(t, "add", "--link", moved).mustFail(t, "add --link").output(), "already exists")

	f.run(t, "remove", "-y", "gamma").mustSucceed(t, "remove")
	mustHaveNoPlugin(t, f, "gamma")
	f.run(t, "add", "--link", moved).mustSucceed(t, "add --link after remove")
}
