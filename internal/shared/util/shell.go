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
	"encoding/base64"
	"encoding/binary"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"unicode/utf16"
)

var powerShellQuotes = strings.NewReplacer(
	"'", "''",
	"\u2018", "\u2018\u2018",
	"\u2019", "\u2019\u2019",
	"\u201a", "\u201a\u201a",
	"\u201b", "\u201b\u201b",
)

// PowerShellQuote returns s wrapped in a PowerShell single-quoted string
// literal. PowerShell terminates a single-quoted literal on U+0027 and the
// typographic single-quote characters U+2018..U+201B, so each of those five
// characters is escaped by doubling it. Spaces, double quotes, backslashes,
// and angle brackets are all preserved literally, so this is safe for
// embedding Windows paths.
func PowerShellQuote(s string) string {
	return "'" + powerShellQuotes.Replace(s) + "'"
}

// PowerShellEncodedCommand encodes script as a UTF-16LE base64 string
// suitable for powershell.exe -EncodedCommand. The result consists only of
// [A-Za-z0-9+/=], so it survives the cmd-line layer unchanged even when the
// script itself contains spaces, quotes, or backslashes. PowerShell-only
// call sites (such as the upgrade launcher) use this transport via
// PowerShellCommand.
func PowerShellEncodedCommand(script string) string {
	utf16CodeUnits := utf16.Encode([]rune(script))
	buf := make([]byte, len(utf16CodeUnits)*2)
	for i, u := range utf16CodeUnits {
		binary.LittleEndian.PutUint16(buf[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// powershellArgs returns the argument slice that runs the given PowerShell
// script without any shell interpretation. The script is passed as a base64
// blob via -EncodedCommand, so spaces, quotes, and backslashes in the
// script are immune to Go's EscapeArg mangling.
func powershellArgs(script string) []string {
	return []string{
		"-NoProfile",
		"-NoLogo",
		"-NonInteractive",
		"-EncodedCommand",
		PowerShellEncodedCommand(script),
	}
}

// windowsCmdLine builds the raw Windows command line that runs command via
// cmd.exe: `<comSpec> /d /c <command>`. The command text is appended
// verbatim so cmd builtins (dir, mklink), switches (/b, /ad), quotes, and
// operators (&&, |, >) keep their exact cmd meaning, identical to typing the
// command in a terminal. `/d` skips AutoRun so launches stay hermetic.
//
// When the text after /c starts with a quote, cmd.exe usually removes that
// quote and the last one on the line, which breaks `"C:\R&D\tool.exe" --version`
// and `"C:\tool.exe" "C:\file"`. Such a command gets a pair of quotes for cmd.exe
// to remove, and /s, with which it always removes one. isProgram reports whether
// a text names a program (see needsOuterQuotes).
//
// Kept as a pure cross-platform function so it is unit-testable on any OS;
// windowsShellCommand (in shell_windows.go) passes its result to the OS via
// SysProcAttr.CmdLine, bypassing Go's EscapeArg mangling entirely.
func windowsCmdLine(comSpec, command string, isProgram func(string) bool) string {
	if strings.Contains(comSpec, " ") && (!strings.HasPrefix(comSpec, `"`) || !strings.HasSuffix(comSpec, `"`)) {
		comSpec = `"` + comSpec + `"`
	}
	if needsOuterQuotes(command, isProgram) {
		return comSpec + ` /d /s /c "` + command + `"`
	}
	return comSpec + " /d /c " + command
}

var windowsVariable = regexp.MustCompile(`%[^%]+%`)

// needsOuterQuotes reports whether command starts with a program in quotes that
// cmd.exe would not run once it removed the first and the last quote.
//
// Plugins also quote a whole command for cmd.exe to unquote, such as
// `"where git.exe" 2>nul` or `"C:\tool a & b\c.exe"`. The text alone does not
// tell it from a path, and a ^ in it may be part of a name or escape the next
// character. So the quoted text, with its %variables% replaced, has to name an
// existing program as it stands, which then wins over any other reading. Every
// other command stays as it is.
func needsOuterQuotes(command string, isProgram func(string) bool) bool {
	rest, quoted := strings.CutPrefix(strings.TrimLeft(command, " \t"), `"`)
	text, after, closed := strings.Cut(rest, `"`)
	if !quoted || !closed || strings.HasPrefix(after, `"`) {
		return false
	}
	program := windowsVariable.ReplaceAllStringFunc(text, func(name string) string {
		if value, ok := os.LookupEnv(strings.Trim(name, "%")); ok {
			return value
		}
		return name
	})
	// Without another quote cmd.exe runs the program itself, unless its path
	// holds one of these characters, or a space together with an @ or a variable.
	if !strings.Contains(after, `"`) && !strings.ContainsAny(program, "&(^,;=") &&
		(!strings.Contains(program, " ") || !strings.ContainsAny(text, "@%")) {
		return false
	}
	return isProgram(program)
}

// PowerShellCommand builds an *exec.Cmd that runs the given PowerShell
// script without any shell interpretation. Use this for PowerShell syntax
// (for example `& 'path'`). On Unix it falls back to /bin/sh -c so callers
// remain testable; the Windows-only call sites guard with IsWindows or
// runtime checks.
func PowerShellCommand(script string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return exec.Command("powershell.exe", powershellArgs(script)...)
	}
	return exec.Command("/bin/sh", "-c", script)
}

// ShellCommand builds an *exec.Cmd that runs the given shell command string
// with the platform's default shell: cmd.exe on Windows, /bin/sh on Unix.
// On Windows it invokes cmd.exe directly with an explicit raw command line
// (see windowsCmdLine), so paths containing spaces, quotes, or backslashes
// survive Go's EscapeArg mangling without changing the shell language.
// cmd.exe is used instead of powershell.exe because powershell.exe creates
// per-user profile directories under %USERPROFILE% on startup, which breaks
// hermetic runs (e.g. plugin development commands must not touch the user's
// home directory).
func ShellCommand(command string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		return windowsShellCommand(command)
	}
	return exec.Command("/bin/sh", "-c", command)
}

// RunPowerShellScript runs a PowerShell script via PowerShellCommand and
// returns combined stdout and stderr together with any error.
func RunPowerShellScript(script string) (output string, err error) {
	out, err := PowerShellCommand(script).CombinedOutput()
	return string(out), err
}

// RunShellScript runs command via ShellCommand and returns combined stdout
// and stderr together with any error. The error's message preserves the
// command output when the command exits non-zero.
func RunShellScript(command string) (output string, err error) {
	out, err := ShellCommand(command).CombinedOutput()
	return string(out), err
}

// IsWindows reports whether the current platform is Windows. Kept as a tiny
// helper so callers do not have to import runtime just for a GOOS check.
func IsWindows() bool {
	return runtime.GOOS == "windows"
}
