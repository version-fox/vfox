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
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain keeps an exec in this process from replacing the tests with the command.
// The processes that runProcess starts do what vfox does.
func TestMain(m *testing.M) {
	if os.Getenv("VFOX_TEST_CLI") != "1" {
		runExecCommand = (*exec.Cmd).Run
	}
	os.Exit(m.Run())
}

// startExec starts `vfox exec alpha@1.0.0 -- command` in a process of its own.
func startExec(t *testing.T, command ...string) (cmd *exec.Cmd, stdout *bufio.Reader, stderr *bytes.Buffer) {
	t.Helper()
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0")
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	cmd = f.command(ctx, exe, append([]string{"-test.run=^TestCLIProcess$", "--", "exec", "alpha@1.0.0", "--"}, command...)...)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	stderr = &bytes.Buffer{}
	cmd.Stderr = stderr
	pipe, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	return cmd, bufio.NewReader(pipe), stderr
}

// A signal sent to vfox, as `docker stop` does, is one for the command.
func TestExecSignalsReachTheCommand(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			cmd, stdout, _ := startExec(t, "/bin/sh", "-c", `trap 'echo stopping; exit 7' TERM INT HUP; echo ready; i=0; while [ $i -lt 100 ]; do /bin/sleep 0.1; i=$((i+1)); done`)
			if line, err := stdout.ReadString('\n'); line != "ready\n" {
				t.Fatalf("the command did not start: %q, %v", line, err)
			}
			must(t, cmd.Process.Signal(sig))
			rest, err := io.ReadAll(stdout)
			must(t, err)
			_ = cmd.Wait()
			if string(rest) != "stopping\n" || cmd.ProcessState.ExitCode() != 7 {
				t.Errorf("the command printed %q and vfox ended with %v, want \"stopping\\n\" and exit status 7", rest, cmd.ProcessState)
			}
		})
	}
}

// vfox ends the way the command does and adds nothing to its output.
func TestExecEndsLikeTheCommand(t *testing.T) {
	for script, want := range map[string]string{
		"echo oops >&2; exit 42":     "exit status 42",
		"echo oops >&2; kill -9 $$":  "signal: killed",
		"echo oops >&2; kill -15 $$": "signal: terminated",
	} {
		t.Run(want, func(t *testing.T) {
			cmd, _, stderr := startExec(t, "/bin/sh", "-c", script)
			var exitErr *exec.ExitError
			if err := cmd.Wait(); !errors.As(err, &exitErr) || exitErr.String() != want {
				t.Errorf("vfox ended with %v, want %s", err, want)
			}
			if stderr.String() != "oops\n" {
				t.Errorf("stderr = %q, want only what the command printed", stderr)
			}
		})
	}
}

// The command gets one PATH, the one with the SDK in it.
func TestExecPassesOnePath(t *testing.T) {
	cmd, stdout, _ := startExec(t, "/usr/bin/env")
	out, err := io.ReadAll(stdout)
	must(t, err)
	must(t, cmd.Wait())
	var paths []string
	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, "PATH=") {
			paths = append(paths, line)
		}
	}
	if len(paths) != 1 || !strings.Contains(paths[0], "v-1.0.0") {
		t.Errorf("PATH of the command = %q, want one, with alpha@1.0.0 in it", paths)
	}
}

// A shell started with `exec vfox exec` has the process id of the activated shell
// it replaces. It is still a new shell: its activation has work to do, and ends
// what exec selected.
func TestExecInPlaceOfAnActivatedShell(t *testing.T) {
	f := newCLIFixture(t, false)
	first := f.installOnDisk(t, "alpha", "1.0.0")
	second := f.installOnDisk(t, "alpha", "2.0.0")
	for _, dir := range []string{first, second} {
		must(t, os.Mkdir(filepath.Join(dir, "include"), 0755))
	}
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644))
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// exec does not pass VFOX_ variables on.
	inner := `export VFOX_TEST_CLI=1
[ "$__VFOX_PID" != $$ ] && echo new shell
"$VFOX" -test.run='^TestCLIProcess$' -- include-path alpha
export __VFOX_PID=$$
"$VFOX" -test.run='^TestCLIProcess$' -- include-path alpha`
	cmd := f.command(ctx, "/bin/sh", "-c", `export __VFOX_PID=$$
exec "$VFOX" -test.run='^TestCLIProcess$' -- exec alpha@1.0.0 -- /bin/sh -c "$INNER"`)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1", "VFOX="+exe, "INNER="+inner)
	got := runCommand(t, cmd)
	lines := strings.Split(strings.TrimSpace(got.stdout), "\n")
	if len(lines) != 3 || lines[0] != "new shell" || !strings.Contains(lines[1], "1.0.0") || !strings.Contains(lines[2], "2.0.0") {
		t.Errorf("got %q (stderr %q), want a new shell, then alpha 1.0.0, then 2.0.0 once it is activated", lines, got.stderr)
	}
}
