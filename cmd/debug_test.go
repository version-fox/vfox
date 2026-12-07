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

package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDebugFlagCLI runs vfox list with each form of the root --debug flag and
// looks for the debug line that list prints.
func TestDebugFlagCLI(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		flag  string
		debug bool
	}{
		{"--debug", true},
		{"--debug=true", true},
		{"--debug=false", false},
	} {
		root := t.TempDir()
		command := exec.Command(executable, "-test.run=^TestPluginCLIProcess$", "--", tc.flag, "list")
		command.Dir = root
		command.Env = append(os.Environ(), "VFOX_PLUGIN_CLI_PROCESS=1",
			"HOME="+filepath.Join(root, "user"), "USERPROFILE="+filepath.Join(root, "user"),
			"VFOX_HOME="+filepath.Join(root, "shared"))
		// list exits with 1 when no SDK is installed.
		out, _ := command.CombinedOutput()
		if !strings.Contains(string(out), "you don't have any sdk installed yet") {
			t.Fatalf("vfox %s list did not run: %q", tc.flag, out)
		}
		if got := strings.Contains(string(out), "Loading all SDKs from"); got != tc.debug {
			t.Errorf("vfox %s list: debug output = %v, want %v: %q", tc.flag, got, tc.debug, out)
		}
	}
}

// TestSearchHelpLeavesOutTheVersionFlag runs vfox search --help with the real
// root flags. -v, -V and --version after the SDK name go to the plugin, so the
// search help must not list them as global options.
func TestSearchHelpLeavesOutTheVersionFlag(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	command := exec.Command(executable, "-test.run=^TestPluginCLIProcess$", "--", "search", "--help")
	command.Dir = root
	command.Env = append(os.Environ(), "VFOX_PLUGIN_CLI_PROCESS=1",
		"HOME="+filepath.Join(root, "user"), "USERPROFILE="+filepath.Join(root, "user"),
		"VFOX_HOME="+filepath.Join(root, "shared"))
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("vfox search --help: %v: %q", err, out)
	}
	if !strings.Contains(string(out), "Search a version of the target SDK") || !strings.Contains(string(out), "--debug") {
		t.Fatalf("vfox search --help did not print the search help: %q", out)
	}
	if strings.Contains(string(out), "print version") {
		t.Errorf("vfox search --help lists the version flag: %q", out)
	}
}

// TestPathCommandDebugOutputStaysOffStdout runs include-path with --debug. A
// build tool takes stdout as the path, so the debug lines go to stderr.
func TestPathCommandDebugOutputStaysOffStdout(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	writeCLIPluginFile(t, shared, "plugin/paths/main.lua", `PLUGIN={name="paths",version="0.0.1"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:Paths(ctx) return {paths={include=ctx.path .. "/include"}} end
`)
	include := filepath.Join(shared, "cache", "paths", "v-1.0.0", "paths-1.0.0", "include")
	if err := os.MkdirAll(include, 0755); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	command := exec.Command(executable, "-test.run=^TestPluginCLIProcess$", "--", "--debug", "include-path", "paths@1.0.0")
	command.Dir = root
	command.Env = append(os.Environ(), "VFOX_PLUGIN_CLI_PROCESS=1",
		"HOME="+filepath.Join(root, "user"), "USERPROFILE="+filepath.Join(root, "user"),
		"VFOX_HOME="+shared)
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("vfox --debug include-path: %v: %q", err, stderr.String())
	}
	if want := include + "\n"; stdout.String() != want {
		t.Errorf("stdout = %q, want %q", stdout.String(), want)
	}
	if !strings.Contains(stderr.String(), "Looking up SDK") {
		t.Errorf("stderr lacks the debug output: %q", stderr.String())
	}
}

// TestPathCommandHelpShowsTheArguments runs the help of include-path and
// lib-path. The usage line has to say which argument the command takes, next to
// the note about leaving the version out.
func TestPathCommandHelpShowsTheArguments(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"include-path", "lib-path"} {
		root := t.TempDir()
		command := exec.Command(executable, "-test.run=^TestPluginCLIProcess$", "--", name, "--help")
		command.Dir = root
		command.Env = append(os.Environ(), "VFOX_PLUGIN_CLI_PROCESS=1",
			"HOME="+filepath.Join(root, "user"), "USERPROFILE="+filepath.Join(root, "user"),
			"VFOX_HOME="+filepath.Join(root, "shared"))
		out, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("vfox %s --help: %v: %q", name, err, out)
		}
		for _, want := range []string{"vfox " + name + " [options] <sdk>[@<version>]", "Without @<version>"} {
			if !strings.Contains(string(out), want) {
				t.Errorf("vfox %s --help does not show %q: %q", name, want, out)
			}
		}
	}
}
