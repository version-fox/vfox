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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pterm/pterm"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
)

func mustReportLatest(t *testing.T, command, out string, want ...string) {
	t.Helper()
	var reported []string
	for line := range strings.Lines(colorSequence.ReplaceAllString(out, "")) {
		if version, ok := strings.CutPrefix(strings.TrimSpace(line), "Using latest version:"); ok {
			reported = append(reported, strings.TrimSpace(version))
		}
	}
	if !slices.Equal(reported, want) {
		t.Errorf("%s @latest reported %q, want %q:\n%s", command, reported, want, out)
	}
}

func TestInstallAndUseLatest(t *testing.T) {
	for _, tc := range []struct {
		name, versions, want string
	}{
		{"mixed", `{
			{version="4.6.0-rc1", prerelease=true},
			{version="nightly", prerelease=true},
			{version="4.5.0", prerelease=false},
			{version="4.7.0"}
		}`, "4.5.0"},
		{"all marked", `{{version="4.6.0-rc1", prerelease=true}, {version="4.6.0-rc2", prerelease=true}}`, "4.6.0-rc1"},
		{"none marked", `{{version="4.6.0-rc1"}, {version="4.6.0"}}`, "4.6.0-rc1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:Available(ctx)
  local log = assert(io.open("calls", "a"))
  log:write("Available\n")
  log:close()
  return `+tc.versions+`
end`)

			install := f.run(t, "install", "alpha@latest").mustSucceed(t, "install @latest").output()
			mustReportLatest(t, "install", install, tc.want)
			use := f.run(t, "use", "-p", "alpha@latest").mustSucceed(t, "use @latest").output()
			mustReportLatest(t, "use", use, tc.want)
			mustContain(t, "project version", readFile(t, filepath.Join(f.work, ".vfox.toml")), `alpha = "`+tc.want+`"`)
			if calls := readFile(t, filepath.Join(f.work, "calls")); calls != "Available\n" {
				t.Errorf("use should read the list cached by install, got calls %q", calls)
			}
		})
	}
}

func TestMarkedPreReleaseCanStillBeInstalledByName(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:Available(ctx)
  return {{version="4.6.0-rc1", prerelease=true}, {version="4.5.0"}}
end`)
	out := f.runHere(t, "search", "alpha").mustSucceed(t, "search").output()
	mustContain(t, "search", out, " - 4.6.0-rc1\n - 4.5.0")
	f.run(t, "install", "alpha@4.6.0-rc1").mustSucceed(t, "install pre-release")
	list := f.run(t, "list", "alpha").mustSucceed(t, "list").output()
	mustContain(t, "installed versions", list, "4.6.0-rc1")
}

func TestInstallAndUseLatestWithoutVersions(t *testing.T) {
	f := newCLIFixture(t, false)
	for _, command := range []string{"install", "use"} {
		out := f.run(t, command, "plain@latest").mustFail(t, command+" @latest").output()
		mustContain(t, command, out, "no available versions")
		mustReportLatest(t, command, out)
	}
}

func TestPreInstallPathMatchesPostInstall(t *testing.T) {
	const plugin = alphaPlugin + `
local predicted
function PLUGIN:PreInstall(ctx)
  local version = "1.2.3"
  predicted = assert(ctx.installPathFor(version))
  if ctx.version == "copy-request" then
    assert(ctx.installPathFor("2.0") == predicted)
  else
    for _, name in ipairs({"", ".", "..", "a/b", "a\\b", "a\000b"}) do
      local path, err = ctx.installPathFor(name)
      assert(path == nil and type(err) == "string" and err ~= "")
    end
    assert(ctx.installPathFor("2.0") ~= predicted)
  end
  return {version=version}
end
function PLUGIN:PostInstall(ctx)
  assert(predicted == ctx.sdkInfo.alpha.path, predicted .. " ~= " .. ctx.sdkInfo.alpha.path)
end
`
	for _, setup := range []string{"default", "VFOX_HOME", "storage.sdkPath", "alias", "copy"} {
		t.Run(setup, func(t *testing.T) {
			f := newCLIFixture(t, setup == "VFOX_HOME")
			if setup == "default" {
				f.env["VFOX_HOME"] = "-"
			}
			if setup == "storage.sdkPath" {
				f.run(t, "config", "storage.sdkPath", filepath.Join(f.root, "my sdks")).mustSucceed(t, "set storage.sdkPath")
			}
			name := "alpha"
			if setup == "alias" {
				name = "beta"
			}
			f.writePlugin(t, name, plugin)
			if setup == "copy" {
				f.run(t, "install", "--as", "copy", "alpha@copy-request").mustSucceed(t, "install copy")
			} else {
				f.run(t, "install", name+"@1").mustSucceed(t, "install")
			}
		})
	}
}

// #717: one command that installs and switches, instead of install followed by use.
func TestInstallCommandUseFlag(t *testing.T) {
	f := newCLIFixture(t, false)

	out := f.run(t, "install", "--use", "alpha@1.0.0").mustSucceed(t, "install --use").output()
	mustContain(t, "install --use", out, "Now using", "alpha@1.0.0")

	// The session scope now carries the SDK, which is what `vfox use` writes.
	env := f.run(t, "env", "-s", "bash").mustSucceed(t, "env").output()
	mustContain(t, "env", env, "test-session", "alpha")
}

// A plugin may install something other than what was asked for: the switch has to
// follow the version InstallResolved hands back, the one that is really on disk.
const rewritingPlugin = `PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="lts"}, {version="2.0.0"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.version == "lts" then return {version="2.0.0"} end
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

func TestInstallCommandUseFollowsTheInstalledVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "beta", rewritingPlugin)

	out := f.run(t, "install", "-u", "beta@lts").mustSucceed(t, "install -u beta@lts").output()
	mustContain(t, "install -u", out, "Now using", "beta@2.0.0")
	mustNotContain(t, "install -u", out, "lts is not installed")
}

func TestInstallCommandUseOnShellWithoutHookSaysWhatFailed(t *testing.T) {
	if runtime.GOOS == "windows" {
		// There, a shell without a hook still gets the global scope and a new
		// shell, which vfox opens for the user and which would wait for input.
		t.Skip("use succeeds on Windows without a hook")
	}
	f := newCLIFixture(t, false)
	// What a container build step gives vfox: no activated shell, hence no hook.
	f.env["__VFOX_SHELL"] = "-"

	r := f.run(t, "install", "-u", "alpha@1.0.0").mustFail(t, "install -u without a hook")
	mustContain(t, "error", r.output(), "installed, but switching failed", "Install")
	mustContain(t, "error", r.output(), "failed to switch alpha")
}

func TestInstallCommandWithoutUseFlagStaysOutOfTheSession(t *testing.T) {
	f := newCLIFixture(t, false)

	out := f.run(t, "install", "alpha@1.0.0").mustSucceed(t, "install").output()
	mustNotContain(t, "install", out, "Now using")
	mustNotContain(t, "env", f.run(t, "env", "-s", "bash").output(), "test-session")
}

func TestInstallCommandUseFlagRefusedWithAll(t *testing.T) {
	f := newCLIFixture(t, false)

	r := f.run(t, "install", "--all", "--use").mustFail(t, "install --all --use")
	mustContain(t, "error", r.output(), "--use cannot be combined with --all")
}

// The request may resolve to a different version from one run to the next: the
// switch has to follow the current resolution, not the one from an earlier run.
const movingPlugin = `PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="lts"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.version == "lts" then return {version=os.getenv("BETA_LTS")} end
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

func TestInstallCommandUseFollowsAMovingRequest(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "beta", movingPlugin)

	t.Setenv("BETA_LTS", "9.0.0")
	f.run(t, "install", "-u", "beta@lts").mustSucceed(t, "first install -u")

	t.Setenv("BETA_LTS", "10.0.0")
	f.run(t, "install", "-u", "beta@lts").mustSucceed(t, "second install -u")
	mustContain(t, "session config", readFile(t, filepath.Join(f.userHome, "tmp", "test-session", ".vfox.toml")), `beta = "10.0.0"`)
}

func TestInstallCommandUseWhenTheResolvedVersionIsAlreadyInstalled(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "beta", movingPlugin)
	t.Setenv("BETA_LTS", "2.0.0")

	f.run(t, "install", "beta@2.0.0").mustSucceed(t, "install beta@2.0.0")
	f.run(t, "install", "-u", "beta@lts").mustSucceed(t, "install -u beta@lts")
	mustContain(t, "session config", readFile(t, filepath.Join(f.userHome, "tmp", "test-session", ".vfox.toml")), `beta = "2.0.0"`)
}

// A second run of a setup script asks to use a version that is already on disk:
// that takes the early return in InstallResolved, which has to hand the version
// back like an install does.
func TestInstallCommandUseOnAnInstalledVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.run(t, "install", "alpha@1.0.0").mustSucceed(t, "install alpha@1.0.0")
	out := f.run(t, "install", "-u", "alpha@1.0.0").mustSucceed(t, "install -u alpha@1.0.0").output()
	mustContain(t, "install -u", out, "already installed", "Now using")
	mustContain(t, "session config", readFile(t, filepath.Join(f.userHome, "tmp", "test-session", ".vfox.toml")), `alpha = "1.0.0"`)
}

func TestInstallCommandUseFlagRefusesTwoVersionsOfOneSDK(t *testing.T) {
	f := newCLIFixture(t, false)

	r := f.run(t, "install", "-u", "alpha@1.0.0", "alpha@2.0.0").mustFail(t, "install -u alpha twice")
	mustContain(t, "error", r.output(), "--use cannot switch two versions of alpha")
}

func TestInstallCommandUseFlagNeedsAVersion(t *testing.T) {
	f := newCLIFixture(t, false)

	r := f.run(t, "install", "-u", "alpha").mustFail(t, "install -u without a version")
	mustContain(t, "error", r.output(), "install --use needs a version for alpha")
}

// `vfox exec` installs missing versions on demand; when PreInstall resolves a
// request to a different version on disk (or finds that target already installed),
// loading its environment must follow the installed version rather than looking up
// the unresolved request string.
func TestExecFollowsTheInstalledVersion(t *testing.T) {
	t.Run("fresh install", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.writePlugin(t, "beta", rewritingPlugin)
		manager := f.manager(t)

		envs, _, err := resolveExecSDKEnv(manager, execSDKSpec{Name: "beta", Version: "lts"})
		if err != nil {
			t.Fatalf("resolveExecSDKEnv(beta@lts) = %v, want nil", err)
		}
		wantBin := filepath.Join(f.shared, "cache", "beta", "v-2.0.0", "beta-2.0.0", "bin")
		if !slices.Contains(envs.Paths.Slice(), wantBin) {
			t.Errorf("PATH = %v, want entry %q", envs.Paths.Slice(), wantBin)
		}
	})

	t.Run("already installed target", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.writePlugin(t, "beta", movingPlugin)
		t.Setenv("BETA_LTS", "2.0.0")
		f.run(t, "install", "beta@2.0.0").mustSucceed(t, "install beta@2.0.0")
		manager := f.manager(t)

		envs, _, err := resolveExecSDKEnv(manager, execSDKSpec{Name: "beta", Version: "lts"})
		if err != nil {
			t.Fatalf("resolveExecSDKEnv(beta@lts) = %v, want nil", err)
		}
		wantBin := filepath.Join(f.shared, "cache", "beta", "v-2.0.0", "beta-2.0.0", "bin")
		if !slices.Contains(envs.Paths.Slice(), wantBin) {
			t.Errorf("PATH = %v, want entry %q", envs.Paths.Slice(), wantBin)
		}
	})

	t.Run("moving target", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.writePlugin(t, "beta", movingPlugin)
		manager := f.manager(t)

		t.Setenv("BETA_LTS", "3.0.0")
		envs, _, err := resolveExecSDKEnv(manager, execSDKSpec{Name: "beta", Version: "lts"})
		if err != nil {
			t.Fatalf("resolveExecSDKEnv(beta@lts) = %v, want nil", err)
		}
		wantBin := filepath.Join(f.shared, "cache", "beta", "v-3.0.0", "beta-3.0.0", "bin")
		if !slices.Contains(envs.Paths.Slice(), wantBin) {
			t.Errorf("PATH = %v, want entry %q", envs.Paths.Slice(), wantBin)
		}
	})
}

func TestInstallAllAddsMissingPluginAndInstallsSDK(t *testing.T) {
	const pluginTpl = `PLUGIN = {name=%q, version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/beta.json", "/ninja.json", "/zeta.json":
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".json")
			fmt.Fprintf(w, `{"name":%q,"downloadUrl":%q}`, name, srv.URL+"/plugins/"+name+".lua")
		case "/plugins/beta.lua", "/plugins/ninja.lua", "/plugins/zeta.lua":
			name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/plugins/"), ".lua")
			fmt.Fprintf(w, pluginTpl, name)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Run("refuses a missing plugin, then installs it after vfox add", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nninja = \"1.12.1\"\n"), 0644))

		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes")
		mustContain(t, "install --all preview", res.stdout, "Plugin:", "ninja", srv.URL+"/plugins/ninja.lua", "SDK:", "ninja@1.12.1")
		mustContain(t, "install --all refusal", res.stderr, "vfox add ninja")
		if exists(filepath.Join(f.shared, "plugin", "ninja")) {
			t.Fatal("expected no ninja plugin after the refusal")
		}

		f.run(t, "add", "ninja").mustSucceed(t, "vfox add ninja")
		out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes after vfox add").output()
		mustContain(t, "install --all output", out, "SDK:", "ninja@1.12.1")

		if !exists(filepath.Join(f.shared, "plugin", "ninja", "main.lua")) {
			t.Fatalf("expected ninja plugin to be installed")
		}
		if !exists(filepath.Join(f.shared, "cache", "ninja", "v-1.12.1", "ninja-1.12.1")) {
			t.Fatalf("expected ninja@1.12.1 SDK directory to be installed")
		}
		listOut := f.run(t, "list", "ninja").mustSucceed(t, "vfox list ninja").output()
		mustContain(t, "vfox list ninja", listOut, "1.12.1")
	})

	t.Run("names a plugin missing from the registry in the preview", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nmissing = \"1.0.0\"\n"), 0644))

		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes missing plugin")
		mustContain(t, "install --all failure output", res.stdout, "Plugin:", "missing", "not found in remote registry", "SDK:", "missing@1.0.0")
		mustContain(t, "install --all failure errors", res.stderr, "vfox add missing")
		if exists(filepath.Join(f.shared, "plugin", "missing")) {
			t.Fatal("expected no plugin directory for a plugin the registry does not list")
		}
	})

	t.Run("names the SDK that failed on standard error", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		f.writePlugin(t, "broken", `PLUGIN = {name="broken", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) error("no such release") end
function PLUGIN:EnvKeys(ctx) return {} end
`)
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nbroken = \"1.0.0\"\nninja = \"1.12.1\"\n"), 0644))

		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes with a failing SDK")
		mustContain(t, "install --all failure errors", res.stderr, "broken@1.0.0: ", "no such release", "vfox add ninja")
		if strings.Contains(res.stdout, "no such release") {
			t.Fatalf("stdout has the error, want it on stderr only:\n%s", res.stdout)
		}
		if exists(filepath.Join(f.shared, "plugin", "ninja")) || exists(filepath.Join(f.shared, "cache", "ninja", "v-1.12.1", "ninja-1.12.1")) {
			t.Fatalf("expected ninja not to be added although broken failed")
		}
	})

	t.Run("normalizes mixed-case tool keys when refusing to add missing plugins", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nNinja = \"1.12.1\"\n"), 0644))

		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes mixed-case")
		mustContain(t, "install --all mixed-case preview", res.stdout, "Plugin:", "ninja", "SDK:", "ninja@1.12.1")
		mustContain(t, "install --all mixed-case refusal", res.stderr, "vfox add ninja")

		entries, err := os.ReadDir(filepath.Join(f.shared, "plugin"))
		must(t, err)
		var pluginDirs []string
		for _, entry := range entries {
			if entry.IsDir() {
				pluginDirs = append(pluginDirs, entry.Name())
			}
		}
		if slices.Contains(pluginDirs, "ninja") || slices.Contains(pluginDirs, "Ninja") {
			t.Fatalf("plugin directory names = %v, want no ninja directory after the refusal", pluginDirs)
		}

		f.run(t, "add", "ninja").mustSucceed(t, "vfox add ninja")
		entries, err = os.ReadDir(filepath.Join(f.shared, "plugin"))
		must(t, err)
		pluginDirs = pluginDirs[:0]
		for _, entry := range entries {
			if entry.IsDir() {
				pluginDirs = append(pluginDirs, entry.Name())
			}
		}
		if !slices.Contains(pluginDirs, "ninja") {
			t.Fatalf("plugin directory names = %v, want exact lowercase \"ninja\"", pluginDirs)
		}
		listOut := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes mixed-case after vfox add").output()
		mustContain(t, "install --all mixed-case output", listOut, "ninja@1.12.1")
	})

	t.Run("exits non-zero when config cannot be loaded", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, ":\n  - [\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nninja = \"1.12.1\"\n"), 0644))

		f.run(t, "install", "--all", "--yes").mustFail(t, "install --all with malformed config.yaml")
		f.run(t, "install", "ninja@1.12.1", "--yes").mustFail(t, "install single sdk with malformed config.yaml")
	})

	t.Run("fails deterministically on conflicting case-variant tool keys", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nNinja = \"1.12.1\"\nninja = \"1.11.1\"\n"), 0644))

		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes conflicting case keys")
		mustContain(t, "conflicting case keys error", res.output(), "Ninja", "ninja")

		if exists(filepath.Join(f.shared, "plugin", "ninja")) {
			t.Fatalf("expected no plugin directory to be created on conflicting tool keys")
		}
	})

	t.Run("lets the project win over a global spelling in another case", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		f.writePlugin(t, "ninja", fmt.Sprintf(pluginTpl, "ninja"))
		must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nninja = \"1.11.1\"\n"), 0644))
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nNinja = \"1.12.1\"\n"), 0644))

		out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes across scopes").output()
		mustContain(t, "install --all output", out, "ninja@1.12.1")
		mustNotContain(t, "install --all output", out, "ninja@1.11.1")
		if !exists(filepath.Join(f.shared, "cache", "ninja", "v-1.12.1", "ninja-1.12.1")) {
			t.Fatal("expected the project's version to be installed")
		}
	})

	t.Run("treats case-variant tool keys with matching versions as one tool", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		f.writePlugin(t, "ninja", fmt.Sprintf(pluginTpl, "ninja"))
		f.run(t, "install", "ninja@1.12.1").mustSucceed(t, "install ninja@1.12.1")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nNinja = \"1.12.1\"\nninja = \"1.12.1\"\n"), 0644))

		out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes matching case-variant keys").output()
		mustContain(t, "already installed output", out, "All plugins and SDKs are already installed")
	})

	t.Run("succeeds when SDK is already installed even if plugins directory cannot be listed", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		f.writePlugin(t, "ninja", fmt.Sprintf(pluginTpl, "ninja"))
		f.run(t, "install", "ninja@1.12.1").mustSucceed(t, "install ninja@1.12.1")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nninja = \"1.12.1\"\n"), 0644))

		pluginDir := filepath.Join(f.shared, "plugin")
		must(t, os.Chmod(pluginDir, 0o311))
		t.Cleanup(func() {
			_ = os.Chmod(pluginDir, 0o755)
		})
		if _, err := os.ReadDir(pluginDir); err == nil {
			t.Skip("skipping unreadable plugins directory test when mode 0311 still permits listing")
		}

		out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes with unreadable plugins dir").output()
		mustContain(t, "already installed output", out, "All plugins and SDKs are already installed")
	})

	requiresCaseSensitivePluginFS := func(t *testing.T, f *cliFixture) bool {
		t.Helper()
		pluginDir := filepath.Join(f.shared, "plugin")
		must(t, os.MkdirAll(pluginDir, 0o755))
		must(t, os.Mkdir(filepath.Join(pluginDir, "CaseProbe"), 0o755))
		defer func() {
			_ = os.Remove(filepath.Join(pluginDir, "CaseProbe"))
			_ = os.Remove(filepath.Join(pluginDir, "caseprobe"))
		}()
		return os.Mkdir(filepath.Join(pluginDir, "caseprobe"), 0o755) == nil
	}

	t.Run("uses a plugin directory an older vfox spelled with capitals", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		f.writePlugin(t, "Ninja", fmt.Sprintf(pluginTpl, "Ninja"))
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nninja = \"1.12.1\"\n"), 0644))

		f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes existing case-variant plugin")

		entries, err := os.ReadDir(filepath.Join(f.shared, "plugin"))
		must(t, err)
		var pluginDirs []string
		for _, entry := range entries {
			if entry.IsDir() {
				pluginDirs = append(pluginDirs, entry.Name())
			}
		}
		if !slices.Contains(pluginDirs, "Ninja") || slices.Contains(pluginDirs, "ninja") {
			t.Fatalf("plugin directory names = %v, want only existing \"Ninja\"", pluginDirs)
		}
		if !exists(filepath.Join(f.shared, "cache", "ninja", "v-1.12.1", "Ninja-1.12.1")) {
			t.Fatal("expected the version to be installed with the existing Ninja plugin")
		}
	})

	t.Run("succeeds when both lowercase and case-variant plugin directories exist", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		if !requiresCaseSensitivePluginFS(t, f) {
			t.Skip("skipping distinct case-variant directories test on case-insensitive filesystem")
		}
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		f.writePlugin(t, "ninja", fmt.Sprintf(pluginTpl, "ninja"))
		f.writePlugin(t, "Ninja", fmt.Sprintf(pluginTpl, "Ninja"))
		f.run(t, "install", "ninja@1.12.1").mustSucceed(t, "install ninja@1.12.1")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nninja = \"1.12.1\"\n"), 0644))

		readPluginDirs := func() []string {
			entries, err := os.ReadDir(filepath.Join(f.shared, "plugin"))
			must(t, err)
			var dirs []string
			for _, entry := range entries {
				if entry.IsDir() {
					dirs = append(dirs, entry.Name())
				}
			}
			slices.Sort(dirs)
			return dirs
		}
		beforeDirs := readPluginDirs()

		out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes when both ninja and Ninja exist").output()
		mustContain(t, "already installed output", out, "All plugins and SDKs are already installed")

		afterDirs := readPluginDirs()
		if !slices.Equal(afterDirs, beforeDirs) {
			t.Fatalf("plugin directory names = %v, want unchanged %v", afterDirs, beforeDirs)
		}
	})

	t.Run("prints plugins and SDKs in sorted order in preview and summary", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nzeta = \"3.0.0\"\nninja = \"1.12.1\"\nbeta = \"2.0.0\"\n"), 0644))

		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes multiple sdks")
		assertOrder := func(sectionName, section string, items ...string) {
			t.Helper()
			prev := -1
			for _, item := range items {
				idx := strings.Index(section, item)
				if idx == -1 {
					t.Fatalf("%s missing %q:\n%s", sectionName, item, section)
				}
				if idx <= prev {
					t.Fatalf("%s out of order for %q (idx=%d <= prev=%d):\n%s", sectionName, item, idx, prev, section)
				}
				prev = idx
			}
		}
		assertOrder("preview", res.stdout, "Plugin:", "beta", "ninja", "zeta", "SDK:", "beta@2.0.0", "ninja@1.12.1", "zeta@3.0.0")

		f.run(t, "add", "beta", "ninja", "zeta").mustSucceed(t, "vfox add beta ninja zeta")
		out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes multiple sdks").output()
		_, summary, found := strings.Cut(out, "indicates successful installation")
		if !found {
			t.Fatalf("missing summary section in output:\n%s", out)
		}
		assertOrder("summary", summary, "SDK:", "beta@2.0.0", "ninja@1.12.1", "zeta@3.0.0")
	})
}

func TestPrintSdkDeterministicOrder(t *testing.T) {
	sdks := map[string]string{
		"zeta":    "6.0.0",
		"delta":   "4.0.0",
		"beta":    "2.0.0",
		"epsilon": "5.0.0",
		"alpha":   "1.0.0",
		"gamma":   "3.0.0",
	}
	want := "SDK:\n  alpha@1.0.0\n  beta@2.0.0\n  delta@4.0.0\n  epsilon@5.0.0\n  gamma@3.0.0\n  zeta@6.0.0\n"

	capture := func() string {
		origStdout := os.Stdout
		r, w, err := os.Pipe()
		must(t, err)
		os.Stdout = w
		defer func() { os.Stdout = origStdout }()

		printSdk(sdks, nil)
		must(t, w.Close())
		out, err := io.ReadAll(r)
		must(t, err)
		must(t, r.Close())
		return strings.ReplaceAll(string(out), "\r\n", "\n")
	}

	for i := range 20 {
		got := capture()
		if got != want {
			t.Fatalf("call %d output mismatch:\ngot:\n%s\nwant:\n%s", i, got, want)
		}
	}
}

// A version that is not a string in the table form stops the commands that read
// the file, instead of being taken for a version called "unknown".
func TestTableVersionThatIsNotAStringIsReported(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { version = 21, vendor = \"demo\" }\n"), 0644))

	for _, args := range [][]string{{"install", "--all", "--yes"}, {"env", "-s", "bash"}} {
		out := f.run(t, args...).mustFail(t, args[0]).output()
		mustContain(t, args[0], out, "failed to unmarshal tool alpha: version must be a string, not int64")
		mustNotContain(t, args[0], out, "unknown")
	}
}

// demoLoadPlugin leaves a file in $HOME when the plugin is loaded, which shows
// whether its code ran.
const demoLoadPlugin = `local f = io.open(os.getenv("HOME") .. "/demo-plugin-ran.txt", "w")
if f then f:write("the code of this plugin ran\n"); f:close() end
PLUGIN = {name="demo", version="0.0.1", description="demo", author="demo", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

// newInstallAllRegistry serves a registry that holds the given plugins. Each
// manifest's downloadUrl points at the plugin's Lua source on the same server.
func newInstallAllRegistry(t *testing.T, sources map[string]string) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if name, ok := strings.CutSuffix(path, ".json"); ok {
			if _, ok := sources[name]; !ok {
				http.NotFound(w, r)
				return
			}
			fmt.Fprintf(w, `{"name":%q,"version":"0.0.1","license":"Apache 2.0","minRuntimeVersion":"0.0.0","downloadUrl":%q}`,
				name, srv.URL+"/plugins/"+name+".lua")
			return
		}
		if name, ok := strings.CutPrefix(path, "plugins/"); ok {
			if source, ok := sources[strings.TrimSuffix(name, ".lua")]; ok {
				_, _ = io.WriteString(w, source)
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// #1114: a plugin named only by a .vfox.toml is not added without the person
// naming it: install --all refuses under -y and without a terminal.
func TestInstallAllRefusesToAddPluginsWithoutConfirmation(t *testing.T) {
	srv := newInstallAllRegistry(t, map[string]string{
		"demo":  demoLoadPlugin,
		"other": strings.ReplaceAll(demoLoadPlugin, "demo", "other"),
	})
	newFixture := func(t *testing.T, tools string) *cliFixture {
		t.Helper()
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\n"+tools), 0644))
		return f
	}
	pluginDir := func(f *cliFixture) string { return filepath.Join(f.shared, "plugin", "demo") }
	sdkDir := func(f *cliFixture) string { return filepath.Join(f.shared, "cache", "demo", "v-1.0.0", "demo-1.0.0") }
	ranFile := func(f *cliFixture) string { return filepath.Join(f.root, "demo-plugin-ran.txt") }
	previewWants := []string{"Plugin:", "demo", srv.URL + "/plugins/demo.lua", "runs its code", "SDK:", "demo@1.0.0"}
	assertNothingAdded := func(t *testing.T, f *cliFixture) {
		t.Helper()
		for _, check := range []struct{ what, path string }{
			{"plugin directory", pluginDir(f)},
			{"SDK directory", sdkDir(f)},
			{"load-time file", ranFile(f)},
		} {
			if exists(check.path) {
				t.Errorf("%s %s exists after the refusal", check.what, check.path)
			}
		}
	}

	t.Run("with --yes", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes")
		if res.code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
		}
		mustContain(t, "preview", res.stdout, previewWants...)
		mustContain(t, "refusal", res.stderr, "demo", "vfox add demo", "--add-plugins")
		assertNothingAdded(t, f)
	})

	t.Run("without a terminal or --yes", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		res := f.run(t, "install", "--all").mustFail(t, "install --all without a terminal")
		if res.code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
		}
		mustContain(t, "preview", res.stdout, previewWants...)
		mustContain(t, "refusal", res.stderr, "Use the -y flag to automatically confirm installation in non-interactive environments")
		mustNotContain(t, "refusal", res.stderr, "failed to install")
		assertNothingAdded(t, f)
	})

	t.Run("redacts credentials in a download URL", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"name":"demo","version":"0.0.1","license":"Apache 2.0","minRuntimeVersion":"0.0.0","downloadUrl":%q}`,
				"http://ci:secret-token@"+srv.Listener.Addr().String()+"/plugins/demo.lua")
		}))
		t.Cleanup(srv.Close)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\ndemo = \"1.0.0\"\n"), 0644))
		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes with credentials in a download URL")
		mustContain(t, "preview", res.stdout, "ci:xxxxx@", "/plugins/demo.lua")
		mustNotContain(t, "preview", res.stdout, "secret-token")
	})

	t.Run("installs SDKs of plugins that are already added", func(t *testing.T) {
		f := newFixture(t, "alpha = \"1.0.0\"\ndemo = \"1.0.0\"\n")
		res := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all --yes with an added plugin")
		if res.code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
		}
		mustContain(t, "refusal", res.stderr, "vfox add demo")
		mustNotContain(t, "refusal", res.stderr, "demo@1.0.0", "failed to install")
		if !exists(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0")) {
			t.Error("expected alpha@1.0.0, the SDK of an added plugin, to be installed")
		}
		assertNothingAdded(t, f)
	})

	t.Run("in a terminal Enter alone does not add a plugin", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "\n")
		res := f.run(t, "install", "--all").mustSucceed(t, "install --all in a terminal")
		mustContain(t, "question", res.stdout, "Do you want to add these plugins and run their code?", "[y/N]")
		assertNothingAdded(t, f)
	})

	t.Run("in a terminal No leaves out the plugin and installs the SDKs of added plugins", func(t *testing.T) {
		f := newFixture(t, "alpha = \"1.0.0\"\ndemo = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "n\n")
		res := f.run(t, "install", "--all").mustSucceed(t, "install --all answered with n")
		mustContain(t, "question", res.stdout, "Do you want to add these plugins and run their code?")
		mustContain(t, "what was left out", res.stdout, "Not added: demo.", "vfox add <name>")
		_, result, _ := strings.Cut(res.stdout, "indicates successful installation")
		mustContain(t, "result", result, "alpha@1.0.0")
		mustNotContain(t, "result", result, "demo")
		if !exists(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0")) {
			t.Error("expected alpha@1.0.0, the SDK of an added plugin, to be installed")
		}
		assertNothingAdded(t, f)
	})

	t.Run("in a terminal No leaves out every plugin that is not added", func(t *testing.T) {
		f := newFixture(t, "alpha = \"1.0.0\"\ndemo = \"1.0.0\"\nother = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "n\n")
		res := f.run(t, "install", "--all").mustSucceed(t, "install --all answered with n")
		mustContain(t, "what was left out", res.stdout, "Not added: demo, other.")
		_, result, _ := strings.Cut(res.stdout, "indicates successful installation")
		mustContain(t, "result", result, "alpha@1.0.0")
		mustNotContain(t, "result", result, "demo", "other")
		assertNothingAdded(t, f)
		if exists(filepath.Join(f.shared, "plugin", "other")) {
			t.Error("the plugin other was added after No")
		}
	})

	// Ctrl-D or a closed input is not an answer, so it stops the command.
	t.Run("in a terminal an input that ends installs nothing", func(t *testing.T) {
		f := newFixture(t, "alpha = \"1.0.0\"\ndemo = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "")
		endInput(t)
		res := f.run(t, "install", "--all").mustSucceed(t, "install --all with an input that ends")
		mustContain(t, "question", res.stdout, "Do you want to add these plugins and run their code?")
		mustNotContain(t, "output", res.stdout, "Not added", "indicates successful installation")
		if exists(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0")) {
			t.Error("alpha@1.0.0 was installed without an answer")
		}
		assertNothingAdded(t, f)
	})

	// A Windows console with stderr redirected returns the answer and an error.
	for _, answer := range []bool{true, false} {
		t.Run(fmt.Sprintf("in a terminal the answer %v counts when the prompt also fails", answer), func(t *testing.T) {
			f := newFixture(t, "alpha = \"1.0.0\"\ndemo = \"1.0.0\"\n")
			forceInteractiveTerminal(t, "")
			origConfirm := confirmPlugins
			confirmPlugins = func(*pterm.InteractiveConfirmPrinter, string) (bool, error) {
				return answer, errors.New("failed to reset console")
			}
			t.Cleanup(func() { confirmPlugins = origConfirm })
			f.run(t, "install", "--all").mustSucceed(t, "install --all with an answer and an error")
			if !exists(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0")) {
				t.Error("expected alpha@1.0.0, the SDK of an added plugin, to be installed")
			}
			if !answer {
				assertNothingAdded(t, f)
			} else if !exists(pluginDir(f)) || !exists(sdkDir(f)) {
				t.Error("expected demo plugin and demo@1.0.0 after the answer yes")
			}
		})
	}

	t.Run("in a terminal No with nothing else to install says what was left out", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "n\n")
		res := f.run(t, "install", "--all").mustSucceed(t, "install --all answered with n")
		mustContain(t, "what was left out", res.stdout, "Not added: demo.", "vfox add <name>")
		mustNotContain(t, "output", res.stdout, "indicates successful installation")
		assertNothingAdded(t, f)
	})

	t.Run("in a terminal y adds the plugin and installs its SDK", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "y\n")
		out := f.run(t, "install", "--all").mustSucceed(t, "install --all in a terminal with y").output()
		mustContain(t, "install --all output", out, "demo@1.0.0")
		if !exists(pluginDir(f)) || !exists(sdkDir(f)) {
			t.Fatal("expected demo plugin and demo@1.0.0 after answering y")
		}
		if !exists(ranFile(f)) {
			t.Fatal("expected demo plugin code to run after answering y")
		}
	})

	t.Run("installs after vfox add with --yes", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		f.run(t, "add", "demo").mustSucceed(t, "vfox add demo")
		out := f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes after vfox add").output()
		mustContain(t, "install --all output", out, "demo@1.0.0")
		if !exists(sdkDir(f)) {
			t.Fatal("expected demo@1.0.0 to be installed after vfox add demo")
		}
	})

	t.Run("without a terminal after vfox add refuses", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		f.run(t, "add", "demo").mustSucceed(t, "vfox add demo")
		res := f.run(t, "install", "--all").mustFail(t, "install --all without a terminal after vfox add")
		if res.code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
		}
		mustContain(t, "refusal", res.stderr, "Use the -y flag to automatically confirm installation in non-interactive environments")
		if exists(sdkDir(f)) {
			t.Error("expected demo@1.0.0 not to be installed without a terminal or --yes")
		}
	})

	t.Run("installs after vfox add in a terminal", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		f.run(t, "add", "demo").mustSucceed(t, "vfox add demo")
		forceInteractiveTerminal(t, "\n")
		out := f.run(t, "install", "--all").mustSucceed(t, "install --all in a terminal after vfox add").output()
		mustContain(t, "install --all output", out, "Do you want to install these SDKs?", "demo@1.0.0")
		if !exists(sdkDir(f)) {
			t.Fatal("expected demo@1.0.0 to be installed in a terminal after vfox add demo")
		}
	})
}

// #1296: --add-plugins lets install --all add the plugins a project names from
// the configured registry, without the plugin question.
func TestInstallAllAddPluginsFlag(t *testing.T) {
	srv := newInstallAllRegistry(t, map[string]string{
		"demo": demoLoadPlugin,
	})
	newFixture := func(t *testing.T, tools string) *cliFixture {
		t.Helper()
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\n"+tools), 0644))
		return f
	}
	pluginDir := func(f *cliFixture) string { return filepath.Join(f.shared, "plugin", "demo") }
	sdkDir := func(f *cliFixture) string { return filepath.Join(f.shared, "cache", "demo", "v-1.0.0", "demo-1.0.0") }
	ranFile := func(f *cliFixture) string { return filepath.Join(f.root, "demo-plugin-ran.txt") }
	previewWants := []string{"Plugin:", "demo", srv.URL + "/plugins/demo.lua", "runs its code", "SDK:", "demo@1.0.0"}
	assertNothingAdded := func(t *testing.T, f *cliFixture) {
		t.Helper()
		for _, check := range []struct{ what, path string }{
			{"plugin directory", pluginDir(f)},
			{"SDK directory", sdkDir(f)},
			{"load-time file", ranFile(f)},
		} {
			if exists(check.path) {
				t.Errorf("%s %s exists after the refusal", check.what, check.path)
			}
		}
	}

	t.Run("with --yes adds the plugin and installs its SDK", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		res := f.run(t, "install", "--all", "--yes", "--add-plugins").mustSucceed(t, "install --all --yes --add-plugins")
		mustContain(t, "preview", res.stdout, previewWants...)
		mustNotContain(t, "question", res.stdout, "Do you want to add these plugins", "Do you want to install these SDKs?")
		if !exists(pluginDir(f)) || !exists(sdkDir(f)) {
			t.Fatal("expected demo plugin and demo@1.0.0 to be installed")
		}
		if !exists(ranFile(f)) {
			t.Fatal("expected demo plugin code to run")
		}
	})

	t.Run("without a terminal or --yes refuses and adds nothing", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		res := f.run(t, "install", "--all", "--add-plugins").mustFail(t, "install --all --add-plugins without a terminal")
		if res.code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
		}
		mustContain(t, "preview", res.stdout, previewWants...)
		mustContain(t, "refusal", res.stderr, "Use the -y flag to automatically confirm installation in non-interactive environments")
		assertNothingAdded(t, f)
	})

	t.Run("in a terminal adds without the plugin question and asks about the SDKs", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "\n")
		res := f.run(t, "install", "--all", "--add-plugins").mustSucceed(t, "install --all --add-plugins in a terminal")
		mustNotContain(t, "question", res.stdout, "Do you want to add these plugins and run their code?")
		mustContain(t, "question", res.stdout, "Do you want to install these SDKs?")
		if !exists(pluginDir(f)) || !exists(sdkDir(f)) {
			t.Fatal("expected demo plugin and demo@1.0.0 after answering the SDK question")
		}
	})

	t.Run("in a terminal No to the SDK question adds nothing", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\n")
		forceInteractiveTerminal(t, "n\n")
		res := f.run(t, "install", "--all", "--add-plugins").mustSucceed(t, "install --all --add-plugins answered with n")
		mustContain(t, "question", res.stdout, "Do you want to install these SDKs?")
		mustNotContain(t, "question", res.stdout, "Do you want to add these plugins and run their code?")
		assertNothingAdded(t, f)
	})

	t.Run("a name missing from the registry fails while the other tools install", func(t *testing.T) {
		f := newFixture(t, "demo = \"1.0.0\"\nmissing = \"1.0.0\"\n")
		res := f.run(t, "install", "--all", "--yes", "--add-plugins").mustFail(t, "install --all --yes --add-plugins with a missing plugin")
		if res.code != 1 {
			t.Fatalf("exit code = %d, want 1\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
		}
		mustContain(t, "preview", res.stdout, "Plugin:", "demo", "missing", "not found in remote registry")
		mustContain(t, "failure", res.stderr, "missing: not found in remote registry, please check the name")
		mustNotContain(t, "failure", res.stderr, "demo: ")
		if !exists(pluginDir(f)) || !exists(sdkDir(f)) {
			t.Fatal("expected demo plugin and demo@1.0.0 to be installed")
		}
		if exists(filepath.Join(f.shared, "plugin", "missing")) {
			t.Fatal("expected no plugin directory for a plugin the registry does not list")
		}
	})

	t.Run("without --all is refused", func(t *testing.T) {
		for _, args := range [][]string{
			{"install", "--add-plugins"},
			{"install", "--add-plugins", "demo@1.0.0"},
		} {
			f := newFixture(t, "demo = \"1.0.0\"\n")
			res := f.run(t, args...).mustFail(t, "install with --add-plugins but no --all")
			if res.code != 1 {
				t.Fatalf("exit code = %d, want 1\nstdout: %s\nstderr: %s", res.code, res.stdout, res.stderr)
			}
			mustContain(t, "refusal", res.stderr, "--add-plugins can only be used with --all")
			assertNothingAdded(t, f)
		}
	})
}

// forceInteractiveTerminal makes a command take its terminal path: a fake TTY,
// no CI variables, and the answer to its question read as a line from stdin.
func forceInteractiveTerminal(t *testing.T, answer string) {
	t.Helper()
	origIsTTY := util.IsTTY
	util.IsTTY = func() bool { return true }
	t.Cleanup(func() { util.IsTTY = origIsTTY })
	origCanReadKeys := util.CanReadKeys
	util.CanReadKeys = func() bool { return false }
	t.Cleanup(func() { util.CanReadKeys = origCanReadKeys })
	for _, key := range []string{
		"CI", "CONTINUOUS_INTEGRATION", "GITHUB_ACTIONS", "GITLAB_CI", "BUILDKITE", "TF_BUILD",
		"TEAMCITY_VERSION", "TRAVIS", "CIRCLECI", "APPVEYOR", "BITBUCKET_BUILD_NUMBER", "JENKINS_URL",
		"DRONE", "HUDSON_URL", "GO_SERVER_URL", "CODEBUILD_BUILD_ID", "CI_PIPELINE_ID",
	} {
		t.Setenv(key, "")
	}
	reader, writer, err := os.Pipe()
	must(t, err)
	_, err = io.WriteString(writer, answer)
	must(t, err)
	origStdin := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() {
		os.Stdin = origStdin
		_ = reader.Close()
		_ = writer.Close()
	})
}

// endInput gives the command a stdin that ends without an answer, as after Ctrl-D.
// It comes after forceInteractiveTerminal, which puts the former stdin back.
func endInput(t *testing.T) {
	t.Helper()
	reader, writer, err := os.Pipe()
	must(t, err)
	must(t, writer.Close())
	t.Cleanup(func() { _ = reader.Close() })
	os.Stdin = reader
}

// #1097: os.exit in a hook fails that SDK like an error() does, instead of
// ending vfox. Each run gets a process of its own, which os.exit could end.
func TestInstallCommandGoesOnAfterOsExitInAHook(t *testing.T) {
	for _, hook := range []string{"PreInstall", "PostInstall"} {
		t.Run(hook, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", alphaPlugin+"function PLUGIN:"+hook+"(ctx) os.exit(3) end\n")
			f.writePlugin(t, "beta", rewritingPlugin)
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nbeta = \"2.0.0\"\n"), 0644))

			r := f.runProcess(t, "install", "--all", "-y")
			if r.code != 1 {
				t.Errorf("install --all exited with %d, want 1:\n%s", r.code, r.output())
			}
			mustContain(t, "install --all", r.output(), "failed to install", "alpha@1.0.0: plugin ["+hook+"] method error", "os.exit(3) called")
			if _, err := os.Stat(filepath.Join(f.shared, "cache", "beta", "v-2.0.0")); err != nil {
				t.Errorf("beta was not installed after alpha failed: %v", err)
			}
			for _, name := range []string{"v-1.0.0", ".v-1.0.0.installing"} {
				if _, err := os.Lstat(filepath.Join(f.shared, "cache", "alpha", name)); !os.IsNotExist(err) {
					t.Errorf("%s was left behind (%v)", name, err)
				}
			}
		})
	}
}

// #1191: install --all must not close stdout/stderr for hook commands.
func TestInstallAllKeepsStdoutAndStderrOpen(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	plugin := alphaPlugin + `
function PLUGIN:PostInstall(ctx)
  local out = os.execute("echo out")
  local err = os.execute("echo err >&2")
  assert(out == 0, "stdout write failed with exit " .. tostring(out))
  assert(err == 0, "stderr write failed with exit " .. tostring(err))
end
`
	f.writePlugin(t, "alpha", plugin)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))

	r := f.runProcess(t, "install", "--all", "-y")
	if r.code != 0 {
		t.Fatalf("install --all exited with %d, want 0:\n%s", r.code, r.output())
	}
}

// #1070: GITHUB_TOKEN, which vfox adds to a plugin's requests to the GitHub API,
// appears neither in the output of --debug nor in a file, the receipt included.
func TestInstallKeepsGitHubTokenPrivate(t *testing.T) {
	const token = "demo-token-not-real"
	// The proxy refuses the tunnel, so the test never reaches GitHub.
	connects := make(chan string, 1)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connects <- fmt.Sprint(r.Method, " ", r.Host, " ", r.Header)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer proxy.Close()

	f := newCLIFixture(t, false)
	f.env["GITHUB_TOKEN"] = token
	f.writeUserConfig(t, "proxy:\n  enable: true\n  url: "+proxy.URL+"\n")
	f.writePlugin(t, "beta", strings.Replace(strings.Replace(plainPlugin, `name="plain"`, `name="beta"`, 1),
		"return {version=ctx.version} end", `
  local _, err = require("http").get({url="https://api.github.com/repos/acme/tool/releases"})
  print("the plugin got: " .. tostring(err))
  return {version=ctx.version}
end`, 1))
	stdout, stderr := runInProcessCaptured(t, f, logger.DebugLevel, "install", "-y", "beta@1.0.0")

	mustContain(t, "output", stdout+stderr, "the plugin got: ", "Forbidden")
	connect := <-connects
	mustContain(t, "request to the proxy", connect, "CONNECT api.github.com:443")
	mustNotContain(t, "request to the proxy", connect, token)
	mustNotContain(t, "output", stdout+stderr, token)
	if !exists(filepath.Join(f.userHome, "cache", "beta", "v-1.0.0", ".vfox-receipt.json")) {
		t.Error("no receipt was written")
	}
	must(t, filepath.WalkDir(f.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, err := os.ReadFile(path)
		mustNotContain(t, path, string(content), token)
		return err
	}))
}
