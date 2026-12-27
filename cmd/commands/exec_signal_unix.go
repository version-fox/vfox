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
	"os/signal"
	"syscall"
	"time"
)

// startAndWaitExec starts the command and forwards termination signals to it.
// SIGINT and SIGQUIT already reach the command when the terminal sends them to
// the foreground process group, so vfox only keeps waiting for those.
func startAndWaitExec(execCmd *exec.Cmd) error {
	var watched []os.Signal
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		if !signal.Ignored(sig) {
			watched = append(watched, sig)
		}
	}
	signals := make(chan os.Signal, len(watched))
	if len(watched) > 0 {
		signal.Notify(signals, watched...)
		defer signal.Stop(signals)
	}

	if err := execCmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case sig := <-signals:
				if sig == syscall.SIGTERM || sig == syscall.SIGHUP {
					_ = execCmd.Process.Signal(sig)
				}
			case <-done:
				return
			}
		}
	}()
	return execCmd.Wait()
}

func shouldMirrorExecSignal(sig syscall.Signal) bool {
	return sig == syscall.SIGINT
}

// Replaced in tests so the branches that cannot end vfox can be exercised.
var (
	execProcessID     = os.Getpid
	execSignalIgnored = signal.Ignored
	execKill          = syscall.Kill
	execReRaiseDelay  = time.Sleep
)

func reRaiseExecSignal(sig syscall.Signal) bool {
	pid := execProcessID()
	if pid == 1 || execSignalIgnored(sig) {
		return false
	}
	signal.Reset(sig)
	if err := execKill(pid, sig); err != nil {
		return false
	}
	execReRaiseDelay(time.Second)
	return true
}
