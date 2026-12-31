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

package managers

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/env"
)

type fixture struct {
	t    *testing.T
	home string
	vars map[string]string
}

// newFixture has a home directory and no installs. Only the variables in vars
// are seen, so the host's own managers never are.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	home := t.TempDir()
	return &fixture{t: t, home: home, vars: map[string]string{
		"HOME":         home,
		"USERPROFILE":  home,
		"LOCALAPPDATA": filepath.Join(home, "AppData", "Local"),
	}}
}

func (f *fixture) dir(elements ...string) string {
	f.t.Helper()
	dir := filepath.Join(append([]string{f.home}, elements...)...)
	if err := os.MkdirAll(dir, 0755); err != nil {
		f.t.Fatal(err)
	}
	return dir
}

// link makes a symlink, or a junction on Windows.
func (f *fixture) link(target, link string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := env.CreateDirSymlink(target, link); err != nil {
		f.t.Fatal(err)
	}
}

// run runs a chunk and returns its result, one "manager name path" per install,
// with the home directory as ~ and forward slashes.
func (f *fixture) run(script string) (string, error) {
	f.t.Helper()
	L := lua.NewState()
	defer L.Close()
	Preload(L, Options{Getenv: func(name string) string { return f.vars[name] }, NoDefaultPrefix: true})
	L.SetGlobal("home", lua.LString(f.home))
	err := L.DoString(`
local managers = require("vfox.managers")
local function line(i) return i and i.manager .. " " .. i.name .. " " .. i.path or "nil" end
local function lines(list)
  local out = {}
  for n, i in ipairs(list) do out[n] = line(i) end
  return table.concat(out, "\n")
end
` + script)
	if err != nil {
		return "", err
	}
	got := strings.ReplaceAll(L.Get(-1).String(), f.home, "~")
	return filepath.ToSlash(got), nil
}

func (f *fixture) installs(request string) string {
	f.t.Helper()
	got, err := f.run("return lines(managers.installs(" + request + "))")
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func (f *fixture) resolve(path string) string {
	f.t.Helper()
	got, err := f.run(fmt.Sprintf("return line(managers.resolve(%q))", path))
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func expect(t *testing.T, got string, want ...string) {
	t.Helper()
	if joined := strings.Join(want, "\n"); got != joined {
		t.Errorf("got:\n%s\nwant:\n%s", got, joined)
	}
}

func miseDefault() []string {
	if runtime.GOOS == "windows" {
		return []string{"AppData", "Local", "mise", "installs"}
	}
	return []string{".local", "share", "mise", "installs"}
}

// The first variable that is set decides, and a later one is not searched.
func TestRoots(t *testing.T) {
	for _, tc := range []struct {
		manager string
		// Each step sets one more variable, which wins over the ones before.
		steps []struct{ variable, value, versions string }
	}{
		{"mise", []struct{ variable, value, versions string }{
			{"", "", strings.Join(miseDefault(), "/") + "/node"},
			{"XDG_DATA_HOME", "xdg", "xdg/mise/installs/node"},
			{"MISE_DATA_DIR", "data", "data/installs/node"},
			{"MISE_INSTALLS_DIR", "direct", "direct/node"},
		}},
		{"asdf", []struct{ variable, value, versions string }{
			{"", "", ".asdf/installs/node"},
			{"ASDF_DATA_DIR", "asdf", "asdf/installs/node"},
		}},
		{"scoop", []struct{ variable, value, versions string }{
			{"", "", "scoop/apps/node"},
			{"SCOOP", "elsewhere", "elsewhere/apps/node"},
		}},
		{"brew", []struct{ variable, value, versions string }{
			{"HOMEBREW_PREFIX", "brew", "brew/Cellar/node"},
		}},
		{"nvm", []struct{ variable, value, versions string }{
			{"", "", ".nvm/versions/node"},
			{"XDG_CONFIG_HOME", "config", "config/nvm/versions/node"},
			{"NVM_DIR", "nvm", "nvm/versions/node"},
		}},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			f := newFixture(t)
			for _, step := range tc.steps {
				f.dir(filepath.FromSlash(step.versions), "22.14.0", "bin")
			}
			for _, step := range tc.steps {
				if step.variable != "" {
					f.vars[step.variable] = filepath.Join(f.home, step.value)
				}
				want := tc.manager + " 22.14.0 ~/" + step.versions + "/22.14.0"
				expect(t, f.installs(fmt.Sprintf(`{ %s = { "node" } }`, tc.manager)), want)
				expect(t, f.resolve(filepath.Join(f.home, filepath.FromSlash(step.versions), "22.14.0", "bin")), want)
			}
		})
	}
}

func TestScoopSearchesUserAndGlobal(t *testing.T) {
	f := newFixture(t)
	f.vars["ProgramData"] = filepath.Join(f.home, "ProgramData")
	f.dir("scoop", "apps", "nodejs", "22.14.0")
	f.dir("ProgramData", "scoop", "apps", "nodejs", "20.1.0")
	f.dir("global", "apps", "nodejs", "18.0.0")
	expect(t, f.installs(`{ scoop = { "nodejs" } }`),
		"scoop 22.14.0 ~/scoop/apps/nodejs/22.14.0",
		"scoop 20.1.0 ~/ProgramData/scoop/apps/nodejs/20.1.0")

	f.vars["SCOOP_GLOBAL"] = filepath.Join(f.home, "global")
	expect(t, f.installs(`{ scoop = { "nodejs" } }`),
		"scoop 22.14.0 ~/scoop/apps/nodejs/22.14.0",
		"scoop 18.0.0 ~/global/apps/nodejs/18.0.0")

	// Both variables on one directory do not list it twice.
	f.vars["SCOOP_GLOBAL"] = filepath.Join(f.home, "scoop")
	expect(t, f.installs(`{ scoop = { "nodejs" } }`), "scoop 22.14.0 ~/scoop/apps/nodejs/22.14.0")
}

func TestScoopCurrent(t *testing.T) {
	f := newFixture(t)
	version := f.dir("scoop", "apps", "nodejs", "22.14.0")
	f.dir("scoop", "apps", "nodejs", "22.14.0", "bin")
	f.dir("scoop", "apps", "nodejs", "_22.14.0.old")
	current := filepath.Join(f.home, "scoop", "apps", "nodejs", "current")
	f.link(version, current)

	want := "scoop 22.14.0 ~/scoop/apps/nodejs/22.14.0"
	expect(t, f.installs(`{ scoop = { "nodejs" } }`), want)
	expect(t, f.resolve(current), want)
	expect(t, f.resolve(filepath.Join(current, "bin")), want)
}

func TestMiseAliases(t *testing.T) {
	f := newFixture(t)
	node := f.dir(append(miseDefault(), "node")...)
	f.dir(append(miseDefault(), "node", "22.14.0", "bin")...)
	f.link(filepath.Join(node, "22.14.0"), filepath.Join(node, "22"))
	f.link(filepath.Join(node, "22"), filepath.Join(node, "latest"))
	// `mise link` makes a version that is a link to a directory elsewhere.
	outside := f.dir("opt", "my-node", "bin")
	f.link(filepath.Dir(outside), filepath.Join(node, "mine"))
	f.link(filepath.Join(node, "mine"), filepath.Join(node, "my"))
	f.link(filepath.Join(f.home, "gone"), filepath.Join(node, "dangling"))
	f.dir(append(miseDefault(), "node", ".hidden")...)
	if err := os.WriteFile(filepath.Join(node, "file"), nil, 0644); err != nil {
		t.Fatal(err)
	}

	root := "~/" + strings.Join(miseDefault(), "/") + "/node/"
	version, mine := "mise 22.14.0 "+root+"22.14.0", "mise mine "+root+"mine"
	expect(t, f.installs(`{ mise = { "node" } }`), version, mine)
	expect(t, f.resolve(filepath.Join(node, "22")), version)
	expect(t, f.resolve(filepath.Join(node, "latest", "bin")), version)
	expect(t, f.resolve(filepath.Join(node, "mine", "bin")), mine)
	expect(t, f.resolve(filepath.Join(node, "my")), mine)
	for _, path := range []string{"dangling", "file", ".hidden", "missing", ""} {
		expect(t, f.resolve(filepath.Join(node, path)), "nil")
	}
	expect(t, f.resolve(outside), "nil")
	expect(t, f.resolve(""), "nil")
}

// A link in a tool's directory can be relative, which junctions never are.
func TestRelativeLinks(t *testing.T) {
	f := newFixture(t)
	f.vars["HOMEBREW_PREFIX"] = filepath.Join(f.home, "brew")
	f.dir("brew", "Cellar", "node", "22.14.0", "bin")
	f.dir("brew", "opt")
	node := filepath.Join(f.home, "brew", "Cellar", "node")
	for link, target := range map[string]string{
		filepath.Join(node, "22"):                    "./22.14.0",
		filepath.Join(f.home, "brew", "opt", "node"): "../Cellar/node/22.14.0",
	} {
		if err := os.Symlink(filepath.FromSlash(target), link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skip("no permission to make symlinks: ", err)
			}
			t.Fatal(err)
		}
	}
	want := "brew 22.14.0 ~/brew/Cellar/node/22.14.0"
	expect(t, f.installs(`{ brew = { "node" } }`), want)
	expect(t, f.resolve(filepath.Join(node, "22", "bin")), want)
	expect(t, f.resolve(filepath.Join(f.home, "brew", "opt", "node", "bin")), want)
}

func TestHomebrewOpt(t *testing.T) {
	f := newFixture(t)
	f.vars["HOMEBREW_PREFIX"] = filepath.Join(f.home, "brew")
	version := f.dir("brew", "Cellar", "node@22", "22.14.0_1")
	opt := filepath.Join(f.home, "brew", "opt", "node@22")
	f.link(version, opt)
	want := "brew 22.14.0_1 ~/brew/Cellar/node@22/22.14.0_1"
	expect(t, f.installs(`{ brew = { "node", "node@22" } }`), want)
	expect(t, f.resolve(opt), want)
	expect(t, f.resolve(filepath.Join(f.home, "brew", "opt")), "nil")
}

// The root itself can be reached through a link, on either side.
func TestLinkedRoot(t *testing.T) {
	f := newFixture(t)
	real := f.dir("real")
	f.dir("real", "installs", "nodejs", "22.14.0")
	linked := filepath.Join(f.home, "linked")
	f.link(real, linked)
	f.vars["ASDF_DATA_DIR"] = linked
	want := "asdf 22.14.0 ~/linked/installs/nodejs/22.14.0"
	expect(t, f.installs(`{ asdf = { "nodejs" } }`), want)
	expect(t, f.resolve(filepath.Join(real, "installs", "nodejs", "22.14.0")), want)
	expect(t, f.resolve(filepath.Join(linked, "installs", "nodejs", "22.14.0")), want)
}

func TestLinkLoopEnds(t *testing.T) {
	f := newFixture(t)
	f.vars["ASDF_DATA_DIR"] = filepath.Join(f.home, "asdf")
	dir := f.dir("asdf", "installs", "nodejs")
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	f.link(b, a)
	f.link(a, b)
	expect(t, f.installs(`{ asdf = { "nodejs" } }`), "")
	expect(t, f.resolve(a), "nil")
}

// The order is that of the managers, of the names as given, then by name.
func TestInstallsOrder(t *testing.T) {
	f := newFixture(t)
	f.dir(".nvm", "versions", "node", "v20.0.0")
	f.dir(".asdf", "installs", "b", "2")
	f.dir(".asdf", "installs", "b", "1")
	f.dir(".asdf", "installs", "a", "3")
	expect(t, f.installs(`{ nvm = { "node" }, asdf = { "b", "a", "b" }, mise = { "node" }, later = 1 }`),
		"asdf 1 ~/.asdf/installs/b/1",
		"asdf 2 ~/.asdf/installs/b/2",
		"asdf 3 ~/.asdf/installs/a/3",
		"nvm v20.0.0 ~/.nvm/versions/node/v20.0.0")
	expect(t, f.installs(`{}`), "")
}

func TestInstallsArguments(t *testing.T) {
	f := newFixture(t)
	for script, want := range map[string]string{
		`managers.installs()`:                           "table expected",
		`managers.installs({ mise = "node" })`:          "mise: expected a list of names, got string",
		`managers.installs({ mise = { 22 } })`:          "mise: names must be strings",
		`managers.installs({ mise = { "" } })`:          "is not the name of a directory",
		`managers.installs({ mise = { ".." } })`:        "is not the name of a directory",
		`managers.installs({ mise = { "../secret" } })`: "is not the name of a directory",
		`managers.installs({ mise = { "a\\b" } })`:      "is not the name of a directory",
		`managers.resolve()`:                            "string expected",
	} {
		if _, err := f.run(script); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error with %q", script, err, want)
		}
	}
}
