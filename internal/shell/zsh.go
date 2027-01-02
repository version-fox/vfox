/*
 *    Copyright 2027 Han Li and contributors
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

	"github.com/version-fox/vfox/internal/env"
)

// Based on https://github.com/direnv/direnv/blob/master/internal/cmd/shell_zsh.go

type zsh struct{}

var Zsh = zsh{}

const zshHook = `
if [[ -z "${__VFOX_PID:-}" || "${__VFOX_PID:-}" != "$$" || "${__VFOX_SHELL:-}" != "zsh" ]]; then
  unset __VFOX_CURTMPPATH;
  {{.EnvContent}}
` + msysSessionDir + `
  export __VFOX_PID=$$;
  export __VFOX_SHELL='zsh';

  _vfox_hook() {
    setopt localoptions localtraps;
    trap -- '' SIGINT;
    {{if .EnablePidCheck}}
    # Check if PID changed (e.g., in tmux new pane)
    if [[ "$$" != "${__VFOX_PID:-}" ]]; then
      export __VFOX_PID=$$;
    fi
    {{end}}
    eval "$({{.SelfPath}} env -s zsh)";
  }
  typeset -ag precmd_functions;
  if [[ -z "${precmd_functions[(r)_vfox_hook]+1}" ]]; then
    precmd_functions=( _vfox_hook ${precmd_functions[@]} )
  fi
  typeset -ag chpwd_functions;
  if [[ -z "${chpwd_functions[(r)_vfox_hook]+1}" ]]; then
    chpwd_functions=( _vfox_hook ${chpwd_functions[@]} )
  fi

  _vfox_cleanup() {
    {{.SelfPath}} env --cleanup;
  }
  typeset -ag zshexit_functions;
  if [[ -z "${zshexit_functions[(r)_vfox_cleanup]+1}" ]]; then
    zshexit_functions=( _vfox_cleanup ${zshexit_functions[@]} )
  fi
fi
`

func (z zsh) Activate(config ActivateConfig) (string, error) {
	return withSelfPath(zshHook, `"`+doubleQuoted.Replace(config.SelfPath)+`"`), nil
}

func (z zsh) Export(envs env.Vars) (out string) {
	for _, key := range sortedEnvKeys(envs) {
		value := envs[key]
		if value == nil {
			out += z.unset(key)
		} else {
			out += z.export(key, *value)
		}
	}
	return out
}

func (z zsh) export(key, value string) string {
	// Use double quotes for PATH-like variables to avoid unnecessary ANSI-C quoting
	if key == "PATH" {
		return fmt.Sprintf("export %s=\"%s\";", key, doubleQuoted.Replace(value))
	}
	return "export " + z.escape(key) + "=" + z.escape(value) + ";"
}

func (z zsh) unset(key string) string {
	return "unset " + z.escape(key) + ";"
}

func (z zsh) escape(str string) string {
	return BashEscape(str)
}
