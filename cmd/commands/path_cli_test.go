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
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var (
	exportedPath = regexp.MustCompile(`export PATH="([^"]*)"`)
	// bash quotes a value that holds ':' as $'...'
	exportedOrig = regexp.MustCompile(`export __VFOX_ORIG_PATH=(?:\$'([^']*)'|([^;']*));`)
	// PowerShell is told $env:PATH='...'
	exportedPwshPath = regexp.MustCompile(`\$env:PATH='([^']*)'`)
)

// exportedBaseline returns the value the script exports as __VFOX_ORIG_PATH.
func exportedBaseline(output string) (string, bool) {
	match := exportedOrig.FindStringSubmatch(output)
	if match == nil {
		return "", false
	}
	return match[1] + match[2], true
}

// pathOf returns the entries of the PATH a command tells the shell to export.
func pathOf(t *testing.T, r cliResult) []string {
	t.Helper()
	match := exportedPath.FindStringSubmatch(r.stdout)
	if match == nil {
		t.Fatalf("no PATH export in:\n%s\nstderr: %s", r.stdout, r.stderr)
	}
	return strings.Split(match[1], ":")
}

// pathFixture is a shell that has vfox active with alpha selected globally, and
// a directory (what path_helper, the Windows machine PATH or `pnpm setup` put
// there) in front of vfox's.
type pathFixture struct {
	*cliFixture
	inherited, vfoxBin string
}

func newPathFixture(t *testing.T) pathFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	p := pathFixture{
		cliFixture: f,
		inherited:  filepath.Join(f.root, "usr-local", "bin"),
		vfoxBin:    filepath.Join(f.userHome, "sdks", "alpha", "bin"),
	}
	f.env["PATH"] = pathList(p.inherited, p.vfoxBin, f.system)
	return p
}

func indexOf(entries []string, want string) int {
	for i, entry := range entries {
		if entry == want {
			return i
		}
	}
	return -1
}

func TestEnvPathModeDecidesWhatStaysInFront(t *testing.T) {
	f := newPathFixture(t)
	f.env["__VFOX_ORIG_PATH"] = pathList(f.inherited, f.system)
	legacyOrder := shellPaths(f.inherited, f.vfoxBin, f.system) // vfox 1.0.x: everything in front of vfox's directory stays there
	baselineOrder := shellPaths(f.vfoxBin, f.inherited, f.system)
	check := func(what string, want []string) {
		t.Helper()
		got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
		if strings.Join(got, ":") != strings.Join(want, ":") {
			t.Errorf("%s: PATH = %v, want %v (a cached answer was served?)", what, got, want)
		}
	}

	// Nothing configured: what the shell brought goes behind vfox's directory.
	check("the default", baselineOrder)

	// Changing the setting must show at the next prompt, not when the PATH
	// happens to change: the output of the previous prompt is cached.
	f.writeUserConfig(t, "path:\n  mode: legacy\n")
	check("legacy", legacyOrder)

	f.writeUserConfig(t, "path:\n  mode: baseline\n")
	check("baseline", baselineOrder)

	f.writeUserConfig(t, "path:\n  mode: legacy\n")
	check("legacy again", legacyOrder)

	// Dropping the setting brings the default back.
	f.writeUserConfig(t, "")
	check("the default again", baselineOrder)
}

// `path.preserve` is read from config.yaml, which the cache does not watch by
// modification time, and the mode can stay the same while the directories to
// preserve change. The next prompt must still follow the setting.
// PowerShell gets the PATH the way the operating system spells it, where bash
// gets a POSIX list: `;` between C:\a\b on Windows, `:` elsewhere. The order is
// the same one.
func TestEnvWritesThePathTheWayPowerShellSpellsIt(t *testing.T) {
	f := newPathFixture(t)
	f.env["__VFOX_SHELL"] = "pwsh" // vfox spells the PATH after the hook it runs in
	f.env["__VFOX_ORIG_PATH"] = pathList(f.inherited, f.system)
	check := func(what string, want ...string) {
		t.Helper()
		r := f.run(t, "env", "-s", "pwsh").mustSucceed(t, "env")
		match := exportedPwshPath.FindStringSubmatch(r.stdout)
		if match == nil {
			t.Fatalf("%s: no PATH export in:\n%s\nstderr: %s", what, r.stdout, r.stderr)
		}
		if got := strings.Split(match[1], string(os.PathListSeparator)); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s: PATH = %v, want %v", what, got, want)
		}
	}

	check("the default", f.vfoxBin, f.inherited, f.system)
	f.writeUserConfig(t, "path:\n  mode: legacy\n")
	check("legacy", f.inherited, f.vfoxBin, f.system)
}

// Git Bash and MSYS2 keep the lists of their shell in POSIX form (/c/a:/c/b) and
// hand a native program that or, converted, the Windows form (C:\a;C:\b). The
// baseline that `vfox activate` recorded has to be understood in both: this is
// the machine PATH of #732.
func TestEnvReadsTheBaselineInTheFormGitBashHoldsIt(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows has two spellings of a path list")
	}
	for _, tt := range []struct {
		name string
		orig func(inherited, system string) string
	}{
		{"the Windows form", func(inherited, system string) string { return pathList(inherited, system) }},
		{"the POSIX form", func(inherited, system string) string { return strings.Join(shellPaths(inherited, system), ":") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newPathFixture(t) // a fixture of its own: the output of a prompt is cached
			f.env["__VFOX_ORIG_PATH"] = tt.orig(f.inherited, f.system)
			got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
			if want := shellPaths(f.vfoxBin, f.inherited, f.system); strings.Join(got, ":") != strings.Join(want, ":") {
				t.Errorf("PATH = %v, want %v: the inherited directory belongs behind vfox's", got, want)
			}
		})
	}
}

func TestEnvFollowsPathPreserveAtTheNextPrompt(t *testing.T) {
	f := newPathFixture(t)
	f.env["__VFOX_ORIG_PATH"] = pathList(f.inherited, f.system)
	inFront := shellPaths(f.inherited, f.vfoxBin, f.system)
	behind := shellPaths(f.vfoxBin, f.inherited, f.system)
	check := func(what string, want []string) {
		t.Helper()
		got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
		if strings.Join(got, ":") != strings.Join(want, ":") {
			t.Errorf("%s: PATH = %v, want %v (a cached answer was served?)", what, got, want)
		}
	}

	f.writeUserConfig(t, fmt.Sprintf("path:\n  mode: baseline\n  preserve:\n    - %s\n", f.inherited))
	check("a preserved directory stays in front", inFront)
	check("and again, from the cache", inFront)

	f.writeUserConfig(t, "path:\n  mode: baseline\n")
	check("the directory is no longer preserved", behind)

	f.writeUserConfig(t, fmt.Sprintf("path:\n  mode: baseline\n  preserve:\n    - %s\n", f.inherited))
	check("the directory is preserved again", inFront)
}

// What `path.preserve` expands to depends on the environment, which can change
// without the PATH changing.
func TestEnvFollowsAnEnvironmentVariableOfPathPreserve(t *testing.T) {
	f := newPathFixture(t)
	f.env["__VFOX_ORIG_PATH"] = pathList(f.inherited, f.system)
	f.writeUserConfig(t, "path:\n  mode: baseline\n  preserve:\n    - $PNPM_HOME\n")

	f.env["PNPM_HOME"] = f.inherited
	got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
	if got[0] != shellPath(f.inherited) {
		t.Fatalf("PNPM_HOME is preserved, so it stays in front: PATH = %v", got)
	}
	delete(f.env, "PNPM_HOME")
	got = pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
	if got[0] != shellPath(f.vfoxBin) {
		t.Errorf("PNPM_HOME is gone, so nothing is preserved: PATH = %v, want vfox first (a cached answer was served?)", got)
	}
}

func TestEnvKeepsWhatWasAddedAfterActivation(t *testing.T) {
	f := newPathFixture(t)
	pnpm := filepath.Join(f.root, "pnpm", "bin")
	f.env["PATH"] = pathList(pnpm, f.inherited, f.vfoxBin, f.system)
	f.env["__VFOX_ORIG_PATH"] = pathList(f.inherited, f.system)
	f.writeUserConfig(t, "path:\n  mode: baseline\n")

	got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
	if want := shellPaths(pnpm, f.vfoxBin, f.inherited, f.system); strings.Join(got, ":") != strings.Join(want, ":") {
		t.Errorf("PATH = %v, want %v: pnpm was added after activation and stays in front, the inherited directory does not", got, want)
	}
}

func TestEnvKeepsAnActiveVirtualenvInFrontInEveryMode(t *testing.T) {
	f := newPathFixture(t)
	venv := filepath.Join(f.root, "venv")
	f.env["VIRTUAL_ENV"] = venv
	f.env["PATH"] = pathList(filepath.Join(venv, "bin"), f.inherited, f.vfoxBin, f.system)
	f.env["__VFOX_ORIG_PATH"] = pathList(filepath.Join(venv, "bin"), f.inherited, f.system)

	for _, mode := range []string{"legacy", "baseline", "aggressive"} {
		f.writeUserConfig(t, "path:\n  mode: "+mode+"\n")
		got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
		if got[0] != shellPath(filepath.Join(venv, "bin")) {
			t.Errorf("%s: PATH = %v, the active virtualenv must stay first", mode, got)
		}
	}
}

func TestEnvAggressiveModeAndPreserve(t *testing.T) {
	f := newPathFixture(t)
	cargo := filepath.Join(f.root, "cargo", "bin")
	f.env["PATH"] = pathList(cargo, f.inherited, f.vfoxBin, f.system)
	f.writeUserConfig(t, fmt.Sprintf("path:\n  mode: aggressive\n  preserve:\n    - %s\n", cargo))

	got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
	if want := shellPaths(cargo, f.vfoxBin, f.inherited, f.system); strings.Join(got, ":") != strings.Join(want, ":") {
		t.Errorf("PATH = %v, want %v", got, want)
	}
}

// An old activation script never recorded a baseline, and neither did a shell
// that was started before vfox was upgraded. The one mode that needs a baseline
// to tell inherited entries from added ones, which is also the default, must not
// reorder the PATH of such a shell. `aggressive` does not read the baseline, so
// it demotes the same entries with or without one.
func TestEnvWithoutABaselineOnlyBaselineModeFallsBackToLegacy(t *testing.T) {
	f := newPathFixture(t)
	legacyOrder := shellPaths(f.inherited, f.vfoxBin, f.system)
	demotedOrder := shellPaths(f.vfoxBin, f.inherited, f.system)
	for _, tt := range []struct {
		name, config string
		want         []string
	}{
		{"the default", "", legacyOrder},
		{"baseline", "path:\n  mode: baseline\n", legacyOrder},
		{"legacy", "path:\n  mode: legacy\n", legacyOrder},
		{"aggressive", "path:\n  mode: aggressive\n", demotedOrder},
	} {
		f.writeUserConfig(t, tt.config)
		got := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env"))
		if strings.Join(got, ":") != strings.Join(tt.want, ":") {
			t.Errorf("%s without a baseline: PATH = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestActivateRecordsTheBaselineOncePerSession(t *testing.T) {
	f := newPathFixture(t)
	f.env["PATH"] = pathList(f.inherited, f.system) // nothing of vfox's yet
	delete(f.env, "__VFOX_SHELL")
	baseline := strings.Join(shellPaths(f.inherited, f.system), ":") // as the bash hook holds it

	// A fresh shell: the PATH it found is recorded.
	r := f.run(t, "activate", "bash").mustSucceed(t, "activate")
	if got, ok := exportedBaseline(r.stdout); !ok || got != baseline {
		t.Fatalf("baseline export = %q (%v), want %s\n%s", got, ok, baseline, r.stdout)
	}

	// The same session running activate again (a re-sourced rc file) keeps the
	// baseline it has, so that what was added since is not mistaken for inherited.
	f.env["__VFOX_ORIG_PATH"] = "/recorded/earlier"
	f.env["__VFOX_PID"] = fmt.Sprint(os.Getpid()) // the child's parent: the same session
	r = f.run(t, "activate", "bash").mustSucceed(t, "activate")
	mustNotContain(t, "activate in the same session", r.stdout, "export __VFOX_ORIG_PATH=")

	// A shell started from another shell inherited the variable, not the session.
	f.env["__VFOX_PID"] = "1"
	r = f.run(t, "activate", "bash").mustSucceed(t, "activate")
	if got, ok := exportedBaseline(r.stdout); !ok || got != baseline {
		t.Fatalf("an inherited session must record its own baseline, got %q (%v)\n%s", got, ok, r.stdout)
	}
}

func TestActivateUsesTheCurrentShellForTheSessionDirectory(t *testing.T) {
	f := newEmptyCLIFixture(t, false)
	pid := fmt.Sprint(os.Getpid()) // the parent of the activate process
	f.env["__VFOX_PID"] = pid
	f.env["__VFOX_CURTMPPATH"] = filepath.Join(f.userHome, "tmp", "existing-session")
	r := f.runProcess(t, "activate", "bash").mustSucceed(t, "reactivate")
	mustContain(t, "reactivation in the same shell", r.stdout, "existing-session")

	f.env["__VFOX_PID"] = fmt.Sprint(os.Getpid() + 1) // inherited from another shell
	r = f.runProcess(t, "activate", "bash").mustSucceed(t, "activate")
	if !regexp.MustCompile(`export __VFOX_CURTMPPATH=[^;]*-` + pid + `'?;`).MatchString(r.stdout) {
		t.Fatalf("want a session directory for shell %s, got:\n%s", pid, r.stdout)
	}
}

// The system Bash on macOS forks an extra process for command substitution.
func TestBashActivationUsesTheShellPIDAfterCommandSubstitution(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses macOS /bin/bash")
	}
	f := newEmptyCLIFixture(t, false)
	f.env["__VFOX_PID"] = "1"
	cmd := f.command(t.Context(), "/bin/bash", "--noprofile", "--norc", "-c", `
		eval "$("$1" activate bash)"
		trap - EXIT
		echo "$$ $__VFOX_CURTMPPATH"
		[[ "$__VFOX_CURTMPPATH" == *-$$ ]]
	`, "bash", f.vfoxCommand(t))
	runCommand(t, cmd).mustSucceed(t, "activate in Bash")
}

func TestActivateBaselineLeavesOutVfoxDirectories(t *testing.T) {
	f := newPathFixture(t) // PATH: inherited, vfox, system
	delete(f.env, "__VFOX_SHELL")
	r := f.run(t, "activate", "bash").mustSucceed(t, "activate")
	if got, ok := exportedBaseline(r.stdout); !ok || got != strings.Join(shellPaths(f.inherited, f.system), ":") {
		t.Fatalf("baseline = %q (%v): vfox's own directory is not part of what the shell brought", got, ok)
	}
}

func TestActivateAppliesThePathMode(t *testing.T) {
	// The workaround for #337/#732 was to drop vfox's directories from PATH
	// before activating, so that nothing counted as "in front of vfox".
	// Activation itself now knows that everything it finds was already there.
	f := newPathFixture(t)
	delete(f.env, "__VFOX_SHELL")

	for _, tt := range []struct{ name, config string }{
		{"the default", ""},
		{"baseline", "path:\n  mode: baseline\n"},
	} {
		f.writeUserConfig(t, tt.config)
		got := pathOf(t, f.run(t, "activate", "bash").mustSucceed(t, "activate"))
		if got[0] != shellPath(f.vfoxBin) || indexOf(got, shellPath(f.inherited)) < 1 {
			t.Errorf("%s: PATH = %v, want vfox's directory first and the inherited one behind it", tt.name, got)
		}
	}

	// What vfox 1.0.x did has to be asked for.
	f.writeUserConfig(t, "path:\n  mode: legacy\n")
	legacy := pathOf(t, f.run(t, "activate", "bash").mustSucceed(t, "activate"))
	if legacy[0] != shellPath(f.inherited) {
		t.Errorf("legacy: PATH = %v, want the inherited directory first as before", legacy)
	}
}

func TestActivateInAnIDEDoesNotLeakTheBaseline(t *testing.T) {
	f := newPathFixture(t)
	delete(f.env, "__VFOX_SHELL")
	f.env["VSCODE_RESOLVING_ENVIRONMENT"] = "1"
	r := f.run(t, "activate", "bash").mustSucceed(t, "activate")
	mustContain(t, "activate", r.stdout, "unset __VFOX_ORIG_PATH;")
	mustNotContain(t, "activate", r.stdout, "export __VFOX_ORIG_PATH=")
}

// The documentation tells people to use `vfox config` for the new settings.
func TestConfigCommandHandlesTheNewSettings(t *testing.T) {
	f := newCLIFixture(t, false)
	userConfig := filepath.Join(f.userHome, "config.yaml")

	if out := f.run(t, "config", "path.mode").mustSucceed(t, "config path.mode").stdout; strings.TrimSpace(out) != "baseline" {
		t.Errorf("default path.mode = %q", out)
	}
	if out := f.run(t, "config", "diagnostics.onUse").mustSucceed(t, "config diagnostics.onUse").stdout; strings.TrimSpace(out) != "true" {
		t.Errorf("default diagnostics.onUse = %q", out)
	}

	// The documentation tells people to run this to keep the behavior of vfox 1.0.x.
	f.run(t, "config", "path.mode", "legacy").mustSucceed(t, "config path.mode legacy")
	f.run(t, "config", "diagnostics.onUse", "false").mustSucceed(t, "config diagnostics.onUse false")
	saved := readFile(t, userConfig)
	mustContain(t, "config.yaml", saved, "mode: legacy", "onUse: false")

	if out := f.run(t, "config", "path.mode").mustSucceed(t, "config path.mode").stdout; strings.TrimSpace(out) != "legacy" {
		t.Errorf("path.mode = %q after setting it", out)
	}
	list := f.run(t, "config", "--list").mustSucceed(t, "config --list").stdout
	mustContain(t, "config --list", list, "path.mode = legacy", "diagnostics.onUse = false", "path.preserve = []", "diagnostics.ignore = []")

	// What was set is what the other commands see.
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.env["PATH"] = pathList(filepath.Join(f.root, "pnpm", "bin"), filepath.Join(f.userHome, "sdks", "alpha", "bin"), f.system)
	must(t, os.MkdirAll(filepath.Join(f.root, "pnpm", "bin"), 0755))
	writeCommand(t, filepath.Join(f.root, "pnpm", "bin"), "alphatool")
	mustNotContain(t, "use with diagnostics.onUse false", f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output(), "comes before vfox")

	f.run(t, "config", "--unset", "diagnostics.onUse").mustSucceed(t, "config --unset diagnostics.onUse")
	f.run(t, "config", "--unset", "path.mode").mustSucceed(t, "config --unset path.mode")
	list = f.run(t, "config", "--list").mustSucceed(t, "config --list").stdout
	mustContain(t, "config --list after unset", list, "path.mode = baseline", "diagnostics.onUse = true")
	mustContain(t, "use with the default settings", f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output(), "comes before vfox")
}
