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
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// optionsPlugin writes the options that each install hook receives to the file
// "hooks" in the project, one line per hook with the names sorted. A value that
// is not a string is written with its type, and a missing table as "nil". While
// the project has a file "broken", PostInstall fails, and with a file "stuck" it
// removes that and never returns.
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
function PLUGIN:PostInstall(ctx)
  record("PostInstall", ctx.options)
  local broken = io.open("broken", "r")
  if broken ~= nil then broken:close() error("broken") end
  local stuck = io.open("stuck", "r")
  if stuck ~= nil then stuck:close() os.remove("stuck") while true do end end
end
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

// A blank version asks for nothing: `install --all` installs the version of the scope
// below it, with the attributes of that entry, and leaves the tool out if no scope
// sets a version, also when its plugin is not added.
func TestInstallAllSkipsABlankVersionForTheOneBelow(t *testing.T) {
	for name, blank := range map[string]string{
		"empty":                     `""`,
		"whitespace":                `" "`,
		"attributes and no version": `{ vendor = "project" }`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", optionsPlugin)
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = "+blank+"\nnotadded = "+blank+"\n"), 0644))

			out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all without a version").output()
			mustContain(t, "install --all without a version", out, "already installed")

			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"global\" }\n"), 0644))
			f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all")
			if _, err := os.Stat(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0")); err != nil {
				t.Errorf("install --all did not install the version of the global entry: %v", err)
			}
			want := "PreInstall: vendor=global\nPostInstall: vendor=global\n"
			if got := readFile(t, filepath.Join(f.work, "hooks")); got != want {
				t.Errorf("options the hooks received:\n%swant:\n%s", got, want)
			}
		})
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

// A reinstall that fails puts the old version back, receipt included, so the next one
// makes the same variant or copy.
func TestReinstallRepeatsAfterAFailure(t *testing.T) {
	for _, tc := range []struct {
		version string
		install []string
	}{
		{"1.0.0", []string{"install", "--all", "--yes"}},
		{"mine", []string{"install", "--as", "mine", "alpha"}},
	} {
		t.Run(tc.version, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", optionsPlugin)
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"acme\" }\n"), 0644))
			f.run(t, tc.install...).mustSucceed(t, "install")
			receipt := filepath.Join(f.shared, "cache", "alpha", "v-"+tc.version, ".vfox-receipt.json")
			before := receiptWithoutTime(t, receipt)

			broken := filepath.Join(f.work, "broken")
			must(t, os.WriteFile(broken, nil, 0644))
			for range 2 {
				f.run(t, "install", "--reinstall", "alpha@"+tc.version).mustFail(t, "install --reinstall")
			}
			must(t, os.Remove(broken))
			hooks := filepath.Join(f.work, "hooks")
			must(t, os.Remove(hooks))
			f.run(t, "install", "--reinstall", "alpha@"+tc.version).mustSucceed(t, "install --reinstall")

			if got, want := readFile(t, hooks), "PreInstall: vendor=acme\nPostInstall: vendor=acme\n"; got != want {
				t.Errorf("options the hooks received:\n%swant:\n%s", got, want)
			}
			if after := receiptWithoutTime(t, receipt); !reflect.DeepEqual(before, after) {
				t.Errorf("receipt after the reinstall:\n%v\nwant:\n%v", after, before)
			}
			if kept := filepath.Join(f.shared, "cache", "alpha", ".v-"+tc.version+".receipt"); exists(kept) {
				t.Errorf("%s is still there after the reinstall", kept)
			}
		})
	}
}

// The receipt that a failed reinstall of vfox 1.1.1 kept describes the old version, so
// it goes when something else takes the name: doctor must not suggest to reinstall from it.
func TestAnotherInstallDropsTheReceiptOfAFailedReinstall(t *testing.T) {
	for _, tc := range []struct {
		name, version string
		before, after []string
	}{
		{"install --all", "1.0.0", []string{"install", "--all", "--yes"}, []string{"install", "--all", "--yes"}},
		{"install --as", "mine", []string{"install", "--as", "mine", "alpha"}, []string{"install", "--as", "mine", "alpha@2.0.0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			kept := f.failReinstall(t, tc.version, tc.before...)
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"other\" }\n"), 0644))

			f.interruptInstall(t, tc.after...)
			if exists(kept) {
				t.Errorf("%s is still there after another install", kept)
			}
			out := f.run(t, "doctor").stdout
			mustContain(t, "doctor", out, "sdk.install-interrupted  alpha@"+tc.version)
			if strings.Contains(out, "--reinstall") {
				t.Errorf("doctor suggests to reinstall the old version:\n%s", out)
			}
		})
	}

	t.Run("link", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		kept := f.failReinstall(t, "1.0.0", "install", "--all", "--yes")
		f.run(t, "link", "alpha@1.0.0", f.external(t, "alpha")).mustSucceed(t, "link")
		if exists(kept) {
			t.Errorf("%s is still there after a link", kept)
		}
	})
}

// failReinstall installs a version of alpha with the option vendor=acme and leaves what
// vfox 1.1.1 left of it when its reinstall failed: the receipt, whose path it returns.
func (f *cliFixture) failReinstall(t *testing.T, version string, install ...string) string {
	t.Helper()
	f.writePlugin(t, "alpha", optionsPlugin)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"acme\" }\n"), 0644))
	f.run(t, install...).mustSucceed(t, "install")
	dir := filepath.Join(f.shared, "cache", "alpha", "v-"+version)
	kept := filepath.Join(f.shared, "cache", "alpha", ".v-"+version+".receipt")
	must(t, os.Rename(filepath.Join(dir, ".vfox-receipt.json"), kept))
	must(t, os.RemoveAll(dir))
	return kept
}

// interruptInstall runs `vfox <args>` with optionsPlugin and kills it in PostInstall.
func (f *cliFixture) interruptInstall(t *testing.T, args ...string) {
	t.Helper()
	stuck := filepath.Join(f.work, "stuck")
	must(t, os.WriteFile(stuck, nil, 0644))
	exe, err := os.Executable()
	must(t, err)
	ctx, kill := context.WithTimeout(context.Background(), time.Minute)
	defer kill()
	cmd := f.command(ctx, exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	must(t, cmd.Start())
	for exists(stuck) && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Errorf("vfox %s did not reach PostInstall", strings.Join(args, " "))
	}
	kill()
	_ = cmd.Wait()
}

func receiptWithoutTime(t *testing.T, path string) map[string]any {
	t.Helper()
	var receipt map[string]any
	must(t, json.Unmarshal([]byte(readFile(t, path)), &receipt))
	delete(receipt, "installedAt")
	return receipt
}

// With the only other version gone, the directory of the SDK stays for the reinstall.
func TestUninstallLeavesTheReceiptOfAFailedReinstall(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", optionsPlugin)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"acme\" }\n"), 0644))
	f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all")
	f.run(t, "install", "alpha@2.0.0").mustSucceed(t, "install")
	broken := filepath.Join(f.work, "broken")
	must(t, os.WriteFile(broken, nil, 0644))
	f.run(t, "install", "--reinstall", "alpha@1.0.0").mustFail(t, "install --reinstall")
	must(t, os.Remove(broken))
	f.run(t, "uninstall", "alpha@2.0.0").mustSucceed(t, "uninstall")

	hooks := filepath.Join(f.work, "hooks")
	must(t, os.Remove(hooks))
	f.run(t, "install", "--reinstall", "alpha@1.0.0").mustSucceed(t, "install --reinstall")
	if got, want := readFile(t, hooks), "PreInstall: vendor=acme\nPostInstall: vendor=acme\n"; got != want {
		t.Errorf("options the hooks received:\n%swant:\n%s", got, want)
	}
}

// A version that is typed gets no options, so where the entry has some, the commands
// that exec and doctor name are those that pass them.
func TestInstallHintsPassTheToolOptions(t *testing.T) {
	const typed, all = "vfox install alpha@1.0.0", "vfox install --all"
	for _, tc := range []struct{ name, entry, global, want string }{
		{"options", `{ version = "1.0.0", vendor = "acme" }`, "", all},
		{"no options", `{ version = "1.0.0", unlink = true }`, "", typed},
		{"a plain version", `"1.0.0"`, "", typed},
		{"options below a blank version", `""`, `{ version = "1.0.0", vendor = "acme" }`, all},
		{"no options below a blank version", `{ vendor = "acme" }`, `"1.0.0"`, typed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", optionsPlugin)
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = "+tc.entry+"\n"), 0644))
			if tc.global != "" {
				must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = "+tc.global+"\n"), 0644))
			}

			res := f.run(t, "exec", "alpha", "--", "alpha")
			mustContain(t, "exec stderr", res.stderr, "Install it with '"+tc.want+"'")
			mustContain(t, "doctor", f.run(t, "doctor").stdout, "sdk.not-installed", "fix: "+tc.want+"\n")

			installs := filepath.Join(f.shared, "cache", "alpha")
			must(t, os.MkdirAll(installs, 0755))
			must(t, os.WriteFile(filepath.Join(installs, ".v-1.0.0.installing"), nil, 0600))
			mustContain(t, "doctor", f.run(t, "doctor").stdout, "sdk.install-interrupted", "fix: "+tc.want+"\n")

			// What was interrupted is a reinstall.
			must(t, os.WriteFile(filepath.Join(installs, ".v-1.0.0.receipt"), []byte("{}"), 0644))
			mustContain(t, "doctor", f.run(t, "doctor").stdout, "sdk.install-interrupted", "fix: vfox install --reinstall alpha@1.0.0\n")
		})
	}
}

// Where the file has to change before --all installs the right version, doctor says so
// and names no command that would install another one.
func TestDoctorNamesNoInstallThatDropsTheToolOptions(t *testing.T) {
	for _, version := range []string{"v1.0.0", "work"} {
		t.Run(version, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writeUserConfig(t, "aliases:\n  alpha:\n    work: 1.0.0\n")
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { version = \""+version+"\", vendor = \"acme\" }\n"), 0644))
			out := f.run(t, "doctor").stdout
			mustContain(t, "doctor", out, "sdk.not-installed", "version file must name 1.0.0")
			if strings.Contains(out, "fix: vfox install") {
				t.Errorf("doctor names an install:\n%s", out)
			}
		})
	}
}
