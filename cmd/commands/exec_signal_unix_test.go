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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func startExecSignalScript(t *testing.T, f *cliFixture, body string) (*exec.Cmd, string) {
	return startExecSignalScriptWith(t, f, body, nil)
}

// startExecSignalScriptWith starts vfox exec on a script. A non-nil wrap names
// a shell that sets up a signal disposition before it execs vfox, so the test
// process itself stays as it was.
func startExecSignalScriptWith(t *testing.T, f *cliFixture, body string, wrap []string) (*exec.Cmd, string) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	script := filepath.Join(f.root, "signal-test.sh")
	logFile := filepath.Join(f.root, "signal-test.log")
	must(t, os.WriteFile(script, []byte(body), 0755))
	log, err := os.Create(logFile)
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	vfoxArgs := []string{"-test.run=^TestCLIProcess$", "--", "exec", "alpha@1.0.0", "--", script}
	var cmd *exec.Cmd
	if wrap == nil {
		cmd = f.command(ctx, exe, vfoxArgs...)
	} else {
		cmd = f.command(ctx, wrap[0], append(wrap[1:], append([]string{"sh", exe}, vfoxArgs...)...)...)
	}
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

// On Unix vfox replaces itself with the command: the command has vfox's PID,
// and a SIGTERM sent to vfox reaches the command once and only once.
// vfox builds its own PATH and adds it to the inherited environment, so the
// command would see two PATH entries if exec passed both through.
func TestExecGivesTheCommandOnePath(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	exe, err := os.Executable()
	must(t, err)
	logFile := filepath.Join(f.root, "env-test.log")
	log, err := os.Create(logFile)
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	cmd := f.command(ctx, exe, "-test.run=^TestCLIProcess$", "--", "exec", "alpha@1.0.0", "--", "/usr/bin/env")
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	cmd.Stdout, cmd.Stderr = log, log
	must(t, cmd.Start())
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		_ = log.Close()
		cancel()
	})
	if code := execSignalExitCode(cmd.Wait()); code != 0 {
		t.Fatalf("exec exited with %d, want 0", code)
	}
	_ = log.Close()
	data, err := os.ReadFile(logFile)
	must(t, err)
	out := string(data)
	paths := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "PATH=") {
			paths++
		}
	}
	if paths != 1 {
		t.Fatalf("command got %d PATH entries, want 1: %s", paths, out)
	}
}

func TestExecReplacesVfoxWithTheCommand(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	script := "#!/bin/sh\n" +
		"trap 'echo got-term; exit 0' TERM\n" +
		"echo pid $$\n" +
		"while :; do /bin/sleep 0.05; done\n"
	cmd, logFile := startExecSignalScript(t, f, script)
	log := waitExecSignalLog(t, logFile, "pid ")
	if !strings.Contains(log, fmt.Sprintf("pid %d", cmd.Process.Pid)) {
		t.Fatalf("command PID is not vfox's PID %d: %s", cmd.Process.Pid, log)
	}
	must(t, cmd.Process.Signal(syscall.SIGTERM))
	if code := execSignalExitCode(cmd.Wait()); code != 0 {
		t.Fatalf("exec exited with %d, want 0", code)
	}
	log = waitExecSignalLog(t, logFile, "got-term")
	if got := strings.Count(log, "got-term"); got != 1 {
		t.Fatalf("command got %d SIGTERMs, want 1: %s", got, log)
	}
}
