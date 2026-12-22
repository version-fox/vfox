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

func prepareExecCommand(execPath string, args []string) (*exec.Cmd, error) {
	return exec.Command(execPath, args...), nil
}

// runExecCommand replaces vfox with the command, so that signals reach the command
// and its exit status is the one the caller sees. It returns only when the command
// cannot be started. Tests that run in this process replace it.
var runExecCommand = func(cmd *exec.Cmd) error {
	if cmd.Err != nil {
		return cmd.Err
	}
	// Environ drops the duplicates that cmd.Env has, such as the PATH of vfox itself.
	err := syscall.Exec(cmd.Path, cmd.Args, cmd.Environ())
	return &os.PathError{Op: "exec", Path: cmd.Path, Err: err}
}
