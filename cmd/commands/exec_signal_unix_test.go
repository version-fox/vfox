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
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func startExecSignalScript(t *testing.T, f *cliFixture, body string) (*exec.Cmd, string) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	script := filepath.Join(f.root, "signal-test.sh")
	logFile := filepath.Join(f.root, "signal-test.log")
	must(t, os.WriteFile(script, []byte(body), 0755))
	log, err := os.Create(logFile)
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	cmd := f.command(ctx, exe, "-test.run=^TestCLIProcess$", "--", "exec", "alpha@1.0.0", "--", script)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		_ = log.Close()
		cancel()
		t.Fatalf("%v: %v", cmd.Args, err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
		_ = log.Close()
		cancel()
	})
	return cmd, logFile
}

func waitExecSignalLog(t *testing.T, logFile, want string) string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(logFile)
		if err == nil && strings.Contains(string(data), want) {
			return string(data)
		}
		if time.Now().After(deadline) {
			t.Fatalf("command did not log %q: %s", want, data)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func execSignalExitCode(waitErr error) int {
	if waitErr == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return -1
	}
	return exitErr.ExitCode()
}

// A signal sent to vfox alone reaches the command, and vfox waits for the
// command's own shutdown before it exits.
func TestExecForwardsTerminationSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix signal forwarding")
	}
	script := "#!/bin/sh\n" +
		"trap 'echo got-term; exit 0' TERM\n" +
		"trap 'echo got-hup; exit 7' HUP\n" +
		"echo started\n" +
		"while :; do /bin/sleep 0.05; done\n"
	for _, tt := range []struct {
		name     string
		sig      syscall.Signal
		wantCode int
		wantLog  string
		notInLog string
	}{
		{name: "SIGTERM", sig: syscall.SIGTERM, wantCode: 0, wantLog: "got-term", notInLog: "got-hup"},
		{name: "SIGHUP", sig: syscall.SIGHUP, wantCode: 7, wantLog: "got-hup", notInLog: "got-term"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			cmd, logFile := startExecSignalScript(t, f, script)
			waitExecSignalLog(t, logFile, "started")
			must(t, cmd.Process.Signal(tt.sig))
			code := execSignalExitCode(cmd.Wait())
			if code != tt.wantCode {
				t.Fatalf("exec exited with %d, want %d", code, tt.wantCode)
			}
			log := waitExecSignalLog(t, logFile, tt.wantLog)
			if strings.Contains(log, tt.notInLog) {
				t.Fatalf("command log contains %q as well as %q: %s", tt.notInLog, tt.wantLog, log)
			}
		})
	}
}

// SIGINT and SIGQUIT reach the command from the terminal. A signal sent to
// vfox alone must not be forwarded to the command, and vfox keeps waiting.
func TestExecWaitsThroughSIGINTAndSIGQUIT(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix signal forwarding")
	}
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	script := "#!/bin/sh\n" +
		"trap 'echo got-int; exit 1' INT\n" +
		"trap 'echo got-quit; exit 2' QUIT\n" +
		"trap 'echo got-term; exit 0' TERM\n" +
		"echo started\n" +
		"while :; do /bin/sleep 0.05; done\n"
	cmd, logFile := startExecSignalScript(t, f, script)
	waitExecSignalLog(t, logFile, "started")
	must(t, cmd.Process.Signal(syscall.SIGINT))
	time.Sleep(300 * time.Millisecond)
	log := waitExecSignalLog(t, logFile, "started")
	if strings.Contains(log, "got-int") {
		t.Fatalf("SIGINT sent to vfox alone reached the command: %s", log)
	}
	must(t, cmd.Process.Signal(syscall.SIGQUIT))
	time.Sleep(300 * time.Millisecond)
	log = waitExecSignalLog(t, logFile, "started")
	if strings.Contains(log, "got-quit") {
		t.Fatalf("SIGQUIT sent to vfox alone reached the command: %s", log)
	}
	must(t, cmd.Process.Signal(syscall.SIGTERM))
	if code := execSignalExitCode(cmd.Wait()); code != 0 {
		t.Fatalf("exec exited with %d, want 0", code)
	}
	log = waitExecSignalLog(t, logFile, "got-term")
	if strings.Contains(log, "got-int") || strings.Contains(log, "got-quit") {
		t.Fatalf("command received SIGINT or SIGQUIT from vfox: %s", log)
	}
}

// A signal that vfox inherited as ignored stays ignored for the command too.
func TestExecPreservesIgnoredSIGHUP(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix signal forwarding")
	}
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	script := "#!/bin/sh\n" +
		"trap 'echo got-term; exit 0' TERM\n" +
		"echo started\n" +
		"while :; do /bin/sleep 0.05; done\n"
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	cmd, logFile := startExecSignalScript(t, f, script)
	signal.Reset(syscall.SIGHUP)
	waitExecSignalLog(t, logFile, "started")
	must(t, cmd.Process.Signal(syscall.SIGHUP))
	time.Sleep(300 * time.Millisecond)
	must(t, cmd.Process.Signal(syscall.SIGTERM))
	if code := execSignalExitCode(cmd.Wait()); code != 0 {
		t.Fatalf("exec exited with %d, want 0", code)
	}
	waitExecSignalLog(t, logFile, "got-term")
}

// When the command dies from SIGINT, vfox must die from SIGINT too, so a shell
// loop around it stops instead of seeing a plain exit 130.
func TestExecEndsWithSIGINTFromCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix signal forwarding")
	}
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := f.command(ctx, exe, "-test.run=^TestCLIProcess$", "--", "exec", "alpha@1.0.0", "--", "/bin/sh", "-c", "kill -INT $$")
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	waitErr := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatalf("exec of a command killed by SIGINT returned %v, want a signal exit", waitErr)
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGINT {
		t.Fatalf("exec ended with %v, want SIGINT", waitErr)
	}
}
