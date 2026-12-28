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

// optionsPlugin writes the options that each install hook receives to the file
// "hooks" in the project, one line per hook with the names sorted. A value that
// is not a string is written with its type, and a missing table as "nil".
const optionsPlugin = alphaPlugin + `
local function record(hook, options)
  local entries = {}
  if options == nil then
    entries[1] = "nil"
  else
    for name, value in pairs(options) do
      if type(value) ~= "string" then value = type(value) end
      entries[#entries + 1] = name .. "=" .. value
    end
    table.sort(entries)
  end
  local log = assert(io.open("hooks", "a"))
  log:write(hook, ": ", table.concat(entries, " "), "\n")
  log:close()
end
function PLUGIN:Available(ctx) record("Available", ctx.options) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) record("PreInstall", ctx.options) return {version=ctx.version} end
function PLUGIN:PostInstall(ctx) record("PostInstall", ctx.options) end
`

func TestInstallPassesToolOptionsToTheInstallHooks(t *testing.T) {
	const none = "PreInstall: \nPostInstall: \n"
	for _, tc := range []struct {
		name, global, project string
		args                  []string
		want                  string
	}{
		{
			name:    "strings, without version and unlink",
			project: `alpha = { version = "1.0.0", vendor = "acme", static = true, jobs = 4, unlink = true }`,
			args:    []string{"install", "--all", "--yes"},
			want:    "PreInstall: jobs=4 static=true vendor=acme\nPostInstall: jobs=4 static=true vendor=acme\n",
		},
		{
			name:    "an empty table for a plain version",
			project: `alpha = "1.0.0"`,
			args:    []string{"install", "--all", "--yes"},
			want:    none,
		},
		{
			name:    "the entry that wins, not merged with the others",
			global:  `alpha = { version = "2.0.0", mirror = "https://example.com", vendor = "other" }`,
			project: `alpha = { version = "1.0.0", vendor = "acme" }`,
			args:    []string{"install", "--all", "--yes"},
			want:    "PreInstall: vendor=acme\nPostInstall: vendor=acme\n",
		},
		{
			name:    "a tool spelled with capitals",
			project: `Alpha = { version = "1.0.0", vendor = "acme" }`,
			args:    []string{"install", "--all", "--yes"},
			want:    "PreInstall: vendor=acme\nPostInstall: vendor=acme\n",
		},
		{
			name:    "the entry of the project that the version is read from",
			project: `alpha = { version = "1.0.0", vendor = "acme", unlink = true }`,
			args:    []string{"install", "alpha"},
			want:    "PreInstall: vendor=acme\nPostInstall: vendor=acme\n",
		},
		{
			name:    "that entry for a copy too",
			project: `alpha = { version = "1.0.0", vendor = "acme" }`,
			args:    []string{"install", "--as", "mine", "alpha"},
			want:    "PreInstall: vendor=acme\nPostInstall: vendor=acme\n",
		},
		{
			name:    "none for a version that was typed",
			project: `alpha = { version = "1.0.0", vendor = "acme" }`,
			args:    []string{"install", "alpha@1.0.0"},
			want:    none,
		},
		{
			name:    "none for the version list",
			project: `alpha = { version = "1.0.0", vendor = "acme" }`,
			args:    []string{"search", "alpha"},
			want:    "Available: nil\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", optionsPlugin)
			if tc.global != "" {
				must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\n"+tc.global+"\n"), 0644))
			}
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\n"+tc.project+"\n"), 0644))

			f.run(t, tc.args...).mustSucceed(t, tc.name)
			if got := readFile(t, filepath.Join(f.work, "hooks")); got != tc.want {
				t.Errorf("options the hooks received:\n%swant:\n%s", got, tc.want)
			}
		})
	}
}

// Two tools of one file must not get each other's options.
func TestInstallAllKeepsTheOptionsOfEachTool(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "alpha", optionsPlugin)
	f.writePlugin(t, "beta", optionsPlugin)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte(`[tools]
alpha = { version = "1.0.0", vendor = "acme" }
beta = { version = "1.0.0", flavor = "zts" }
`), 0644))

	f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all")
	want := "PreInstall: vendor=acme\nPostInstall: vendor=acme\nPreInstall: flavor=zts\nPostInstall: flavor=zts\n"
	if got := readFile(t, filepath.Join(f.work, "hooks")); got != want {
		t.Errorf("options the hooks received:\n%swant:\n%s", got, want)
	}
}

// A reinstall makes the variant that is installed again, whatever .vfox.toml says by
// then, and records the same options, so that the next one does too.
func TestReinstallRepeatsTheRecordedOptions(t *testing.T) {
	const (
		acme = "PreInstall: vendor=acme\nPostInstall: vendor=acme\n"
		none = "PreInstall: \nPostInstall: \n"
	)
	for _, tc := range []struct {
		name            string
		install         []string
		reinstall, want string
	}{
		{"install --all", []string{"install", "--all", "--yes"}, "alpha@1.0.0", acme},
		{"install --as", []string{"install", "--as", "mine", "alpha"}, "alpha@mine", acme},
		{"the version comes from the entry again", []string{"install", "alpha"}, "alpha", acme},
		{"installed without options", []string{"install", "alpha@1.0.0"}, "alpha", none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", optionsPlugin)
			config := filepath.Join(f.work, ".vfox.toml")
			hooks := filepath.Join(f.work, "hooks")
			must(t, os.WriteFile(config, []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"acme\" }\n"), 0644))
			f.run(t, tc.install...).mustSucceed(t, tc.name)
			must(t, os.WriteFile(config, []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"other\" }\n"), 0644))

			for range 2 {
				must(t, os.Remove(hooks))
				f.run(t, "install", "--reinstall", tc.reinstall).mustSucceed(t, "install --reinstall")
				if got := readFile(t, hooks); got != tc.want {
					t.Fatalf("options the hooks received:\n%swant:\n%s", got, tc.want)
				}
			}
		})
	}
}

// A receipt that says nothing about options is from an older vfox. Only then does a
// reinstall take them from the entry, if that is where the version comes from.
func TestReinstallWithoutRecordedOptions(t *testing.T) {
	for _, tc := range []struct{ arg, want string }{
		{"alpha", "PreInstall: vendor=acme\nPostInstall: vendor=acme\n"},
		{"alpha@1.0.0", "PreInstall: \nPostInstall: \n"},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", optionsPlugin)
			f.run(t, "install", "alpha@1.0.0").mustSucceed(t, "install")
			receipt := filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", ".vfox-receipt.json")
			must(t, os.WriteFile(receipt, []byte(`{"schema":1,"sdk":"alpha","version":"1.0.0","origin":"installed"}`), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"acme\" }\n"), 0644))
			hooks := filepath.Join(f.work, "hooks")
			must(t, os.Remove(hooks))

			f.run(t, "install", "--reinstall", tc.arg).mustSucceed(t, "install --reinstall")
			if got := readFile(t, hooks); got != tc.want {
				t.Errorf("options the hooks received:\n%swant:\n%s", got, tc.want)
			}
		})
	}
}
