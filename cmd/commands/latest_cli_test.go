// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// latestPlugin lists a pre-release first and resolves 1 to 1.1.0. It prints
// whenever it can, and says so if it is told about an installed version.
const latestPlugin = `print("noise: loading")
PLUGIN = {name="demo", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx)
  print("noise: Available")
  return {{version="3.0.0-rc.1", prerelease=true}, {version="2.0.0"}, {version="1.1.0"}, {version="1.0.0"}}
end
function PLUGIN:PreInstall(ctx)
  print("noise: PreInstall")
  if next(ctx.installedSdks or {}) ~= nil then error("got the installed versions") end
  if ctx.version == "1" then return {version="1.1.0"} end
  if ctx.version == "9" then error("no release matches 9") end
  if ctx.version == "10" then return nil end
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

func newLatestFixture(t *testing.T) *cliFixture {
	t.Helper()
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "demo", latestPlugin)
	return f
}

// Standard output holds the version and nothing else, also when the plugin prints.
func TestLatestPrintsTheVersionAnInstallWouldGive(t *testing.T) {
	f := newLatestFixture(t)
	f.installOnDisk(t, "demo", "1.0.0", "demotool")
	f.writeUserConfig(t, "aliases:\n  demo:\n    lts: 1.0.0\n")
	for arg, want := range map[string]string{
		"demo":         "2.0.0", // skips the pre-release
		"demo@latest":  "2.0.0",
		"DEMO":         "2.0.0",
		"demo@1":       "1.1.0", // not the installed 1.0.0
		"demo@v1":      "1.1.0",
		"demo@1.0.0":   "1.0.0",
		"demo@7":       "7",   // the plugin does not resolve it
		"demo@lts":     "lts", // install does not resolve aliases either
		"demo@vlatest": "2.0.0",
	} {
		r := f.run(t, "latest", arg).mustSucceed(t, "latest "+arg)
		if r.stdout != want+"\n" {
			t.Errorf("latest %s printed %q, want %q", arg, r.stdout, want+"\n")
		}
	}
}

func TestLatestInstallsNothing(t *testing.T) {
	f := newLatestFixture(t)
	files := func() map[string]bool {
		found := map[string]bool{}
		must(t, filepath.WalkDir(f.root, func(path string, _ os.DirEntry, err error) error {
			found[path] = true
			return err
		}))
		return found
	}
	// The first command of any kind sets up the home directory.
	f.run(t, "info", "demo").mustSucceed(t, "info demo")
	before := files()
	f.run(t, "latest", "demo").mustSucceed(t, "latest demo")
	f.run(t, "latest", "demo@1").mustSucceed(t, "latest demo@1")
	for path := range files() {
		// search and install keep the list of the plugin in the same cache.
		if !before[path] && filepath.Base(path) != ".available.cache" {
			t.Errorf("latest left %s behind", path)
		}
	}
}

// An error exits with 1 and leaves standard output empty.
func TestLatestFailsWithAnEmptyStdout(t *testing.T) {
	f := newLatestFixture(t)
	for arg, want := range map[string]string{
		"demo@system":  "reserved",
		"demo@vsystem": "reserved",
		"demo@9":       "no release matches 9",
		"demo@10":      "no installable runtime provided",
		"plain":        "no available versions",
		"missing":      "missing not supported",
		"demo@":        "usage: vfox latest",
		"@1":           "usage: vfox latest",
		"demo@1@2":     "usage: vfox latest",
	} {
		r := f.run(t, "latest", arg)
		if r.code != 1 || r.stdout != "" {
			t.Errorf("latest %s exited with %d and printed %q, want 1 and nothing", arg, r.code, r.stdout)
		}
		mustContain(t, "latest "+arg, r.stderr, want)
	}
	for _, args := range [][]string{{"latest"}, {"latest", "demo", "plain"}} {
		mustContain(t, "vfox "+strings.Join(args, " "), f.run(t, args...).mustFail(t, "latest").stderr, "usage: vfox latest")
	}
	if _, err := os.Stat(filepath.Join(f.shared, "plugin", "missing")); !os.IsNotExist(err) {
		t.Errorf("latest must not add a plugin: stat error = %v", err)
	}
}
