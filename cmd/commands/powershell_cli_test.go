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
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/shared/util"
)

// powerShellProbe runs in PowerShell with its console reading native output as
// code page 936, the one Simplified Chinese Windows uses. It activates vfox the
// way the README does, then prints the session as base64, so that the report
// does not depend on the code page either. The errors come last: they may span
// lines.
const powerShellProbe = `
$ErrorActionPreference = 'Continue'
try { [System.Text.Encoding]::RegisterProvider([System.Text.CodePagesEncodingProvider]::Instance) } catch { }
[Console]::OutputEncoding = [System.Text.Encoding]::GetEncoding(936)
$codePage = [Console]::OutputEncoding.CodePage
$Error.Clear()
Invoke-Expression "$(& $env:VFOX_TEST_VFOX activate pwsh)"
$nl = [char]10
$hookErrors = ($Error | ForEach-Object { $_.ToString() }) -join $nl
$report = 'CP=' + $codePage + $nl + 'PATH=' + $env:PATH + $nl + 'INITIALIZED=' + ($env:__VFOX_INITIALIZED -eq $pid) + $nl + 'ERRORS=' + $hookErrors
[Console]::Out.Write([System.Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($report)))
`

// powerShells returns the PowerShells that run the session test: Windows
// PowerShell and PowerShell 7, whichever is installed.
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

// probeFields decodes the report that powerShellProbe prints.
func probeFields(t *testing.T, r cliResult) (codePage, path, initialized, hookErrors string) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(r.stdout))
	if err != nil {
		t.Fatalf("the probe printed no base64 report (%v)\nstdout: %q\nstderr: %s", err, r.stdout, r.stderr)
	}
	lines := strings.SplitN(string(raw), "\n", 4)
	if len(lines) != 4 {
		t.Fatalf("the probe report has %d lines, want 4:\n%s\nstderr: %s", len(lines), raw, r.stderr)
	}
	return strings.TrimPrefix(lines[0], "CP="), strings.TrimPrefix(lines[1], "PATH="),
		strings.TrimPrefix(lines[2], "INITIALIZED="), strings.TrimPrefix(lines[3], "ERRORS=")
}

// TestPowerShellSessionKeepsNonASCIIPath activates vfox in PowerShell whose
// console reads native output with a Chinese code page, and checks that the
// session starts with the non-ASCII PATH entry it was given. The vfox executable
// lives below a non-ASCII directory too, as it does for a user whose name is not
// ASCII. Windows only: the console code page is a Windows setting.
func TestPowerShellSessionKeepsNonASCIIPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the console code page that garbles the output is a Windows setting")
	}
	// Activating selects no SDK, so nothing here reaches the Windows registry and
	// the fixture needs no runner that is thrown away.
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	vfox := buildVfox(t)
	vfoxDir := filepath.Join(f.root, "中文", "bin")
	must(t, os.MkdirAll(vfoxDir, 0755))
	vfoxExe := filepath.Join(vfoxDir, "vfox.exe")
	must(t, os.Rename(vfox, vfoxExe))
	entry := filepath.Join(f.root, "用户工具", "bin")
	must(t, os.MkdirAll(entry, 0755))
	f.env["PATH"] = pathList(entry, f.system)
	f.env["VFOX_TEST_VFOX"] = vfoxExe

	for _, shell := range powerShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			r := runCommand(t, f.command(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(powerShellProbe)))
			codePage, path, initialized, hookErrors := probeFields(t, r)
			if codePage != "936" {
				t.Fatalf("the console took code page %q, not 936, so the output is not read the way a Chinese Windows reads it\nstderr: %s", codePage, r.stderr)
			}
			if !slices.Contains(strings.Split(path, string(os.PathListSeparator)), entry) {
				t.Errorf("the session starts with PATH %q, which lost the entry %q", path, entry)
			}
			if initialized != "True" {
				t.Error("the hook did not finish (__VFOX_INITIALIZED is not the PID of the session)")
			}
			if hookErrors != "" {
				t.Errorf("activating vfox reported errors:\n%s", hookErrors)
			}
		})
	}
}

// TestPowerShellHookInNestedSession activates vfox in a PowerShell that was
// started from an activated one, so that it inherits that session's variables,
// and checks that it gets its own prompt hook. Activating a second time in the
// same session must not wrap the prompt again.
func TestPowerShellHookInNestedSession(t *testing.T) {
	const probe = `
$activation = "$(& $env:VFOX_TEST_VFOX activate pwsh)"
Invoke-Expression $activation
Invoke-Expression $activation
$hook = 'env -s pwsh'
Write-Output ('hooked=' + ($function:prompt -match $hook) + ' twice=' + ($originalPrompt -match $hook))
`
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.env["VFOX_TEST_VFOX"] = buildVfox(t)
	f.env["__VFOX_SHELL"] = "pwsh"
	f.env["__VFOX_PID"] = "1"
	f.env["__VFOX_INITIALIZED"] = "1"

	for _, shell := range powerShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			r := runCommand(t, f.command(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(probe)))
			if got, want := strings.TrimSpace(r.stdout), "hooked=True twice=False"; got != want {
				t.Errorf("the nested session reports %q, want %q\nstderr: %s", got, want, r.stderr)
			}
		})
	}
}

// TestPowerShellHookAfterProfileReload activates vfox twice in one session with a
// new prompt in between, as `. $PROFILE` does when the profile defines a prompt.
// The second activation has to put its hook on the new prompt, and must not
// register the cleanup again. A prompt that calls the one it replaced, as that of
// a virtualenv does, has the first hook below it: drawing it must still end.
func TestPowerShellHookAfterProfileReload(t *testing.T) {
	const probe = `
$activation = "$(& $env:VFOX_TEST_VFOX activate pwsh)"
$hook = 'env -s pwsh'
function prompt { 'first> ' }
Invoke-Expression $activation
%PROMPT%
Invoke-Expression $activation
$wrapped = $originalPrompt
$hooked = $function:prompt -match $hook
Invoke-Expression $activation
Write-Output ('hooked=' + $hooked + ' twice=' + ($wrapped -match $hook) + ' rewrapped=' + ($wrapped -ne $originalPrompt) + ' cleanups=' + @(Get-EventSubscriber).Count + ' prompt=' + (prompt))
`
	prompts := map[string]struct{ define, want string }{
		"replaced": {`function prompt { 'second> ' }`, "second> "},
		"chained": {`Copy-Item function:prompt function:OldPrompt
function prompt { '(venv) ' + (OldPrompt) }`, "(venv) first> "},
	}

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.env["VFOX_TEST_VFOX"] = buildVfox(t)
	f.env["__VFOX_SHELL"] = "pwsh"
	f.env["__VFOX_PID"] = "1"

	for _, shell := range powerShells(t) {
		for name, prompt := range prompts {
			t.Run(filepath.Base(shell)+"/"+name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				script := strings.Replace(probe, "%PROMPT%", prompt.define, 1)
				r := runCommand(t, f.command(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(script)))
				want := "hooked=True twice=False rewrapped=False cleanups=1 prompt=" + prompt.want
				if got := strings.TrimRight(r.stdout, "\r\n"); got != want {
					t.Errorf("the session reports %q, want %q\nstderr: %s", got, want, r.stderr)
				}
			})
		}
	}
}
