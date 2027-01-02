// Copyright 2027 Han Li and contributors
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
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/pathmeta"
)

const here = runtime.GOOS + "/" + runtime.GOARCH

// checkJSON runs `vfox lock` with the arguments and --json, and returns the status
// of each tool and the output.
func (f *cliFixture) checkJSON(t *testing.T, args ...string) (map[string]string, cliResult) {
	t.Helper()
	result := f.run(t, append([]string{"lock", "--json"}, args...)...)
	var report struct {
		SDKs []struct {
			SDK, Status string
		}
	}
	if err := json.Unmarshal([]byte(result.stdout), &report); err != nil {
		t.Fatalf("lock --json %v: %v\n%s", args, err, result.output())
	}
	statuses := make(map[string]string)
	for _, tool := range report.SDKs {
		statuses[tool.SDK] = tool.Status
	}
	if len(statuses) != len(report.SDKs) {
		t.Errorf("a tool is there twice:\n%s", result.stdout)
	}
	return statuses, result
}

// Each status with its exit status, and what a person reads about it.
func TestLockCheckStatuses(t *testing.T) {
	installed := func(t *testing.T, f *cliFixture) {
		f.installOnDisk(t, "alpha", "1.0.0")
		f.writeAlphaReceipt(t, "1.0.0", "sha256:here")
	}
	withoutReceipt := func(t *testing.T, f *cliFixture) { f.installOnDisk(t, "alpha", "1.0.0") }
	withoutChecksum := func(t *testing.T, f *cliFixture) {
		f.installOnDisk(t, "alpha", "1.0.0")
		f.writeAlphaReceipt(t, "1.0.0", "")
	}
	linked := func(t *testing.T, f *cliFixture) {
		f.run(t, "link", "alpha@1.0.0", f.external(t, "alphatool")).mustSucceed(t, "link")
	}
	nothing := func(*testing.T, *cliFixture) {}
	same := alphaLocked("1.0.0", "sha256:here")
	noSources := "\n[[sdk]]\nname = \"alpha\"\nversion = \"1.0.0\"\n" + lockedHere
	const none = "" // no vfox.lock
	// `vfox lock` refuses these, so the check does not send anyone there first.
	const installFirst = "not locked for " + here + ", and not installed under that name. Run `vfox install --all` first, then `vfox lock`\n" +
		"a partial version has to be replaced by the exact one in between, which `vfox use -p` does"

	for _, tt := range []struct {
		name    string
		install func(t *testing.T, f *cliFixture)
		version string // in .vfox.toml
		lock    string // the entries of vfox.lock
		status  string
		exit    int
		want    string // the lines before the last one, without the name of the tool
	}{
		{"same", installed, "1.0.0", same, "ok", 0, ""},
		{"same digest in upper case", installed, "1.0.0", alphaLocked("1.0.0", "sha256:HERE"), "ok", 0, ""},
		{"no lock", installed, "1.0.0", none, "not-locked", 1, "not locked for " + here + ". `vfox lock` adds it"},
		{"no lock and not installed", nothing, "1.0.0", none, "not-locked", 1, installFirst},
		{"a partial version", installed, "1", none, "not-locked", 1, installFirst},
		{"no entry", installed, "1.0.0", "\n", "not-locked", 1, "not locked for " + here + ". `vfox lock` adds it"},
		{"another platform", installed, "1.0.0", "\n[[sdk]]\nname = \"alpha\"\nversion = \"1.0.0\"\n" + lockedThere,
			"not-locked", 1, "not locked for " + here + ". `vfox lock` adds it"},
		{"another platform and not installed", nothing, "1.0.0", "\n[[sdk]]\nname = \"alpha\"\nversion = \"1.0.0\"\n" + lockedThere,
			"not-locked", 1, installFirst},
		{"another arch and another os", installed, "1.0.0", "\n[[sdk]]\nname = \"alpha\"\nversion = \"1.0.0\"\n" +
			strings.Replace(lockedThere, "plan9", runtime.GOOS, 1) + strings.Replace(lockedThere, "mips", runtime.GOARCH, 1),
			"not-locked", 1, "not locked for " + here + ". `vfox lock` adds it"},
		{"another version", installed, "1.0.0", alphaLocked("2.0.0", "sha256:here"), "version", 1, "version differs: vfox.lock has 2.0.0"},
		{"system now", nothing, "system", same, "version", 1, "version differs: vfox.lock has 1.0.0"},
		{"not installed", nothing, "1.0.0", same, "not-installed", 1, "locked, but not installed. `vfox install --all` installs it"},
		{"another checksum", installed, "1.0.0", alphaLocked("1.0.0", "sha256:there"), "checksum", 1,
			"checksum differs on " + here + "\nlocked    sha256:there\ninstalled sha256:here"},
		{"another checksum and plugin", installed, "1.0.0", strings.Replace(alphaLocked("1.0.0", "sha256:there"), "alpha@0.0.1", "alpha@0.0.2", 1), "checksum", 1,
			"checksum differs on " + here + "\nlocked    sha256:there\ninstalled sha256:here\nnotice: plugin differs\nlocked    alpha@0.0.2\ninstalled alpha@0.0.1"},
		{"a source more in the lock", installed, "1.0.0", same + "\n[[sdk.platform.source]]\nname = \"zeta\"\nchecksum = \"sha256:zeta\"\n", "checksum", 1,
			"checksum of zeta differs on " + here + "\nlocked    sha256:zeta\ninstalled nothing of that name"},
		{"another source", installed, "1.0.0", strings.Replace(same, "source]]\nname = \"alpha\"", "source]]\nname = \"beta\"", 1), "checksum", 1,
			"checksum of beta differs on " + here + "\nlocked    sha256:here\ninstalled nothing of that name\n" +
				"checksum differs on " + here + "\nlocked    nothing of that name\ninstalled sha256:here"},
		{"no longer in .vfox.toml", installed, "", same, "stale", 1, "locked, but not in .vfox.toml. `vfox lock` removes it"},
		{"no receipt", withoutReceipt, "1.0.0", same, "no-receipt", 0, "notice: not compared, because vfox does not know what it was installed from"},
		{"no sources in the lock", installed, "1.0.0", noSources, "no-receipt", 0, "notice: not compared, because vfox.lock has no sources of it for " + here},
		{"another type of checksum", installed, "1.0.0", alphaLocked("1.0.0", "md5:here"), "no-receipt", 0,
			"notice: checksum not compared\nlocked    md5:here\ninstalled sha256:here"},
		{"no checksum here", withoutChecksum, "1.0.0", same, "no-receipt", 0,
			"notice: checksum not compared\nlocked    sha256:here\ninstalled no checksum"},
		{"no checksum in the lock", installed, "1.0.0", strings.Replace(same, "checksum = \"sha256:here\"\n", "", 1), "no-receipt", 0,
			"notice: checksum not compared\nlocked    no checksum\ninstalled sha256:here"},
		{"another plugin", installed, "1.0.0", strings.Replace(same, "alpha@0.0.1", "alpha@0.0.2", 1), "plugin", 0,
			"notice: plugin differs\nlocked    alpha@0.0.2\ninstalled alpha@0.0.1"},
		{"another url", installed, "1.0.0", strings.Replace(same, "example.com", "example.org", 1), "ok", 0, ""},
		{"linked", linked, "1.0.0", none, "linked", 0, "notice: not compared, because it is linked"},
		{"linked and locked elsewhere", linked, "1.0.0", same, "linked", 0, "notice: not compared, because it is linked"},
		{"system", nothing, "system", none, "system", 0, "notice: not compared, because vfox did not install it"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			tt.install(t, f)
			f.writeProject(t, fmt.Sprintf("alpha = %q", tt.version))
			lockFile := filepath.Join(f.work, "vfox.lock")
			if tt.lock != none {
				must(t, os.WriteFile(lockFile, []byte(lockHeader+tt.lock), 0644))
			}

			result := f.run(t, "lock", "--check")
			if result.code != tt.exit || result.stderr != "" {
				t.Errorf("lock --check exited with %d and %q on stderr, want %d and nothing", result.code, result.stderr, tt.exit)
			}
			label := "alpha@" + tt.version
			if tt.status == "stale" {
				label = "alpha@1.0.0"
			}
			var want string
			if tt.want != "" {
				for i, line := range strings.Split(tt.want, "\n") {
					if i > 0 {
						label = strings.Repeat(" ", len(label))
					}
					want += label + "   " + line + "\n"
				}
			}
			switch {
			case tt.exit != 0:
				want += "Differs from vfox.lock on " + here + ": 1 of 1 tool.\n"
			case tt.status == "ok" || tt.status == "plugin":
				want += "No difference from vfox.lock on " + here + ". Compared 1 of 1 tool.\n"
			default:
				want += "No difference from vfox.lock on " + here + ". Compared 0 of 1 tool.\n"
			}
			if result.stdout != want {
				t.Errorf("lock --check printed\n%s\nwant\n%s", result.stdout, want)
			}

			statuses, result := f.checkJSON(t, "--check")
			if len(statuses) != 1 || statuses["alpha"] != tt.status || result.code != tt.exit || result.stderr != "" {
				t.Errorf("lock --check --json exited with %d, %q on stderr and\n%s\nwant %d and %s", result.code, result.stderr, result.stdout, tt.exit, tt.status)
			}
			if exists(lockFile) != (tt.lock != none) {
				t.Error("lock --check wrote or removed vfox.lock")
			} else if tt.lock != none && readFile(t, lockFile) != lockHeader+tt.lock {
				t.Error("lock --check changed vfox.lock")
			}
		})
	}
}

// The JSON has both sides of each tool, sorted by name.
func TestLockCheckJSON(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0")
	f.writeAlphaReceipt(t, "1.0.0", "sha256:here")
	const same = "a-long-name-that-is-the-same" // it is not shown, so it does not move the other lines
	f.writePlugin(t, same, strings.ReplaceAll(alphaPlugin, `"alpha"`, `"`+same+`"`))
	f.installOnDisk(t, same, "1.0.0")
	receipt := readFile(t, filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", ".vfox-receipt.json"))
	must(t, os.WriteFile(filepath.Join(f.shared, "cache", same, "v-1.0.0", ".vfox-receipt.json"), []byte(receipt), 0644))
	f.writeProject(t, `alpha = "1.0.0"`, `beta = "1"`, `zeta = "system"`)
	gone := "\n[[sdk]]\nname = \"gone\"\nversion = \"3\"\n" + lockedThere
	goneHere := strings.Replace(alphaLocked("2.0.0", "sha256:gone"), "name = \"alpha\"", "name = \"gone-here\"", 1)
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+gone+goneHere+alphaLocked("1.0.0", "sha256:there")), 0644))

	const want = `{
  "sdks": [
    {
      "sdk": "alpha",
      "required": "1.0.0",
      "status": "checksum",
      "locked": {
        "version": "1.0.0",
        "plugin": "alpha@0.0.1",
        "sources": [
          {
            "name": "alpha",
            "url": "https://example.com/alpha.tar.gz",
            "checksum": "sha256:there"
          }
        ]
      },
      "installed": {
        "version": "1.0.0",
        "plugin": "alpha@0.0.1",
        "sources": [
          {
            "name": "alpha",
            "url": "https://example.com/alpha.tar.gz",
            "checksum": "sha256:here"
          }
        ]
      }
    },
    {
      "sdk": "beta",
      "required": "1",
      "status": "not-locked",
      "locked": null,
      "installed": null
    },
    {
      "sdk": "gone",
      "required": null,
      "status": "stale",
      "locked": {
        "version": "3",
        "sources": []
      },
      "installed": null
    },
    {
      "sdk": "gone-here",
      "required": null,
      "status": "stale",
      "locked": {
        "version": "2.0.0",
        "plugin": "alpha@0.0.1",
        "sources": [
          {
            "name": "alpha",
            "url": "https://example.com/alpha.tar.gz",
            "checksum": "sha256:gone"
          }
        ]
      },
      "installed": null
    },
    {
      "sdk": "zeta",
      "required": "system",
      "status": "system",
      "locked": null,
      "installed": null
    }
  ]
}
`
	if _, result := f.checkJSON(t, "--check"); result.stdout != want || result.code != 1 {
		t.Errorf("lock --check --json exited with %d and printed\n%s\nwant 1 and\n%s", result.code, result.stdout, want)
	}

	f.writeProject(t, `alpha = "1.0.0"`, `beta = "1"`, same+` = "1.0.0"`, `zeta = "system"`)
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+gone+alphaLocked("1.0.0", "sha256:there")+
		strings.Replace(alphaLocked("1.0.0", "sha256:here"), "name = \"alpha\"", "name = \""+same+"\"", 1)), 0644))
	text := f.run(t, "lock", "--check").mustFail(t, "lock --check").stdout
	mustNotContain(t, "text", text, same)
	mustContain(t, "text", text, "\nbeta@1        not locked", "\ngone@3        locked, but", "\nzeta@system   notice: ", "\nDiffers from vfox.lock on "+here+": 3 of 5 tools.")

	f.writeProject(t)
	must(t, os.Remove(filepath.Join(f.work, "vfox.lock")))
	if _, result := f.checkJSON(t, "--check"); result.stdout != "{\n  \"sdks\": []\n}\n" || result.code != 0 {
		t.Errorf("without tools, lock --check --json exited with %d and printed %q", result.code, result.stdout)
	}
}

// Whatever a machine locked passes its own check right after, and --json of both
// says the same.
func TestLockPassesItsOwnCheck(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	for _, version := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		f.installOnDisk(t, "alpha", version)
	}
	f.writeAlphaReceipt(t, "1.0.0", "sha256:here")
	f.writeAlphaReceipt(t, "2.0.0", "") // the plugin gave no checksum
	f.run(t, "link", "alpha@4.0.0", f.external(t, "alphatool")).mustSucceed(t, "link")
	gone := "\n[[sdk]]\nname = \"gone\"\nversion = \"3\"\n" + lockedThere
	for version, status := range map[string]string{
		"1.0.0": "ok", "2.0.0": "no-receipt", "3.0.0": "no-receipt", "4.0.0": "linked", "system": "system",
	} {
		t.Run(version, func(t *testing.T) {
			must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+alphaLocked("0.9.0", "sha256:old")+gone), 0644))
			f.writeProject(t, fmt.Sprintf("alpha = %q", version))
			if statuses, result := f.checkJSON(t, "--check"); result.code != 1 || statuses["alpha"] != "version" || statuses["gone"] != "stale" {
				t.Errorf("before the lock, lock --check --json exited with %d and\n%s", result.code, result.stdout)
			}
			statuses, locked := f.checkJSON(t)
			if len(statuses) != 1 || statuses["alpha"] != status || locked.code != 0 || locked.stderr != "" {
				t.Errorf("lock --json exited with %d, %q on stderr and\n%s\nwant 0 and %s", locked.code, locked.stderr, locked.stdout, status)
			}
			if _, checked := f.checkJSON(t, "--check"); checked.code != 0 || checked.stdout != locked.stdout {
				t.Errorf("lock --check --json exited with %d and\n%s\nwant 0 and what lock --json printed:\n%s", checked.code, checked.stdout, locked.stdout)
			}
			f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
		})
	}
}

// lock --json fails like lock does, without half a result on stdout.
func TestLockJSONWhenAVersionIsNotInstalled(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeProject(t, `alpha = "1.0.0"`, `nosuch = "1"`)
	result := f.run(t, "lock", "--json").mustFail(t, "lock --json")
	mustContain(t, "stderr", result.stderr, "Not installed: alpha@1.0.0, nosuch@1.")
	if result.stdout != "" || exists(filepath.Join(f.work, "vfox.lock")) {
		t.Errorf("stdout is %q, or a vfox.lock was written", result.stdout)
	}

	// --check has an answer for a tool without a plugin too.
	statuses, _ := f.checkJSON(t, "--check")
	if statuses["alpha"] != "not-locked" || statuses["nosuch"] != "not-locked" {
		t.Errorf("statuses are %v", statuses)
	}
}

// A lock that vfox does not understand is an error, not a difference.
func TestLockCheckRefusesWhatItDoesNotUnderstand(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeProject(t, `alpha = "1.0.0"`)
	for _, tt := range []struct{ content, want string }{
		{"version = 2\n", "upgrade vfox"},
		{"<<<<<<< HEAD\n", "cannot read"},
	} {
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(tt.content), 0644))
		for _, args := range [][]string{{"lock", "--check"}, {"lock", "--check", "--json"}} {
			result := f.run(t, args...).mustFail(t, "lock --check")
			mustContain(t, "stderr", result.stderr, "vfox.lock", tt.want)
			if result.stdout != "" {
				t.Errorf("%v printed %q", args, result.stdout)
			}
		}
	}
}

// The check needs no permission to write, does not even touch the project, and
// does not make a .vfox.toml from a .tool-versions.
func TestLockCheckWritesNothing(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))
	mustContain(t, "stderr", f.run(t, "lock", "--check").mustFail(t, "lock --check").stderr, "There is no .vfox.toml or vfox.toml")
	if entries, err := os.ReadDir(f.work); err != nil || len(entries) != 1 {
		t.Errorf("the project holds %v, %v, want .tool-versions only", entries, err)
	}

	f.installOnDisk(t, "alpha", "1.0.0")
	f.writeAlphaReceipt(t, "1.0.0", "sha256:here")
	f.writeProject(t, `alpha = "1.0.0"`)
	f.lock(t)
	files := []string{f.work, filepath.Join(f.work, ".vfox.toml"), filepath.Join(f.work, "vfox.lock")}
	if runtime.GOOS != "windows" {
		must(t, os.Chmod(f.work, 0555))
		defer func() { must(t, os.Chmod(f.work, 0755)) }()
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, file := range files {
		must(t, os.Chtimes(file, old, old))
	}
	f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
	for _, file := range files {
		info, err := os.Stat(file)
		must(t, err)
		if !info.ModTime().Equal(old) {
			t.Errorf("%s was written at %v", file, info.ModTime())
		}
	}
}

// What a plugin prints as it loads stays out of the JSON, and what the project's
// lock holds cannot send escape sequences to the terminal.
func TestLockCheckOutputIsClean(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "noisy", `print("loading noisy")
PLUGIN = {name="noisy", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`)
	f.installOnDisk(t, "noisy", "1.0.0")
	f.writeProject(t, `noisy = "1.0.0"`)
	for _, args := range [][]string{{"lock", "--json"}, {"lock", "--check", "--json"}} {
		result := f.runProcess(t, args...).mustSucceed(t, "lock")
		if !json.Valid([]byte(result.stdout)) {
			t.Errorf("%v is not one JSON document: %q", args, result.stdout)
		}
		mustContain(t, "stderr", result.stderr, "loading noisy")
	}

	f.installOnDisk(t, "alpha", "1.0.0")
	f.writeAlphaReceipt(t, "1.0.0", "sha256:here")
	f.writeProject(t, `alpha = "1.0.0"`)
	evil := strings.ReplaceAll(alphaLocked("1.0.0", `sha256:\u001b[2J`), `\\u`, `\u`) + "\n[[sdk]]\nname = \"\\u001b[31mgone\"\nversion = \"1\"\n"
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+evil), 0644))
	stdout := f.run(t, "lock", "--check").mustFail(t, "lock --check").stdout
	mustContain(t, "stdout", stdout, "locked    sha256:[2J", "[31mgone@1")
	mustNotContain(t, "stdout", stdout, "\x1b")
}

func TestCompareSources(t *testing.T) {
	source := func(name, checksum string) pathmeta.LockedSource {
		return pathmeta.LockedSource{Name: name, Checksum: checksum}
	}
	main, zeta, eta := source("alpha", "sha256:1"), source("zeta", "sha256:2"), source("eta", "")
	type list = []pathmeta.LockedSource
	for _, tt := range []struct {
		name              string
		locked, installed list
		want              lockStatus
	}{
		{"same", list{main, zeta}, list{main, zeta}, lockOK},
		{"another order", list{main, zeta}, list{zeta, main}, lockOK},
		{"an addition differs", list{main, zeta}, list{main, source("zeta", "sha256:3")}, lockChecksum},
		{"an addition is new", list{main}, list{main, zeta}, lockChecksum},
		{"one without a checksum is new", list{main}, list{main, eta}, lockChecksum},
		{"an addition is gone", list{main, zeta}, list{main}, lockChecksum},
		{"the same name twice", list{main, zeta, zeta}, list{main, zeta}, lockChecksum},
		{"an addition without a checksum", list{main, eta}, list{main, eta}, lockNoReceipt},
		{"a difference after one that has no checksum", list{eta, main}, list{eta, source("alpha", "sha256:3")}, lockChecksum},
		{"a type without a value", list{source("alpha", "sha256:")}, list{main}, lockNoReceipt},
		{"a type without a value here", list{main}, list{source("alpha", "sha256:")}, lockNoReceipt},
	} {
		if got := compareSources(tt.locked, tt.installed); got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

// A check next to a lock sees the file before or after it, never an error, and
// does not make the lock fail.
func TestLockCheckRunsNextToALock(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0")
	f.writeAlphaReceipt(t, "1.0.0", "sha256:here")
	f.writeProject(t, `alpha = "1.0.0"`)
	locks, checks := make([]cliResult, 3), make([]cliResult, 6)
	var wg sync.WaitGroup
	for i := range locks {
		wg.Go(func() { locks[i] = f.runProcess(t, "lock") })
	}
	for i := range checks {
		wg.Go(func() { checks[i] = f.runProcess(t, "lock", "--check") })
	}
	wg.Wait()
	for _, result := range locks {
		if result.code != 0 {
			t.Errorf("lock exited with %d: %s", result.code, result.output())
		}
	}
	// Not that stderr is empty: with -coverprofile, processes that end at the same
	// time on Windows can fail to write their coverage, and Go says so there.
	for _, result := range checks {
		if (result.code != 0) != strings.Contains(result.stdout, "not locked for") {
			t.Errorf("lock --check exited with %d: %s", result.code, result.output())
		}
	}
}
