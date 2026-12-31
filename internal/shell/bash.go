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
	"fmt"
	"strings"

	"github.com/version-fox/vfox/internal/env"
)

// Based on https://github.com/direnv/direnv/blob/master/internal/cmd/shell_bash.go
const bashHook = `
{{.EnvContent}}
` + msysSessionDir + `
export __VFOX_PID=$$;
export __VFOX_SHELL='bash';

_vfox_hook() {
  local previous_exit_status=$?;
  local _vfox_int_trap;
  _vfox_int_trap="$(trap -p SIGINT)";
  trap -- '' SIGINT;
  {{if .EnablePidCheck}}
  # Check if PID changed (e.g., in tmux new pane)
  if [[ "$$" != "$__VFOX_PID" ]]; then
    export __VFOX_PID=$$;
  fi
  {{end}}
  eval "$({{.SelfPath}} env -s bash)";
  # trap -p prints a command to restore the trap, or nothing for the default.
  eval "${_vfox_int_trap:-trap - SIGINT}";
  return $previous_exit_status;
};
if ! [[ "${PROMPT_COMMAND[*]:-}" =~ _vfox_hook ]]; then
  if [[ "$(declare -p PROMPT_COMMAND 2>&1)" == "declare -a"* ]]; then
    PROMPT_COMMAND=(_vfox_hook "${PROMPT_COMMAND[@]}")
  else
    # shellcheck disable=SC2128,SC2178 # PROMPT_COMMAND is a string or unset here, not an array.
    PROMPT_COMMAND="_vfox_hook${PROMPT_COMMAND:+;$PROMPT_COMMAND}"
  fi
fi

_vfox_cleanup() {
  {{.SelfPath}} env --cleanup;
};
# Bash keeps one EXIT trap: one that was set before runs first, then the cleanup.
_vfox_exit_trap="$(trap -p EXIT)";
if [[ "$_vfox_exit_trap" != *_vfox_cleanup* ]]; then
  if [[ "${BASH_SUBSHELL:-0}" != 0 ]]; then
    # In a subshell, trap -p prints the trap of the parent, which only the parent runs.
    trap -- '_vfox_cleanup' EXIT;
  else
    # trap -p prints the command to set the trap again: trap -- '<handler>' EXIT.
    # With no trap, bash --posix prints "trap -- - EXIT". "-" is not a command.
    eval "_vfox_exit_trap=($_vfox_exit_trap)";
    if [[ "${_vfox_exit_trap[2]:-}" == "-" ]]; then
      _vfox_exit_trap[2]="";
    fi
    trap -- "${_vfox_exit_trap[2]:-}"$'\n''_vfox_cleanup' EXIT;
  fi
fi
unset _vfox_exit_trap
`

// msysSessionDir names the session directory after the Windows PID of the shell
// in Git Bash and other MSYS2 or Cygwin shells, the only ones with a winpid file.
// There $(vfox activate bash) runs vfox under a process of its own, which ends
// with the substitution. vfox names the directory after that process, so the
// cleanup of another shell would delete it the next day under a running session.
// A shell started from one with a Windows PID, such as PowerShell, keeps the
// directory of that shell, and what "vfox use -s" selected there, while it runs.
// Reading /proc/self with a builtin starts no process, and is right in a subshell.
const msysSessionDir = `
{{if not .SharesParentSession}}
if [[ -r /proc/self/winpid ]]; then
  read -r _vfox_winpid < /proc/self/winpid;
  export __VFOX_CURTMPPATH="${__VFOX_CURTMPPATH%-*}-$_vfox_winpid";
  unset _vfox_winpid;
fi
{{end}}
`

type bash struct{}

var Bash = bash{}

func (b bash) Activate(config ActivateConfig) (string, error) {
	return withSelfPath(bashHook, `"`+doubleQuoted.Replace(config.SelfPath)+`"`), nil
}

func (b bash) Export(envs env.Vars) (out string) {
	for _, key := range sortedEnvKeys(envs) {
		value := envs[key]
		if value == nil {
			out += b.unset(key)
		} else {
			out += b.export(key, *value)
		}
	}
	return
}

// doubleQuoted escapes the characters that stay special between double quotes
// in Bash and Zsh, so that the shell reads a PATH value as it is.
var doubleQuoted = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`")

func (b bash) export(key, value string) string {
	// Use double quotes for PATH-like variables to avoid unnecessary ANSI-C quoting
	if key == "PATH" {
		return fmt.Sprintf("export %s=\"%s\";", key, doubleQuoted.Replace(value))
	}
	return "export " + b.escape(key) + "=" + b.escape(value) + ";"
}

func (b bash) unset(key string) string {
	return "unset " + b.escape(key) + ";"
}

func (b bash) escape(str string) string {
	return BashEscape(str)
}

// nolint
const (
	ACK           = 6
	TAB           = 9
	LF            = 10
	CR            = 13
	US            = 31
	SPACE         = 32
	AMPERSTAND    = 38
	SINGLE_QUOTE  = 39
	PLUS          = 43
	NINE          = 57
	QUESTION      = 63
	UPPERCASE_Z   = 90
	OPEN_BRACKET  = 91
	BACKSLASH     = 92
	UNDERSCORE    = 95
	CLOSE_BRACKET = 93
	BACKTICK      = 96
	LOWERCASE_Z   = 122
	TILDA         = 126
	DEL           = 127
)

// https://github.com/solidsnack/shell-escape/blob/master/Text/ShellEscape/Bash.hs
/*
A Bash escaped string. The strings are wrapped in @$\'...\'@ if any
bytes within them must be escaped; otherwise, they are left as is.
Newlines and other control characters are represented as ANSI escape
sequences. High bytes are represented as hex codes. Thus Bash escaped
strings will always fit on one line and never contain non-ASCII bytes.
*/
func BashEscape(str string) string {
	if str == "" {
		return "''"
	}
	in := []byte(str)
	out := ""
	i := 0
	l := len(in)
	escape := false

	hex := func(char byte) {
		escape = true
		out += fmt.Sprintf("\\x%02x", char)
	}

	backslash := func(char byte) {
		escape = true
		out += string([]byte{BACKSLASH, char})
	}

	escaped := func(str string) {
		escape = true
		out += str
	}

	quoted := func(char byte) {
		escape = true
		out += string([]byte{char})
	}

	literal := func(char byte) {
		out += string([]byte{char})
	}

	for i < l {
		char := in[i]
		switch {
		case char == ACK:
			hex(char)
		case char == TAB:
			escaped(`\t`)
		case char == LF:
			escaped(`\n`)
		case char == CR:
			escaped(`\r`)
		case char <= US:
			hex(char)
		case char <= AMPERSTAND:
			quoted(char)
		case char == SINGLE_QUOTE:
			backslash(char)
		case char <= PLUS:
			quoted(char)
		case char <= NINE:
			literal(char)
		case char <= QUESTION:
			quoted(char)
		case char <= UPPERCASE_Z:
			literal(char)
		case char == OPEN_BRACKET:
			quoted(char)
		case char == BACKSLASH:
			backslash(char)
		case char == UNDERSCORE:
			literal(char)
		case char <= CLOSE_BRACKET:
			quoted(char)
		case char <= BACKTICK:
			quoted(char)
		case char <= TILDA:
			quoted(char)
		case char == DEL:
			hex(char)
		default:
			hex(char)
		}
		i++
	}

	if escape {
		out = "$'" + out + "'"
	}

	return out
}
