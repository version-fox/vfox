//go:build !windows

// Copyright 2027 Han Li and contributors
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
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// tree is the program and, when it is grouped, what the program started: its
// process group. A process that makes a group or session of its own leaves it.
type tree struct {
	process *os.Process
	grouped bool
	// signals receives what would end vfox while a group runs. The terminal
	// sends Ctrl+C to the group of vfox only, so the group would outlive vfox.
	signals chan os.Signal
}

func newTree(cmd *exec.Cmd, grouped bool) (*tree, error) {
	t := &tree{grouped: grouped}
	if !grouped {
		return t, nil
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var watched []os.Signal
	for _, sig := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		// nohup, for one, starts vfox with a signal ignored: leave it so.
		if !signal.Ignored(sig) {
			watched = append(watched, sig)
		}
	}
	if len(watched) > 0 { // Notify takes an empty list for every signal
		t.signals = make(chan os.Signal, 1)
		signal.Notify(t.signals, watched...)
	}
	return t, nil
}

func (t *tree) start(cmd *exec.Cmd) error {
	err := cmd.Start()
	t.process = cmd.Process
	return err
}

func (t *tree) kill() {
	if t.process == nil {
		return
	}
	// Best effort: an error means that nothing is left to kill.
	if t.grouped {
		_ = syscall.Kill(-t.process.Pid, syscall.SIGKILL)
		return
	}
	_ = t.process.Kill()
}

// die kills the tree and lets the signal do to vfox what it does without run,
// which is to end it unless another part of vfox handles the signal.
func (t *tree) die(sig os.Signal) {
	t.kill()
	signal.Stop(t.signals)
	if number, ok := sig.(syscall.Signal); ok {
		_ = syscall.Kill(syscall.Getpid(), number)
		// Another thread can be the one that gets it, a moment later.
		time.Sleep(100 * time.Millisecond)
	}
}

func (t *tree) close() {
	if t.signals == nil {
		return
	}
	signal.Stop(t.signals)
	select {
	case sig := <-t.signals: // it came when the program had ended, or never started
		t.die(sig)
	default:
	}
}

func signalName(state *os.ProcessState) string {
	status, ok := state.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		return ""
	}
	if name := unix.SignalName(status.Signal()); name != "" {
		return name
	}
	return status.Signal().String()
}
