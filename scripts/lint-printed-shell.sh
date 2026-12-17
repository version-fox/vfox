#!/bin/bash
# Copyright 2026 Han Li and contributors
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#   http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# lint-printed-shell.sh - Lint the shell code that `vfox activate` and `vfox env`
# print, which lives in Go strings in internal/shell and no other linter reads.
# Usage: scripts/lint-printed-shell.sh [<psscriptanalyzer.psd1>]
#
# Builds vfox, saves what it prints for bash, zsh, fish, PowerShell and Nushell
# into a temporary directory and checks each file with that shell's checker:
# ShellCheck, `zsh -n`, `fish --no-execute`, PSScriptAnalyzer and `nu-check`.
# `vfox activate` is printed three ways: plain, inside tmux (adds the PID check)
# and for an IDE that only reads the environment (prints exports only).
# It needs shellcheck, zsh, fish, pwsh and nu on PATH. PSScriptAnalyzer is
# imported from the given module manifest, or by name when none is given.
# Exits non-zero when vfox fails to print a script or a checker reports a problem.

set -euo pipefail

repo="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
psscriptanalyzer="${1:-PSScriptAnalyzer}"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

go build -o "${work}/vfox" "${repo}"
# An empty home, so the output doesn't depend on the SDKs of whoever runs this.
mkdir "${work}/home" "${work}/out"
run_vfox() {
	env -u TMUX -u VSCODE_RESOLVING_ENVIRONMENT -u INTELLIJ_ENVIRONMENT_READER \
		-u __VFOX_PID -u __VFOX_SHELL -u __VFOX_CURTMPPATH -u __VFOX_ORIG_PATH \
		HOME="${work}/home" USERPROFILE="${work}/home" "$@"
}

# The extension is what each checker expects; PSScriptAnalyzer skips anything
# but .ps1.
declare -A extension=([bash]=bash [zsh]=zsh [fish]=fish [pwsh]=ps1 [nushell]=nu)
for shell in bash zsh fish pwsh nushell; do
	ext="${extension[${shell}]}"
	run_vfox "${work}/vfox" activate "${shell}" >"${work}/out/activate.${ext}"
	run_vfox TMUX=/tmp/tmux "${work}/vfox" activate "${shell}" >"${work}/out/activate-tmux.${ext}"
	run_vfox VSCODE_RESOLVING_ENVIRONMENT=1 "${work}/vfox" activate "${shell}" >"${work}/out/activate-ide.${ext}"
	# Nushell reads JSON from `vfox env`, not code.
	if [ "${shell}" != nushell ]; then
		run_vfox "${work}/vfox" env -s "${shell}" >"${work}/out/env.${ext}"
	fi
done

status=0
check() {
	echo "::group::$*"
	"$@" || status=1
	echo "::endgroup::"
}

shellcheck --version
check shellcheck --shell=bash "${work}"/out/*.bash
zsh --version
for file in "${work}"/out/*.zsh; do
	check zsh --no-exec "${file}"
done
fish --version
for file in "${work}"/out/*.fish; do
	check fish --no-execute "${file}"
done
# pwsh -Command takes no arguments, so the paths go through the environment.
# shellcheck disable=SC2016 # PowerShell expands these, not Bash.
PSSA_MODULE="${psscriptanalyzer}" PSSA_SETTINGS="${repo}/PSScriptAnalyzerSettings.psd1" PSSA_DIR="${work}/out" \
	check pwsh -NoProfile -NonInteractive -Command '
		$ErrorActionPreference = "Stop"
		Import-Module $env:PSSA_MODULE
		"PSScriptAnalyzer $((Get-Module PSScriptAnalyzer).Version)"
		$findings = Invoke-ScriptAnalyzer -Path $env:PSSA_DIR -Settings $env:PSSA_SETTINGS
		$findings | Format-List ScriptPath, Line, Severity, RuleName, Message
		if ($findings) { exit 1 }
	'
nu --version
for file in "${work}"/out/*.nu; do
	# nu-check prints true or false and exits 0 either way; --debug prints why.
	check nu --no-config-file --commands "if not (nu-check --debug '${file}') { exit 1 }"
done
exit "${status}"
