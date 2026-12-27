//go:build windows

// Copyright 2026 vfox project contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShellCommandWindows(t *testing.T) {
	cmd := ShellCommand(`echo hello`)
	if len(cmd.Args) == 0 {
		t.Fatalf("ShellCommand args is empty")
	}
	// ShellCommand must stay on cmd.exe: plugin commands use cmd syntax
	// (e.g. `dir /b /ad`), which PowerShell would reinterpret.
	if got := strings.ToLower(cmd.Args[0]); !strings.HasSuffix(got, "cmd.exe") && got != "cmd" {
		t.Errorf("ShellCommand first arg = %q, want cmd.exe", cmd.Args[0])
	}
	if len(cmd.Args) != 4 || cmd.Args[1] != "/d" || cmd.Args[2] != "/c" || cmd.Args[3] != "echo hello" {
		t.Errorf("ShellCommand args = %v, want [cmd.exe /d /c 'echo hello']", cmd.Args)
	}
	if cmd.SysProcAttr == nil {
		t.Fatalf("ShellCommand SysProcAttr is nil, want raw CmdLine")
	}
	// The raw command line carries the command verbatim so spaces, quotes,
	// and backslashes survive Go's EscapeArg mangling.
	if !strings.HasSuffix(cmd.SysProcAttr.CmdLine, " /d /c echo hello") {
		t.Errorf("ShellCommand CmdLine = %q, want suffix %q", cmd.SysProcAttr.CmdLine, " /d /c echo hello")
	}
}

func TestShellCommandWindowsPathWithSpaces(t *testing.T) {
	// cmd syntax with spaces and quotes must be preserved verbatim in the
	// raw command line; this is what makes the command safe to pass through
	// Go's exec.Command → CreateProcess chain.
	script := `mklink /j "C:\Program Files\vfox\link" "C:\Program Files\vfox\target"`
	cmd := ShellCommand(script)
	if cmd.SysProcAttr == nil {
		t.Fatalf("ShellCommand SysProcAttr is nil, want raw CmdLine")
	}
	if !strings.HasSuffix(cmd.SysProcAttr.CmdLine, " /d /c "+script) {
		t.Errorf("ShellCommand CmdLine = %q, want suffix %q", cmd.SysProcAttr.CmdLine, " /d /c "+script)
	}
}

// cmd.exe must run a program by its quoted path whatever its folder is called,
// also with a quoted argument after it.
func TestRunShellScriptWindowsQuotedProgram(t *testing.T) {
	program, err := os.ReadFile(filepath.Join(os.Getenv("SystemRoot"), "System32", "findstr.exe"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"RD", "R D", "R(D)", "R&D", "R^D", "R,D", "R & D", "R D^"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), name)
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			exe, data := filepath.Join(dir, "findstr.exe"), filepath.Join(dir, "data.txt")
			if err := os.WriteFile(exe, program, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(data, []byte("ok line\r\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			batch := filepath.Join(dir, "tool.cmd")
			if err := os.WriteFile(batch, []byte("@echo ok line\r\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			line := `"` + exe + `" /c:ok "` + data + `"`
			for _, command := range []string{
				`"` + exe + `" /c:ok < "` + data + `"`,
				line,
				line + " 2>nul",
				`"` + line + `"`,
				`"` + line + `" 2>nul`,
				`"type "` + data + `" 2>nul"`,
				`"` + batch + `"`,
				`"` + batch + `" `,
				`"` + batch + "\"\t",
				`"` + strings.TrimSuffix(batch, ".cmd") + `" a`,
				`"findstr /c:"ok" "` + data + `""`,
				`"echo ok line" 2>nul`,
				`"` + batch + `" 2>nul`,
				`"` + strings.TrimSuffix(batch, ".cmd") + `"`,
				`"` + filepath.ToSlash(batch) + `" 2>nul`,
			} {
				output, err := RunShellScript(command)
				if err != nil || strings.TrimSpace(output) != "ok line" {
					t.Errorf("RunShellScript(%q) = %q, %v, want %q", command, output, err, "ok line")
				}
			}
		})
	}
}

// Lines that cmd.exe runs without help keep running: a caret that escapes, a
// variable with its own quotes, and two commands in one pair of quotes.
func TestRunShellScriptWindowsQuotedCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"R&D", "R D", "sub"} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tool.cmd"), []byte("@echo ok %1\r\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("VFOX_QUOTED", `"R D"`)
	t.Setenv("VFOX_AMP", `R&D`)
	t.Setenv("VFOX_SUB", `sub`)
	for command, want := range map[string]string{
		`"R^&D\tool.cmd" a`:              "ok a",
		`"%VFOX_QUOTED%\tool.cmd" a`:     "ok a",
		`"%VFOX_AMP%\tool.cmd" a`:        "ok a",
		`"echo a& sub\tool.cmd" 2>nul`:   "a\r\nok",
		`"echo a&& %VFOX_SUB%\tool.cmd"`: "a\r\nok",
		`"echo a&sub\..\sub\tool.cmd"`:   "a\r\nok",
		`"sub\tool.cmd " a b" "c d""`:    `ok " a b"`,
		`"sub\..\R&D\tool" a`:            "ok a",
	} {
		output, err := RunShellScript(command)
		if err != nil || strings.TrimSpace(output) != want {
			t.Errorf("RunShellScript(%q) = %q, %v, want %q", command, output, err, want)
		}
	}
}

func TestIsWindowsProgram(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", filepath.Join(dir, "bin"))
	t.Setenv("PATHEXT", ".EXE;.CMD")
	for _, folder := range []string{"bin", "sub", "folder.exe"} {
		if err := os.Mkdir(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"here.cmd", `bin\onpath.cmd`, `sub\tool.exe`} {
		if err := os.WriteFile(file, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]bool{
		dir + `\sub\tool.exe`:       true,
		dir + `\sub\tool`:           true,
		`sub\tool.exe`:              true,
		`sub/tool`:                  true,
		`sub\..\sub\tool.exe`:       true,
		`onpath`:                    true,
		`sub\tool.exe `:             false,
		`x a & sub\..\sub\tool.exe`: false,
		`x a/../sub/tool.exe`:       false,
		`here.cmd\..\sub\tool.exe`:  false,
		`sub\missing.exe`:           false,
		`sub`:                       false,
		dir + `\folder.exe`:         false,
		`missing`:                   false,
		``:                          false,
	} {
		if got := isWindowsProgram(name); got != want {
			t.Errorf("isWindowsProgram(%q) = %v, want %v", name, got, want)
		}
	}
	// A name without a folder in the current directory, unless this variable
	// tells cmd.exe not to look there.
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	if isWindowsProgram("here") {
		t.Error("isWindowsProgram(here) = true with NoDefaultCurrentDirectoryInExePath")
	}
	if err := os.Unsetenv("NoDefaultCurrentDirectoryInExePath"); err != nil {
		t.Fatal(err)
	}
	if !isWindowsProgram("here") {
		t.Error("isWindowsProgram(here) = false, want true")
	}
}
