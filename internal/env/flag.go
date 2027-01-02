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

package env

import (
	"os"
	"strconv"

	"github.com/shirou/gopsutil/v4/process"
)

const (
	HomeFromEnv     = "VFOX_HOME"
	HookFlag        = "__VFOX_SHELL"
	PidFlag         = "__VFOX_PID"
	InitializedFlag = "__VFOX_INITIALIZED"
	// OrigPathFlag holds the PATH `vfox activate` found in this shell, without
	// vfox's own directories. Entries in front of vfox's directories that are
	// not in it were added after activation. Nushell, which cannot evaluate the
	// output of `vfox activate`, sets it from the generated vfox.nu instead, with
	// vfox's directories left in: they are skipped when it is compared.
	OrigPathFlag = "__VFOX_ORIG_PATH"
	// ExecVersionsFlag tells the processes `vfox exec` starts which SDK versions
	// it selected for them, and where on PATH it put each. See ExecSelections.
	ExecVersionsFlag = "__VFOX_EXEC_VERSIONS"
	// SDKVarsFlag records the variables other than PATH that vfox set in this
	// shell and what they were before, so that they can be put back when their
	// SDK is no longer active. It describes the variables next to it, so unlike
	// the other flags it has to go wherever they are inherited. See TrackSDKVars.
	SDKVarsFlag = "__VFOX_SDK_VARS"
)

func IsHookEnv() bool {
	return os.Getenv(HookFlag) != ""
}

// IsMultiplexerEnvironment detects if the current shell session is running inside a multiplexer
// or other environment where new panes/windows should have isolated environments.
// This includes tmux, screen, and potentially other terminal multiplexers.
//
// Supported multiplexers:
//   - tmux: Detects via TMUX environment variable
//
// Returns true if running in a multiplexer environment.
func IsMultiplexerEnvironment() bool {
	return os.Getenv("TMUX") != ""
}

// IsIDEEnvironmentResolution detects shells launched by IDEs only to read the
// shell environment. Those shells should not publish vfox hook session state.
func IsIDEEnvironmentResolution() bool {
	return os.Getenv("VSCODE_RESOLVING_ENVIRONMENT") != "" ||
		os.Getenv("INTELLIJ_ENVIRONMENT_READER") != ""
}

// IsInheritedHookSession reports whether vfox hook state was inherited from a
// different shell process.
func IsInheritedHookSession() bool {
	pid := os.Getenv(PidFlag)
	if pid == "" {
		return false
	}
	p, err := strconv.Atoi(pid)
	if err != nil {
		return false
	}
	return p != os.Getppid()
}

func GetPid() int {
	if IsHookEnv() {
		if pid := os.Getenv(PidFlag); pid != "" {
			p, _ := strconv.Atoi(pid) // Convert pid from string to int
			return p
		}
	}

	return os.Getppid()
}

// SharesParentSession reports whether GetPid is the PID of a running Windows
// shell from which this one inherited it. The session directory named after that
// PID is safe from the cleanup while the parent runs. The PID that Bash, Zsh and
// Fish export is not a Windows PID on Windows, where all three run on MSYS2 or Cygwin.
func SharesParentSession() bool {
	switch os.Getenv(HookFlag) {
	case "", "bash", "zsh", "fish":
		return false
	}
	pid, err := strconv.ParseInt(os.Getenv(PidFlag), 10, 32)
	if err != nil || pid <= 0 {
		return false
	}
	running, err := process.PidExists(int32(pid))
	return err == nil && running
}

func GetVfoxHome() string {
	return os.Getenv(HomeFromEnv)
}
