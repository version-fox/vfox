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
 *
 */

package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestIncludeAndLibPathOfAnInstalledVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.MkdirAll(filepath.Join(home, "include"), 0755))
	must(t, os.MkdirAll(filepath.Join(home, "lib"), 0755))

	// A Makefile gets the path and nothing else.
	if out := f.run(t, "include-path", "alpha@1.0.0").mustSucceed(t, "include-path").stdout; out != filepath.Join(home, "include")+"\n" {
		t.Errorf("include-path = %q, want the include directory alone", out)
	}
	if out := f.run(t, "lib-path", "alpha@1.0.0").mustSucceed(t, "lib-path").stdout; out != filepath.Join(home, "lib")+"\n" {
		t.Errorf("lib-path = %q, want the lib directory alone", out)
	}
}

func TestIncludePathOfTheVersionInEffect(t *testing.T) {
	f := newCLIFixture(t, false)
	home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.MkdirAll(filepath.Join(home, "include"), 0755))

	r := f.run(t, "include-path", "alpha").mustFail(t, "include-path with no version in effect")
	mustContain(t, "stderr", r.stderr, "no installed version of alpha is set here")

	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	if out := strings.TrimSpace(f.run(t, "include-path", "alpha").mustSucceed(t, "include-path alpha").stdout); out != filepath.Join(home, "include") {
		t.Errorf("include-path alpha = %q, want the directory of the version in effect", out)
	}
}

// Without a version, include-path names the version that `vfox env` puts on
// PATH, so that build tools get the headers of the commands the shell runs.
// Sdk.Current would find nothing when the project asks for a version it has not
// installed, while the shell still runs the installed one.
func TestIncludePathFollowsTheVersionTheShellUses(t *testing.T) {
	t.Run("the installed global version when the project asks for a missing one", func(t *testing.T) {
		f := newCLIFixture(t, false)
		home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		must(t, os.MkdirAll(filepath.Join(home, "include"), 0755))
		f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644)) // not installed

		if out := strings.TrimSpace(f.run(t, "include-path", "alpha").mustSucceed(t, "include-path alpha").stdout); out != filepath.Join(home, "include") {
			t.Errorf("include-path alpha = %q, want the installed version the shell uses", out)
		}
	})

	t.Run("the installed project version over the global one", func(t *testing.T) {
		f := newCLIFixture(t, false)
		global := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		project := f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
		must(t, os.MkdirAll(filepath.Join(global, "include"), 0755))
		must(t, os.MkdirAll(filepath.Join(project, "include"), 0755))
		f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644))

		if out := strings.TrimSpace(f.run(t, "include-path", "alpha").mustSucceed(t, "include-path alpha").stdout); out != filepath.Join(project, "include") {
			t.Errorf("include-path alpha = %q, want the project's version", out)
		}
	})

	t.Run("nothing installed for the directory", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644)) // not installed

		r := f.run(t, "include-path", "alpha").mustFail(t, "include-path when the only version asked for is missing")
		mustContain(t, "stderr", r.stderr, "no installed version of alpha is set here")
	})
}

// noisyPlugin writes to stdout in each way a plugin can, as it loads and when
// it is asked for its paths.
const noisyPlugin = `PLUGIN = {name="noisy", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
print("load print")
io.write("load io.write\n")
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:Paths(ctx)
  print("hook print")
  io.write("hook io.write\n")
  io.stdout:write("hook io.stdout\n")
  os.execute("echo hook os.execute")
  return {paths={include=ctx.path .. "/include"}}
end
`

// chattyPlugin is loaded to read its legacy version file, whichever SDK is
// asked about.
const chattyPlugin = `PLUGIN = {name="chatty", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".chattyrc"}}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:ParseLegacyFile(ctx)
  print("legacy print")
  return {version="1.0.0"}
end
`

// A build tool takes stdout as the path, so whatever plugins print has to go to
// stderr.
func TestPathCommandsPrintNothingButThePath(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "noisy", noisyPlugin)
	f.writePlugin(t, "chatty", chattyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("chatty true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".chattyrc"), []byte("1.0.0\n"), 0644))
	home := f.installOnDisk(t, "noisy", "1.0.0")
	must(t, os.MkdirAll(filepath.Join(home, "include"), 0755))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nnoisy = \"1.0.0\"\n"), 0644))

	// A process of its own shows what really reaches the standard streams.
	r := f.runProcess(t, "include-path", "noisy").mustSucceed(t, "include-path noisy")
	if want := filepath.Join(home, "include") + "\n"; r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
	mustContain(t, "stderr", r.stderr, "load print", "load io.write", "hook print", "hook io.write",
		"hook io.stdout", "hook os.execute", "legacy print")
}

// A version file that cannot be read is reported as such, not as a missing
// version.
func TestIncludePathReportsVersionFilesItCannotRead(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools\n"), 0644))

	r := f.run(t, "include-path", "alpha").mustFail(t, "include-path with a broken .vfox.toml")
	mustContain(t, "stderr", r.stderr, "cannot tell which version applies here")
}

func TestIncludePathOfALinkedVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	must(t, os.MkdirAll(filepath.Join(external, "include"), 0755))
	f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link")

	// The plugin reports the directory under the version's own path, which is a
	// link to the linked SDK, so the path printed leads into that SDK.
	home := filepath.Join(f.shared, "cache", "alpha", "v-sys", "alpha-sys")
	if out := strings.TrimSpace(f.run(t, "include-path", "alpha@sys").mustSucceed(t, "include-path of a linked version").stdout); out != filepath.Join(home, "include") {
		t.Errorf("include-path alpha@sys = %q, want %q", out, filepath.Join(home, "include"))
	}
}

func TestPathCommandsUnderstandAliasesAndTheConventionalV(t *testing.T) {
	f := newCLIFixture(t, false)
	home := f.installOnDisk(t, "alpha", "21.0.2+13", "alphatool")
	must(t, os.MkdirAll(filepath.Join(home, "include"), 0755))
	f.run(t, "alias", "set", "alpha", "j21", "21.0.2+13").mustSucceed(t, "alias set")

	want := filepath.Join(home, "include")
	for _, arg := range []string{"alpha@v21.0.2+13", "alpha@j21"} {
		if out := strings.TrimSpace(f.run(t, "include-path", arg).mustSucceed(t, "include-path "+arg).stdout); out != want {
			t.Errorf("include-path %s = %q, want %q", arg, out, want)
		}
	}
}

func TestPathCommandsReportWhatIsMissing(t *testing.T) {
	f := newCLIFixture(t, false)

	r := f.run(t, "include-path", "alpha@nope").mustFail(t, "include-path of a version that is not installed")
	mustContain(t, "stderr", r.stderr, "alpha@nope is not installed")

	f.installOnDisk(t, "plain", "1.0.0")
	r = f.run(t, "lib-path", "plain@1.0.0").mustFail(t, "lib-path of a plugin without the hook")
	mustContain(t, "stderr", r.stderr, "plain@1.0.0 has no lib directory")

	// The plugin reports include, but the directory is not on disk.
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	r = f.run(t, "include-path", "alpha@2.0.0").mustFail(t, "include-path of a directory that is not there")
	mustContain(t, "stderr", r.stderr, "not an existing directory")

	f.run(t, "include-path").mustFail(t, "include-path without an SDK")
}

// Both commands take one <sdk>[@<version>]. Anything after it is a mistake, and
// printing a path anyway would hand a build tool a directory it may not have
// asked for, so nothing may reach stdout.
func TestPathCommandsRejectExtraArguments(t *testing.T) {
	f := newCLIFixture(t, false)
	home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.MkdirAll(filepath.Join(home, "include"), 0755))
	must(t, os.MkdirAll(filepath.Join(home, "lib"), 0755))

	for _, command := range []string{"include-path", "lib-path"} {
		for _, extra := range []string{"unexpected", "alpha@1.0.0"} {
			label := command + " alpha@1.0.0 " + extra
			r := f.run(t, command, "alpha@1.0.0", extra).mustFail(t, label)
			mustContain(t, "stderr", r.stderr, "invalid arguments")
			if r.stdout != "" {
				t.Errorf("%s printed %q, want nothing", label, r.stdout)
			}
		}
	}
}

func TestPathCommandsRejectMalformedAndUnknownArguments(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")

	r := f.run(t, "include-path", "alpha@").mustFail(t, "include-path with an empty version")
	mustContain(t, "stderr", r.stderr, "invalid arguments")

	r = f.run(t, "lib-path", "nosuch").mustFail(t, "lib-path of an SDK without a plugin")
	mustContain(t, "stderr", r.stderr, "nosuch not supported")

	r = f.run(t, "include-path", "nosuch@1.0.0").mustFail(t, "include-path of an SDK without a plugin")
	mustContain(t, "stderr", r.stderr, "nosuch not supported")

	// vfox cannot load its settings, so it cannot find any SDK either.
	f.writeUserConfig(t, "proxy: [\n")
	r = f.run(t, "include-path", "alpha@1.0.0").mustFail(t, "include-path with a broken config.yaml")
	mustContain(t, "stderr", r.stderr, "load config failed")
}

// betaPathsPlugin is a second SDK that reports an include directory.
const betaPathsPlugin = `PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:Paths(ctx) return {paths={include=ctx.path .. "/include"}} end
`

// The commands vfox exec runs get the versions it selected, so the path commands
// without a version name those, not the ones the version files ask for.
func TestPathCommandsFollowVfoxExec(t *testing.T) {
	// VFOX_HOME apart from the user's home: the vfox that the command runs needs
	// it as well.
	f := newCLIFixture(t, true)
	f.writePlugin(t, "beta", betaPathsPlugin)
	include := map[string]string{}
	for _, spec := range []string{"alpha@1.0.0", "alpha@2.0.0", "beta@1.0.0", "beta@2.0.0"} {
		name, version, _ := strings.Cut(spec, "@")
		include[spec] = filepath.Join(f.installOnDisk(t, name, version), "include")
		must(t, os.MkdirAll(include[spec], 0755))
	}
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nbeta = \"1.0.0\"\n"), 0644))
	vfox := f.vfoxCommand(t)

	for _, tt := range []struct {
		why  string
		args []string
		want string
	}{
		{"the version exec selected", []string{"exec", "alpha@2.0.0", "--", vfox, "include-path", "alpha"}, "alpha@2.0.0"},
		{"however the SDK is spelled", []string{"exec", "Alpha@2.0.0", "--", vfox, "include-path", "ALPHA"}, "alpha@2.0.0"},
		{"a version named inside exec", []string{"exec", "alpha@2.0.0", "--", vfox, "include-path", "alpha@1.0.0"}, "alpha@1.0.0"},
		{"the first of two versions of an SDK", []string{"exec", "alpha@2.0.0", "alpha@1.0.0", "--", vfox, "include-path", "alpha"}, "alpha@2.0.0"},
		{"the configured version of an SDK exec did not name", []string{"exec", "alpha@2.0.0", "--", vfox, "include-path", "beta"}, "beta@1.0.0"},
		{"an outer exec's selection", []string{"exec", "beta@2.0.0", "--", vfox, "exec", "alpha@2.0.0", "--", vfox, "include-path", "beta"}, "beta@2.0.0"},
		{"the inner exec's selection", []string{"exec", "alpha@1.0.0", "--", vfox, "exec", "alpha@2.0.0", "--", vfox, "include-path", "alpha"}, "alpha@2.0.0"},
	} {
		r := f.run(t, tt.args...).mustSucceed(t, tt.why)
		if want := include[tt.want] + "\n"; r.stdout != want {
			t.Errorf("%s: stdout = %q, want %q", tt.why, r.stdout, want)
		}
	}
}

// A nested exec keeps on PATH what the outer one put there for the SDKs it does
// not name, so that the versions it passes on are the ones whose commands run.
// This takes the default layout, where the installed versions are under a .vfox
// directory, which exec otherwise takes out of PATH.
func TestNestedExecKeepsTheOuterSelectionOnPath(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "beta", betaPathsPlugin)
	bin := map[string]string{}
	for _, spec := range []string{"alpha@1.0.0", "alpha@2.0.0", "beta@1.0.0", "beta@2.0.0"} {
		name, version, _ := strings.Cut(spec, "@")
		bin[spec] = filepath.Join(f.installOnDisk(t, name, version), "bin")
	}
	vfox := f.vfoxCommand(t)
	// showpath prints the PATH it runs with.
	showpath := filepath.Join(f.system, commandFile("showpath"))
	script := "#!/bin/sh\nprintf '%s\\n' \"$PATH\"\n"
	if runtime.GOOS == "windows" {
		script = "@echo off\r\necho %PATH%\r\n"
	}
	must(t, os.WriteFile(showpath, []byte(script), 0755))

	for _, tt := range []struct {
		why  string
		args []string
		want []string
	}{
		{
			"the outer exec's other SDK stays, after the inner ones",
			[]string{"exec", "beta@2.0.0", "alpha@1.0.0", "--", vfox, "exec", "alpha@2.0.0", "--", showpath},
			[]string{bin["alpha@2.0.0"], bin["beta@2.0.0"], f.system},
		},
		{
			"through a third exec",
			[]string{"exec", "beta@2.0.0", "--", vfox, "exec", "alpha@2.0.0", "--", vfox, "exec", "alpha@1.0.0", "--", showpath},
			[]string{bin["alpha@1.0.0"], bin["beta@2.0.0"], f.system},
		},
		{
			"an SDK the inner exec names is replaced",
			[]string{"exec", "beta@2.0.0", "--", vfox, "exec", "beta@1.0.0", "--", showpath},
			[]string{bin["beta@1.0.0"], f.system},
		},
	} {
		r := f.run(t, tt.args...).mustSucceed(t, tt.why)
		if got := filepath.SplitList(strings.TrimSpace(r.stdout)); !slices.Equal(got, tt.want) {
			t.Errorf("%s: PATH = %q, want %q", tt.why, got, tt.want)
		}
	}
}

// vfoxCommand writes a command that runs this test binary as vfox, for a process
// that vfox itself starts, whose environment lacks what the fixture sets.
func (f *cliFixture) vfoxCommand(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	script, name := "#!/bin/sh\nVFOX_TEST_CLI=1 exec '"+exe+"' '-test.run=^TestCLIProcess$' -- \"$@\"\n", "vfox-under-test"
	if runtime.GOOS == "windows" {
		script, name = "@echo off\r\nset VFOX_TEST_CLI=1\r\n\""+exe+"\" \"-test.run=^TestCLIProcess$\" -- %*\r\n", name+".cmd"
	}
	path := filepath.Join(f.system, name)
	must(t, os.WriteFile(path, []byte(script), 0755))
	return path
}

// SDK names are not case-sensitive, so a version file may spell one as it likes,
// for every command that reads or writes it.
func TestToolNamesInVersionFilesAreNotCaseSensitive(t *testing.T) {
	f := newCLIFixture(t, false)
	global := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	project := f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "3.0.0", "alphatool")
	must(t, os.MkdirAll(filepath.Join(global, "include"), 0755))
	must(t, os.MkdirAll(filepath.Join(project, "include"), 0755))
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	toml := filepath.Join(f.work, ".vfox.toml")
	must(t, os.WriteFile(toml, []byte("[tools]\nAlpha = \"2.0.0\"\n"), 0644))
	read := func() string {
		data, err := os.ReadFile(toml)
		must(t, err)
		return string(data)
	}

	mustContain(t, "current alpha", f.run(t, "current", "alpha").mustSucceed(t, "current alpha").stdout, "2.0.0")
	if out := f.run(t, "include-path", "alpha").mustSucceed(t, "include-path alpha").stdout; out != filepath.Join(project, "include")+"\n" {
		t.Errorf("include-path alpha = %q, want the project's version", out)
	}
	// The project's version is the only one of the SDK that env puts on PATH.
	env := f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout
	mustContain(t, "env --json", env, "v-2.0.0")
	mustNotContain(t, "env --json", env, "v-1.0.0")
	r := f.run(t, "exec", "alpha", "--", f.vfoxCommand(t), "include-path", "alpha").mustSucceed(t, "exec alpha")
	if r.stdout != filepath.Join(project, "include")+"\n" {
		t.Errorf("exec alpha ran with %q, want the project's version", r.stdout)
	}

	f.run(t, "use", "-p", "alpha@3.0.0").mustSucceed(t, "use -p alpha@3.0.0")
	if got := read(); got != "[tools]\nAlpha = \"3.0.0\"\n" {
		t.Errorf(".vfox.toml after use -p = %q, want its one entry changed", got)
	}
	f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse -p alpha")
	mustNotContain(t, ".vfox.toml after unuse -p", read(), "3.0.0")

	// Of two spellings in one file, the same one counts every time.
	must(t, os.WriteFile(toml, []byte("[tools]\nAlpha = \"3.0.0\"\nalpha = \"2.0.0\"\n"), 0644))
	for range 10 {
		env := f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout
		mustContain(t, "env --json", env, "v-2.0.0")
		mustNotContain(t, "env --json", env, "v-1.0.0", "v-3.0.0")
	}
	script := f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash").stdout
	mustContain(t, "env -s bash", script, "export PATH")
	link, err := os.Readlink(filepath.Join(f.work, ".vfox", "sdks", "alpha"))
	if runtime.GOOS != "windows" && (err != nil || !strings.Contains(link, "v-2.0.0")) {
		t.Errorf("project link = %q, %v, want 2.0.0", link, err)
	}
}
