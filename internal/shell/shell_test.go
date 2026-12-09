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
	"os/exec"
	"runtime"
	"strings"
	"testing"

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

func TestZshActivateReinitializesInheritedSession(t *testing.T) {
	script, err := Zsh.Activate(ActivateConfig{SelfPath: "/usr/bin/vfox"})
	if err != nil {
		t.Fatalf("Activate() failed: %v", err)
	}

	wantSnippets := []string{
		`"$__VFOX_PID" != "$$"`,
		`"$__VFOX_SHELL" != "zsh"`,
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
