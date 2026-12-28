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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	lockHeader  = "# Written by `vfox lock`. Commit it next to .vfox.toml, and do not edit it by hand.\nversion = 1\n"
	lockedHere  = "\n[[sdk.platform]]\nos = \"" + runtime.GOOS + "\"\narch = \"" + runtime.GOARCH + "\"\n"
	lockedThere = "\n[[sdk.platform]]\nos = \"plan9\"\narch = \"mips\"\nplugin = \"alpha@0.0.0\"\n\n[[sdk.platform.source]]\nname = \"alpha\"\nchecksum = \"sha256:there\"\n"
)

// writeProject writes the .vfox.toml of the project with the given lines of [tools].
func (f *cliFixture) writeProject(t *testing.T, tools ...string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\n"+strings.Join(tools, "\n")+"\n"), 0644))
}

// lock runs `vfox lock`, which must succeed, and returns what it wrote.
func (f *cliFixture) lock(t *testing.T) (cliResult, string) {
	t.Helper()
	result := f.run(t, "lock").mustSucceed(t, "lock")
	return result, readFile(t, filepath.Join(f.work, "vfox.lock"))
}

// writeAlphaReceipt gives a version from installOnDisk a receipt with one source.
func (f *cliFixture) writeAlphaReceipt(t *testing.T, version, checksum string) {
	t.Helper()
	receipt := fmt.Sprintf(`{"schema": 1, "sdk": "alpha", "version": %q, "origin": "installed", "installedAt": "2026-12-01T00:00:00Z",
"plugin": {"name": "alpha", "version": "0.0.1"}, "sources": [{"name": "alpha", "version": %q, "url": "https://example.com/alpha.tar.gz", "checksum": %q}]}`, version, version, checksum)
	must(t, os.WriteFile(filepath.Join(f.shared, "cache", "alpha", "v-"+version, ".vfox-receipt.json"), []byte(receipt), 0644))
}

// alphaLocked is the entry of a version with the receipt of writeAlphaReceipt.
func alphaLocked(version, checksum string) string {
	return fmt.Sprintf("\n[[sdk]]\nname = \"alpha\"\nversion = %q\n", version) + lockedHere +
		fmt.Sprintf("plugin = \"alpha@0.0.1\"\n\n[[sdk.platform.source]]\nname = \"alpha\"\nurl = \"https://example.com/alpha.tar.gz\"\nchecksum = %q\n", checksum)
}

// lock writes what install recorded. It downloads nothing and calls no hook.
func TestLockRecordsWhatWasInstalled(t *testing.T) {
	content := []byte("the bytes of a tool\n")
	sum := sha256.Sum256(content)
	checksum := hex.EncodeToString(sum[:])
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	local, hooks := filepath.Join(f.root, "local.bin"), filepath.Join(f.root, "hooks.log")
	must(t, os.WriteFile(local, content, 0644))
	// Every hook, called or looked up as a legacy file, leaves a line in hooks.log.
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.7", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".beta-version"}}
local function called(name)
  local f = io.open(%q, "a")
  f:write(name .. "\n")
  f:close()
end
function PLUGIN:Available(ctx) called("Available") return {} end
function PLUGIN:PreInstall(ctx)
  called("PreInstall")
  return {version=ctx.version, url=%q, sha256=%q, addition={
    {name="zeta", version="3", url=%q, sha256=%q},
    {name="eta", version="4", url=%q},
  }}
end
function PLUGIN:PostInstall(ctx) called("PostInstall") end
function PLUGIN:PreUse(ctx) called("PreUse") return {version=ctx.version} end
function PLUGIN:ParseLegacyFile(ctx) called("ParseLegacyFile") return {version="1.0.0"} end
function PLUGIN:Fingerprint(ctx) called("Fingerprint") return {facts={}} end
function PLUGIN:EnvKeys(ctx) called("EnvKeys") return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(hooks), strings.Replace(srv.URL, "://", "://user:secret@", 1)+"/beta.bin?token=secret", checksum, // credentials stay out of the receipt
		filepath.ToSlash(local), checksum, srv.URL+"/eta.bin"))
	f.run(t, "install", "-y", "beta@1.0.0").mustSucceed(t, "install")
	must(t, os.WriteFile(filepath.Join(f.work, ".beta-version"), []byte("1.0.0\n"), 0644))
	f.writeProject(t, `Beta = "1.0.0"`) // the plugin and the lock have it in lower case
	installRequests, installHooks := requests.Load(), readFile(t, hooks)

	result, got := f.lock(t)
	want := lockHeader + `
[[sdk]]
name = "beta"
version = "1.0.0"
` + lockedHere + `plugin = "beta@0.0.7"

[[sdk.platform.source]]
name = "beta"
url = "` + srv.URL + `/beta.bin"
checksum = "sha256:` + checksum + `"

[[sdk.platform.source]]
name = "zeta"
checksum = "sha256:` + checksum + `"

[[sdk.platform.source]]
name = "eta"
url = "` + srv.URL + `/eta.bin"
`
	if got != want {
		t.Errorf("vfox.lock:\n%s\nwant:\n%s", got, want)
	}
	if want := "Locked 1 tool for " + runtime.GOOS + "/" + runtime.GOARCH + " in vfox.lock.\n"; result.stdout != want || result.stderr != "" {
		t.Errorf("output = %q and %q, want %q", result.stdout, result.stderr, want)
	}
	if _, again := f.lock(t); again != want {
		t.Errorf("a second run wrote:\n%s", again)
	}
	// eta has no checksum to compare.
	checked := f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
	mustContain(t, "stdout", checked.stdout, "beta@1.0.0   notice: checksum of eta not compared\n")
	if n := requests.Load(); n != installRequests {
		t.Errorf("lock sent %d requests", n-installRequests)
	}
	if now := readFile(t, hooks); now != installHooks {
		t.Errorf("lock called hooks: %q", strings.TrimPrefix(now, installHooks))
	}
}

// The entries of other platforms belong to the version they were made for.
func TestLockKeepsOtherPlatformsOfTheSameVersion(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	for _, version := range []string{"1.0.0", "2.0.0"} {
		f.installOnDisk(t, "alpha", version)
		f.writeAlphaReceipt(t, version, "sha256:here-"+version)
	}
	entry := "\n[[sdk]]\nname = \"alpha\"\nversion = \"1.0.0\"\n"
	sameOS := strings.Replace(strings.Replace(lockedThere, "plan9", runtime.GOOS, 1), "mips", "zarch", 1)
	gone := "\n[[sdk]]\nname = \"gone\"\nversion = \"3\"\n" + lockedThere
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+entry+lockedThere+sameOS+gone), 0644))

	f.writeProject(t, `alpha = "1.0.0"`)
	all := alphaLocked("1.0.0", "sha256:here-1.0.0") + sameOS
	if runtime.GOOS < "plan9" {
		all += lockedThere
	} else {
		all = strings.Replace(all, lockedHere, lockedThere+lockedHere, 1)
	}
	if _, got := f.lock(t); got != lockHeader+all {
		t.Errorf("vfox.lock:\n%s\nwant all three platforms and no entry of gone:\n%s", got, lockHeader+all)
	}

	f.writeProject(t, `alpha = "2.0.0"`)
	if _, got := f.lock(t); got != lockHeader+alphaLocked("2.0.0", "sha256:here-2.0.0") {
		t.Errorf("after a change of the version, vfox.lock is:\n%s", got)
	}

	f.writeProject(t)
	if _, got := f.lock(t); got != lockHeader {
		t.Errorf("without tools, vfox.lock is:\n%s", got)
	}
}

// What vfox did not install, or does not know the sources of, does not change
// what a machine that does know them recorded for the same version.
func TestLockOfVersionsWithoutSources(t *testing.T) {
	recorded := alphaLocked("1.0.0", "sha256:recorded")
	empty := "\n[[sdk]]\nname = \"alpha\"\nversion = \"1.0.0\"\n" + lockedHere
	for _, tt := range []struct {
		name        string
		install     func(t *testing.T, f *cliFixture)
		version     string // in .vfox.toml
		notice      string
		fresh, over string // the entry without a lock, and over the recorded one
	}{
		{"no receipt", func(t *testing.T, f *cliFixture) { f.installOnDisk(t, "alpha", "1.0.0") },
			"1.0.0", "vfox install --reinstall alpha@1.0.0", empty, recorded},
		{"adopted", func(t *testing.T, f *cliFixture) {
			f.installOnDisk(t, "alpha", "1.0.0")
			f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "doctor --adopt")
		}, "1.0.0", "vfox install --reinstall alpha@1.0.0", empty, recorded},
		{"linked", func(t *testing.T, f *cliFixture) {
			f.run(t, "link", "alpha@1.0.0", f.external(t, "alphatool")).mustSucceed(t, "link")
		}, "1.0.0", "Skipped alpha@1.0.0", "", recorded},
		{"system", func(*testing.T, *cliFixture) {}, "system", "Skipped alpha@system", "", ""},
		{"empty", func(*testing.T, *cliFixture) {}, "", "", "", ""}, // configures nothing
		{"blank", func(*testing.T, *cliFixture) {}, " ", "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			tt.install(t, f)
			f.writeProject(t, fmt.Sprintf("alpha = %q", tt.version))

			result, got := f.lock(t)
			if got != lockHeader+tt.fresh {
				t.Errorf("vfox.lock:\n%s\nwant:\n%s", got, lockHeader+tt.fresh)
			}
			mustContain(t, "stderr", result.stderr, tt.notice)
			if tt.notice == "" && result.stderr != "" {
				t.Errorf("unexpected notice: %q", result.stderr)
			}

			must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+recorded), 0644))
			if _, got := f.lock(t); got != lockHeader+tt.over {
				t.Errorf("over a recorded entry, vfox.lock is:\n%s\nwant:\n%s", got, lockHeader+tt.over)
			}
		})
	}
}

// One tool that is not installed is enough to write nothing.
func TestLockWritesNothingWhenAVersionIsNotInstalled(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.1.0")
	f.writeAlphaReceipt(t, "1.1.0", "sha256:here")
	for _, tt := range []struct {
		name  string
		tools []string
		want  string
	}{
		{"another version", []string{`alpha = "1.0.0"`}, "Not installed: alpha@1.0.0."},
		{"partial version", []string{`alpha = "1"`}, "Not installed: alpha@1."},
		{"no plugin", []string{`alpha = "1.1.0"`, `nosuch = "1"`, `plain = "2"`}, "Not installed: nosuch@1, plain@2."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			lockFile := filepath.Join(f.work, "vfox.lock")
			_ = os.Remove(lockFile) // of the case before
			f.writeProject(t, tt.tools...)
			result := f.run(t, "lock").mustFail(t, "lock")
			mustContain(t, "stderr", result.stderr, tt.want, "vfox.lock was not written")
			if exists(lockFile) {
				t.Error("a vfox.lock was written")
			}

			old := lockHeader + alphaLocked("0.9.0", "sha256:old")
			must(t, os.WriteFile(lockFile, []byte(old), 0644))
			f.run(t, "lock").mustFail(t, "lock")
			if got := readFile(t, lockFile); got != old {
				t.Errorf("vfox.lock was changed:\n%s", got)
			}
		})
	}
}

// Reading a directory that only has a .tool-versions would write a .vfox.toml.
func TestLockNeedsAVfoxToml(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))
	result := f.run(t, "lock").mustFail(t, "lock")
	mustContain(t, "stderr", result.stderr, "There is no .vfox.toml or vfox.toml")
	if entries, err := os.ReadDir(f.work); err != nil || len(entries) != 1 {
		t.Errorf("the project holds %v, %v, want .tool-versions only", entries, err)
	}
	if exists(filepath.Join(f.userHome, "sdks")) {
		t.Error("vfox was loaded before the refusal")
	}

	// The other name counts too.
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.toml"), []byte("[tools]\n"), 0644))
	if _, got := f.lock(t); got != lockHeader {
		t.Errorf("vfox.lock:\n%s", got)
	}
}

func TestLockRefusesTheLockOfANewerVfox(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeProject(t)
	const newer = "version = 2\n"
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(newer), 0644))
	mustContain(t, "stderr", f.run(t, "lock").mustFail(t, "lock").stderr, "vfox.lock", "upgrade vfox")
	if got := readFile(t, filepath.Join(f.work, "vfox.lock")); got != newer {
		t.Errorf("vfox.lock was changed:\n%s", got)
	}
}

// Two shells can lock the same project at once.
func TestLockRunsAtTheSameTime(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0")
	f.writeAlphaReceipt(t, "1.0.0", "sha256:here")
	f.writeProject(t, `alpha = "1.0.0"`)
	results := make([]cliResult, 6)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() { results[i] = f.runProcess(t, "lock") })
	}
	wg.Wait()
	for _, result := range results {
		if result.code != 0 {
			t.Errorf("lock exited with %d: %s", result.code, result.output())
		}
	}
	if got := readFile(t, filepath.Join(f.work, "vfox.lock")); got != lockHeader+alphaLocked("1.0.0", "sha256:here") {
		t.Errorf("vfox.lock:\n%s", got)
	}
	if entries, err := os.ReadDir(f.work); err != nil || len(entries) != 2 {
		t.Errorf("the project holds %v, %v, want .vfox.toml and vfox.lock", entries, err)
	}
}

// env never reads the lock: not even one that lock would refuse changes what it
// prints or caches.
func TestEnvIgnoresTheLock(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.writeProject(t, `alpha = "1.0.0"`)
	state := filepath.Join(f.userHome, "tmp", "test-session", "env-state.json")
	env := func() (stdout, cached string) {
		t.Helper()
		result := f.run(t, "env", "-s", "bash").mustSucceed(t, "env")
		var fields map[string]any
		must(t, json.Unmarshal([]byte(readFile(t, state)), &fields))
		delete(fields, "last_check") // the time of the run
		return result.stdout, fmt.Sprint(fields)
	}
	env() // makes the links, which are part of the cached state
	must(t, os.Remove(state))
	stdout, cached := env()
	mustContain(t, "env", stdout, "PATH")

	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte("version = 99\n"), 0644))
	if stdoutHit, cachedHit := env(); stdoutHit != stdout || cachedHit != cached {
		t.Errorf("with a vfox.lock the cached env prints\n%s\nand keeps\n%s\nwant\n%s\nand\n%s", stdoutHit, cachedHit, stdout, cached)
	}
	must(t, os.Remove(state))
	if stdoutNew, cachedNew := env(); stdoutNew != stdout || cachedNew != cached {
		t.Errorf("with a vfox.lock env prints\n%s\nand caches\n%s\nwant\n%s\nand\n%s", stdoutNew, cachedNew, stdout, cached)
	}
}
