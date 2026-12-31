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
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// channelPlugin resolves the channel stable to THETA_STABLE, or to 3.2.0, and 3 to
// 3.2.0. THETA_FAIL makes PreInstall fail as without a network, and THETA_URL is what
// it gives as the download. PreUse answers THETA_USE, or fails if that is "error".
const channelPlugin = `PLUGIN = {name="theta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local function env(name)
  local value = os.getenv(name)
  if value ~= "" then return value end
end
function PLUGIN:Available(ctx) return {{version="9.0.0"}} end
function PLUGIN:PreInstall(ctx)
  if env("THETA_FAIL") == "nothing" then return nil end
  if env("THETA_FAIL") == "no version" then return {} end
  if env("THETA_FAIL") then error("no route to host") end
  local version = ctx.version
  if version == "stable" or version == "vnext" or version == "next" then version = env("THETA_STABLE") or "3.2.0" end
  if version == "3" then version = "3.2.0" end
  return {version=version, url=env("THETA_URL")}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:Paths(ctx) return {paths={include=ctx.path .. "/bin", lib=ctx.path .. "/bin"}} end
`

const channelPreUse = `function PLUGIN:PreUse(ctx)
  print("PreUse " .. ctx.version)
  local answer = env("THETA_USE")
  if answer == "error" then error("the channel list is damaged") end
  if answer == "same" then return {version=ctx.version} end
  if ctx.version == "stable" or ctx.version == "3" then return {version=answer} end
end
`

func newChannelFixture(t *testing.T, preUse bool) *cliFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	source := channelPlugin
	if preUse {
		source += channelPreUse
	}
	f.writePlugin(t, "theta", source)
	return f
}

// channel installs theta@stable while the channel points to version.
func (f *cliFixture) channel(t *testing.T, version string) {
	t.Helper()
	f.env["THETA_STABLE"] = version
	installWith(t, f, "theta", "stable", version)
}

func (f *cliFixture) thetaDir(version string) string {
	return filepath.Join(f.shared, "cache", "theta", "v-"+version)
}

func (f *cliFixture) thetaVersions(t *testing.T) string {
	t.Helper()
	dirs, err := filepath.Glob(f.thetaDir("*"))
	must(t, err)
	for i, dir := range dirs {
		dirs[i] = strings.TrimPrefix(filepath.Base(dir), "v-")
	}
	slices.Sort(dirs)
	return strings.Join(dirs, " ")
}

// installFromFile runs `install --all` in a project whose version file asks for version.
func (f *cliFixture) installFromFile(t *testing.T, version string) {
	t.Helper()
	writeTools(t, f.work, "theta", version)
	f.run(t, "install", "--all", "-y").mustSucceed(t, "install --all")
	must(t, os.Remove(filepath.Join(f.work, ".vfox.toml")))
}

func (f *cliFixture) damageReceipt(t *testing.T, version string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(f.thetaDir(version), ".vfox-receipt.json"), []byte("{"), 0644))
}

func TestCommandsAcceptTheNameAVersionWasInstalledAs(t *testing.T) {
	for _, tt := range []struct {
		name, arg, want string
		preUse          bool
		setup           func(t *testing.T, f *cliFixture)
	}{
		{name: "one version", arg: "stable", want: "3.2.0"},
		{name: "the newest of several", arg: "stable", want: "3.10.0", setup: func(t *testing.T, f *cliFixture) {
			f.channel(t, "3.10.0")
			f.channel(t, "3.3.0")
		}},
		{name: "PreUse gives no answer", arg: "stable", want: "3.2.0", preUse: true},
		{name: "PreUse gives the name back", arg: "stable", want: "3.2.0", preUse: true, setup: func(t *testing.T, f *cliFixture) {
			f.env["THETA_USE"] = "same"
		}},
		{name: "PreUse answers a version that is not installed", arg: "stable", want: "3.2.0", preUse: true, setup: func(t *testing.T, f *cliFixture) {
			f.env["THETA_USE"] = "4.0.0"
		}},
		{name: "PreUse answers an installed version", arg: "stable", want: "3.1.0", preUse: true, setup: func(t *testing.T, f *cliFixture) {
			installWith(t, f, "theta", "3.1.0", "3.1.0")
			f.env["THETA_USE"] = "3.1.0"
		}},
		{name: "an alias", arg: "stable", want: "3.1.0", setup: func(t *testing.T, f *cliFixture) {
			installWith(t, f, "theta", "3.1.0", "3.1.0")
			f.run(t, "alias", "set", "theta", "stable", "3.1.0").mustSucceed(t, "alias set")
		}},
		{name: "a linked version", arg: "stable", want: "stable", setup: func(t *testing.T, f *cliFixture) {
			f.run(t, "link", "theta@stable", f.external(t, "thetatool")).mustSucceed(t, "link")
		}},
		{name: "a copy made under the name", arg: "stable", want: "stable", setup: func(t *testing.T, f *cliFixture) {
			installWith(t, f, "theta", "3.1.0", "stable", "--as", "stable")
		}},
		{name: "a prefix match that is newer", arg: "3", want: "3.5.0", setup: func(t *testing.T, f *cliFixture) {
			f.run(t, "uninstall", "theta@3.2.0").mustSucceed(t, "uninstall")
			installWith(t, f, "theta", "3", "3.2.0")
			installWith(t, f, "theta", "3.5.0", "3.5.0")
		}},
		{name: "a leading v", arg: "vstable", want: "3.2.0"},
		{name: "a name with a v from a version file", arg: "vnext", want: "4.1.0", setup: func(t *testing.T, f *cliFixture) {
			f.env["THETA_STABLE"] = "4.1.0"
			f.installFromFile(t, "vnext")
			must(t, os.MkdirAll(filepath.Join(f.thetaDir("4.1.0"), "theta-4.1.0", "bin"), 0755))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newChannelFixture(t, tt.preUse)
			f.channel(t, "3.2.0")
			if tt.setup != nil {
				tt.setup(t, f)
			}
			arg := "theta@" + tt.arg

			r := f.run(t, "info", arg).mustSucceed(t, "info")
			if got := strings.TrimSpace(r.stdout); got != f.thetaDir(tt.want) {
				t.Errorf("info printed %q, want %q", got, f.thetaDir(tt.want))
			}
			r = f.run(t, "info", "--json", arg).mustSucceed(t, "info --json")
			var data versionJSON
			if err := json.Unmarshal([]byte(r.stdout), &data); err != nil || data.Version != tt.want || !data.Installed {
				t.Errorf("info --json gave version %q, installed %v (%v), want %s", data.Version, data.Installed, err, tt.want)
			}
			r = f.run(t, "info", "--format", "{{.Version}}", arg).mustSucceed(t, "info --format")
			if r.stdout != tt.want {
				t.Errorf("info --format printed %q, want %q", r.stdout, tt.want)
			}
			if tt.want != "stable" { // a linked SDK is somewhere else
				want := filepath.Join(f.thetaDir(tt.want), "theta-"+tt.want, "bin")
				for _, command := range []string{"include-path", "lib-path"} {
					r = f.run(t, command, arg).mustSucceed(t, command)
					if got := strings.TrimSpace(r.stdout); got != want {
						t.Errorf("%s printed %q, want %q", command, got, want)
					}
				}
			}

			for _, scope := range []string{"-g", "-p"} {
				r = f.run(t, "use", scope, arg).mustSucceed(t, "use "+scope)
				mustContain(t, "use", colorSequence.ReplaceAllString(r.stdout, ""), "Now using theta@"+tt.want+".")
			}
			for _, dir := range []string{f.userHome, f.work} {
				mustContain(t, "the version file in "+dir, readFile(t, filepath.Join(dir, ".vfox.toml")), `theta = "`+tt.want+`"`)
			}
		})
	}
}

func TestNamesNoVersionWasInstalledAsAreNotInstalled(t *testing.T) {
	withoutReceipt := func(t *testing.T, f *cliFixture) {
		f.channel(t, "3.2.0")
		must(t, os.Remove(filepath.Join(f.thetaDir("3.2.0"), ".vfox-receipt.json")))
	}
	for _, tt := range []struct {
		name, arg string
		setup     func(t *testing.T, f *cliFixture)
	}{
		{"without a receipt", "stable", withoutReceipt},
		{"another name", "beta", func(t *testing.T, f *cliFixture) { f.channel(t, "3.2.0") }},
		{"another case", "Stable", func(t *testing.T, f *cliFixture) { f.channel(t, "3.2.0") }},
		{"a copy", "stable", func(t *testing.T, f *cliFixture) {
			installWith(t, f, "theta", "stable", "3.2.0-db", "--as", "3.2.0-db")
		}},
		{"a link whose target is gone", "stable", func(t *testing.T, f *cliFixture) {
			f.channel(t, "3.2.0")
			external := f.external(t, "thetatool")
			f.run(t, "link", "theta@stable", external).mustSucceed(t, "link")
			must(t, os.RemoveAll(external))
		}},
		{"an alias for a version that is gone", "stable", func(t *testing.T, f *cliFixture) {
			f.channel(t, "3.2.0")
			f.writeUserConfig(t, "aliases:\n  theta:\n    stable: 1.0.0\n")
		}},
		{"system", "system", func(t *testing.T, f *cliFixture) {
			f.channel(t, "3.2.0")
			receipt := filepath.Join(f.thetaDir("3.2.0"), ".vfox-receipt.json")
			must(t, os.WriteFile(receipt, []byte(strings.Replace(readFile(t, receipt), `"stable"`, `"system"`, 1)), 0644))
		}},
		{"latest", "latest", func(t *testing.T, f *cliFixture) {
			f.channel(t, "3.2.0")
			receipt := filepath.Join(f.thetaDir("3.2.0"), ".vfox-receipt.json")
			must(t, os.WriteFile(receipt, []byte(strings.Replace(readFile(t, receipt), `"stable"`, `"latest"`, 1)), 0644))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newChannelFixture(t, false)
			tt.setup(t, f)
			before := f.thetaVersions(t)
			arg := "theta@" + tt.arg
			if tt.arg != "system" { // selects the SDK outside of vfox
				r := f.run(t, "use", "-g", arg).mustFail(t, "use")
				mustContain(t, "use", r.stderr, "is not installed")
			}
			r := f.run(t, "info", arg).mustSucceed(t, "info")
			if r.stdout != "notfound\n" || r.stderr != "" {
				t.Errorf("info printed %q and %q, want notfound", r.stdout, r.stderr)
			}
			mustContain(t, "include-path", f.run(t, "include-path", arg).mustFail(t, "include-path").stderr, "is not installed")
			if tt.name == "a link whose target is gone" {
				return // uninstall removes the link
			}
			mustContain(t, "uninstall", f.run(t, "uninstall", arg).mustFail(t, "uninstall").stderr, "is not installed")
			if after := f.thetaVersions(t); after != before {
				t.Errorf("uninstall left %q of %q", after, before)
			}
		})
	}
}

func TestUseDoesNotLookUpTheNameInAVersionFile(t *testing.T) {
	f := newChannelFixture(t, false)
	f.channel(t, "3.2.0")
	writeTools(t, f.work, "theta", "stable")

	r := f.run(t, "use", "theta").mustFail(t, "use theta")
	mustContain(t, "use", r.stderr, "theta@stable is not installed")
	f.run(t, "use", "-s", "theta@stable").mustSucceed(t, "use -s theta@stable")
}

func TestUseListAcceptsTheNameAVersionWasInstalledAs(t *testing.T) {
	f := newChannelFixture(t, false)
	f.channel(t, "3.2.0")
	f.channel(t, "3.10.0")
	f.installOnDisk(t, "plain", "1.0.0", "plaintool")

	f.run(t, "use", "-p", "theta@stable", "plain@1.0.0").mustSucceed(t, "use -p theta@stable plain@1.0.0")
	config := readFile(t, filepath.Join(f.work, ".vfox.toml"))
	mustContain(t, "the version file", config, `theta = "3.10.0"`, `plain = "1.0.0"`)

	// The name in the version file is not typed, so it is not looked up in a list either.
	writeTools(t, f.work, "theta", "stable")
	r := f.run(t, "use", "-g", "theta", "plain@1.0.0").mustFail(t, "use -g theta plain@1.0.0")
	mustContain(t, "use", r.stderr, "theta@stable is not installed", "failed to use: theta\n")
}

func TestUseReportsAFailingPreUseForARequestedName(t *testing.T) {
	f := newChannelFixture(t, true)
	f.channel(t, "3.2.0")
	f.env["THETA_USE"] = "error"

	for _, command := range [][]string{{"use", "-g"}, {"include-path"}, {"uninstall"}} {
		r := f.run(t, append(command, "theta@stable")...).mustFail(t, command[0])
		mustContain(t, command[0], r.stderr, "the channel list is damaged")
	}
	r := f.run(t, "info", "--json", "theta@stable").mustSucceed(t, "info")
	mustContain(t, "info", r.stdout, `"installed": false`)
	mustContain(t, "info", r.stderr, "the channel list is damaged")
	if got := f.thetaVersions(t); got != "3.2.0" {
		t.Errorf("installed versions = %q, want 3.2.0", got)
	}
}

func TestUninstallByTheNameAVersionWasInstalledAs(t *testing.T) {
	for _, tt := range []struct {
		name, arg string
		preUse    bool
		setup     func(t *testing.T, f *cliFixture)
		refusal   string // what a refusal says; nothing is removed then
		left      string
	}{
		{name: "one version", arg: "stable", left: "3.1.0"},
		{name: "a leading v", arg: "vstable", left: "3.1.0"},
		{name: "several versions", arg: "stable", left: "3.1.0 3.2.0 3.3.0",
			setup:   func(t *testing.T, f *cliFixture) { f.channel(t, "3.3.0") },
			refusal: "theta@stable matches several installed versions: 3.3.0, 3.2.0. Uninstall one of them by its version."},
		{name: "use selects another one by prefix", arg: "3", left: "3.1.0 3.2.0 3.5.0",
			setup: func(t *testing.T, f *cliFixture) {
				f.run(t, "uninstall", "theta@3.2.0").mustSucceed(t, "uninstall")
				installWith(t, f, "theta", "3", "3.2.0")
				installWith(t, f, "theta", "3.5.0", "3.5.0")
			},
			refusal: "theta@3 matches several installed versions: 3.5.0, 3.2.0."},
		{name: "use selects another one by PreUse", arg: "stable", preUse: true, left: "3.1.0 3.2.0",
			setup:   func(t *testing.T, f *cliFixture) { f.env["THETA_USE"] = "3.1.0" },
			refusal: "theta@stable matches several installed versions: 3.2.0, 3.1.0."},
		{name: "a partial version nothing was installed as", arg: "3.1", left: "3.1.0 3.2.0",
			refusal: "is not installed"},
		{name: "names with and without a v", arg: "vnext", left: "3.1.0 3.2.0 4.1.0 4.2.0",
			setup: func(t *testing.T, f *cliFixture) {
				f.env["THETA_STABLE"] = "4.1.0"
				f.installFromFile(t, "vnext")
				f.env["THETA_STABLE"] = "4.2.0"
				f.run(t, "install", "theta@vnext").mustSucceed(t, "install")
			},
			refusal: "theta@vnext matches several installed versions: 4.2.0, 4.1.0."},
		{name: "a receipt that cannot be read", arg: "stable", left: "3.1.0 3.2.0",
			setup:   func(t *testing.T, f *cliFixture) { f.damageReceipt(t, "3.1.0") },
			refusal: "cannot read the receipt of theta@3.1.0"},
		{name: "several versions and a receipt that cannot be read", arg: "stable", left: "3.1.0 3.2.0 3.3.0",
			setup: func(t *testing.T, f *cliFixture) {
				f.channel(t, "3.3.0")
				f.damageReceipt(t, "3.1.0")
			},
			refusal: "theta@stable was not uninstalled, name one of the versions instead (theta@3.3.0, theta@3.2.0): "},
		{name: "several versions and a PreUse that fails", arg: "stable", preUse: true, left: "3.1.0 3.2.0 3.3.0",
			setup: func(t *testing.T, f *cliFixture) {
				f.channel(t, "3.3.0")
				f.env["THETA_USE"] = "error"
			},
			refusal: "theta@stable was not uninstalled, name one of the versions instead (theta@3.3.0, theta@3.2.0): "},
		{name: "several versions and a plugin that does not load", arg: "stable", left: "3.1.0 3.2.0 3.3.0",
			setup: func(t *testing.T, f *cliFixture) {
				f.channel(t, "3.3.0")
				f.writePlugin(t, "theta", "this is not lua")
			},
			refusal: "theta@stable was not uninstalled, name one of the versions instead (theta@3.3.0, theta@3.2.0): "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newChannelFixture(t, tt.preUse)
			installWith(t, f, "theta", "3.1.0", "3.1.0")
			f.channel(t, "3.2.0")
			if tt.setup != nil {
				tt.setup(t, f)
			}
			r := f.run(t, "uninstall", "theta@"+tt.arg)
			if tt.refusal != "" {
				mustContain(t, "uninstall", r.mustFail(t, "uninstall").stderr, tt.refusal)
			} else {
				mustContain(t, "uninstall", r.mustSucceed(t, "uninstall").stdout, "Uninstalled theta@3.2.0 successfully!")
			}
			if got := f.thetaVersions(t); got != tt.left {
				t.Errorf("uninstall left %q, want %q", got, tt.left)
			}
		})
	}

	t.Run("the global version", func(t *testing.T) {
		f := newChannelFixture(t, false)
		installWith(t, f, "theta", "3.1.0", "3.1.0")
		f.channel(t, "3.2.0")
		f.run(t, "alias", "set", "theta", "mine", "3.2.0").mustSucceed(t, "alias set")
		f.run(t, "use", "-g", "theta@stable").mustSucceed(t, "use")
		r := f.run(t, "uninstall", "theta@stable").mustSucceed(t, "uninstall")
		mustContain(t, "uninstall", r.stdout, "Removed the alias(es) mine of theta@3.2.0.")
		mustContain(t, "the global version file", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `theta = "3.1.0"`)
		f.run(t, "uninstall", "theta@stable").mustFail(t, "a second uninstall")
		if got := f.thetaVersions(t); got != "3.1.0" {
			t.Errorf("a second uninstall left %q, want 3.1.0", got)
		}
	})
}

func TestAnUnreadableInstallationIsNotTakenForAnotherName(t *testing.T) {
	check := func(t *testing.T, f *cliFixture, reason string) {
		t.Helper()
		for _, command := range [][]string{{"use", "-g"}, {"include-path"}, {"uninstall"}} {
			r := f.run(t, append(command, "theta@stable")...).mustFail(t, command[0])
			mustContain(t, command[0], r.stderr, "theta@stable is not installed; vfox cannot tell what every version of theta was installed as: ", reason)
		}
		r := f.run(t, "info", "--json", "theta@stable").mustSucceed(t, "info")
		mustContain(t, "info", r.stdout, `"installed": false`)
		mustContain(t, "info", r.stderr, reason)
	}

	t.Run("damaged receipt", func(t *testing.T) {
		f := newChannelFixture(t, false)
		f.channel(t, "3.2.0")
		f.damageReceipt(t, "3.2.0")
		check(t, f, "cannot read the receipt of theta@3.2.0: parse ")
		f.run(t, "use", "-g", "theta@3.2.0").mustSucceed(t, "use by version")
	})
	t.Run("empty receipt", func(t *testing.T) {
		f := newChannelFixture(t, false)
		f.channel(t, "3.2.0")
		must(t, os.WriteFile(filepath.Join(f.thetaDir("3.2.0"), ".vfox-receipt.json"), []byte("null"), 0644))
		check(t, f, "cannot read the receipt of theta@3.2.0: ")
	})
	t.Run("receipt that links to nowhere", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("needs a symbolic link")
		}
		f := newChannelFixture(t, false)
		f.channel(t, "3.2.0")
		receipt := filepath.Join(f.thetaDir("3.2.0"), ".vfox-receipt.json")
		must(t, os.Remove(receipt))
		must(t, os.Symlink(filepath.Join(f.root, "nowhere"), receipt))
		check(t, f, "cannot read the receipt of theta@3.2.0: ")
	})
	t.Run("damaged receipt of a copy", func(t *testing.T) {
		f := newChannelFixture(t, false)
		f.channel(t, "3.2.0")
		installWith(t, f, "theta", "stable", "3.2.0-db", "--as", "3.2.0-db")
		f.damageReceipt(t, "3.2.0-db")
		f.run(t, "uninstall", "theta@stable").mustSucceed(t, "uninstall")
		if got := f.thetaVersions(t); got != "3.2.0-db" {
			t.Errorf("uninstall left %q, want the copy", got)
		}
	})
	for _, tt := range []struct {
		name, path string
		mode       os.FileMode
	}{
		{"receipt without permission", "v-3.2.0/.vfox-receipt.json", 0},
		{"version without permission", "v-3.2.0", 0},
		{"SDK directory that cannot be listed", ".", 0300},
		{"SDK directory that cannot be entered", ".", 0600},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("needs a file mode that keeps the user out")
			}
			f := newChannelFixture(t, false)
			f.channel(t, "3.2.0")
			path := filepath.Join(filepath.Dir(f.thetaDir("3.2.0")), tt.path)
			must(t, os.Chmod(path, tt.mode))
			t.Cleanup(func() { _ = os.Chmod(path, 0755) })
			check(t, f, "permission denied")
		})
	}
}

// The version the channel moved to may be half installed: the good one is all the user
// has then, and must not be taken for the only version installed as stable.
func TestAnIncompleteInstallationMayBeTheOneInstalledAsTheName(t *testing.T) {
	marker := func(f *cliFixture, version string) string {
		return filepath.Join(filepath.Dir(f.thetaDir(version)), ".v-"+version+".installing")
	}
	for _, tt := range []struct {
		name   string
		damage func(t *testing.T, f *cliFixture)
		usable bool // nothing suggests that 3.3.0 was installed as stable
	}{
		{name: "interrupted installation", damage: func(t *testing.T, f *cliFixture) {
			must(t, os.Remove(filepath.Join(f.thetaDir("3.3.0"), ".vfox-receipt.json")))
			must(t, os.WriteFile(marker(f, "3.3.0"), nil, 0644))
		}},
		{name: "interrupted before the version directory was made", damage: func(t *testing.T, f *cliFixture) {
			must(t, os.RemoveAll(f.thetaDir("3.3.0")))
			must(t, os.WriteFile(marker(f, "3.3.0"), nil, 0644))
		}},
		{name: "interrupted reinstallation", damage: func(t *testing.T, f *cliFixture) {
			dir := f.thetaDir("3.3.0")
			must(t, os.Rename(filepath.Join(dir, ".vfox-receipt.json"), filepath.Join(filepath.Dir(dir), ".v-3.3.0.receipt")))
			must(t, os.WriteFile(marker(f, "3.3.0"), nil, 0644))
		}},
		{name: "interrupted reinstallation with the old version moved aside", damage: func(t *testing.T, f *cliFixture) {
			dir := f.thetaDir("3.3.0")
			receipt, err := os.ReadFile(filepath.Join(dir, ".vfox-receipt.json"))
			must(t, err)
			must(t, os.WriteFile(filepath.Join(filepath.Dir(dir), ".v-3.3.0.receipt"), receipt, 0644))
			must(t, os.Rename(dir, filepath.Join(filepath.Dir(dir), ".v-3.3.0.previous")))
		}},
		{name: "failed reinstallation", damage: func(t *testing.T, f *cliFixture) {
			must(t, os.WriteFile(marker(f, "3.3.0"), nil, 0644))
			f.env["THETA_URL"] = "http://127.0.0.1:1/theta.tar.gz"
			f.run(t, "install", "--reinstall", "theta@3.3.0").mustFail(t, "install --reinstall")
			delete(f.env, "THETA_URL")
			if exists(f.thetaDir("3.3.0")) {
				t.Fatal("the failed reinstallation left the version directory")
			}
		}},
		{name: "failed reinstallation of another name", usable: true, damage: func(t *testing.T, f *cliFixture) {
			f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall")
			installWith(t, f, "theta", "3.3.0", "3.3.0")
			must(t, os.WriteFile(marker(f, "3.3.0"), nil, 0644))
			f.env["THETA_URL"] = "http://127.0.0.1:1/theta.tar.gz"
			f.run(t, "install", "--reinstall", "theta@3.3.0").mustFail(t, "install --reinstall")
			delete(f.env, "THETA_URL")
		}},
		{name: "the files are gone", damage: func(t *testing.T, f *cliFixture) {
			must(t, os.RemoveAll(filepath.Join(f.thetaDir("3.3.0"), "theta-3.3.0")))
		}},
		{name: "a link in place of the files leads nowhere", damage: func(t *testing.T, f *cliFixture) {
			main := filepath.Join(f.thetaDir("3.3.0"), "theta-3.3.0")
			must(t, os.RemoveAll(main))
			target := f.external(t)
			linkDirectory(t, target, main)
			must(t, os.RemoveAll(target))
		}},
		{name: "a linked version that is gone", usable: true, damage: func(t *testing.T, f *cliFixture) {
			f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall")
			external := f.external(t, "thetatool")
			f.run(t, "link", "theta@mine", external).mustSucceed(t, "link")
			must(t, os.RemoveAll(external))
		}},
		{name: "a copy without files and receipt", usable: true, damage: func(t *testing.T, f *cliFixture) {
			f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall")
			installWith(t, f, "theta", "stable", "db", "--as", "db")
			must(t, os.RemoveAll(filepath.Join(f.thetaDir("db"), "theta-db")))
			must(t, os.Remove(filepath.Join(f.thetaDir("db"), ".vfox-receipt.json")))
		}},
		{name: "a stray directory", usable: true, damage: func(t *testing.T, f *cliFixture) {
			f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall")
			must(t, os.MkdirAll(f.thetaDir(""), 0755))
			must(t, os.MkdirAll(filepath.Join(filepath.Dir(f.thetaDir("x")), ".v-3.3.0.removing-old"), 0755))
		}},
		{name: "installed as another name", usable: true, damage: func(t *testing.T, f *cliFixture) {
			f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall")
			installWith(t, f, "theta", "3.3.0", "3.3.0")
			must(t, os.RemoveAll(filepath.Join(f.thetaDir("3.3.0"), "theta-3.3.0")))
		}},
		{name: "interrupted copy", usable: true, damage: func(t *testing.T, f *cliFixture) {
			f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall")
			installWith(t, f, "theta", "stable", "db", "--as", "db")
			must(t, os.WriteFile(marker(f, "db"), nil, 0644))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newChannelFixture(t, false)
			f.channel(t, "3.2.0")
			f.channel(t, "3.3.0")
			tt.damage(t, f)
			const reason = "the installation of theta@3.3.0 is not complete"

			use := f.run(t, "use", "-g", "theta@stable").mustSucceed(t, "use")
			mustContain(t, "use", colorSequence.ReplaceAllString(use.stdout, ""), "Now using theta@3.2.0.")
			info := f.run(t, "info", "theta@stable").mustSucceed(t, "info")
			if got := strings.TrimSpace(info.stdout); got != f.thetaDir("3.2.0") {
				t.Errorf("info printed %q, want %q", got, f.thetaDir("3.2.0"))
			}
			uninstall := f.run(t, "uninstall", "theta@stable")
			if tt.usable {
				uninstall.mustSucceed(t, "uninstall")
				mustNotContain(t, "use and info", use.output()+info.stderr, "is not complete")
				return
			}
			mustContain(t, "use", use.stdout, reason)
			mustContain(t, "info", info.stderr, reason)
			mustContain(t, "uninstall", uninstall.mustFail(t, "uninstall").stderr, "theta@stable was not uninstalled", reason)
			if !exists(filepath.Join(f.thetaDir("3.2.0"), "theta-3.2.0")) {
				t.Error("uninstall removed the version that works")
			}
		})
	}
}

// A reinstallation is given the version, and the version keeps the name.
func TestAReinstalledVersionKeepsTheNameItWasInstalledAs(t *testing.T) {
	f := newChannelFixture(t, false)
	f.channel(t, "3.2.0")
	f.env["THETA_STABLE"] = "3.3.0" // the channel has moved on
	for range 2 {
		f.run(t, "install", "--reinstall", "theta@3.2.0").mustSucceed(t, "install --reinstall")
	}
	info := f.run(t, "info", "theta@stable").mustSucceed(t, "info")
	if got := strings.TrimSpace(info.stdout); got != f.thetaDir("3.2.0") {
		t.Errorf("info printed %q, want %q", got, f.thetaDir("3.2.0"))
	}
	f.run(t, "uninstall", "theta@stable").mustSucceed(t, "uninstall theta@stable")
	if got := f.thetaVersions(t); got != "" {
		t.Errorf("%q is still installed", got)
	}
}

// uninstall by version is the way out after a reinstallation that failed, for a user who
// does not want that version any more.
func TestUninstallAfterAFailedReinstallation(t *testing.T) {
	f := newChannelFixture(t, false)
	fail := func() {
		t.Helper()
		// Over an interrupted installation, there is nothing to go back to.
		marker := filepath.Join(filepath.Dir(f.thetaDir("3.3.0")), ".v-3.3.0.installing")
		must(t, os.WriteFile(marker, nil, 0644))
		f.env["THETA_URL"] = "http://127.0.0.1:1/theta.tar.gz"
		f.run(t, "install", "--reinstall", "theta@3.3.0").mustFail(t, "install --reinstall")
		delete(f.env, "THETA_URL")
	}
	f.channel(t, "3.2.0")
	f.channel(t, "3.3.0")
	fail()
	f.run(t, "uninstall", "theta@stable").mustFail(t, "uninstall theta@stable")

	r := f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall theta@3.3.0")
	mustContain(t, "uninstall", r.stdout, "Removed what was left of theta@3.3.0.")
	r = f.run(t, "use", "-g", "theta@stable").mustSucceed(t, "use theta@stable")
	mustNotContain(t, "use", r.output(), "is not complete")
	f.run(t, "uninstall", "theta@stable").mustSucceed(t, "uninstall theta@stable")

	// The directory of the SDK goes too, unless local files were kept in it.
	dir := filepath.Dir(f.thetaDir("3.3.0"))
	if exists(dir) {
		t.Errorf("%s is still there", dir)
	}
	f.channel(t, "3.3.0")
	fail()
	local := filepath.Join(dir, "kept-3.3.0-1", "file")
	must(t, os.MkdirAll(filepath.Dir(local), 0755))
	must(t, os.WriteFile(local, []byte("mine"), 0644))
	f.run(t, "uninstall", "theta@3.3.0").mustSucceed(t, "uninstall theta@3.3.0")
	if got := readFile(t, local); got != "mine" {
		t.Errorf("the local file holds %q", got)
	}
}

func TestUseSaysWhyABrokenInstallationOfTheNameIsNotUsed(t *testing.T) {
	f := newChannelFixture(t, false)
	f.channel(t, "3.2.0")
	must(t, os.MkdirAll(f.thetaDir("stable"), 0755))
	r := f.run(t, "use", "-g", "theta@stable").mustFail(t, "use")
	mustContain(t, "use", r.stderr, "theta@stable is not installed; the installation of theta@stable is not complete")
}

// goneDuringPreUse is a PreUse hook during which another process uninstalls 3.2.0.
const goneDuringPreUse = `function PLUGIN:PreUse(ctx)
  if ctx.version ~= "stable" and ctx.version ~= "3" then return end
  assert(os.rename(env("THETA_DIR") .. "/v-3.2.0", env("THETA_DIR") .. "/gone"))
  if env("THETA_USE") then return {version=env("THETA_USE")} end
end
`

// What PreUse or a prefix selects was not installed as the name, so it stays when the
// version that was is gone by then.
func TestUninstallByNameWhenTheVersionGoesMeanwhile(t *testing.T) {
	for _, tt := range []struct{ name, request, use, other string }{
		{"PreUse selects another version", "stable", "3.1.0", "3.1.0"},
		{"a prefix selects another version", "3", "", "3.5.0"},
		{"nothing is selected", "stable", "", "2.0.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.writePlugin(t, "theta", channelPlugin+goneDuringPreUse)
			installWith(t, f, "theta", tt.request, "3.2.0")
			installWith(t, f, "theta", tt.other, tt.other)
			f.env["THETA_USE"], f.env["THETA_DIR"] = tt.use, filepath.ToSlash(filepath.Dir(f.thetaDir("3.2.0")))

			r := f.run(t, "uninstall", "theta@"+tt.request).mustFail(t, "uninstall")
			mustContain(t, "uninstall", r.stderr, "is not installed")
			if got := f.thetaVersions(t); got != tt.other {
				t.Errorf("uninstall left %q, want %q", got, tt.other)
			}
		})
	}
}

func TestASecondUninstallOfAnAliasDoesNotRemoveAnotherVersion(t *testing.T) {
	f := newChannelFixture(t, false)
	installWith(t, f, "theta", "3.1.0", "3.1.0")
	f.channel(t, "3.2.0")
	f.run(t, "alias", "set", "theta", "stable", "3.1.0").mustSucceed(t, "alias set")
	keepFiles(t, filepath.Join(filepath.Dir(f.thetaDir("3.1.0")), ".v-3.1.0.removing"))

	r := f.run(t, "uninstall", "theta@stable").mustFail(t, "uninstall")
	mustContain(t, "uninstall", r.stderr, "could not delete all files of theta@3.1.0")
	r = f.run(t, "uninstall", "theta@stable").mustFail(t, "the second uninstall")
	mustContain(t, "the second uninstall", r.stderr, "name the version instead (theta@3.2.0)", "uninstall theta@3.1.0 again to delete them")
	if got := f.thetaVersions(t); got != "3.2.0" {
		t.Errorf("the second uninstall left %q, want 3.2.0", got)
	}

	// Installed again, 3.1.0 is not what is left of an uninstall.
	installWith(t, f, "theta", "3.1.0", "3.1.0")
	f.run(t, "uninstall", "theta@stable").mustSucceed(t, "uninstall once 3.1.0 is back")
	if got := f.thetaVersions(t); got != "3.1.0" {
		t.Errorf("uninstall left %q, want 3.1.0", got)
	}
}

func TestASecondUninstallOfAnAliasThatLeftLinks(t *testing.T) {
	skipUnlessPermissionsHold(t)
	f := newChannelFixture(t, false)
	installWith(t, f, "theta", "3.1.0", "3.1.0")
	f.channel(t, "3.2.0")
	f.run(t, "alias", "set", "theta", "stable", "3.1.0").mustSucceed(t, "alias set")
	f.run(t, "use", "-g", "theta@3.1.0").mustSucceed(t, "use")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), nil, 0644))
	defer lock(t, filepath.Join(f.userHome, "sdks"))()

	r := f.run(t, "uninstall", "theta@stable").mustFail(t, "uninstall")
	mustContain(t, "uninstall", r.stderr, "could not remove all links to theta@3.1.0")
	r = f.run(t, "uninstall", "theta@stable").mustFail(t, "the second uninstall")
	mustContain(t, "the second uninstall", r.stderr, "uninstall theta@3.1.0 again to delete them")
	if got := f.thetaVersions(t); got != "3.2.0" {
		t.Errorf("the second uninstall left %q, want 3.2.0", got)
	}
}

func TestUninstallByNameSeesAVersionDirectoryThatIsALink(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(t *testing.T, moved string)
		reason string // of a refusal
	}{
		{"it works", func(t *testing.T, moved string) {}, " is a link"},
		{"it leads nowhere", func(t *testing.T, moved string) {
			must(t, os.Rename(moved, moved+"-away"))
		}, " is a link, and there is no receipt behind it"},
		{"nothing is in it", func(t *testing.T, moved string) {
			must(t, os.RemoveAll(moved))
			must(t, os.Mkdir(moved, 0755))
		}, " is a link, and there is no receipt behind it"},
		{"its receipt is empty", func(t *testing.T, moved string) {
			must(t, os.WriteFile(filepath.Join(moved, ".vfox-receipt.json"), []byte("null"), 0644))
		}, " is a link: "},
		{"its receipt leads nowhere", func(t *testing.T, moved string) {
			if runtime.GOOS == "windows" {
				t.Skip("needs a symbolic link")
			}
			receipt := filepath.Join(moved, ".vfox-receipt.json")
			must(t, os.Rename(receipt, receipt+"-away"))
			must(t, os.Symlink(receipt+"-gone", receipt))
		}, " is a link: "},
		{"it is from before receipts existed", func(t *testing.T, moved string) {
			must(t, os.Remove(filepath.Join(moved, ".vfox-receipt.json")))
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newChannelFixture(t, false)
			f.channel(t, "3.2.0")
			f.channel(t, "3.3.0")
			moved := filepath.Join(f.root, "moved")
			must(t, os.Rename(f.thetaDir("3.3.0"), moved))
			linkDirectory(t, moved, f.thetaDir("3.3.0"))
			tt.change(t, moved)

			r := f.run(t, "uninstall", "theta@stable")
			want := "3.2.0 3.3.0"
			if tt.reason == "" {
				r.mustSucceed(t, "uninstall")
				want = "3.3.0"
			} else {
				mustContain(t, "uninstall", r.mustFail(t, "uninstall").stderr, f.thetaDir("3.3.0")+tt.reason)
			}
			if got := f.thetaVersions(t); got != want {
				t.Errorf("uninstall left %q, want %q", got, want)
			}
		})
	}
}

func TestUninstallByNameStopsWhenTheGlobalLinksCannotBeRead(t *testing.T) {
	skipUnlessPermissionsHold(t)
	f := newChannelFixture(t, false)
	installWith(t, f, "theta", "3.1.0", "3.1.0")
	f.channel(t, "3.2.0")
	f.run(t, "use", "-g", "theta@3.1.0").mustSucceed(t, "use")
	links := filepath.Join(f.userHome, "sdks")
	must(t, os.Chmod(links, 0))
	t.Cleanup(func() { _ = os.Chmod(links, 0755) })

	r := f.run(t, "uninstall", "theta@stable").mustFail(t, "uninstall")
	mustContain(t, "uninstall", r.stderr, "could not read the global links")
	if got := f.thetaVersions(t); got != "3.1.0 3.2.0" {
		t.Errorf("uninstall left %q, want both versions", got)
	}
}

// Without its PreUse hook, vfox cannot tell what `vfox use` selects for the name.
func TestUninstallByNameWithAPluginThatDoesNotLoad(t *testing.T) {
	f := newChannelFixture(t, false)
	installWith(t, f, "theta", "3.1.0", "3.1.0")
	f.channel(t, "3.2.0")
	f.writePlugin(t, "theta", "this is not lua")

	r := f.run(t, "uninstall", "theta@stable").mustFail(t, "uninstall by the name")
	mustContain(t, "uninstall", r.stderr, "theta@stable was not uninstalled, name the version instead (theta@3.2.0): ")
	r = f.run(t, "uninstall", "theta@beta").mustFail(t, "uninstall by a name nothing was installed as")
	mustContain(t, "uninstall", r.stderr, "is not installed")
	if got := f.thetaVersions(t); got != "3.1.0 3.2.0" {
		t.Errorf("uninstall left %q, want both versions", got)
	}

	f.run(t, "uninstall", "theta@3.2.0").mustSucceed(t, "uninstall by the version")
	if got := f.thetaVersions(t); got != "3.1.0" {
		t.Errorf("uninstall left %q, want 3.1.0", got)
	}
}

func TestExecFollowsAChannelUnlessThePluginCannotSay(t *testing.T) {
	newFixture := func(t *testing.T) *cliFixture {
		t.Helper()
		f := newChannelFixture(t, false)
		f.channel(t, "3.2.0")
		writeCommand(t, f.system, "anytool")
		return f
	}

	t.Run("the channel moved", func(t *testing.T) {
		f := newFixture(t)
		f.env["THETA_STABLE"] = "3.3.0"
		r := f.run(t, "exec", "theta@stable", "--", "anytool").mustSucceed(t, "exec")
		mustNotContain(t, "exec", r.stderr, "Using the installed")
		if got := f.thetaVersions(t); got != "3.2.0 3.3.0" {
			t.Errorf("installed versions = %q, want the release of the channel too", got)
		}
	})
	t.Run("PreInstall fails", func(t *testing.T) {
		f := newFixture(t)
		f.env["THETA_FAIL"] = "1"
		r := f.run(t, "exec", "theta@stable", "--", "thetatool").mustSucceed(t, "exec")
		mustContain(t, "exec", r.stderr, "no route to host", "Using the installed theta@3.2.0, which was installed as stable")

		for answer, reason := range map[string]string{"nothing": "no installable runtime provided", "no version": "no version number provided"} {
			f.env["THETA_FAIL"] = answer
			r = f.run(t, "exec", "theta@stable", "--", "thetatool").mustSucceed(t, "exec without an answer")
			mustContain(t, "exec", r.stderr, reason, "Using the installed theta@3.2.0")
		}

		f.env["THETA_FAIL"] = "1"
		r = f.run(t, "exec", "theta@beta", "--", "anytool").mustFail(t, "exec of another channel")
		mustContain(t, "exec", r.stderr, "failed to install theta@beta", "no route to host")

		f.damageReceipt(t, "3.2.0")
		r = f.run(t, "exec", "theta@stable", "--", "anytool").mustFail(t, "exec with a damaged receipt")
		mustContain(t, "exec", r.stderr, "no route to host", "cannot read the receipt of theta@3.2.0")
	})
	t.Run("the answer is not valid", func(t *testing.T) {
		f := newFixture(t)
		f.env["THETA_STABLE"] = "../../3.3.0"
		r := f.run(t, "exec", "theta@stable", "--", "anytool").mustFail(t, "exec")
		mustNotContain(t, "exec", r.stderr, "Using the installed")
	})
	t.Run("the download fails", func(t *testing.T) {
		f := newFixture(t)
		f.env["THETA_STABLE"], f.env["THETA_URL"] = "3.3.0", "http://127.0.0.1:1/theta.tar.gz"
		r := f.run(t, "exec", "theta@stable", "--", "anytool").mustFail(t, "exec")
		mustContain(t, "exec", r.stderr, "failed to install theta@stable")
		mustNotContain(t, "exec", r.stderr, "Using the installed")
	})
}
