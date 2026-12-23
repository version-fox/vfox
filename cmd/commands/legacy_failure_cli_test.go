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
	"testing"
)

// pickyPlugin reads .picky-version and raises an error that quotes a file it does
// not understand.
const pickyPlugin = `PLUGIN = {name="picky", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".picky-version"}}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  local version = content:match("^%d+%.%d+%.%d+")
  if not version then error("no version in " .. content) end
  return {version=version}
end
`

// newPickyFixture has picky@1.0.0 installed, and content in .picky-version
// unless that is empty.
func newPickyFixture(t *testing.T, content string) *cliFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.writePlugin(t, "picky", pickyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("picky true\n"), 0644))
	f.installOnDisk(t, "picky", "1.0.0", "pickytool")
	if content != "" {
		must(t, os.WriteFile(filepath.Join(f.work, ".picky-version"), []byte(content), 0644))
	}
	return f
}

// mustFailCurrent runs `vfox current picky`, which must exit with 1, and returns
// what it printed.
func mustFailCurrent(t *testing.T, f *cliFixture) string {
	t.Helper()
	r := f.run(t, "current", "picky")
	if r.code != 1 {
		t.Errorf("current exits with %d, want 1", r.code)
	}
	return r.output()
}

func TestCurrentSaysThatALegacyFileCouldNotBeRead(t *testing.T) {
	f := newPickyFixture(t, "lts/*\x1b[31m\nsecond line\n")
	out := mustFailCurrent(t, f)
	mustContain(t, "current", out, "no current version of picky (.picky-version could not be read: ", "no version in lts/*")
	mustNotContain(t, "current", out, "\x1b[31m", "second line", "stack traceback")

	// Switched off, the file is not read.
	f.writeUserConfig(t, "legacyVersionFile:\n  enable: false\n")
	mustNotContain(t, "current", mustFailCurrent(t, f), "could not be read")
}

// The plugin is not run for a directory.
func TestCurrentSaysThatALegacyFileIsNotRegular(t *testing.T) {
	f := newPickyFixture(t, "")
	must(t, os.Mkdir(filepath.Join(f.work, ".picky-version"), 0755))
	mustContain(t, "current", mustFailCurrent(t, f),
		"no current version of picky (.picky-version could not be read: it is not a regular file)")
}

func TestCurrentGivesNoReasonWithoutAnUnreadableLegacyFile(t *testing.T) {
	f := newPickyFixture(t, "")
	mustNotContain(t, "no file", mustFailCurrent(t, f), "could not be read")

	must(t, os.WriteFile(filepath.Join(f.work, ".picky-version"), []byte("1.0.0\n"), 0644))
	mustNotContain(t, "readable file", f.run(t, "current", "picky").mustSucceed(t, "current").output(), "could not be read")

	// Another scope sets the version, so there is a current one.
	must(t, os.WriteFile(filepath.Join(f.work, ".picky-version"), []byte("lts/*\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\npicky = \"1.0.0\"\n"), 0644))
	out := f.run(t, "current", "picky").mustSucceed(t, "current").output()
	mustContain(t, "global version", out, "1.0.0")
	mustNotContain(t, "global version", out, "could not be read")
}

// `vfox env` runs at every prompt, so it goes on as if the file were not there.
func TestEnvSaysNothingAboutAnUnreadableLegacyFile(t *testing.T) {
	f := newPickyFixture(t, "lts/*\n")
	failing := f.run(t, "env", "-s", "bash").mustSucceed(t, "env")
	must(t, os.Remove(filepath.Join(f.work, ".picky-version")))
	without := f.run(t, "env", "-s", "bash").mustSucceed(t, "env")
	if failing.stdout != without.stdout || failing.stderr != without.stderr {
		t.Errorf("env with an unreadable legacy file printed\n%s%s\nwant what it prints without the file\n%s%s",
			failing.stdout, failing.stderr, without.stdout, without.stderr)
	}
}
