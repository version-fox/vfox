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
# is passed as the text that was typed. $wordToComplete and $cursorPosition only
# keep the positions.
[Diagnostics.CodeAnalysis.SuppressMessageAttribute('PSReviewUnusedParameter', '')]
param()

$fn = $($MyInvocation.MyCommand.Name)
$name = $fn -replace "(.*)\.ps1$", '$1'
Register-ArgumentCompleter -Native -CommandName $name -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $words = @($commandAst.CommandElements | ForEach-Object {
            if ($_ -is [System.Management.Automation.Language.StringConstantExpressionAst]) {
                $_.Value
            }
            else {
                $_.Extent.Text
            }
        })
    $program = $words[0]
    $arguments = @($words | Select-Object -Skip 1) + '--generate-shell-completion'
    & $program @arguments | ForEach-Object {
        [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
    }
}
