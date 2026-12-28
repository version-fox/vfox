//go:build !windows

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
	"os/exec"
	"strings"
	"syscall"
)

// startAndWaitExec replaces vfox with the command, so the command has vfox's
// PID and receives signals once, with the exit status and the ignored signals
// it would have without vfox. It does not return on success.
func startAndWaitExec(execCmd *exec.Cmd) error {
	argv := append([]string{execCmd.Path}, execCmd.Args[1:]...)
	return syscall.Exec(execCmd.Path, argv, dedupEnv(execCmd.Environ()))
}

// dedupEnv keeps the last value of each variable, as os/exec does, so the
// command sees the PATH that exec built and not the one it inherited.
func dedupEnv(env []string) []string {
	at := make(map[string]int, len(env))
	out := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		if i, seen := at[key]; seen {
			out[i] = kv
			continue
		}
		at[key] = len(out)
		out = append(out, kv)
	}
	return out
}
