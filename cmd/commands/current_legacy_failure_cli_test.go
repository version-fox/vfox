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

// pickyLegacyPlugin reads .picky-version and raises an error when it does not
// start with a numeric version, as a real plugin does for a file it cannot use.
const pickyLegacyPlugin = `PLUGIN = {name="picky", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".picky-version"}}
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

// newPickyLegacyFixture has picky@1.0.0 installed and its legacy file switched on.
func newPickyLegacyFixture(t *testing.T) *cliFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.writePlugin(t, "picky", pickyLegacyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("picky true\n"), 0644))
	f.installOnDisk(t, "picky", "1.0.0", "pickytool")
	return f
}

// A legacy file the plugin cannot parse makes `vfox current <sdk>` say which
// file it was and why, on one line, without the plugin's stack traceback.
func TestCurrentSaysWhyALegacyFileCouldNotBeRead(t *testing.T) {
	f := newPickyLegacyFixture(t)
	must(t, os.WriteFile(filepath.Join(f.work, ".picky-version"), []byte("lts/*\x1b[31m\nsecond line\n"), 0644))

	out := f.run(t, "current", "picky").mustFail(t, "current picky").output()
	mustContain(t, "current picky", out,
		"no current version of picky (.picky-version could not be read: ", "no version in lts/*")
	mustNotContain(t, "current picky", out, "\x1b[31m", "second line", "stack traceback")

	// Switched off, the file is not read and there is no reason to give.
	f.writeUserConfig(t, "legacyVersionFile:\n  enable: false\n")
	mustNotContain(t, "legacy files off", f.run(t, "current", "picky").mustFail(t, "current picky with legacy files off").output(), "could not be read")
}

// The plugin is never asked to read a directory, so the reason is the file type.
func TestCurrentSaysWhenALegacyFileIsNotRegular(t *testing.T) {
	f := newPickyLegacyFixture(t)
	must(t, os.Mkdir(filepath.Join(f.work, ".picky-version"), 0755))

	mustContain(t, "current picky", f.run(t, "current", "picky").mustFail(t, "current picky").output(),
		"no current version of picky (.picky-version could not be read: it is not a regular file)")
}

func TestCurrentAddsNoLegacyReasonWithoutAnUnreadableFile(t *testing.T) {
	f := newPickyLegacyFixture(t)
	file := filepath.Join(f.work, ".picky-version")

	mustNotContain(t, "no legacy file", f.run(t, "current", "picky").mustFail(t, "current picky").output(), "could not be read")

	must(t, os.WriteFile(file, []byte("1.0.0\n"), 0644))
	out := f.run(t, "current", "picky").mustSucceed(t, "current picky").output()
	mustContain(t, "readable legacy file", out, "1.0.0")
	mustNotContain(t, "readable legacy file", out, "could not be read")

	// Another scope sets the version, so there is a current one and the
	// unreadable file adds nothing.
	must(t, os.WriteFile(file, []byte("lts/*\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\npicky = \"1.0.0\"\n"), 0644))
	out = f.run(t, "current", "picky").mustSucceed(t, "current picky with global version").output()
	mustContain(t, "global version", out, "1.0.0")
	mustNotContain(t, "global version", out, "could not be read")
}

// When .vfox.toml explicitly names the SDK with no version, the legacy file
// does not count, so `vfox current <sdk>` must not blame it.
func TestCurrentAddsNoLegacyReasonWhenProjectEntryHasNoVersion(t *testing.T) {
	cases := []struct {
		name string
		toml string
	}{
		{name: "empty string", toml: "[tools]\npicky = \"\"\n"},
		{name: "table without version", toml: "[tools.picky]\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPickyLegacyFixture(t)
			must(t, os.WriteFile(filepath.Join(f.work, ".picky-version"), []byte("lts/*\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte(tc.toml), 0644))

			out := f.run(t, "current", "picky").mustFail(t, "current picky with "+tc.name).output()
			mustNotContain(t, tc.name, out, "could not be read")
		})
	}
}

// `vfox env` runs at every prompt, so it goes on as if the file were not there.
func TestEnvSaysNothingAboutAnUnreadableLegacyFile(t *testing.T) {
	f := newPickyLegacyFixture(t)
	file := filepath.Join(f.work, ".picky-version")
	must(t, os.WriteFile(file, []byte("lts/*\n"), 0644))
	failing := f.run(t, "env", "-s", "bash").mustSucceed(t, "env with unreadable legacy file")
	must(t, os.Remove(file))
	without := f.run(t, "env", "-s", "bash").mustSucceed(t, "env without legacy file")
	if failing.stdout != without.stdout || failing.stderr != without.stderr {
		t.Errorf("env with an unreadable legacy file printed\n%s%s\nwant what it prints without the file\n%s%s",
			failing.stdout, failing.stderr, without.stdout, without.stderr)
	}
}
