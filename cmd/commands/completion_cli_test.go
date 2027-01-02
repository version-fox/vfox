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
package commands

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const completionFlag = "--generate-shell-completion"

// complete returns what vfox prints when Tab is pressed after `vfox <args> `, and
// checks that it prints nothing else and does not fail.
func (f *cliFixture) complete(t *testing.T, args ...string) []string {
	t.Helper()
	result := f.runHere(t, append(slices.Clone(args), completionFlag)...).mustSucceed(t, "completion")
	if result.stderr != "" {
		t.Errorf("completion of %q wrote to stderr: %s", args, result.stderr)
	}
	return strings.Fields(result.stdout)
}

// files lists everything in the root of the fixture, files with their size and time. The
// time of a directory is left out: NTFS can update it after the change that caused it.
func (f *cliFixture) files(t *testing.T) []string {
	t.Helper()
	var files []string
	must(t, filepath.WalkDir(f.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		line := path + " " + info.Mode().String()
		if !entry.IsDir() {
			line += fmt.Sprintf(" %d %s", info.Size(), info.ModTime())
		}
		files = append(files, line)
		return nil
	}))
	return files
}

func (f *cliFixture) mustComplete(t *testing.T, args, want []string) {
	t.Helper()
	before := f.files(t)
	if got := f.complete(t, args...); !slices.Equal(got, want) {
		t.Errorf("vfox %s <Tab> = %q, want %q", strings.Join(args, " "), got, want)
	}
	if after := f.files(t); !slices.Equal(after, before) {
		t.Errorf("vfox %s <Tab> changed files:\nbefore %q\nafter %q", strings.Join(args, " "), before, after)
	}
}

func TestCompletionOffersSdksAndVersions(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	f.installOnDisk(t, "alpha", "1.1.0")
	f.run(t, "link", "alpha@sys", f.external(t, "alphatool")).mustSucceed(t, "link")
	f.run(t, "install", "alpha@1.2.0", "--as", "spare").mustSucceed(t, "install --as")
	f.run(t, "alias", "set", "alpha", "work", "1.1.0").mustSucceed(t, "alias set")

	// beta is the alpha plugin under another name, so its runtime is called alpha.
	// An added package is no runtime.
	cache := filepath.Join(f.shared, "cache")
	for _, dir := range []string{
		"beta/v-2.0.0/alpha-2.0.0",
		"beta/v-2.1.0/add-alpha-2.1.0",
		"gone/v-1.0.0/gone-1.0.0",
		"alpha/v-3.0.0/alpha-3.0.0",
		"alpha/v-4.0.0",
		"alpha/v-1.0.0$(touch evaluated)/alpha-1.0.0$(touch evaluated)",
		"alpha/v-5 0/alpha-5 0",
	} {
		must(t, os.MkdirAll(filepath.Join(cache, filepath.FromSlash(dir)), 0755))
	}
	must(t, os.WriteFile(filepath.Join(cache, "alpha", ".v-3.0.0.installing"), nil, 0644))

	// No plugin loads from here on, and an SDK is offered all the same.
	for _, name := range []string{"alpha", "beta", "plain"} {
		f.writePlugin(t, name, "this is not Lua")
	}
	plugins := filepath.Join(f.shared, "plugin")
	linked := filepath.Join(f.root, "linked-plugin")
	must(t, os.MkdirAll(linked, 0755))
	linkDirectory(t, linked, filepath.Join(plugins, "delta"))
	must(t, os.MkdirAll(filepath.Join(plugins, "Capital"), 0755))
	must(t, os.MkdirAll(filepath.Join(plugins, "not a name"), 0755))
	must(t, os.WriteFile(filepath.Join(plugins, "old.lua"), nil, 0644))

	added := []string{"alpha", "beta", "capital", "delta", "plain"}
	versions := []string{"alpha@1.1.0", "alpha@sys", "alpha@spare", "alpha@work", "beta@2.0.0"}
	exact := []string{"alpha@1.1.0", "alpha@spare", "beta@2.0.0"} // no linked version, no alias
	use := []string{
		"alpha", "alpha@1.1.0", "alpha@sys", "alpha@spare", "alpha@work", "alpha@system",
		"beta", "beta@2.0.0", "beta@system",
	}
	useBeta := []string{"beta", "beta@2.0.0", "beta@system"} // once alpha is given
	exec := []string{"alpha", "alpha@1.1.0", "alpha@sys", "alpha@spare", "alpha@work", "beta", "beta@2.0.0"}
	info := append(slices.Clone(exec), "capital", "delta", "plain")
	for _, tt := range []struct {
		args string
		want []string
	}{
		{args: "use", want: use},
		{args: "u", want: use},
		{args: "use --global", want: use},
		{args: "use -g", want: use},
		{args: "use alpha", want: useBeta},
		{args: "use --global alpha", want: useBeta},
		{args: "use alpha@1.1.0", want: useBeta},
		{args: "use -g plain@1.0.0 Alpha@1.1.0", want: useBeta},
		{args: "use alpha beta@2.0.0"},
		{args: "uninstall", want: versions},
		{args: "uninstall alpha@sys", want: []string{"alpha@1.1.0", "alpha@spare", "alpha@work", "beta@2.0.0"}},
		{args: "uninstall alpha@sys beta@2.0.0", want: []string{"alpha@1.1.0", "alpha@spare", "alpha@work"}},
		{args: "un", want: versions},
		{args: "uninstall --skip-installer-cleanup", want: exact},
		{args: "un --skip-installer-cleanup=true", want: exact},
		{args: "uninstall --skip-installer-cleanup=false", want: versions},
		{args: "uninstall --skip-installer-cleanup alpha@1.1.0"},
		{args: "uninstall alpha@1.1.0 --skip-installer-cleanup"},
		{args: "exec", want: exec},
		{args: "x", want: exec},
		{args: "exec alpha@1.1.0"},
		{args: "exec alpha@1.1.0 alphatool"},
		{args: "info", want: info},
		{args: "info --format"},
		{args: "info -f"},
		{args: "info --format x", want: info},
		{args: "doctor", want: info},
		{args: "info --format=x", want: info},
		{args: "info -f=x", want: info},
		{args: "doctor --ignore"},
		{args: "doctor --ignore=x", want: info},
		{args: "doctor --unknown=x"},
		{args: "use --global=true", want: use},
		{args: "use --global=true alpha", want: useBeta},
		{args: "include-path", want: info},
		{args: "lib-path", want: info},
		{args: "unuse", want: added},
		{args: "unuse alpha", want: []string{"beta", "capital", "delta", "plain"}},
		{args: "unuse alpha -g", want: []string{"beta", "capital", "delta", "plain"}},
		{args: "list", want: added},
		{args: "ls", want: added},
		{args: "current", want: added},
		{args: "search", want: added},
		{args: "search alpha"},
		{args: "latest", want: added},
		{args: "cd", want: added},
		{args: "cd -p", want: added},
		{args: "update", want: added},
		{args: "remove", want: added},
		{args: "remove alpha beta", want: []string{"capital", "delta", "plain"}},
		{args: "prune", want: added},
		{args: "prune --dry-run", want: added},
		{args: "prune alpha", want: []string{"beta", "capital", "delta", "plain"}},
		{args: "link", want: added},
		{args: "ln --detect", want: added},
		{args: "link alpha@x"},
		{args: "alias set", want: added},
		{args: "alias set alpha"},
		{args: "alias list", want: added},
		{args: "alias unset", want: added},
	} {
		f.mustComplete(t, strings.Fields(tt.args), tt.want)
	}
}

// Without a cached answer of the Available hook only the versions are missing.
func TestCompletionOfInstall(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	const available = `
function PLUGIN:Available(ctx)
  local first = os.getenv("ALPHA_FIRST") or "3.0.0-rc1"
  return {{version=first}, {version="2.0.0", note="LTS"}, {version="1.0 beta"}, {version="1.0.0$(touch evaluated)"}, {version="1.0.0"}}
end
`
	f.writePlugin(t, "alpha", alphaPlugin+available)
	uncached := []string{"alpha", "alpha@latest", "plain", "plain@latest"}
	cached := []string{"alpha", "alpha@3.0.0-rc1", "alpha@2.0.0", "alpha@1.0.0", "alpha@latest", "plain", "plain@latest"}
	f.mustComplete(t, []string{"install"}, uncached)
	f.run(t, "search", "alpha").mustSucceed(t, "search")
	f.writePlugin(t, "alpha", "this is not Lua")

	for _, tt := range []struct {
		args string
		want []string
	}{
		{args: "install", want: cached},
		{args: "i", want: cached},
		{args: "install -y", want: cached},
		{args: "install --as spare", want: cached},
		{args: "install --as"},
		{args: "install --as spare alpha@2.0.0"},
		{args: "install --all"},
		{args: "install alpha@2.0.0", want: []string{"alpha", "alpha@3.0.0-rc1", "alpha@1.0.0", "alpha@latest", "plain", "plain@latest"}},
		{args: "install alpha@2.0.0 plain -y", want: []string{"alpha", "alpha@3.0.0-rc1", "alpha@1.0.0", "alpha@latest", "plain@latest"}},
	} {
		f.mustComplete(t, strings.Fields(tt.args), tt.want)
	}

	// The hook read ALPHA_FIRST, so its answer does not count for another value.
	f.env["ALPHA_FIRST"] = "9.0.0"
	f.mustComplete(t, []string{"install"}, uncached)
	delete(f.env, "ALPHA_FIRST")
	f.mustComplete(t, []string{"install"}, cached)

	f.writeUserConfig(t, "cache:\n  availableHookDuration: 0\n")
	f.mustComplete(t, []string{"install"}, uncached)
	f.writeUserConfig(t, "cache:\n  availableHookDuration: 12h\n")
	f.mustComplete(t, []string{"install"}, cached)

	must(t, os.WriteFile(filepath.Join(f.shared, "plugin", "alpha", ".available.cache"), []byte("cut off"), 0644))
	f.mustComplete(t, []string{"install"}, uncached)
}

// A plugin can list a version twice, such as one release per channel, and can list
// latest itself.
func TestCompletionOffersEachVersionOnce(t *testing.T) {
	for name, tt := range map[string]struct {
		available string
		want      []string
	}{
		"a version listed twice": {`{version="2.0.0"}, {version="1.0.0"}, {version="2.0.0"}`, []string{"alpha", "alpha@2.0.0", "alpha@1.0.0", "alpha@latest"}},
		"latest listed":          {`{version="latest"}, {version="1.0.0"}`, []string{"alpha", "alpha@latest", "alpha@1.0.0"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newEmptyCLIFixture(t, false)
			f.writePlugin(t, "alpha", alphaPlugin+"\nfunction PLUGIN:Available(ctx) return {"+tt.available+"} end\n")
			f.run(t, "search", "alpha").mustSucceed(t, "search")
			f.mustComplete(t, []string{"install"}, tt.want)
		})
	}
}

// TestCompletionReadsTheConfig checks the settings completion depends on: where
// the SDKs are, and the aliases. The shared config counts without one of the user.
func TestCompletionReadsTheConfig(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	sdks := filepath.Join(f.root, "sdks")
	must(t, os.MkdirAll(filepath.Join(sdks, "alpha", "v-1.0.0", "alpha-1.0.0"), 0755))
	config := "storage:\n  sdkPath: '" + sdks + "'\naliases:\n  alpha:\n    work: 1.0.0\n    1.0.0: 1.0.0\n    a b: 1.0.0\n"
	must(t, os.WriteFile(filepath.Join(f.shared, "config.yaml"), []byte(config), 0644))
	f.mustComplete(t, []string{"uninstall"}, []string{"alpha@1.0.0", "alpha@work"})

	f.writeUserConfig(t, "storage:\n  sdkPath: '"+filepath.Join(f.root, "missing")+"'\n")
	f.mustComplete(t, []string{"exec"}, nil)

	f.writeUserConfig(t, "storage: [\n")
	f.mustComplete(t, []string{"list"}, nil)
}

func TestCompletionInANewHomeCreatesNothing(t *testing.T) {
	f := newEmptyCLIFixture(t, false)
	must(t, os.Remove(f.userHome))
	f.mustComplete(t, []string{"use"}, nil)
	f.mustComplete(t, []string{"list"}, nil)
}
