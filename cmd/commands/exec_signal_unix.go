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
	"os"
	"os/exec"
	"syscall"
)

// startAndWaitExec replaces vfox with the command, so the command has vfox's
// PID and receives signals once, with the exit status it would have without
// vfox. An inherited ignore for SIGHUP or SIGINT survives execve, so the
// command keeps those two ignored; the Go runtime installs its own handler for
// SIGQUIT, SIGTERM, SIGUSR1, SIGUSR2 and SIGALRM, so those start at default.
// It does not return on success.
func startAndWaitExec(execCmd *exec.Cmd) error {
	argv := append([]string{execCmd.Path}, execCmd.Args[1:]...)
	if err := syscall.Exec(execCmd.Path, argv, execCmd.Environ()); err != nil {
		return &os.PathError{Op: "exec", Path: execCmd.Path, Err: err}
	}
	return nil
}
