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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// homePlugin exports a variable next to PATH, as the java, golang and gradle
// plugins do.
const homePlugin = `PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}, {key="ALPHA_HOME", value=ctx.path}} end
`

// sdkVarsShell is how one shell runs the session of TestSDKVarsFollowTheSDK.
// VFOX, PROJECT and PLAIN in the scripts stand for paths.
type sdkVarsShell struct {
	name     string
	args     []string
	activate string
	cd       string // DIR stands for the directory
	prompt   string
	set      string // sets ALPHA_HOME to /mine
	print    string // LABEL stands for the name of the step
	unuse    string
}

var sdkVarsShells = []sdkVarsShell{
	{
		name: "bash", args: []string{"--noprofile", "--norc", "-c"},
		activate: `eval "$('VFOX' activate bash)"`, cd: `cd 'DIR'`, prompt: `_vfox_hook`,
		set: `export ALPHA_HOME=/mine`, print: `echo "LABEL=${ALPHA_HOME-unset}"`,
		unuse: `'VFOX' unuse -p alpha`,
	},
	{
		name: "zsh", args: []string{"-f", "-c"},
		activate: `eval "$('VFOX' activate zsh)"`, cd: `cd 'DIR'`, prompt: `_vfox_hook`,
		set: `export ALPHA_HOME=/mine`, print: `echo "LABEL=${ALPHA_HOME-unset}"`,
		unuse: `'VFOX' unuse -p alpha`,
	},
	{
		name: "fish", args: []string{"--no-config", "-c"},
		activate: `'VFOX' activate fish | source`, cd: `cd 'DIR'`, prompt: `emit fish_prompt`,
		set: `set -gx ALPHA_HOME /mine`, print: `if set -q ALPHA_HOME; echo "LABEL=$ALPHA_HOME"; else; echo LABEL=unset; end`,
		unuse: `'VFOX' unuse -p alpha`,
	},
	{
		name: "pwsh", args: []string{"-NoProfile", "-NonInteractive", "-Command"},
		activate: `Invoke-Expression "$(& 'VFOX' activate pwsh | Out-String)"`, cd: `Set-Location 'DIR'`, prompt: `prompt | Out-Null`,
		set: `$env:ALPHA_HOME = '/mine'`, print: `if (Test-Path env:ALPHA_HOME) { "LABEL=$env:ALPHA_HOME" } else { "LABEL=unset" }`,
		unuse: `& 'VFOX' unuse -p alpha`,
	},
	{
		name: "nu", args: []string{"--no-config-file", "-c"},
		// VFOX.nu is what `vfox activate nushell` printed: source needs a file.
		activate: `source 'VFOX.nu'`, cd: `cd 'DIR'`, prompt: `for hook in $env.config.hooks.pre_prompt { do --env $hook }`,
		set: `$env.ALPHA_HOME = '/mine'`, print: `print $"LABEL=($env.ALPHA_HOME? | default 'unset')"`,
		unuse: `^'VFOX' unuse -p alpha`,
	},
}

// The variables an SDK exports besides PATH follow it: when no scope selects
// the SDK any more, the shell gets back what it had before vfox set them.
func TestSDKVarsFollowTheSDK(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the sessions are exercised on Unix only")
	}
	vfox := buildVfox(t)

	for _, sh := range sdkVarsShells {
		for name, before := range map[string]string{"unset before": "", "set before": "/opt/my alpha $1"} {
			t.Run(sh.name+"/"+name, func(t *testing.T) {
				shell, err := exec.LookPath(sh.name)
				if err != nil {
					t.Skipf("%s is not installed", sh.name)
				}
				f := newCLIFixture(t, false)
				f.writePlugin(t, "alpha", homePlugin)
				f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
				must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
				plain := filepath.Join(f.root, "plain")
				must(t, os.MkdirAll(plain, 0755))
				// A shell that has not activated vfox yet.
				f.env["__VFOX_SHELL"], f.env["__VFOX_CURTMPPATH"] = "-", "-"
				f.env["XDG_CONFIG_HOME"] = filepath.Join(f.root, "config")
				f.env["XDG_DATA_HOME"] = filepath.Join(f.root, "data")
				f.env["PATH"] = pathList(f.system, "/usr/bin", "/bin")
				want := "unset"
				f.env["ALPHA_HOME"] = "-"
				if before != "" {
					want, f.env["ALPHA_HOME"] = before, before
				}
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				self := filepath.Join(f.root, "vfox")
				linkFile(t, vfox, self)
				if sh.name == "nu" {
					script := runCommand(t, f.command(ctx, self, "activate", "nushell")).mustSucceed(t, "vfox activate nushell")
					must(t, os.WriteFile(self+".nu", []byte(script.stdout), 0644))
				}

				inProject := filepath.Join(f.work, ".vfox", "sdks", "alpha")
				var script []string
				var expected []string
				step := func(label, value string, commands ...string) {
					script = append(script, commands...)
					script = append(script, strings.ReplaceAll(sh.print, "LABEL", label))
					expected = append(expected, label+"="+value)
				}
				cd := func(dir string) string { return strings.ReplaceAll(sh.cd, "DIR", dir) }

				step("activated in the project", inProject, sh.activate, sh.prompt)
				step("left the project", want, cd(plain), sh.prompt)
				step("back in the project", inProject, cd(f.work), sh.prompt, sh.prompt, sh.prompt)
				step("left it again", want, cd(plain), sh.prompt)
				// Putting the value back is done once, not at every prompt.
				step("set by the user", "/mine", sh.set, sh.prompt, sh.prompt, sh.prompt)
				step("in the project over it", inProject, cd(f.work), sh.prompt)
				step("unused", "/mine", sh.unuse, sh.prompt)

				source := strings.ReplaceAll(strings.Join(script, "\n"), "VFOX", self)
				r := runCommand(t, f.command(ctx, shell, append(sh.args, source)...)).mustSucceed(t, sh.name)
				var got []string
				for _, line := range strings.Split(r.stdout, "\n") {
					if strings.Contains(line, "=") {
						got = append(got, strings.TrimSpace(line))
					}
				}
				if strings.Join(got, "\n") != strings.Join(expected, "\n") {
					t.Fatalf("ALPHA_HOME:\n%s\nwant:\n%s\nstderr: %s", strings.Join(got, "\n"), strings.Join(expected, "\n"), r.stderr)
				}
				if state := readFile(t, statePath(t, f)); strings.Contains(state, "/mine") || before != "" && strings.Contains(state, "/opt/my alpha") {
					t.Errorf("a value of the user was written to disk: %s", state)
				}
				if r.stderr != "" {
					t.Errorf("%s printed errors: %s", sh.name, r.stderr)
				}
			})
		}
	}
}

// statePath is the env-state.json of the only session of f.
func statePath(t *testing.T, f *cliFixture) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(f.userHome, "tmp", "*", "env-state.json"))
	must(t, err)
	if len(paths) != 1 {
		t.Fatalf("state files = %v, want one", paths)
	}
	return paths[0]
}

// A shell started from an activated one inherits the variables together with
// the record of them, so it can put them back too.
func TestSDKVarsInNestedShell(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash on Unix")
	}
	vfox := buildVfox(t)
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", homePlugin)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	f.env["__VFOX_SHELL"], f.env["__VFOX_CURTMPPATH"] = "-", "-"
	f.env["PATH"] = pathList(f.system, "/usr/bin", "/bin")
	f.env["ALPHA_HOME"] = "/opt/alpha"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	activate := `eval "$('` + vfox + `' activate bash)"; `
	inner := `cd "$HOME"; ` + activate + `echo "$ALPHA_HOME"; ` +
		// Set by the profile of the nested shell before it activates vfox.
		`cd project; _vfox_hook; ALPHA_HOME=/profile; ` + activate + `cd "$HOME"; _vfox_hook; echo "$ALPHA_HOME"`
	script := activate + `echo "$ALPHA_HOME"; INNER=$1; bash --noprofile --norc -c "$INNER"; cd "$HOME"; _vfox_hook; echo "$ALPHA_HOME"`
	r := runCommand(t, f.command(ctx, bash, "--noprofile", "--norc", "-c", script, "bash", inner)).mustSucceed(t, "bash")
	want := strings.Join([]string{filepath.Join(f.work, ".vfox", "sdks", "alpha"), "/opt/alpha", "/profile", "/opt/alpha", ""}, "\n")
	if r.stdout != want {
		t.Fatalf("ALPHA_HOME:\n%s\nwant:\n%s\nstderr: %s", r.stdout, want, r.stderr)
	}
}
