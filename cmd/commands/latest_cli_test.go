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
	"slices"
	"testing"
)

// latestPlugin resolves requests, marks a pre-release, and prints in each way a
// plugin can. With an installed version given, it would resolve a request to that.
const latestPlugin = `PLUGIN = {name="channels", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
print("load print")
function PLUGIN:Available(ctx)
  io.write("hook io.write\n")
  return {{version="3.0.0-rc1", prerelease=true}, {version="2.0.0"}, {version="1.1.0"}, {version="1.0.0"}}
end
function PLUGIN:PreInstall(ctx)
  os.execute("echo hook os.execute")
  for name in pairs(ctx.installedSdks) do return {version=name} end
  if ctx.version == "1" then return {version="1.1.0"} end
  if ctx.version == "broken" then error({message="the release list cannot be read"}) end
  if ctx.version == "missing" then return nil end
  if ctx.version == "blank" then return {version=""} end
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {} end
`

func TestLatestPrintsTheVersionAlone(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "channels", latestPlugin)
	f.installOnDisk(t, "channels", "1.0.0")
	f.installOnDisk(t, "channels", "vendor")
	f.run(t, "alias", "set", "channels", "1", "1.0.0").mustSucceed(t, "alias set")
	f.run(t, "latest", "channels").mustSucceed(t, "latest") // caches the list
	before := f.files(t)

	for arg, want := range map[string]string{
		"channels":           "2.0.0", // not the pre-release
		"channels@latest":    "2.0.0",
		"Channels":           "2.0.0",
		"channels@1":         "1.1.0", // what the plugin says, not the alias or what is installed
		"channels@v1":        "1.1.0",
		"channels@3.0.0-rc1": "3.0.0-rc1",
		"channels@9":         "9", // the plugin does not resolve it
		"channels@vendor":    "vendor",
	} {
		// A process of its own shows what really reaches the standard streams.
		r := f.runProcess(t, "latest", arg).mustSucceed(t, "latest "+arg)
		if r.stdout != want+"\n" {
			t.Errorf("latest %s: stdout = %q, want %q alone", arg, r.stdout, want)
		}
		mustContain(t, "stderr", r.stderr, "load print")
	}

	if after := f.files(t); !slices.Equal(after, before) {
		t.Errorf("latest changed files:\nbefore %q\nafter %q", before, after)
	}
}

func TestLatestFailsWithNothingOnStdout(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "channels", latestPlugin)
	for name, list := range map[string]string{
		"noversion":    `{{note="x"}}`,
		"blankversion": `{{version=""}, {version="1.0.0"}}`,
	} {
		f.writePlugin(t, name, `PLUGIN = {name="`+name+`", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return `+list+` end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`)
	}

	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "invalid arguments"},
		{[]string{"channels", "plain"}, "invalid arguments"},
		{[]string{"@1"}, "invalid arguments"},
		{[]string{"channels@"}, "invalid arguments"},
		{[]string{"channels@1@2"}, "invalid arguments"},
		{[]string{"channels@system"}, "cannot look up channels@system"},
		{[]string{"channels@vsystem"}, "cannot look up channels@system"},
		{[]string{"channels@broken"}, "the release list cannot be read"},
		{[]string{"channels@missing"}, "no installable runtime provided"},
		{[]string{"channels@blank"}, "no version number provided"},
		{[]string{"noversion"}, "no available versions for noversion"},
		{[]string{"blankversion"}, "no available versions for blankversion"},
		{[]string{"blankversion@latest"}, "no available versions for blankversion"},
		{[]string{"plain"}, "no available versions for plain"},
		{[]string{"nosuchsdk"}, "nosuchsdk not installed"},
	} {
		r := f.runProcess(t, append([]string{"latest"}, tt.args...)...)
		if r.code != 1 || r.stdout != "" {
			t.Errorf("latest %q: exit %d, stdout %q; want exit 1 and nothing on stdout", tt.args, r.code, r.stdout)
		}
		mustContain(t, "stderr", r.stderr, tt.want)
	}
	if _, err := os.Stat(f.shared + "/plugin/nosuchsdk"); !os.IsNotExist(err) {
		t.Errorf("latest added the plugin it was asked about: %v", err)
	}
}
