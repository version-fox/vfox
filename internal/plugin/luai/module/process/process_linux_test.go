// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package process

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// startVfoxInTerminal runs a script with the module under a terminal of its own,
// and returns the side of the terminal that a user types on.
func startVfoxInTerminal(t *testing.T, script string) (*exec.Cmd, *os.File, *strings.Builder) {
	t.Helper()
	terminal, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	must(t, unix.IoctlSetPointerInt(int(terminal.Fd()), unix.TIOCSPTLCK, 0))
	number, err := unix.IoctlGetInt(int(terminal.Fd()), unix.TIOCGPTN)
	must(t, err)
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	must(t, err)
	defer func() { _ = slave.Close() }()

	exe, err := os.Executable()
	must(t, err)
	output := &strings.Builder{}
	vfox := exec.Command(exe, "lua", script)
	vfox.Env = append(os.Environ(), childMode+"=1")
	vfox.Stdin, vfox.Stdout, vfox.Stderr = slave, output, output
	vfox.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	must(t, vfox.Start())
	t.Cleanup(func() {
		if vfox.ProcessState == nil {
			_ = vfox.Process.Kill()
			_ = vfox.Wait()
		}
	})
	return vfox, terminal, output
}

func TestCtrlCEndsAGroupedProgram(t *testing.T) {
	t.Parallel()
	b := newBeacon(t)
	vfox, terminal, _ := startVfoxInTerminal(t, spawnScript(t, b, ", timeout = 60"))
	b.wait(t)
	_, err := terminal.WriteString("\x03")
	must(t, err)
	_ = vfox.Wait()
	if status := vfox.ProcessState.Sys().(syscall.WaitStatus); status.Signal() != syscall.SIGINT {
		t.Errorf("vfox ended with %v, want SIGINT", vfox.ProcessState)
	}
	if b.alive(t, 10*time.Second) {
		t.Error("the program outlived vfox")
	}
}

// Without a timeout the program can read from the terminal. With one it is in a
// group of its own, which the system stops when it reads: the timeout ends it.
func TestInheritedTerminalInput(t *testing.T) {
	t.Parallel()
	for options, want := range map[string]string{
		"":              `read "typed\n",false`,
		", timeout = 2": `,true`,
	} {
		t.Run("options"+options, func(t *testing.T) {
			t.Parallel()
			exe, err := os.Executable()
			must(t, err)
			vfox, terminal, output := startVfoxInTerminal(t, `
				local r = require("vfox.process").run({program = `+luaString(exe)+`, args = {"stdin"}, stdin = "inherit"`+options+`})
				print(r.stdout .. "," .. tostring(r.timed_out))`)
			_, err = terminal.WriteString("typed\n\x04")
			must(t, err)
			must(t, vfox.Wait())
			if got := strings.TrimSpace(output.String()); got != want {
				t.Errorf("result = %q, want %q", got, want)
			}
		})
	}
}
