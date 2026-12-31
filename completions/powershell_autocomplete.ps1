<#
 Copyright 2026 Han Li and contributors

 Licensed under the Apache License, Version 2.0 (the "License");
 you may not use this file except in compliance with the License.
 You may obtain a copy of the License at

     http://www.apache.org/licenses/LICENSE-2.0

 Unless required by applicable law or agreed to in writing, software
 distributed under the License is distributed on an "AS IS" BASIS,
 WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 See the License for the specific language governing permissions and
 limitations under the License.
#>

# A native completer gets the word to complete, the syntax tree of the command and
# the cursor position, in that order. The words of the command are passed to vfox
# as arguments and are never evaluated, because Tab is pressed before the user
# presses Enter. A constant string is passed by its value, so that its quotes do
# not become part of the argument; anything else, such as $(...) or a variable,
# is passed as the text that was typed. Only the words that start before the
# cursor are passed. The word being completed is passed only if it is a flag;
# otherwise it just filters the suggestions. Only the suggestions that start with
# it are offered.
# Register for vfox, as the bash, zsh and fish scripts do, whatever this file is
# called.
param()

Register-ArgumentCompleter -Native -CommandName vfox -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $prefix = $wordToComplete -replace '["'']', ''
    $words = @($commandAst.CommandElements | Where-Object {
            $_.Extent.StartOffset -lt $cursorPosition
        } | ForEach-Object {
            if ($_ -is [System.Management.Automation.Language.StringConstantExpressionAst]) {
                $_.Value
            }
            else {
                $_.Extent.Text
            }
        })
    # A partial command such as "un" can already be an alias. Use it only
    # to filter the suggestions. Flags still need to reach vfox.
    if ($wordToComplete -and $prefix -notlike '-*') {
        $words = @($words | Select-Object -SkipLast 1)
        # A flag in front of a command would now be the last argument, and vfox
        # would stop offering commands. A flag of a command stays: vfox offers
        # nothing for the value of one that takes a value.
        if (-not ($words | Select-Object -Skip 1 | Where-Object { $_ -notlike '-*' -or $_ -eq '--' })) {
            $words = @($words[0])
        }
    }
    $program = $words[0]
    $arguments = @($words | Select-Object -Skip 1) + '--generate-shell-completion'
    # vfox switches to the zsh candidate format when SHELL ends with zsh, so
    # ask for the plain format while the command runs, like the other scripts do.
    $shell = $env:SHELL
    $env:SHELL = 'powershell'
    try {
        & $program @arguments | Where-Object {
            $_ -and $_.StartsWith($prefix, [System.StringComparison]::OrdinalIgnoreCase)
        } | ForEach-Object {
            [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
        }
    }
    finally {
        if ($null -eq $shell) {
            Remove-Item Env:SHELL -ErrorAction SilentlyContinue
        }
        else {
            $env:SHELL = $shell
        }
    }
}
