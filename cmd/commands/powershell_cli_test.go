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

// TestPowerShellHookInConstrainedLanguageModeChangesProjectEnvironment checks
// that in a ConstrainedLanguage session the prompt hook installs and that a cd
// into a project that pins a version changes the environment on the next prompt.
func TestPowerShellHookInConstrainedLanguageModeChangesProjectEnvironment(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "alpha", strings.Replace(alphaPlugin,
		`function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end`,
		`function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}, {key="ALPHA_VERSION", value=ctx.main.version}} end`, 1))
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	f.env["VFOX_TEST_VFOX"] = buildVfox(t)
	project := filepath.Join(f.root, "project-alpha")
	must(t, os.MkdirAll(project, 0755))
	must(t, os.WriteFile(filepath.Join(project, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644))
	f.env["VFOX_TEST_PROJECT"] = project

	const probe = `
$Error.Clear()
$ExecutionContext.SessionState.LanguageMode = 'ConstrainedLanguage'
function prompt { 'CLM' }
Invoke-Expression "$(& $env:VFOX_TEST_VFOX activate pwsh)"
$null = prompt
$before = "$env:ALPHA_VERSION"
Set-Location $env:VFOX_TEST_PROJECT
$null = prompt
$errors = @($Error).Count
Write-Output ('before=' + $before + ' after=' + $env:ALPHA_VERSION + ' errors=' + $errors)
`
	want := "before= after=2.0.0 errors=0"
	for _, shell := range powerShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			r := runCommand(t, f.command(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(probe)))
			if got := strings.TrimSpace(r.stdout); got != want {
				t.Errorf("the constrained session reported %q, want %q\nstderr: %s", got, want, r.stderr)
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
$first = $function:prompt
Invoke-Expression $activation
Write-Output ('hooked=' + ($function:prompt -match 'env -s pwsh') + ' twice=' + ($function:prompt -ne $first))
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

func TestPowerShellRunsCleanupOnExit(t *testing.T) {
	shells := powerShells(t)
	vfox := buildVfox(t)
	for _, shell := range shells {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			f := newEmptyCLIFixture(t, false)
			f.env["VFOX_TEST_VFOX"] = vfox
			f.env["VFOX_TEST_TMP"] = filepath.Join(f.userHome, "tmp")
			const probe = `
$ErrorActionPreference = 'Stop'
Invoke-Expression "$(& $env:VFOX_TEST_VFOX activate pwsh)"
# Make a sweep due only after activation, so startup cleanup cannot pass the test.
$stale = Join-Path $env:VFOX_TEST_TMP 'vfox-dl-stale'
New-Item -ItemType Directory -Path $stale | Out-Null
[IO.Directory]::SetLastWriteTimeUtc($stale, [DateTime]::UtcNow.AddDays(-2))
[IO.File]::WriteAllText((Join-Path $env:VFOX_TEST_TMP '.cleanup'), '0')
exit 0
`
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			r := runCommand(t, f.command(ctx, shell, "-NoProfile", "-NonInteractive", "-EncodedCommand", util.PowerShellEncodedCommand(probe)))
			if r.code != 0 {
				t.Fatalf("PowerShell exited with %d:\n%s", r.code, r.output())
			}
			if _, err := os.Stat(filepath.Join(f.userHome, "tmp", "vfox-dl-stale")); !os.IsNotExist(err) {
				t.Fatalf("PowerShell exit did not remove the stale directory: stat error = %v\n%s", err, r.output())
			}
		})
	}
}
