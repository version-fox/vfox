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
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"

	"github.com/version-fox/vfox/internal/env"
)

// Based on https://github.com/direnv/direnv/blob/master/internal/cmd/shell_pwsh.go
type pwsh struct{}

// Pwsh shell instance
var Pwsh Shell = pwsh{}

// hook is a template. {{.EnvContent}} is the export of the environment, and
// {{.SelfPath}} stands for the vfox executable: Activate puts that in as a
// PowerShell expression, see PowerShellEscape. Comments in it are <# #>: a
// profile that runs Invoke-Expression "$(vfox activate pwsh)" joins the lines.
const hook = `
{{.EnvContent}}

<#
Due to a bug in PowerShell, we have to cleanup first when the shell open.
#>
& {{.SelfPath}} env --cleanup 2>$null | Out-Null;

$env:__VFOX_PID = $pid;
$env:__VFOX_SHELL = 'pwsh';

<#
ConstrainedLanguage mode refuses the console property setters, which would report errors during activation.
#>
if ($ExecutionContext.SessionState.LanguageMode -ne 'ConstrainedLanguage') {
	$OutputEncoding = [console]::InputEncoding = [console]::OutputEncoding = [Text.UTF8Encoding]::UTF8;
}

<#
Set while a hook draws the prompt it wraps. The prompt of a virtualenv, of conda or of an editor calls the one it
replaced, so an older hook can be below: the outer one has asked vfox already, and the older one only passes on.
#>
$env:__VFOX_IN_PROMPT = $null;

<#
A profile that is read again can define its own prompt again, which drops the hook: look at the prompt, not at the flag.
The session draws the global prompt. A function that reads the profile runs this in its own scope, which ends with it.
Each hook keeps the prompt it wraps in its own global variable: ConstrainedLanguage mode refuses GetNewClosure() and the
method calls a closure needs.
#>
if ("$function:global:prompt" -notmatch 'vfoxPromptHook') {
	& {
		$__vfoxPromptId = 1;
		while (Test-Path -Path "variable:global:__VFOX_PROMPT_$__vfoxPromptId") {
			$__vfoxPromptId += 1;
		}
		$__vfoxPromptName = "__VFOX_PROMPT_$__vfoxPromptId";
		Set-Variable -Name $__vfoxPromptName -Value $function:global:prompt -Scope Global;
		Set-Variable -Name "__VFOX_SELF_$__vfoxPromptId" -Value {{.SelfPath}} -Scope Global;
		$__vfoxPromptBody = '<# vfoxPromptHook #>
[Diagnostics.CodeAnalysis.SuppressMessageAttribute(''PSAvoidUsingInvokeExpression'', '''', Justification = ''vfox env -s pwsh prints code for this session to run, as eval does in the other shells.'')]
param()
<# The original prompt may show the status of the last command, which the commands below overwrite. #>
$previousSuccess = $?;
$previousExitCode = $global:LASTEXITCODE;
$inPrompt = $env:__VFOX_IN_PROMPT;
if (-not $inPrompt) {
	$export = & $global:__VFOX_SELF_@@ID@@ env -s pwsh;
	if ($export) {
		Invoke-Expression -Command $export;
	}
	$global:LASTEXITCODE = $previousExitCode;
}
try {
	$env:__VFOX_IN_PROMPT = 1;
	<# $? cannot be assigned: a failure that is not reported sets it to False. #>
	if (-not $previousSuccess) {
		Write-Error ''status'' -ErrorAction Ignore;
	}
	&$global:__VFOX_PROMPT_@@ID@@;
} finally {
	$env:__VFOX_IN_PROMPT = $inPrompt;
}
';
		Set-Item -Path function:global:prompt -Value $__vfoxPromptBody.Replace('@@ID@@', $__vfoxPromptId);
	}
}

<# A PowerShell started from this one inherits the flag, but it needs its own cleanup. #>
if ($env:__VFOX_INITIALIZED -ne $pid) {
	$env:__VFOX_INITIALIZED = $pid;
	Register-EngineEvent -SourceIdentifier PowerShell.Exiting -Action {
        & {{.SelfPath}} env --cleanup
    } | Out-Null;
}
`

func (sh pwsh) Activate(config ActivateConfig) (string, error) {
	// text/template reads "{{" in a path as the start of an action. A path that
	// has it takes the encoded form, which has no braces.
	self := PowerShellEscape(config.SelfPath)
	if strings.Contains(config.SelfPath, "{{") {
		self = powerShellUTF8(config.SelfPath)
	}
	return strings.ReplaceAll(hook, "{{.SelfPath}}", self), nil
}

func (sh pwsh) Export(e env.Vars) (out string) {
	for _, key := range sortedEnvKeys(e) {
		value := e[key]
		if value == nil {
			out += sh.unset(key)
		} else {
			out += sh.export(key, *value)
		}
	}
	return out
}

func (sh pwsh) export(key, value string) string {
	if !isEnvName(key) {
		return fmt.Sprintf("[System.Environment]::SetEnvironmentVariable(%s,%s);", PowerShellEscape(key), PowerShellEscape(value))
	}
	return fmt.Sprintf("$env:%s=%s;", key, PowerShellEscape(value))
}

func (sh pwsh) unset(key string) string {
	if !isEnvName(key) {
		// From PowerShell 7.5 on, a $null value only empties the variable;
		// [NullString]::Value removes it.
		return fmt.Sprintf("[System.Environment]::SetEnvironmentVariable(%s,[NullString]::Value);", PowerShellEscape(key))
	}
	return fmt.Sprintf("Remove-Item -Path 'env:/%s';", key)
}

// envName matches the names that $env: can spell without quotes.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func isEnvName(key string) bool {
	return envName.MatchString(key)
}

// PowerShellEscape returns a PowerShell expression that evaluates to str.
//
// PowerShell decodes the output of a native command with the console's code
// page, and the hook can switch the console to UTF-8 only after the output of
// `vfox activate` has been decoded. On many Windows systems that page is not
// UTF-8, so the output must be ASCII. Printable ASCII becomes a single-quoted
// literal, in which the only escape is a doubled quote. Anything else becomes
// the base64 of its UTF-8 bytes, which PowerShell decodes when the expression runs.
func PowerShellEscape(str string) string {
	if isPrintableASCII(str) {
		return "'" + strings.ReplaceAll(str, "'", "''") + "'"
	}
	return powerShellUTF8(str)
}

// powerShellUTF8 is the expression that decodes the base64 of the UTF-8 bytes of str.
func powerShellUTF8(str string) string {
	return "([System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" +
		base64.StdEncoding.EncodeToString([]byte(str)) + "')))"
}

// isPrintableASCII reports whether every byte of str is a printable ASCII character.
func isPrintableASCII(str string) bool {
	for i := 0; i < len(str); i++ {
		if str[i] < 0x20 || str[i] > 0x7e {
			return false
		}
	}
	return true
}
