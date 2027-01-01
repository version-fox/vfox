//go:build windows

/*
 *    Copyright 2027 Han Li and contributors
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
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestExecBreakChild is the command of the test below: it needs one second to
// clean up after Ctrl+Break.
func TestExecBreakChild(t *testing.T) {
	if os.Getenv("TEST_BREAK_CHILD") != "1" {
		return
	}
	c := make(chan os.Signal, 4)
	signal.Notify(c, os.Interrupt)
	fmt.Println("child: started")
	select {
	case <-c:
		time.Sleep(time.Second)
		fmt.Println("child: cleanup done")
		os.Exit(0)
	case <-time.After(30 * time.Second):
		os.Exit(99)
	}
}

func TestExecWaitsForTheCommandAfterCtrlBreak(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	exe, err := os.Executable()
	must(t, err)
	logFile := filepath.Join(f.root, "break.log")
	log, err := os.Create(logFile)
	must(t, err)
	defer log.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	cmd := f.command(ctx, exe, "-test.run=^TestCLIProcess$", "--", "exec", "alpha@1.0.0", "--", exe, "-test.run=^TestExecBreakChild$")
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1", "TEST_BREAK_CHILD=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	cmd.Stdout, cmd.Stderr = log, log
	must(t, cmd.Start())
	deadline := time.Now().Add(20 * time.Second)
	for {
		data, _ := os.ReadFile(logFile)
		if strings.Contains(string(data), "child: started") {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			t.Fatalf("command did not start: %s", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	must(t, windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid)))
	waitErr := cmd.Wait()
	data, _ := os.ReadFile(logFile)
	t.Logf("vfox ended with %v; log at that moment: %q", waitErr, data)
	if waitErr != nil || !strings.Contains(string(data), "child: cleanup done") {
		t.Fatalf("vfox did not wait for the command: %v", waitErr)
	}
}
