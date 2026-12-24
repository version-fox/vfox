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

package shell

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/util"
)

// powerShellValue evaluates an expression the way PowerShell reads it, for the
// two forms PowerShellEscape returns: a single-quoted literal, whose only escape
// is a doubled quote, and the decoding of base64 UTF-8. Anything else fails the
// test.
func powerShellValue(t *testing.T, expr string) string {
	t.Helper()
	const decodePrefix = "([System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('"
	const decodeSuffix = "')))"
	switch {
	case strings.HasPrefix(expr, decodePrefix) && strings.HasSuffix(expr, decodeSuffix):
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(strings.TrimPrefix(expr, decodePrefix), decodeSuffix))
		if err != nil {
			t.Fatalf("%q does not decode: %v", expr, err)
		}
		return string(raw)
	case len(expr) >= 2 && strings.HasPrefix(expr, "'") && strings.HasSuffix(expr, "'"):
		body := expr[1 : len(expr)-1]
		if strings.Contains(strings.ReplaceAll(body, "''", ""), "'") {
			t.Fatalf("%q has a quote that does not close the literal", expr)
		}
		return strings.ReplaceAll(body, "''", "'")
	}
	t.Fatalf("%q is neither a single-quoted literal nor the decoding of base64", expr)
	return ""
}

// isASCIIText reports whether s holds only ASCII bytes.
func isASCIIText(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// PowerShell reads the output of a native command with the console's code page,
// so what vfox prints for it has to be ASCII, and it has to mean the value.
func TestPowerShellEscapeIsASCIIAndMeansTheValue(t *testing.T) {
	for _, value := range []string{
		"",
		`C:\bin`,
		"C:/Program Files (x86)/vfox",
		"it's a 'quoted' value",
		"a$b`c\"d",
		"{{ not an action }}",
		"tab\tand\nnewline\rand control \x01",
		"C:\\用户\\bin",
		"emoji 😀 and a typographic quote’s",
	} {
		expr := PowerShellEscape(value)
		if !isASCIIText(expr) {
			t.Errorf("PowerShellEscape(%q) = %q is not ASCII", value, expr)
		}
		if got := powerShellValue(t, expr); got != value {
			t.Errorf("PowerShellEscape(%q) = %q, which PowerShell reads as %q", value, expr, got)
		}
	}
}

func TestPwshExportIsASCII(t *testing.T) {
	path := "C:\\用户\\bin;C:\\Windows"
	version := "1.0.0"
	out := Pwsh.Export(env.Vars{
		"PATH":          &path,
		"ALPHA_VERSION": &version,
		"WITH.DOT":      &version,
		"GONE":          nil,
	})
	if !isASCIIText(out) {
		t.Fatalf("Export returned text that is not ASCII:\n%s", out)
	}
	for _, want := range []string{
		"$env:ALPHA_VERSION='1.0.0';",
		"$env:PATH=" + PowerShellEscape(path) + ";",
		// A name that $env: cannot spell goes through the .NET API.
		"[System.Environment]::SetEnvironmentVariable('WITH.DOT','1.0.0');",
		"Remove-Item -Path 'env:/GONE';",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("Export is missing %q:\n%s", want, out)
		}
	}
	if got := Pwsh.Export(env.Vars{"WITH.DOT": nil}); got != "[System.Environment]::SetEnvironmentVariable('WITH.DOT',[NullString]::Value);" {
		t.Errorf("unset of a name that $env: cannot spell = %q", got)
	}
}

func TestPwshActivateHookIsASCIIAndStillATemplate(t *testing.T) {
	for _, self := range []string{
		"C:/Users/张三/scoop/apps/vfox/current/vfox.exe", // a user name that is not ASCII
		"C:/Users/O'Brien/vfox.exe",
		"C:/{{odd}}/vfox.exe", // text/template would read {{ as the start of an action
	} {
		script, err := Pwsh.Activate(ActivateConfig{SelfPath: self})
		if err != nil {
			t.Fatalf("Activate(%q): %v", self, err)
		}
		if !isASCIIText(script) {
			t.Errorf("Activate(%q) is not ASCII:\n%s", self, script)
		}
		// renderActivateScript executes the script as a template, with the export as EnvContent.
		tmpl, err := template.New("hook").Parse(script)
		if err != nil {
			t.Fatalf("Activate(%q) is not a template: %v", self, err)
		}
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, struct{ SelfPath, EnvContent string }{self, "$env:ALPHA_VERSION='1.0.0';"}); err != nil {
			t.Fatalf("executing the hook for %q: %v", self, err)
		}
		hook := buf.String()
		if !strings.Contains(hook, "$env:ALPHA_VERSION='1.0.0';") {
			t.Errorf("the hook for %q does not hold the export:\n%s", self, hook)
		}
		// The first line of the hook runs vfox by the path it was given.
		end := strings.Index(hook, " env --cleanup 2>$null")
		if end < 0 {
			t.Fatalf("the hook for %q has no cleanup call:\n%s", self, hook)
		}
		head := hook[:end]
		start := strings.LastIndex(head, "& ")
		if start < 0 {
			t.Fatalf("the cleanup call of the hook for %q is not a call operator:\n%s", self, hook)
		}
		if got := powerShellValue(t, head[start+len("& "):]); got != self {
			t.Errorf("the hook runs %q for %q", got, self)
		}
	}
}

// powerShells returns the PowerShells on this machine: Windows PowerShell and
// PowerShell 7, whichever is installed. The native test skips without one.
func powerShells(t *testing.T) []string {
	t.Helper()
	var found []string
	for _, name := range []string{"powershell", "pwsh"} {
		if path, err := exec.LookPath(name); err == nil {
			found = append(found, path)
		}
	}
	if len(found) == 0 {
		t.Skip("neither powershell nor pwsh is installed")
	}
	return found
}

// TestPwshUnsetRemovesVariableInPowerShell runs the export of a value and then
// its unset, as Export writes them, in each PowerShell on this machine, and
// checks what the session holds afterwards. The text assertions cannot show the
// difference: from PowerShell 7.5 on, SetEnvironmentVariable(name, $null) only
// empties the variable, so a name that $env: cannot spell must be unset with
// [NullString]::Value instead.
func TestPwshUnsetRemovesVariableInPowerShell(t *testing.T) {
	shells := powerShells(t)
	for _, name := range []string{"PLAIN_NAME", "WITH.DOT"} {
		value := "present"
		script := "$ErrorActionPreference = 'Stop';\n" +
			Pwsh.Export(env.Vars{name: &value}) + "\n" +
			"$before = [System.Environment]::GetEnvironmentVariable('" + name + "');\n" +
			Pwsh.Export(env.Vars{name: nil}) + "\n" +
			"$exists = Test-Path -LiteralPath 'Env:" + name + "';\n" +
			"$after = [System.Environment]::GetEnvironmentVariable('" + name + "');\n" +
			"Write-Output ('set=' + $before + ' exists=' + $exists + ' null=' + ($null -eq $after));\n"
		for _, shell := range shells {
			t.Run(name+" in "+filepath.Base(shell), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(script))
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", shell, err, out, stderr.String())
				}
				const want = "set=present exists=False null=True"
				if got := strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")); got != want {
					t.Errorf("%s reports %q after the unset of %s, want %q\nstderr: %s", shell, got, name, want, stderr.String())
				}
			})
		}
	}
}

// TestPowerShellEscapeEvaluatesToTheValueInPowerShell has each PowerShell on
// this machine evaluate what PowerShellEscape writes, and checks that it gives
// the value back. The tests above read the expression with a Go function that
// follows PowerShell's rules; this one asks PowerShell, which also decides what
// counts as a quote: it closes a single-quoted literal with a typographic quote
// too. The values come back as base64 of their UTF-8 bytes, so the console's
// code page does not matter on the way out either.
func TestPowerShellEscapeEvaluatesToTheValueInPowerShell(t *testing.T) {
	shells := powerShells(t)
	values := []string{
		"",
		`C:\bin`,
		"it's a 'quoted' value",
		"'",
		"''",
		"a$b`c\"d",
		"$(Get-Date) ${env:PATH} $env:PATH",
		"{{ not an action }}",
		"tab\tand\nnewline\rand control \x01 and \x7f",
		"C:\\用户\\bin",
		"emoji 😀",
		"typographic ‘quotes’, ‚low‛ ones, “double” ones and a no-break\u00a0space",
	}
	var script strings.Builder
	script.WriteString("$ErrorActionPreference = 'Stop';\n")
	for _, value := range values {
		script.WriteString("[Console]::Out.WriteLine([System.Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes(" +
			PowerShellEscape(value) + ")));\n")
	}
	for _, shell := range shells {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(script.String()))
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", shell, err, out, stderr.String())
			}
			lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
			if len(lines) != len(values)+1 || lines[len(values)] != "" { // the last line ends with a newline
				t.Fatalf("%s printed %d lines for %d values:\n%s\nstderr: %s", shell, len(lines)-1, len(values), out, stderr.String())
			}
			for i, value := range values {
				raw, err := base64.StdEncoding.DecodeString(lines[i])
				if err != nil {
					t.Errorf("%s printed %q for %q, which is not base64: %v", shell, lines[i], value, err)
					continue
				}
				if string(raw) != value {
					t.Errorf("%s reads %s as %q, want %q", shell, PowerShellEscape(value), raw, value)
				}
			}
		})
	}
}

// TestPwshPromptKeepsStatusOfLastCommand draws the prompt that the hook wraps
// after commands that end in different ways, in each PowerShell on this machine.
// A prompt theme reads $? and $LASTEXITCODE first, so the vfox that the hook
// runs before it must not change them. The hook is loaded in both documented
// ways: "$(...)" joins its lines with spaces, Out-String keeps them.
func TestPwshPromptKeepsStatusOfLastCommand(t *testing.T) {
	shells := powerShells(t)

	// A stand-in for vfox: a native command that succeeds and prints an export.
	self := filepath.Join(t.TempDir(), "vfox")
	stub := "#!/bin/sh\necho \"\\$env:HOOK_RUNS=1+\\$env:HOOK_RUNS;\"\n"
	exit := "& sh -c 'exit %CODE%'"
	if runtime.GOOS == "windows" {
		self += ".cmd"
		stub = "@echo $env:HOOK_RUNS=1+$env:HOOK_RUNS;\r\n"
		exit = "& cmd /c 'exit %CODE%'"
	}
	if err := os.WriteFile(self, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	activate, err := Pwsh.Activate(ActivateConfig{SelfPath: self})
	if err != nil {
		t.Fatal(err)
	}
	// PowerShell reads the hook line by line, as it does the output of vfox.
	hookFile := filepath.Join(t.TempDir(), "hook.txt")
	if err := os.WriteFile(hookFile, []byte(strings.ReplaceAll(activate, "{{.EnvContent}}", "")), 0o644); err != nil {
		t.Fatal(err)
	}
	readHook := "Get-Content -Encoding UTF8 -LiteralPath " + PowerShellEscape(hookFile)
	forms := map[string]string{
		"quoted":     "Invoke-Expression \"$(" + readHook + ")\"",
		"Out-String": readHook + " | Out-String | Invoke-Expression",
	}
	script := strings.Join([]string{
		"$ErrorActionPreference = 'Stop';",
		"$env:__VFOX_INITIALIZED = $null;",
		"function prompt { $ok = $?; $code = $global:LASTEXITCODE; \"ok=$ok code=$code\" }",
		"%ACTIVATE%",
		"$ErrorActionPreference = 'Continue';",
		"$env:HOOK_RUNS = 0; $Error.Clear();",
		strings.ReplaceAll(exit, "%CODE%", "3"),
		"prompt",
		strings.ReplaceAll(exit, "%CODE%", "0"),
		"prompt",
		"Get-Item -LiteralPath 'no such file' -ErrorAction SilentlyContinue",
		"prompt",
		"\"runs=$env:HOOK_RUNS errors=$($Error.Count)\"",
	}, "\n")
	want := strings.Join([]string{
		"ok=False code=3",
		"ok=True code=0",
		"ok=False code=0",
		"runs=3 errors=1", // the error of Get-Item, none from the hook
	}, "\n")

	for _, shell := range shells {
		for form, load := range forms {
			t.Run(filepath.Base(shell)+"/"+form, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				cmd := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(strings.Replace(script, "%ACTIVATE%", load, 1)))
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", shell, err, out, stderr.String())
				}
				if got := strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")); got != want {
					t.Errorf("the prompt under the hook in %s printed\n%s\nwant\n%s\nstderr: %s", shell, got, want, stderr.String())
				}
			})
		}
	}
}
