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
	"slices"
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

// pwshHookForms returns the commands that activate vfox in PowerShell in both
// documented ways: "$(...)" joins the lines of the hook with spaces, Out-String
// keeps them. The hook runs a stand-in for vfox, a native command that succeeds
// and prints an export which counts its runs in $env:HOOK_RUNS.
func pwshHookForms(t *testing.T) map[string]string {
	t.Helper()
	self := filepath.Join(t.TempDir(), "vfox")
	stub := "#!/bin/sh\necho \"\\$env:HOOK_RUNS=1+\\$env:HOOK_RUNS;\"\n"
	if runtime.GOOS == "windows" {
		self += ".cmd"
		stub = "@echo $env:HOOK_RUNS=1+$env:HOOK_RUNS;\r\n"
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
	return map[string]string{
		"quoted":     "Invoke-Expression \"$(" + readHook + ")\"",
		"Out-String": readHook + " | Out-String | Invoke-Expression",
	}
}

// runPwshSession runs script in shell and returns what it printed.
func runPwshSession(t *testing.T, shell, script string) (stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(script))
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\nstdout: %s\nstderr: %s", shell, err, out, errOut.String())
	}
	return strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")), errOut.String()
}

// TestPwshPromptKeepsStatusOfLastCommand draws the prompt that the hook wraps
// after commands that end in different ways, in each PowerShell on this machine.
// A prompt theme reads $? and $LASTEXITCODE first, so the vfox that the hook
// runs before it must not change them.
func TestPwshPromptKeepsStatusOfLastCommand(t *testing.T) {
	shells := powerShells(t)

	exit := "& sh -c 'exit %CODE%'"
	if runtime.GOOS == "windows" {
		exit = "& cmd /c 'exit %CODE%'"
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

	forms := pwshHookForms(t)
	for _, shell := range shells {
		for form, load := range forms {
			t.Run(filepath.Base(shell)+"/"+form, func(t *testing.T) {
				got, stderr := runPwshSession(t, shell, strings.Replace(script, "%ACTIVATE%", load, 1))
				if got != want {
					t.Errorf("the prompt under the hook in %s printed\n%s\nwant\n%s\nstderr: %s", shell, got, want, stderr)
				}
			})
		}
	}
}

// TestPwshHookInConstrainedLanguageMode activates vfox in a language-mode
// constrained session: locking down Windows with AppLocker or WDAC still allows
// PowerShell scripts, and the prompt hook must install and run vfox without
// errors there. The session sets LanguageMode itself, as issue #1222's repro
// does; a system policy would set it before the profile runs. The hook keeps the
// wrapped prompt in a global variable instead of GetNewClosure(), and skips
// console property setters that CLM refuses.
func TestPwshHookInConstrainedLanguageMode(t *testing.T) {
	shells := powerShells(t)
	forms := pwshHookForms(t)
	script := strings.Join([]string{
		"$Error.Clear();",
		"$ExecutionContext.SessionState.LanguageMode = 'ConstrainedLanguage';",
		"function prompt { 'CLM>' }",
		"%ACTIVATE%",
		"$installed = \"$function:prompt\" -match 'vfoxPromptHook';",
		"$activationErrors = @($Error).Count;",
		"$env:HOOK_RUNS = 0;",
		"$drawn = prompt;",
		"\"installed=$installed activationErrors=$activationErrors drawn=$drawn runs=$env:HOOK_RUNS promptErrors=$(@($Error).Count)\"",
	}, "\n")
	want := "installed=True activationErrors=0 drawn=CLM> runs=1 promptErrors=0"
	for _, shell := range shells {
		for form, load := range forms {
			t.Run(filepath.Base(shell)+"/"+form, func(t *testing.T) {
				got, stderr := runPwshSession(t, shell, strings.Replace(script, "%ACTIVATE%", load, 1))
				if got != want {
					t.Errorf("ConstrainedLanguage prompt in %s printed %q, want %q\nstderr: %s", shell, got, want, stderr)
				}
			})
		}
	}
}

// TestPwshHookAfterProfileReload activates vfox again in a session whose prompt
// has changed, as `. $PROFILE` does when the profile defines a prompt or another
// tool has put its own on top. The hook has to come back, vfox has to run once
// for each prompt, however many hooks are below it, and the cleanup must be
// registered once.
func TestPwshHookAfterProfileReload(t *testing.T) {
	const (
		// What Activate.ps1 of a Python virtualenv and the shell integration of an
		// editor do: both prompts call the one they replaced.
		virtualenv = "Copy-Item function:prompt function:_OLD_VIRTUAL_PROMPT; function prompt { '(venv) ' + (_OLD_VIRTUAL_PROMPT) }"
		deactivate = "Copy-Item function:_OLD_VIRTUAL_PROMPT function:prompt"
		editor     = "$Global:__EditorOriginalPrompt = $function:prompt; function prompt { '[editor] ' + (& $Global:__EditorOriginalPrompt) }"
		draw       = "$env:HOOK_RUNS = 0; $drawn = prompt; \"$drawn runs=$env:HOOK_RUNS\""
	)
	sessions := map[string]struct{ steps, want []string }{
		"prompt replaced": {
			[]string{"function prompt { 'first>' }", "%ACTIVATE%", draw, "function prompt { 'second>' }", "%ACTIVATE%", draw, "%ACTIVATE%", draw},
			[]string{"first> runs=1", "second> runs=1", "second> runs=1"},
		},
		"prompt wrapped twice": {
			[]string{
				"function prompt { 'PS>' }", "%ACTIVATE%", draw,
				virtualenv, draw, "%ACTIVATE%", draw, "%ACTIVATE%", draw,
				editor, draw, "%ACTIVATE%", draw,
				deactivate, draw,
			},
			[]string{
				"PS> runs=1",
				"(venv) PS> runs=1", "(venv) PS> runs=1", "(venv) PS> runs=1",
				"[editor] (venv) PS> runs=1", "[editor] (venv) PS> runs=1",
				"PS> runs=1",
			},
		},
		// Ctrl+C ends a prompt early too. The next one has to ask vfox again.
		"prompt throws once": {
			[]string{
				"$global:broken = $true; function prompt { if ($global:broken) { $global:broken = $false; throw 'broken theme' }; 'PS>' }", "%ACTIVATE%",
				"try { " + draw + " } catch { \"$_\" }", draw,
			},
			[]string{"broken theme", "PS> runs=1"},
		},
		// A function that reads the profile has a scope of its own, which ends with
		// it. The session draws the global prompt, so that one needs the hook.
		"activated in a function": {
			[]string{
				"function prompt { 'first>' }",
				"function load { function prompt { 'local>' }; %ACTIVATE% }; load", draw,
				"$hook = $function:prompt; load; \"same hook: $($hook -eq $function:prompt)\"",
				"function reload { function global:prompt { 'second>' }; %ACTIVATE% }; reload", draw, "reload", draw,
			},
			[]string{"first> runs=1", "same hook: True", "second> runs=1", "second> runs=1"},
		},
	}

	shells := powerShells(t)
	forms := pwshHookForms(t)
	for _, shell := range shells {
		for form, load := range forms {
			for name, session := range sessions {
				t.Run(filepath.Base(shell)+"/"+form+"/"+name, func(t *testing.T) {
					// A PowerShell that a prompt starts inherits __VFOX_IN_PROMPT.
					steps := append([]string{"$ErrorActionPreference = 'Stop'; Set-StrictMode -Version Latest; $env:__VFOX_INITIALIZED = $null; $env:__VFOX_IN_PROMPT = 1"}, session.steps...)
					steps = append(steps, "\"cleanups=$(@(Get-EventSubscriber).Count)\"")
					want := strings.Join(append(slices.Clone(session.want), "cleanups=1"), "\n")
					got, stderr := runPwshSession(t, shell, strings.ReplaceAll(strings.Join(steps, "\n"), "%ACTIVATE%", load))
					if got != want {
						t.Errorf("the session in %s printed\n%s\nwant\n%s\nstderr: %s", shell, got, want, stderr)
					}
				})
			}
		}
	}
}
