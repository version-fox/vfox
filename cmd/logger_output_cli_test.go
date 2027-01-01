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

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// colorSequence matches the color control sequences pterm writes around its
// text. Colors are on when NO_COLOR is unset, as on the Windows CI runner, so
// text read from stdout has to be compared without them.
var colorSequence = regexp.MustCompile("\x1b\\[[0-9;]*m")

const loggerOutputPlugin = `PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

// writeLoggerOutputFixture creates a project that selects the installed alpha
// 1.0.0, so current, doctor, info, env and activate all have output to check.
func writeLoggerOutputFixture(t *testing.T, root string) {
	t.Helper()
	shared := filepath.Join(root, "shared")
	writeCLIPluginFile(t, shared, "plugin/alpha/main.lua", loggerOutputPlugin)
	for _, dir := range []string{
		filepath.Join(shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0", "bin"),
		filepath.Join(root, "user", ".vfox", "tmp"),
		filepath.Join(root, "session"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
}

// loggerCLIEnv is the environment of a fixture: the user's vfox state is
// inside root, while the variables of the caller's own vfox are left out.
func loggerCLIEnv(root string) []string {
	env := make([]string, 0, len(os.Environ())+8)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "VFOX_") || strings.HasPrefix(upper, "__VFOX_") ||
			upper == "HOME" || upper == "USERPROFILE" || upper == "VIRTUAL_ENV" ||
			upper == "CONDA_PREFIX" || upper == "TMUX" ||
			upper == "VSCODE_RESOLVING_ENVIRONMENT" || upper == "INTELLIJ_ENVIRONMENT_READER" {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"VFOX_PLUGIN_CLI_PROCESS=1",
		"HOME="+filepath.Join(root, "user"),
		"USERPROFILE="+filepath.Join(root, "user"),
		"VFOX_HOME="+filepath.Join(root, "shared"),
		"__VFOX_CURTMPPATH="+filepath.Join(root, "session"),
		"__VFOX_SHELL=bash",
	)
}

// runLoggerCLI runs vfox in a fresh process with stdout and stderr captured
// separately.
func runLoggerCLI(t *testing.T, root string, args ...string) (string, string, int) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, executable, append([]string{"-test.run=^TestPluginCLIProcess$", "--"}, args...)...)
	command.Dir = root
	command.Env = loggerCLIEnv(root)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err = command.Run()
	code := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatal(err)
		}
		code = exitErr.ExitCode()
	}
	if ctx.Err() != nil {
		t.Fatal("vfox CLI hung")
	}
	return stdout.String(), stderr.String(), code
}

// TestDebugLogsGoToStderrForMachineOutput covers the commands whose stdout a
// program reads: --debug must not change what they print there, and the debug
// lines must be on stderr.
func TestDebugLogsGoToStderrForMachineOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		json bool
	}{
		{"current --json", []string{"current", "--json"}, true},
		{"doctor --json", []string{"doctor", "--json"}, true},
		{"lock --json", []string{"lock", "--json"}, true},
		{"info --json", []string{"info", "--json", "alpha@1.0.0"}, true},
		{"env --json", []string{"env", "--json"}, true},
		{"env -s bash", []string{"env", "-s", "bash"}, false},
		{"activate bash", []string{"activate", "bash"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeLoggerOutputFixture(t, root)

			normalOut, normalErr, normalCode := runLoggerCLI(t, root, tc.args...)
			if normalCode != 0 {
				t.Fatalf("vfox %v exited %d:\nstdout: %s\nstderr: %s", tc.args, normalCode, normalOut, normalErr)
			}
			if normalErr != "" {
				t.Errorf("vfox %v without --debug wrote to stderr: %q", tc.args, normalErr)
			}

			debugOut, debugErr, debugCode := runLoggerCLI(t, root, append([]string{"--debug"}, tc.args...)...)
			if debugCode != 0 {
				t.Fatalf("vfox --debug %v exited %d:\nstdout: %s\nstderr: %s", tc.args, debugCode, debugOut, debugErr)
			}
			if debugOut != normalOut {
				t.Errorf("stdout changed with --debug:\ngot:\n%s\nwant:\n%s", debugOut, normalOut)
			}
			if debugErr == "" {
				t.Error("--debug wrote nothing to stderr")
			}
			if !strings.HasSuffix(debugErr, "\n") {
				t.Errorf("stderr does not end with a newline: %q", debugErr)
			}
			for _, debugLine := range []string{"Loading legacy file record", "Looking up SDK"} {
				if strings.Contains(debugOut, debugLine) {
					t.Errorf("stdout contains the debug line %q: %q", debugLine, debugOut)
				}
			}
			if tc.json && !json.Valid([]byte(debugOut)) {
				t.Errorf("stdout is not one JSON document with --debug: %q", debugOut)
			}
		})
	}
}

// TestOldPluginWarningGoesToStderr checks the old-format notice: it is a
// complete line on stderr, and the JSON or list output is unchanged without it.
func TestOldPluginWarningGoesToStderr(t *testing.T) {
	root := t.TempDir()
	writeLoggerOutputFixture(t, root)
	stray := filepath.Join(root, "shared", "plugin", "oldstyle.lua")
	if err := os.WriteFile(stray, []byte("-- stray"), 0644); err != nil {
		t.Fatal(err)
	}
	warning := "Found old plugin format: " + stray

	for _, tc := range []struct {
		name string
		args []string
		json bool
	}{
		{"list", []string{"list"}, false},
		{"current --json", []string{"current", "--json"}, true},
		{"doctor --json", []string{"doctor", "--json"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runLoggerCLI(t, root, tc.args...)
			if code != 0 {
				t.Fatalf("vfox %v exited %d:\nstdout: %s\nstderr: %s", tc.args, code, stdout, stderr)
			}
			if !strings.Contains(stderr, warning+"\n") {
				t.Errorf("stderr = %q, want the warning line %q", stderr, warning)
			}
			if strings.Count(stderr, "Found old plugin format:") != 1 {
				t.Errorf("stderr has %d old plugin warnings: %q", strings.Count(stderr, "Found old plugin format:"), stderr)
			}
			if strings.Contains(stdout, "Found old plugin format:") {
				t.Errorf("stdout contains the warning: %q", stdout)
			}
			if tc.json && !json.Valid([]byte(stdout)) {
				t.Errorf("stdout is not one JSON document: %q", stdout)
			}
			if tc.name == "list" {
				plain := colorSequence.ReplaceAllString(stdout, "")
				if !strings.HasPrefix(plain, "All installed sdk versions") {
					t.Errorf("list output = %q (without color sequences %q), want it to start with the list heading", stdout, plain)
				}
			}
		})
	}
}

// TestUnparseableProjectConfigIsReported covers the two commands that ask
// ResolveVersion for the version a project config selects. A config that does
// not parse must be the error the command reports, on stderr, not an unrelated
// "is not installed" message after a log line on stdout.
func TestUnparseableProjectConfigIsReported(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"use", []string{"use", "alpha@"}},
		{"install", []string{"install", "-y", "alpha"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeLoggerOutputFixture(t, root)
			if err := os.WriteFile(filepath.Join(root, ".vfox.toml"), []byte("[tools\nalpha = "), 0644); err != nil {
				t.Fatal(err)
			}

			stdout, stderr, code := runLoggerCLI(t, root, tc.args...)
			if code == 0 {
				t.Fatalf("vfox %v succeeded with an unparseable .vfox.toml:\nstdout: %s\nstderr: %s", tc.args, stdout, stderr)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			for _, want := range []string{".vfox.toml", "failed to parse vfox.toml"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr = %q, want it to name %q", stderr, want)
				}
			}
			for _, misleading := range []string{
				"Failed to get workspace config",
				"not installed",
				"specify a version",
				"no versions available",
			} {
				if strings.Contains(stderr, misleading) {
					t.Errorf("stderr = %q, must not contain %q", stderr, misleading)
				}
			}
		})
	}
}
