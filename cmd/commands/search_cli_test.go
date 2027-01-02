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
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// echoPlugin lists the arguments its Available hook receives as versions.
const echoPlugin = `PLUGIN = {name="echo", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx)
  local list = {}
  for _, arg in ipairs(ctx.args) do table.insert(list, {version=arg}) end
  return list
end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`

func TestSearchPassesArgumentsThatStartWithADashToThePlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "echo", echoPlugin)

	out := f.runHere(t, "search", "echo", "--no-cache", "-x", "plain").mustSucceed(t, "search with dash arguments").output()

	mustContain(t, "search output", out, " - --no-cache", " - -x", " - plain")
}

func TestSearchStillAcceptsADoubleDashBeforeThePluginArguments(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "echo", echoPlugin)

	out := f.runHere(t, "search", "echo", "--", "--no-cache").mustSucceed(t, "search with --").output()

	mustContain(t, "search output", out, " - --no-cache")
	mustNotContain(t, "search output", out, " - --\n")
}

func TestSearchStillAcceptsADoubleDashBeforeTheSDKName(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "echo", echoPlugin)

	out := f.runHere(t, "search", "--", "echo", "--no-cache").mustSucceed(t, "search -- echo").output()

	mustContain(t, "search output", out, " - --no-cache")
}

func TestSearchStillShowsItsHelp(t *testing.T) {
	f := newCLIFixture(t, false)

	for _, args := range [][]string{{"--help"}, {"-h"}, {"echo", "--help"}, {"echo", "-x", "-h"}, {"-help"}, {"--help=true"}, {"--h"}, {"-h=true"}} {
		out := f.runHere(t, append([]string{"search"}, args...)...).mustSucceed(t, "search help").output()
		mustContain(t, "search help", out, "Search a version of the target SDK")
	}
}

func TestSearchRejectsAnEmptySDKName(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "echo", echoPlugin)

	for _, args := range [][]string{{"", "echo", "x"}, {"", "--no-cache"}} {
		r := f.runHere(t, append([]string{"search"}, args...)...).mustFail(t, "search with an empty sdk name")
		if r.code != 1 {
			t.Errorf("search %q: exit code %d, want 1", args, r.code)
		}
		mustContain(t, "search error", r.output(), "sdk name is required")
	}
}

func TestSearchPassesHelpAndDebugAfterADoubleDashToThePlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "echo", echoPlugin)

	out := f.runHere(t, "search", "echo", "--", "--help", "--debug").mustSucceed(t, "search with -- --help").output()

	mustContain(t, "search output", out, " - --help", " - --debug")
}

func TestSearchArgs(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		want  searchCall
		error bool
	}{
		{args: []string{"clang", "--no-cache"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"--no-cache"}}},
		{args: []string{"--", "clang", "--no-cache"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"--no-cache"}}},
		{args: []string{"clang", "--debug"}, want: searchCall{sdkName: "clang", debug: true}},
		{args: []string{"--debug", "clang"}, want: searchCall{sdkName: "clang", debug: true}},
		{args: []string{"clang", "-debug=true"}, want: searchCall{sdkName: "clang", debug: true}},
		{args: []string{"clang", "--debug=false"}, want: searchCall{sdkName: "clang"}},
		{args: []string{"clang", "--debug=maybe"}, error: true},
		{args: []string{"clang", "--", "--debug", "--help"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"--debug", "--help"}}},
		{args: []string{"clang", "--help"}, want: searchCall{sdkName: "clang", help: true}},
		{args: []string{"-h"}, want: searchCall{help: true}},
		{args: []string{"--h"}, want: searchCall{help: true}},
		{args: []string{"-help"}, want: searchCall{help: true}},
		{args: []string{"-h=true"}, want: searchCall{help: true}},
		{args: []string{"--help=true"}, want: searchCall{help: true}},
		{args: []string{"--help=false", "clang"}, want: searchCall{sdkName: "clang"}},
		{args: []string{"clang", "--help=maybe"}, error: true},
		{args: []string{"---help"}, error: true},
		{args: []string{"clang", "--debug", "--debug=false"}, want: searchCall{sdkName: "clang"}},
		{args: []string{"clang", "-v", "--version"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"-v", "--version"}}},
		{args: []string{"clang", "debug"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"debug"}}},
		{args: []string{"debug"}, want: searchCall{sdkName: "debug"}},
		{args: []string{"clang", "a b"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"a b"}}},
		{args: []string{"--version"}, error: true},
		{args: []string{"--no-cache", "clang"}, error: true},
		{args: []string{"--", "--version"}, error: true},
		{args: []string{"clang", "--json"}, want: searchCall{sdkName: "clang", json: true}},
		{args: []string{"--json", "clang"}, want: searchCall{sdkName: "clang", json: true}},
		{args: []string{"clang", "-json=true"}, want: searchCall{sdkName: "clang", json: true}},
		{args: []string{"clang", "--json=false"}, want: searchCall{sdkName: "clang"}},
		{args: []string{"clang", "--json", "--json=false"}, want: searchCall{sdkName: "clang"}},
		{args: []string{"clang", "--json=maybe"}, error: true},
		{args: []string{"clang", "--", "--json"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"--json"}}},
		{args: []string{"--json", "clang", "--", "--json"}, want: searchCall{sdkName: "clang", json: true, pluginArgs: []string{"--json"}}},
		{args: []string{"clang", "json"}, want: searchCall{sdkName: "clang", pluginArgs: []string{"json"}}},
		{args: []string{"json"}, want: searchCall{sdkName: "json"}},
		{args: []string{"", "echo"}, want: searchCall{pluginArgs: []string{"echo"}}},
	} {
		got, err := searchArgs(tc.args)
		if tc.error {
			if err == nil {
				t.Errorf("searchArgs(%q): want an error, got %+v", tc.args, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("searchArgs(%q): %v", tc.args, err)
			continue
		}
		if got.sdkName != tc.want.sdkName || got.help != tc.want.help || got.debug != tc.want.debug || got.json != tc.want.json || !slices.Equal(got.pluginArgs, tc.want.pluginArgs) {
			t.Errorf("searchArgs(%q) = %+v, want %+v", tc.args, got, tc.want)
		}
	}
}

func TestSearchPassesAPlainDebugArgumentToThePlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "echo", echoPlugin)

	out := f.runHere(t, "search", "echo", "x", "debug", "y").mustSucceed(t, "search with debug").output()

	mustContain(t, "search output", out, " - x", " - debug", " - y")
}

func TestSearchRejectsAnSDKNameThatStartsWithADash(t *testing.T) {
	f := newCLIFixture(t, false)

	for _, args := range [][]string{{"--version"}, {"--no-cache", "echo"}, {"--", "--version"}} {
		out := f.runHere(t, append([]string{"search"}, args...)...).mustFail(t, "search with a dash sdk name").output()
		mustContain(t, "search error", out, "cannot start with a dash", "vfox --version")
	}
}

// counterPlugin returns how many times its Available hook ran, and with
// --no-cache removes the cache vfox keeps for it, as a refresh flag should.
const counterPlugin = `PLUGIN = {name="counter", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx)
  local f = io.open("count", "r")
  local n = 0
  if f then n = tonumber(f:read("*a")) f:close() end
  n = n + 1
  f = io.open("count", "w") f:write(tostring(n)) f:close()
  if ctx.args[1] == "--no-cache" then os.remove(RUNTIME.pluginDirPath .. "/.available.cache") end
  return {{version="call-" .. n}}
end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`

func TestSearchWithPluginArgumentsSkipsTheCache(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "counter", counterPlugin)

	for i, step := range []struct {
		args []string
		want string
	}{
		{[]string{"counter"}, "call-1"},
		{[]string{"counter"}, "call-1"}, // from the cache
		{[]string{"counter", "--no-cache"}, "call-2"},
		{[]string{"counter", "--no-cache"}, "call-3"}, // arguments are never cached
		{[]string{"counter"}, "call-4"},               // the plugin removed the cache
	} {
		out := f.runHere(t, append([]string{"search"}, step.args...)...).mustSucceed(t, "search").output()
		if !strings.Contains(out, " - "+step.want+"\n") {
			t.Fatalf("step %d, search %v: want %s in %q", i+1, step.args, step.want, out)
		}
	}
}

func TestSearchPrintsEachErrorPrefixOnce(t *testing.T) {
	const pluginTable = `PLUGIN = {name="bad", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`
	for _, tc := range []struct {
		name, plugin, prefix, reason string
	}{
		{
			name:   "Available fails",
			plugin: pluginTable + `function PLUGIN:Available(ctx) error("no versions today") end`,
			prefix: "plugin [Available] method error:",
			reason: "no versions today",
		},
		{
			name:   "Available returns nil",
			plugin: pluginTable + `function PLUGIN:Available(ctx) return nil end`,
			prefix: "plugin [Available] method error:",
			reason: "no available version provided",
		},
		{
			name:   "the plugin cannot be loaded",
			plugin: pluginTable + `error("this plugin cannot be loaded")`,
			prefix: "bad not supported, error:",
			reason: "this plugin cannot be loaded",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.writePlugin(t, "bad", tc.plugin)

			out := f.runHere(t, "search", "bad").mustFail(t, "search with a broken plugin").output()

			mustContain(t, "search output", out, tc.reason)
			if got := strings.Count(out, tc.prefix); got != 1 {
				t.Fatalf("%q is printed %d times, want 1:\n%s", tc.prefix, got, out)
			}
		})
	}
}

const richSearchPlugin = `PLUGIN = {name="rich", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx)
  return {
    {version="2.0.0", note="LTS", addition={{name="beta", version="11.1.0"}}},
    {version="1.1.0"},
    {version="1.0.0"},
  }
end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

const richSearchJSON = `{
  "sdks": [
    {
      "sdk": "rich",
      "versions": [
        {
          "version": "2.0.0",
          "note": "LTS",
          "additions": [
            {
              "name": "beta",
              "version": "11.1.0"
            }
          ],
          "installed": true
        },
        {
          "version": "1.1.0",
          "note": null,
          "additions": [],
          "installed": true
        },
        {
          "version": "1.0.0",
          "note": null,
          "additions": [],
          "installed": false
        }
      ]
    }
  ]
}
`

const aliasedSearchJSON = `{
  "sdks": [
    {
      "sdk": "rich-dev",
      "versions": [
        {
          "version": "2.0.0",
          "note": "LTS",
          "additions": [
            {
              "name": "beta",
              "version": "11.1.0"
            }
          ],
          "installed": false
        },
        {
          "version": "1.1.0",
          "note": null,
          "additions": [],
          "installed": false
        },
        {
          "version": "1.0.0",
          "note": null,
          "additions": [],
          "installed": true
        }
      ]
    }
  ]
}
`

func TestSearchJSON(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "rich", richSearchPlugin)
	// 2.0.0 is linked (counts as installed), 1.1.0 is installed normally, and
	// 1.0.0 only has a copy named "db" made with install --as (leaves 1.0.0 uninstalled).
	f.run(t, "link", "rich@2.0.0", f.external(t, "richtool")).mustSucceed(t, "link rich@2.0.0")
	f.installOnDisk(t, "rich", "1.1.0", "richtool")
	f.run(t, "install", "--as", "db", "rich@1.0.0").mustSucceed(t, "install --as db rich@1.0.0")

	for _, noColor := range []string{"-", "1"} {
		f.env["NO_COLOR"] = noColor
		for _, args := range [][]string{
			{"search", "--json", "rich"},
			{"search", "rich", "--json"},
			{"search", "RICH", "--json"},
			{"search", "-json", "rich"},
			{"search", "rich", "--json=true"},
		} {
			name := strings.Join(args, " ")
			got := f.runProcess(t, args...).mustSucceed(t, name).stdout
			if got != richSearchJSON {
				t.Errorf("%s (NO_COLOR %s) = %s\nwant %s", name, noColor, got, richSearchJSON)
			}
			if strings.Contains(got, "\x1b") {
				t.Errorf("%s (NO_COLOR %s) contains an ESC byte: %q", name, noColor, got)
			}
		}
	}

	// An added alias of the same plugin reports its alias as "sdk" and checks its
	// own installed versions independently from the original SDK.
	src := filepath.Join(t.TempDir(), "rich.lua")
	must(t, os.WriteFile(src, []byte(richSearchPlugin), 0644))
	f.run(t, "add", "--source", src, "--alias", "rich-dev").mustSucceed(t, "add --alias rich-dev")
	f.run(t, "install", "rich-dev@1.0.0").mustSucceed(t, "install rich-dev@1.0.0")
	for _, args := range [][]string{
		{"search", "--json", "rich-dev"},
		{"search", "RICH-DEV", "--json"},
	} {
		name := strings.Join(args, " ")
		got := f.run(t, args...).mustSucceed(t, name).stdout
		if got != aliasedSearchJSON {
			t.Errorf("%s = %s\nwant %s", name, got, aliasedSearchJSON)
		}
	}
}

func TestSearchTextIsNotChangedByTheJSONFlag(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "rich", richSearchPlugin)
	f.installOnDisk(t, "rich", "1.1.0", "richtool")
	f.installOnDisk(t, "rich", "1.0.0", "richtool")

	want := "Available versions:\n - 2.0.0 (LTS) [beta 11.1.0]\n - 1.1.0 (installed)\n - 1.0.0 (installed)\n"
	for _, args := range [][]string{
		{"search", "rich"},
		{"search", "--json=false", "rich"},
		{"search", "rich", "--json=false"},
	} {
		name := strings.Join(args, " ")
		got := f.run(t, args...).mustSucceed(t, name).stdout
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestSearchJSONEmptyListExitsZero(t *testing.T) {
	f := newCLIFixture(t, false)
	mustContain(t, "search plain", f.run(t, "search", "plain").mustFail(t, "search plain").stderr, "no available version")

	want := "{\n  \"sdks\": [\n    {\n      \"sdk\": \"plain\",\n      \"versions\": []\n    }\n  ]\n}\n"
	for _, args := range [][]string{
		{"search", "--json", "plain"},
		{"search", "plain", "--json"},
	} {
		name := strings.Join(args, " ")
		got := f.run(t, args...).mustSucceed(t, name).stdout
		if got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestSearchJSONDoesNotPassFlagToPluginAndUsesCache(t *testing.T) {
	t.Run("flag consumed before double dash and forwarded after", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.writePlugin(t, "echo", echoPlugin)

		wantArg1 := "{\n  \"sdks\": [\n    {\n      \"sdk\": \"echo\",\n      \"versions\": [\n        {\n          \"version\": \"arg1\",\n          \"note\": null,\n          \"additions\": [],\n          \"installed\": false\n        }\n      ]\n    }\n  ]\n}\n"
		for _, args := range [][]string{
			{"search", "--json", "echo", "arg1"},
			{"search", "echo", "--json", "arg1"},
		} {
			name := strings.Join(args, " ")
			got := f.runHere(t, args...).mustSucceed(t, name).stdout
			if got != wantArg1 {
				t.Errorf("%s = %s\nwant %s", name, got, wantArg1)
			}
		}

		// After "--", --json goes to the plugin rather than enabling JSON output.
		textOut := f.runHere(t, "search", "echo", "--", "--json").mustSucceed(t, "search echo -- --json").stdout
		mustContain(t, "text after --", textOut, " - --json\n")

		// --json before "--" enables JSON output while a second --json after "--" goes to the plugin.
		jsonOut := f.runHere(t, "search", "--json", "echo", "--", "--json").mustSucceed(t, "search --json echo -- --json").stdout
		wantLiteral := strings.Replace(wantArg1, `"arg1"`, `"--json"`, 1)
		if jsonOut != wantLiteral {
			t.Errorf("search --json echo -- --json = %s\nwant %s", jsonOut, wantLiteral)
		}
	})

	t.Run("uses cache when no plugin args are passed", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.writePlugin(t, "counter", counterPlugin)

		wantCall1 := "{\n  \"sdks\": [\n    {\n      \"sdk\": \"counter\",\n      \"versions\": [\n        {\n          \"version\": \"call-1\",\n          \"note\": null,\n          \"additions\": [],\n          \"installed\": false\n        }\n      ]\n    }\n  ]\n}\n"
		if got := f.runHere(t, "search", "--json", "counter").mustSucceed(t, "first json search").stdout; got != wantCall1 {
			t.Fatalf("first search = %s\nwant %s", got, wantCall1)
		}
		if got := f.runHere(t, "search", "counter", "--json").mustSucceed(t, "cached json search").stdout; got != wantCall1 {
			t.Fatalf("second search (cached) = %s\nwant %s", got, wantCall1)
		}
		wantCall2 := strings.Replace(wantCall1, `"call-1"`, `"call-2"`, 1)
		if got := f.runHere(t, "search", "--json", "counter", "--no-cache").mustSucceed(t, "uncached json search").stdout; got != wantCall2 {
			t.Fatalf("third search (with plugin arg) = %s\nwant %s", got, wantCall2)
		}
	})
}

func TestSearchJSONFailsWithNothingOnStdout(t *testing.T) {
	f := newCLIFixture(t, false)
	broken := `PLUGIN = {name="broken", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) error("boom") end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`
	f.writePlugin(t, "broken", broken)

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"search", "--json", "nosuchsdk"}, "Plugin nosuchsdk is not installed"},
		{[]string{"search", "--json", "broken"}, "boom"},
		{[]string{"search", "--json"}, "sdk name is required"},
		{[]string{"search", "--json=maybe", "alpha"}, "invalid value"},
	} {
		name := strings.Join(tt.args, " ")
		r := f.run(t, tt.args...).mustFail(t, name)
		if r.stdout != "" {
			t.Errorf("%s wrote %q to stdout, want nothing", name, r.stdout)
		}
		mustContain(t, name+" stderr", r.stderr, tt.want)
	}
}

func TestSearchJSONRedirectsPluginOutputToStderr(t *testing.T) {
	noisyAvail := `print("noise: during load")
PLUGIN = {name="chatty", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx)
  print("noise: during Available")
  return {{version="1.0.0"}}
end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`
	f := newCLIFixture(t, false)
	f.writePlugin(t, "chatty", noisyAvail)

	r := f.run(t, "search", "--json", "chatty").mustSucceed(t, "search --json chatty")
	want := "{\n  \"sdks\": [\n    {\n      \"sdk\": \"chatty\",\n      \"versions\": [\n        {\n          \"version\": \"1.0.0\",\n          \"note\": null,\n          \"additions\": [],\n          \"installed\": false\n        }\n      ]\n    }\n  ]\n}\n"
	if r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
	mustContain(t, "stderr", r.stderr, "noise: during load", "noise: during Available")
}
