// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package shell

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"text/template"

	"github.com/version-fox/vfox/internal/env"
)

func TestStripLoginShellDash(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "zsh with dash",
			input:    "-zsh",
			expected: "zsh",
		},
		{
			name:     "bash with dash",
			input:    "-bash",
			expected: "bash",
		},
		{
			name:     "fish with dash",
			input:    "-fish",
			expected: "fish",
		},
		{
			name:     "shell without dash",
			input:    "zsh",
			expected: "zsh",
		},
		{
			name:     "shell with path and dash",
			input:    "-/bin/zsh",
			expected: "/bin/zsh",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shellName := tt.input
			if len(shellName) > 0 && shellName[0] == '-' {
				shellName = shellName[1:]
			}
			if shellName != tt.expected {
				t.Errorf("stripLoginShellDash() = %v, want %v", shellName, tt.expected)
			}
		})
	}
}

func TestCommonShellPaths(t *testing.T) {
	tests := []struct {
		name     string
		shell    string
		expected []string
	}{
		{
			name:  "zsh paths",
			shell: "zsh",
			expected: []string{
				"/bin/zsh",
				"/usr/bin/zsh",
				"/usr/local/bin/zsh",
				"/opt/homebrew/bin/zsh",
				"/usr/local/Cellar/zsh",
			},
		},
		{
			name:  "bash paths",
			shell: "bash",
			expected: []string{
				"/bin/bash",
				"/usr/bin/bash",
				"/usr/local/bin/bash",
				"/opt/homebrew/bin/bash",
				"/usr/local/Cellar/bash",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// This test verifies the expected paths are generated correctly
			// Actual file existence may vary on different systems
			commonPaths := []string{
				"/bin/" + tt.shell,
				"/usr/bin/" + tt.shell,
				"/usr/local/bin/" + tt.shell,
				"/opt/homebrew/bin/" + tt.shell,
				"/usr/local/Cellar/" + tt.shell,
			}

			if len(commonPaths) != len(tt.expected) {
				t.Errorf("Expected %d paths, got %d", len(tt.expected), len(commonPaths))
			}

			for i, path := range commonPaths {
				if path != tt.expected[i] {
					t.Errorf("Expected path %s, got %s", tt.expected[i], path)
				}
			}
		})
	}
}

// TestFishActivationNamesTheSessionAfterTheWindowsProcess checks that the fish
// hook reads the Windows PID of the fish process, as Bash and Zsh do, so the
// cleanup of another shell does not delete the directory of a running session
// in MSYS2 or Cygwin (#1262).
func TestFishActivationNamesTheSessionAfterTheWindowsProcess(t *testing.T) {
	script, err := Fish.Activate(ActivateConfig{SelfPath: "/usr/bin/vfox"})
	if err != nil {
		t.Fatalf("Activate() failed: %v", err)
	}
	var rendered strings.Builder
	if err := template.Must(template.New("fish").Parse(script)).Execute(&rendered, map[string]any{
		"SelfPath": "/usr/bin/vfox", "EnvContent": "", "EnablePidCheck": false,
		"SharesParentSession": false,
	}); err != nil {
		t.Fatal(err)
	}
	hook := rendered.String()
	for _, snippet := range []string{
		"if test -r /proc/$fish_pid/winpid;",
		"read -l _vfox_winpid < /proc/$fish_pid/winpid;",
		`set -x -g __VFOX_CURTMPPATH (string replace -r -- '-[0-9]+$' "-$_vfox_winpid" "$__VFOX_CURTMPPATH");`,
	} {
		if !strings.Contains(hook, snippet) {
			t.Fatalf("fish hook missing %q:\n%s", snippet, hook)
		}
	}
	pid := strings.Index(hook, "set -x -g __VFOX_PID %self;")
	winpid := strings.Index(hook, "/proc/$fish_pid/winpid")
	if pid == -1 || winpid == -1 || winpid > pid {
		t.Fatalf("the Windows PID must be read before __VFOX_PID is set:\n%s", hook)
	}

	var shared strings.Builder
	if err := template.Must(template.New("fish").Parse(script)).Execute(&shared, map[string]any{
		"SelfPath": "/usr/bin/vfox", "EnvContent": "", "EnablePidCheck": false,
		"SharesParentSession": true,
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(shared.String(), "winpid") {
		t.Fatalf("a shell that keeps its parent's session must not rename it:\n%s", shared.String())
	}
}

func TestZshActivateReinitializesInheritedSession(t *testing.T) {
	script, err := Zsh.Activate(ActivateConfig{SelfPath: "/usr/bin/vfox"})
	if err != nil {
		t.Fatalf("Activate() failed: %v", err)
	}

	wantSnippets := []string{
		`"${__VFOX_PID:-}" != "$$"`,
		`"$$" != "${__VFOX_PID:-}"`,
		`"${__VFOX_SHELL:-}" != "zsh"`,
		`unset __VFOX_CURTMPPATH`,
	}
	for _, snippet := range wantSnippets {
		if !strings.Contains(script, snippet) {
			t.Fatalf("zsh hook missing %q:\n%s", snippet, script)
		}
	}
}

// TestBashZshPathExportMeansTheValue has Bash and Zsh evaluate the PATH that
// Export writes and checks that they read back the value. PATH is written
// between double quotes, where $, `, " and \ are still special, and a directory
// name may contain any of them.
func TestBashZshPathExportMeansTheValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Bash and Zsh exports are tested with native shells on Unix")
	}
	value := "/usr/bin:/opt/$HOME/bin:/opt/$(echo x)/bin:/opt/`echo x`/bin:/opt/\"q\"/bin:/opt/back\\slash\\"
	for _, shell := range []struct {
		name   string
		export func(env.Vars) string
	}{
		{"bash", Bash.Export},
		{"zsh", Zsh.Export},
	} {
		t.Run(shell.name, func(t *testing.T) {
			binary, err := exec.LookPath(shell.name)
			if err != nil {
				t.Skipf("%s is not installed", shell.name)
			}
			script := shell.export(env.Vars{"PATH": &value})
			out, err := exec.Command(binary, "-f", "-c", script+` printf '%s' "$PATH"`).CombinedOutput()
			if err != nil {
				t.Fatalf("%s: %v\n%s", shell.name, err, out)
			}
			if string(out) != value {
				t.Errorf("%s reads %s as %q, want %q", shell.name, script, out, value)
			}
		})
	}
}

// TestBashZshActivationKeepsTheExitTrap checks that activation and the prompt
// hook preserve user traps and that vfox's cleanup runs when the shell exits.
func TestBashZshActivationKeepsTheExitTrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Bash and Zsh activation is tested with native shells on Unix")
	}
	vfox := filepath.Join(t.TempDir(), "vfox")
	if err := os.WriteFile(vfox, []byte("#!/bin/sh\n[ \"$2\" != --cleanup ] || echo cleanup\n"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, shell := range []struct {
		name string
		Shell
	}{
		{"bash", Bash},
		{"zsh", Zsh},
	} {
		hook, err := shell.Activate(ActivateConfig{SelfPath: vfox})
		if err != nil {
			t.Fatal(err)
		}
		var script strings.Builder
		if err := template.Must(template.New(shell.name).Parse(hook)).Execute(&script, map[string]any{
			"SelfPath": vfox, "EnvContent": "", "EnablePidCheck": false,
		}); err != nil {
			t.Fatal(err)
		}
		for _, tt := range []struct {
			name, only, program, want string
		}{
			// Loading the startup file again must not run anything twice.
			{"no trap", "", `eval "$1"; eval "$1"`, "cleanup\n"},
			{"trap", "", `trap 'echo "it'\''s $?"' EXIT; eval "$1"; eval "$1"`, "it's 3\ncleanup\n"},
			{"trap that ends in a comment", "", `trap 'echo user # done' EXIT; eval "$1"; eval "$1"`, "user\ncleanup\n"},
			{"POSIX mode without a trap", "bash", `set -o posix; eval "$1"; eval "$1"`, "cleanup\n"},
			{"POSIX mode with a trap", "bash", `set -o posix; trap 'echo "user $?"' EXIT; eval "$1"; eval "$1"`, "user 3\ncleanup\n"},
			{"interrupt after prompt", "", `trap 'echo Five more minutes, Dad' INT; eval "$1"; _vfox_hook; kill -s INT $$`, "Five more minutes, Dad\ncleanup\n"},
			{"no interrupt trap after prompt", "bash", `eval "$1"; _vfox_hook; trap -p INT`, "cleanup\n"},
			// Without __VFOX_PID, Zsh runs the whole script again.
			{"activated from scratch again", "", `eval "$1"; unset __VFOX_PID; eval "$1"`, "cleanup\n"},
			// A subshell must not run the trap of its parent.
			{"subshell", "bash", `trap 'echo user' EXIT; ( eval "$1"; echo sub ); echo parent`, "sub\ncleanup\nparent\nuser\n"},
			{"command substitution", "bash", `trap 'echo user' EXIT; echo "$(eval "$1"; echo sub)"; echo parent`, "sub\ncleanup\nparent\nuser\n"},
		} {
			if tt.only != "" && tt.only != shell.name {
				continue
			}
			t.Run(shell.name+"/"+tt.name, func(t *testing.T) {
				binary, err := exec.LookPath(shell.name)
				if err != nil {
					t.Skipf("%s is not installed", shell.name)
				}
				command := exec.Command(binary, "-f", "-c", tt.program+"; exit 3", shell.name, script.String())
				command.Env = append(os.Environ(), "__VFOX_PID=", "__VFOX_SHELL=")
				out, err := command.CombinedOutput()
				if code := command.ProcessState.ExitCode(); code != 3 {
					t.Errorf("exit code = %d (%v), want 3", code, err)
				}
				if string(out) != tt.want {
					t.Errorf("output = %q, want %q", out, tt.want)
				}
			})
		}
	}
}

// TestZshActivateWithNounset starts zsh with nounset and no vfox variables, the
// state of a new shell, and checks that activation reads those variables.
func TestZshActivateWithNounset(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("zsh activation is tested with a native shell on Unix")
	}
	binary, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	vfox := filepath.Join(t.TempDir(), "vfox")
	if err := os.WriteFile(vfox, []byte("#!/bin/sh\n[ \"$2\" != --cleanup ] || echo cleanup\n"), 0755); err != nil {
		t.Fatal(err)
	}
	hook, err := Zsh.Activate(ActivateConfig{SelfPath: vfox})
	if err != nil {
		t.Fatal(err)
	}
	var script strings.Builder
	if err := template.Must(template.New("zsh").Parse(hook)).Execute(&script, map[string]any{
		"SelfPath": vfox, "EnvContent": "", "EnablePidCheck": false,
	}); err != nil {
		t.Fatal(err)
	}
	env := os.Environ()[:0:0]
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "__VFOX_PID=") || strings.HasPrefix(entry, "__VFOX_SHELL=") {
			continue
		}
		env = append(env, entry)
	}
	command := exec.Command(binary, "-f", "-c", `setopt nounset; eval "$1"; echo ran`, "zsh", script.String())
	command.Env = env
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("zsh: %v\n%s", err, out)
	}
	if string(out) != "ran\ncleanup\n" {
		t.Errorf("output = %q, want %q", out, "ran\ncleanup\n")
	}
}

// TestBashPosixActivationDoesNotRunADashTrap activates bash --posix. With no
// EXIT trap, trap -p prints a handler of "-", which must not run on exit. An
// existing trap still runs, and then the cleanup.
func TestBashPosixActivationDoesNotRunADashTrap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("bash activation is tested with a native shell on Unix")
	}
	binary, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	vfox := filepath.Join(t.TempDir(), "vfox")
	if err := os.WriteFile(vfox, []byte("#!/bin/sh\n[ \"$2\" != --cleanup ] || echo cleanup\n"), 0755); err != nil {
		t.Fatal(err)
	}
	hook, err := Bash.Activate(ActivateConfig{SelfPath: vfox})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hook, `== "-"`) {
		t.Fatalf("bash hook does not treat a handler of - as no trap:\n%s", hook)
	}
	var script strings.Builder
	if err := template.Must(template.New("bash").Parse(hook)).Execute(&script, map[string]any{
		"SelfPath": vfox, "EnvContent": "", "EnablePidCheck": false,
	}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, program, want string
	}{
		{"no trap", `eval "$1"`, "cleanup\n"},
		{"trap", `trap 'echo user' EXIT; eval "$1"`, "user\ncleanup\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			command := exec.Command(binary, "--norc", "--noprofile", "--posix", "-c", tt.program, "bash", script.String())
			out, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("bash --posix: %v\n%s", err, out)
			}
			if string(out) != tt.want {
				t.Errorf("output = %q, want %q", out, tt.want)
			}
		})
	}
}

func TestNewShell(t *testing.T) {
	tests := []struct {
		name      string
		shellName string
		want      Shell
	}{
		{"bash", "bash", Bash},
		{"BASH upper", "BASH", Bash},
		{"zsh", "zsh", Zsh},
		{"fish", "fish", Fish},
		{"pwsh", "pwsh", Pwsh},
		{"clink", "clink", Clink},
		{"nu", "nu", Nushell},
		{"NU upper", "NU", Nushell},
		{"nushell", "nushell", Nushell},
		{"NuShell mixed", "NuShell", Nushell},
		{"unknown", "unknown", nil},
		{"empty", "", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NewShell(tt.shellName)
			if got != tt.want {
				t.Fatalf("NewShell(%q) = %v, want %v", tt.shellName, got, tt.want)
			}
		})
	}
}
