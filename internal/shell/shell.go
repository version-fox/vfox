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
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v4/process"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/logger"
)

type ActivateConfig struct {
	SelfPath       string
	Args           []string
	EnablePidCheck bool
}

type Shell interface {
	// Activate generates a shell script to be placed in the shell's configuration file, which will set up initial
	// environment variables and set a hook to update the environment variables when needed.
	Activate(config ActivateConfig) (string, error)

	// Export generates a string that can be used by the shell to set or unset the given environment variables. (The
	// input specifies environment variables to be unset by giving them a nil value.)
	Export(envs env.Vars) string
}

func sortedEnvKeys(envs env.Vars) []string {
	keys := make([]string, 0, len(envs))
	for key := range envs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// withSelfPath puts the path of vfox, already quoted for the shell, into hook.
// The hook is a text/template, which would read "{{" in a path as the start of
// an action, so the path goes in as a string constant that the template prints.
func withSelfPath(hook, quoted string) string {
	return strings.ReplaceAll(hook, "{{.SelfPath}}", "{{"+strconv.Quote(quoted)+"}}")
}

func NewShell(name string) Shell {
	switch strings.ToLower(name) {
	case "bash":
		return Bash
	case "zsh":
		return Zsh
	case "pwsh":
		return Pwsh
	case "fish":
		return Fish
	case "clink":
		return Clink
	case "nu", "nushell":
		return Nushell
	}
	return nil
}

func Open(pid int) error {
	logger.Debugf("open a new shell: %d\n", pid)
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		return fmt.Errorf("open a new shell failed, err:%w", err)
	}

	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("open a new shell failed, err:%w", err)
	}
	// Scoop launches vfox through a same-named executable shim. Follow the
	// native parent chain past those launchers, without assuming a shell name
	// or treating an inherited/MSYS hook PID as a native process ID.
	for {
		executable, err := p.Exe()
		if err != nil {
			// Command-line lookup below remains usable on platforms where
			// querying the process executable is unavailable.
			break
		}
		if !strings.EqualFold(filepath.Base(executable), filepath.Base(self)) {
			break
		}
		parent, err := p.Parent()
		if err != nil {
			return fmt.Errorf("find shell above vfox launcher %d: %w", p.Pid, err)
		}
		if parent.Pid <= 0 || parent.Pid == p.Pid {
			return fmt.Errorf("cannot find shell above vfox launcher %d", p.Pid)
		}
		p = parent
	}

	cmdSlice, err := p.CmdlineSlice()
	if err != nil {
		return fmt.Errorf("open a new shell failed, err:%w", err)
	}

	if len(cmdSlice) == 0 {
		return fmt.Errorf("open a new shell failed, err: cannot find the command of the process: %d", pid)
	}

	// dev case
	if len(cmdSlice) > 1 && cmdSlice[0] == "go" && cmdSlice[1] == "run" {
		return fmt.Errorf("you are running the command in development mode, please use the binary file instead")
	}

	logger.Debugf("open a new shell: %s\n", cmdSlice[0])

	// Remove leading '-' from shell name (login shell indicator)
	shellName := cmdSlice[0]
	if executable, err := p.Exe(); err == nil && executable != "" {
		// The native executable path also avoids ambiguous command-line
		// quoting when the shell is installed under a path with spaces.
		shellName = executable
	}
	shellName = strings.TrimPrefix(shellName, "-")

	// Look for the shell in PATH
	shellPath, err := exec.LookPath(shellName)
	if err != nil {
		// Try to find common shell paths if not in PATH
		commonPaths := []string{
			"/bin/" + shellName,
			"/usr/bin/" + shellName,
			"/usr/local/bin/" + shellName,
			"/opt/homebrew/bin/" + shellName, // macOS ARM Homebrew
			"/usr/local/Cellar/" + shellName, // macOS Intel Homebrew
		}
		for _, path := range commonPaths {
			if _, err := os.Stat(path); err == nil {
				shellPath = path
				break
			}
		}
		if shellPath == "" {
			return fmt.Errorf("open a new shell failed, err: %s executable not found in $PATH or common locations", shellName)
		}
	}

	logger.Debugf("Using shell path: %s\n", shellPath)
	command := exec.Command(shellPath)
	command.Env = os.Environ()
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("open a new shell failed, err:%w", err)
	}
	return nil
}
