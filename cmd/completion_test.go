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
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCompletionScriptsUseCurrentCliFlag(t *testing.T) {
	t.Parallel()

	scriptPaths := []string{
		filepath.Join("..", "completions", "bash_autocomplete"),
		filepath.Join("..", "completions", "zsh_autocomplete"),
		filepath.Join("..", "completions", "powershell_autocomplete.ps1"),
		filepath.Join("..", "completions", "vfox.fish"),
	}

	for _, scriptPath := range scriptPaths {
		scriptPath := scriptPath

		t.Run(filepath.Base(scriptPath), func(t *testing.T) {
			t.Parallel()

			content, err := os.ReadFile(scriptPath)
			if err != nil {
				t.Fatalf("read completion script %q: %v", scriptPath, err)
			}

			script := string(content)
			if strings.Contains(script, "--generate-bash-completion") {
				t.Fatalf("completion script %q still references deprecated completion flag", scriptPath)
			}
			if !strings.Contains(script, "--generate-shell-completion") {
				t.Fatalf("completion script %q does not reference current completion flag", scriptPath)
			}
		})
	}
}

// TestCompletionScriptsUseLFLineEndings guards the completions/** rule in
// .gitattributes. A CR breaks every POSIX shell ("$'\r': command not found") and
// the scripts are packaged as-is, yet Windows checkouts get CRLF through
// core.autocrlf and the native Bash/Zsh tests below are skipped there.
func TestCompletionScriptsUseLFLineEndings(t *testing.T) {
	t.Parallel()

	scriptPaths, err := filepath.Glob(filepath.Join("..", "completions", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(scriptPaths) == 0 {
		t.Fatal("no completion scripts found")
	}

	for _, scriptPath := range scriptPaths {
		t.Run(filepath.Base(scriptPath), func(t *testing.T) {
			t.Parallel()

			content, err := os.ReadFile(scriptPath)
			if err != nil {
				t.Fatalf("read completion script %q: %v", scriptPath, err)
			}
			if bytes.Contains(content, []byte("\r")) {
				t.Fatalf("completion script %q contains carriage returns; completions/ must be checked out with LF line endings "+
					"(see .gitattributes; to refresh a stale checkout, delete the files in completions/ and run git checkout -- completions)", scriptPath)
			}
		})
	}
}

func TestGenerateShellCompletionFlagProducesSuggestions(t *testing.T) {
	t.Parallel()

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestShellCompletionProcess$", "--", "--generate-shell-completion")
	command.Env = append(os.Environ(), "VFOX_COMPLETION_TEST_PROCESS=1", "SHELL=fish")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("run shell completion: %v\n%s", err, output)
	}

	suggestions := string(output)
	if !strings.Contains(suggestions, "install") {
		t.Fatalf("shell completion output missing install command: %q", suggestions)
	}
	if !strings.Contains(suggestions, "use") {
		t.Fatalf("shell completion output missing use command: %q", suggestions)
	}
}

// TestCompletionAfterSeparatorDoesNotRunTheCommand sends what the Bash, Zsh and
// PowerShell scripts send when Tab is pressed on a line that holds "--".
func TestCompletionAfterSeparatorDoesNotRunTheCommand(t *testing.T) {
	t.Parallel()

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		args []string
		runs bool
	}{
		{name: "the command itself", args: []string{"config", "proxy.enable", "--", "true"}, runs: true},
		{name: "Tab after the separator", args: []string{"config", "proxy.enable", "true", "--", "--generate-shell-completion"}},
		{name: "Tab after a word behind the separator", args: []string{"config", "--", "proxy.enable", "true", "--generate-shell-completion"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			command := exec.Command(executable, append([]string{"-test.run=^TestShellCompletionProcess$", "--"}, tt.args...)...)
			command.Env = append(os.Environ(), "VFOX_COMPLETION_TEST_PROCESS=1", "HOME="+home, "USERPROFILE="+home, "VFOX_HOME="+home)
			// Not CombinedOutput: under -coverprofile the child may report a failed
			// write of its coverage data on stderr.
			output, err := command.Output()
			if err != nil {
				t.Fatalf("run vfox: %v\n%s", err, output)
			}
			if len(output) != 0 {
				t.Errorf("output = %q, want none", output)
			}

			content, err := os.ReadFile(filepath.Join(home, ".vfox", "config.yaml"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if ran := strings.Contains(string(content), "enable: true"); ran != tt.runs {
				t.Errorf("config was changed: %v, want %v\n%s", ran, tt.runs, content)
			}
		})
	}
}

// TestShellCompletionProcess runs the real CLI in a separate process so that
// urfave/cli sees the same os.Args as it would when invoked by a shell.
func TestShellCompletionProcess(t *testing.T) {
	if os.Getenv("VFOX_COMPLETION_TEST_PROCESS") != "1" {
		return
	}
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		os.Exit(2)
	}
	os.Args = append([]string{"vfox"}, os.Args[separator+1:]...)
	Execute(os.Args)
	os.Exit(0)
}

func TestFishCompletion(t *testing.T) {
	script, err := filepath.Abs(filepath.Join("..", "completions", "vfox.fish"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Fatal(err)
	}
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("fish is not installed; install fish to run native completion tests")
	}
	dir := installCompletionTestCLI(t)
	addCompletionTestSDK(t, dir)
	// Fish can be started from Zsh: completion output must not inherit its
	// colon-separated description format.
	t.Setenv("SHELL", "/bin/zsh")

	for _, tt := range []struct {
		name    string
		line    string
		want    string
		absent  []string
		noCalls bool
	}{
		{name: "commands", line: "vfox ", want: "install", absent: []string{"activate", "completion", "bin/"}},
		{name: "partial command", line: "vfox unins", want: "uninstall"},
		{name: "global flag", line: "vfox --de", want: "--debug"},
		{name: "double dash flag prefix", line: "vfox --", want: "--help"},
		{name: "install flag", line: "vfox install --y", want: "--yes"},
		{name: "command alias", line: "vfox i --a", want: "--all"},
		{name: "scope flag", line: "vfox use --g", want: "--global"},
		{name: "global option before command", line: "vfox --debug use --s", want: "--session"},
		{name: "flag after SDK argument", line: "vfox use nodejs --p", want: "--project"},
		{name: "quoted argument", line: "vfox info 'sdk with spaces' --f", want: "--format"},
		{name: "leaf command file fallback", line: "vfox link demo@x b", want: "bin/"},
		{name: "empty completion file fallback", line: "vfox add --source b", want: "bin/"},
		{name: "leaf command offers no help candidate", line: "vfox link demo@x ", want: "bin/", absent: []string{"help"}},
		{name: "SDK name", line: "vfox use al", want: "alpha", absent: []string{"help"}},
		{name: "SDK version", line: "vfox use --global alpha@", want: "alpha@1.1.0", absent: []string{"alpha", "alpha@1.0.0$(touch evaluated)"}},
		{name: "SDK alias", line: "vfox uninstall alpha@w", want: "alpha@work"},
		{name: "SDK to install", line: "vfox install alpha@l", want: "alpha@latest", absent: []string{"help"}},
		{name: "second SDK", line: "vfox uninstall alpha@1.1.0 alpha@", want: "alpha@work", absent: []string{"alpha@1.1.0"}},
		{name: "flag value", line: "vfox doctor --ignore b", want: "bin/", absent: []string{"alpha"}},
		{name: "after the first exec SDK", line: "vfox exec alpha@1.1.0 b", want: "bin/", absent: []string{"alpha"}},
		{name: "after separator", line: "vfox exec nodejs -- echo --", noCalls: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			trace := filepath.Join(t.TempDir(), "calls")
			t.Setenv("VFOX_COMPLETION_TEST_TRACE", trace)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, fish, "--no-config", "-c", `source $argv[1]; complete --do-complete "$argv[2]"`, "--", script, tt.line)
			command.Dir = dir
			var stdout, stderr bytes.Buffer
			command.Stdout = &stdout
			command.Stderr = &stderr
			if err := command.Run(); err != nil {
				t.Fatalf("fish completion: %v\n%s", err, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("fish completion emitted errors: %s", stderr.String())
			}
			var suggestions []string
			for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
				candidate, _, _ := strings.Cut(line, "\t")
				suggestions = append(suggestions, candidate)
			}
			if tt.want != "" && !slices.Contains(suggestions, tt.want) {
				t.Errorf("completion for %q = %q, want %q", tt.line, suggestions, tt.want)
			}
			for _, candidate := range tt.absent {
				if slices.Contains(suggestions, candidate) {
					t.Errorf("completion for %q includes hidden command %q", tt.line, candidate)
				}
			}
			if tt.noCalls {
				if _, err := os.Stat(trace); !os.IsNotExist(err) {
					t.Errorf("completion after -- invoked vfox: %v", err)
				}
			}
		})
	}
}

// addCompletionTestSDK gives the vfox of installCompletionTestCLI an SDK with one
// installed version, an alias for it, and a version directory that a shell must not
// evaluate. Its plugin does not load.
func addCompletionTestSDK(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("USERPROFILE", dir)
	for _, path := range []string{
		"vfox/plugin/alpha",
		"vfox/cache/alpha/v-1.1.0/alpha-1.1.0",
		"vfox/plugin/beta",
		"vfox/cache/beta/v-2.0.0/beta-2.0.0",
		"vfox/cache/alpha/v-1.0.0$(touch evaluated)/alpha-1.0.0$(touch evaluated)",
		".vfox",
	} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(path)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		"vfox/plugin/alpha/main.lua": "this is not Lua",
		".vfox/config.yaml":          "aliases:\n  alpha:\n    work: 1.1.0\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(path)), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func installCompletionTestCLI(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0755); err != nil {
		t.Fatal(err)
	}
	// The wrapper only dispatches the test executable; it never evaluates the
	// text being completed as shell code.
	wrapper := "#!/bin/sh\nprintf '%s\\n' called >> \"$VFOX_COMPLETION_TEST_TRACE\"\nexec \"$VFOX_COMPLETION_TEST_EXECUTABLE\" -test.run='^TestShellCompletionProcess$' -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "vfox"), []byte(wrapper), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("VFOX_HOME", filepath.Join(dir, "vfox"))
	t.Setenv("VFOX_COMPLETION_TEST_PROCESS", "1")
	t.Setenv("VFOX_COMPLETION_TEST_EXECUTABLE", executable)
	t.Setenv("VFOX_COMPLETION_TEST_TRACE", filepath.Join(dir, "calls"))
	return dir
}

func TestBashZshCompletionShellFormat(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX completion adapters are tested with native Bash and Zsh on Unix")
	}
	type completionCase struct {
		current int
		args    []string
		want    string
		absent  []string
	}
	for _, shell := range []struct {
		name       string
		parent     string
		program    string
		command    string
		flag       string
		extraCases []completionCase
	}{
		{
			name: "bash", parent: "/bin/zsh", command: "install", flag: "--global",
			program: `source "$1"
shift
_init_completion() { words=("${COMP_WORDS[@]}"); cword=$COMP_CWORD; cur=${COMP_WORDS[COMP_CWORD]}; }
COMP_WORDS=(vfox "$@")
COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
__vfox_bash_autocomplete
printf '%s\n' "${COMPREPLY[@]}"`,
		},
		{
			name: "zsh", parent: "/bin/bash", command: "install:Install a version of the target SDK", flag: "--global:Used with the global environment",
			program: `compdef() { :; }
_describe() { printf '%s\n' "${opts[@]}"; }
_files() { printf '__vfox_files__\n'; }
source "$1"
shift
words=(vfox "$@")
CURRENT=${TEST_CURRENT:-$#words}
_vfox`,
			extraCases: []completionCase{
				{args: []string{"exec", "", "--", "echo", "hi"}, current: 3, want: "alpha"},
				{args: []string{"use", "--g", "alpha@1.1.0", "beta@2.0.0"}, current: 3, want: "--global:Used with the global environment"},
				{args: []string{"use", "--g", "--", "x"}, current: 3, want: "--global:Used with the global environment"},
				{args: []string{"link", "demo@x", ""}, want: "__vfox_files__"},
				{args: []string{"add", "--source", ""}, want: "__vfox_files__"},
				{args: []string{"doctor", "--ignore", ""}, want: "__vfox_files__"},
				{args: []string{"exec", "alpha@1.1.0", ""}, want: "__vfox_files__"},
				{args: []string{"plugin", ""}, want: "test:Run Lua test files (offline by default)", absent: []string{"__vfox_files__"}},
			},
		},
	} {
		t.Run(shell.name, func(t *testing.T) {
			binary, err := exec.LookPath(shell.name)
			if err != nil {
				t.Skipf("%s is not installed", shell.name)
			}
			script, err := filepath.Abs(filepath.Join("..", "completions", shell.name+"_autocomplete"))
			if err != nil {
				t.Fatal(err)
			}
			dir := installCompletionTestCLI(t)
			addCompletionTestSDK(t, dir)
			t.Setenv("SHELL", shell.parent)
			cases := append([]completionCase{
				{args: []string{""}, want: shell.command},
				{args: []string{"use", "--g"}, want: shell.flag},
				{args: []string{"use", "al"}, want: "alpha", absent: []string{"help"}},
				{args: []string{"use", "--global", "alpha@"}, want: "alpha@1.1.0"},
				{args: []string{"use", "alpha@1.1.0", "be"}, want: "beta@2.0.0", absent: []string{"alpha"}},
				{args: []string{"uninstall", "alpha@w"}, want: "alpha@work"},
				{args: []string{"install", "alpha@l"}, want: "alpha@latest", absent: []string{"help"}},
				{args: []string{"uninstall", "alpha@1.1.0", "alpha@"}, want: "alpha@work", absent: []string{"alpha@1.1.0"}},
				{args: []string{"--debug", "alias", "unset", "al"}, want: "alpha"},
			}, shell.extraCases...)
			for _, tt := range cases {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				args := append([]string{"-f", "-c", shell.program, "completion-test", script}, tt.args...)
				command := exec.CommandContext(ctx, binary, args...)
				command.Dir = dir
				if tt.current != 0 {
					command.Env = append(os.Environ(), fmt.Sprintf("TEST_CURRENT=%d", tt.current))
				}
				output, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("%s completion: %v\n%s", shell.name, err, output)
				}
				lines := strings.Split(strings.TrimSpace(string(output)), "\n")
				if !slices.Contains(lines, tt.want) {
					t.Errorf("%s completion for %q under SHELL=%s = %q, want %q", shell.name, tt.args, shell.parent, output, tt.want)
				}
				for _, candidate := range tt.absent {
					if slices.Contains(lines, candidate) {
						t.Errorf("%s completion for %q under SHELL=%s unexpectedly returned %q: %q", shell.name, tt.args, shell.parent, candidate, output)
					}
				}
				if strings.Contains(string(output), "touch") {
					t.Errorf("%s completion for %q offers a version a shell could evaluate: %q", shell.name, tt.args, output)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "evaluated")); !os.IsNotExist(err) {
				t.Errorf("%s completion evaluated the name of a version (stat: %v)", shell.name, err)
			}
		})
	}
}

// TestBashCompletionPassesWordsAsTyped checks that Bash completion hands the
// words on the line to vfox without evaluating them: it runs before the user
// presses Enter, so a command substitution among them must not run.
func TestBashCompletionPassesWordsAsTyped(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX completion adapters are tested with native Bash and Zsh on Unix")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	script, err := filepath.Abs(filepath.Join("..", "completions", "bash_autocomplete"))
	if err != nil {
		t.Fatal(err)
	}
	dir := installCompletionTestCLI(t)
	program := `source "$1"
shift
_init_completion() { words=("${COMP_WORDS[@]}"); cword=$COMP_CWORD; cur=${COMP_WORDS[COMP_CWORD]}; }
COMP_WORDS=(vfox "$@")
COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
__vfox_bash_autocomplete
printf '%s\n' "${COMPREPLY[@]}"`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, bash, "-f", "-c", program, "completion-test", script, "use", "$(touch evaluated)", "--g")
	command.Dir = dir
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("bash completion: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(dir, "evaluated")); !os.IsNotExist(err) {
		t.Errorf("bash completion evaluated a word on the command line (stat: %v)", err)
	}
	if !slices.Contains(strings.Split(strings.TrimSpace(string(output)), "\n"), "--global") {
		t.Errorf("bash completion = %q, want --global", output)
	}
}

// TestPowerShellCompletionPassesWordsAsTyped is the PowerShell counterpart of
// the Bash test above: a subexpression on the line must not run when Tab is
// pressed. It also completes a quoted argument, and a program given as a quoted
// path with a space, which is not on PATH. The quotes must reach neither.
func TestPowerShellCompletionPassesWordsAsTyped(t *testing.T) {
	var shells []string
	for _, name := range []string{"powershell", "pwsh"} {
		if path, err := exec.LookPath(name); err == nil {
			shells = append(shells, path)
		}
	}
	if len(shells) == 0 {
		t.Skip("neither powershell nor pwsh is installed")
	}
	content, err := os.ReadFile(filepath.Join("..", "completions", "powershell_autocomplete.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	dir := installCompletionTestCLI(t)
	// Without SHELL=bash, vfox may print name:description, as it does under zsh.
	t.Setenv("SHELL", "/bin/bash")
	if runtime.GOOS == "windows" {
		// PowerShell on Windows cannot run the POSIX shell wrapper.
		if err := os.Remove(filepath.Join(dir, "bin", "vfox")); err != nil {
			t.Fatal(err)
		}
		wrapper := "@echo off\r\n\"%VFOX_COMPLETION_TEST_EXECUTABLE%\" \"-test.run=^TestShellCompletionProcess$\" -- %*\r\n"
		if err := os.WriteFile(filepath.Join(dir, "bin", "vfox.cmd"), []byte(wrapper), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The script registers its completer under its own file name.
	if err := os.WriteFile(filepath.Join(dir, "vfox.ps1"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	driver := `$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'vfox.ps1')
function Write-Completion($line) {
    $result = [System.Management.Automation.CommandCompletion]::CompleteInput($line, $line.Length, $null)
    Write-Output (($result.CompletionMatches | ForEach-Object { $_.CompletionText }) -join ',')
}
Write-Completion 'vfox use $(New-Item -ItemType File ./evaluated.txt) --g'
Write-Completion 'vfox info ''sdk with spaces'' --f'
# Moving the wrapper takes it off PATH, so only the path on the line can start it.
Rename-Item ./bin 'my tools'
Write-Completion '& ''./my tools/vfox'' use --g'
# Put it back for the next shell: Windows runs both in the same directory.
Rename-Item './my tools' 'bin'
`
	if err := os.WriteFile(filepath.Join(dir, "driver.ps1"), []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, shell := range shells {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			command := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "driver.ps1")
			command.Dir = dir
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("PowerShell completion: %v\n%s", err, output)
			}
			if _, err := os.Stat(filepath.Join(dir, "evaluated.txt")); !os.IsNotExist(err) {
				t.Errorf("PowerShell completion evaluated a word on the command line (stat: %v)", err)
			}
			got := strings.Split(strings.ReplaceAll(strings.TrimSpace(string(output)), "\r\n", "\n"), "\n")
			want := []string{"--global", "--format", "--global"}
			if !slices.Equal(got, want) {
				t.Errorf("PowerShell completion = %q, want %q", got, want)
			}
		})
	}
}

// TestBashCompletionExpandsCommandName checks that a vfox started as ~/... or
// $NAME/... still completes: the command name is expanded as the shell would,
// without evaluating the line.
func TestBashCompletionExpandsCommandName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX completion adapters are tested with native Bash and Zsh on Unix")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	script, err := filepath.Abs(filepath.Join("..", "completions", "bash_autocomplete"))
	if err != nil {
		t.Fatal(err)
	}
	dir := installCompletionTestCLI(t)
	program := `source "$1"
shift
_init_completion() { words=("${COMP_WORDS[@]}"); cword=$COMP_CWORD; cur=${COMP_WORDS[COMP_CWORD]}; }
COMP_WORDS=("$@")
COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
__vfox_bash_autocomplete
printf '%s\n' "${COMPREPLY[@]}"`
	for _, name := range []string{"~/bin/vfox", "$HOME/bin/vfox"} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, bash, "-f", "-c", program, "completion-test", script, name, "use", "--g")
		command.Dir = dir
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("bash completion of %s: %v\n%s", name, err, output)
		}
		if !slices.Contains(strings.Split(strings.TrimSpace(string(output)), "\n"), "--global") {
			t.Errorf("bash completion of %s = %q, want --global", name, output)
		}
	}
}

// powerShellCompletionDriver is run by each PowerShell on the machine. It
// loads the completion script from its own directory, asks PowerShell's
// completion engine for the candidates of several typed lines, and prints them
// as key=value lines for the Go test to compare. "set" mode starts with
// SHELL=/bin/zsh, as a parent zsh leaves it; the other mode starts without
// SHELL. At the end it prints the SHELL the session is left with.
const powerShellCompletionDriver = `param([string]$ShellMode)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'completion.ps1')

if ($ShellMode -eq 'set') {
    # A parent zsh can leave SHELL set to zsh, whose candidate format has
    # descriptions. Completion must still offer plain names, and must put this
    # value back when it is done.
    $env:SHELL = '/bin/zsh'
}

$cases = [ordered]@{
    'commands'               = 'vfox '
    'partial-command'        = 'vfox in'
    'partial-command-prefix' = 'vfox ins'
    'use-alias'              = 'vfox u'
    'uninstall-alias'        = 'vfox un'
    'install-alias'          = 'vfox i'
    'current-alias'          = 'vfox c'
    'subcommand-partial'     = 'vfox alias s'
    'debug-partial'          = 'vfox --debug in'
    'partial-flag'           = 'vfox use --g'
    'single-dash'            = 'vfox use -'
    'quoted-flag'            = 'vfox use "--g'
    'global-flag'            = 'vfox --de'
    'install-flag'           = 'vfox install --y'
    'global-option'          = 'vfox --debug use --s'
    'flag-after-sdk'         = 'vfox use nodejs --p'
    'add-flag'               = 'vfox add --a'
    'quoted-command'         = 'vfox "in"'
    'unclosed-quote'         = 'vfox "in'
    'empty-quote'            = 'vfox "'
    'quoted-argument'        = "vfox info 'sdk with spaces' --f"
    'case-variant'           = 'vfox IN'
    'sdk'                    = 'vfox use al'
    'sdk-after-flag'         = 'vfox use --global al'
    'sdk-version'            = 'vfox uninstall alpha@1'
    'sdk-plugin'             = 'vfox alias set al'
    'sdk-install'            = 'vfox install al'
    'sdk-second'             = 'vfox uninstall alpha@1.1.0 al'
    'flag-value'             = 'vfox doctor --ignore al'
    'exec-command'           = 'vfox exec alpha@1.1.0 al'
}

foreach ($case in $cases.GetEnumerator()) {
    $line = $case.Value
    $result = [System.Management.Automation.CommandCompletion]::CompleteInput($line, $line.Length, $null)
    $matches = @($result.CompletionMatches | ForEach-Object { $_.CompletionText })
    Write-Output ($case.Key + '=' + ($matches -join ','))
}

# The cursor can be before the end of the command line: only the text before
# it is completed.
$result = [System.Management.Automation.CommandCompletion]::CompleteInput('vfox use --g extra', 12, $null)
$matches = @($result.CompletionMatches | ForEach-Object { $_.CompletionText })
Write-Output ('cursor-before-end=' + ($matches -join ','))

# Completion sets SHELL while it runs vfox. It must restore the session's
# value, including when SHELL was not set at all.
if (Test-Path Env:SHELL) {
    Write-Output ('shell=[' + $env:SHELL + ']')
}
else {
    Write-Output 'shell=<unset>'
}
`

// TestPowerShellCompletion loads the shipped completion script from a file
// whose name is not vfox.ps1 and asks each PowerShell on the machine for the
// candidates of typed lines. The script has to register itself for vfox and
// keep only the candidates that match the word being completed; PowerShell
// offers everything a native completer returns.
func TestPowerShellCompletion(t *testing.T) {
	var shells []string
	for _, name := range []string{"powershell", "pwsh"} {
		if path, err := exec.LookPath(name); err == nil {
			shells = append(shells, path)
		}
	}
	if len(shells) == 0 {
		t.Skip("neither powershell nor pwsh is installed")
	}
	script, err := filepath.Abs(filepath.Join("..", "completions", "powershell_autocomplete.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	dir := installCompletionTestCLI(t)
	addCompletionTestSDK(t, dir)
	if runtime.GOOS == "windows" {
		// installCompletionTestCLI writes a POSIX shell wrapper; PowerShell on
		// Windows resolves vfox.cmd from PATH instead.
		wrapper := "@echo off\r\n\"%VFOX_COMPLETION_TEST_EXECUTABLE%\" \"-test.run=^TestShellCompletionProcess$\" -- %*\r\n"
		if err := os.WriteFile(filepath.Join(dir, "bin", "vfox.cmd"), []byte(wrapper), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	content, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	// Neither the shipped file name nor vfox.ps1: the registration must not
	// depend on the name the file happens to have.
	if err := os.WriteFile(filepath.Join(dir, "completion.ps1"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	driver := filepath.Join(dir, "drive-completion.ps1")
	if err := os.WriteFile(driver, []byte(powerShellCompletionDriver), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, shell := range shells {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			for _, mode := range []struct {
				name      string
				arg       string
				wantShell string
			}{
				// The session had SHELL=/bin/zsh and keeps it.
				{name: "shell-set", arg: "set", wantShell: "[/bin/zsh]"},
				// The session had no SHELL and still has none.
				{name: "shell-unset", arg: "unset", wantShell: "<unset>"},
			} {
				t.Run(mode.name, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					command := exec.CommandContext(ctx, shell, "-NoProfile", "-NonInteractive", "-File", driver, mode.arg)
					command.Dir = dir
					command.Env = withoutEnvironment(os.Environ(), "SHELL")
					var stdout, stderr bytes.Buffer
					command.Stdout = &stdout
					command.Stderr = &stderr
					if err := command.Run(); err != nil {
						t.Fatalf("PowerShell completion: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
					}

					candidates := map[string][]string{}
					for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
						key, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
						if !ok {
							t.Fatalf("PowerShell completion printed %q, want a key=value line\nstderr: %s", line, stderr.String())
						}
						if value != "" {
							candidates[key] = strings.Split(value, ",")
						} else {
							candidates[key] = nil
						}
					}

					for _, tt := range []struct {
						name     string
						want     []string
						contains []string
						absent   []string
					}{
						{name: "commands", contains: []string{"install", "use"}, absent: []string{"activate", "completion"}},
						{name: "partial-command", want: []string{"info", "install", "include-path"}},
						{name: "partial-command-prefix", want: []string{"install"}},
						{name: "use-alias", want: []string{"use", "unuse", "uninstall", "update", "upgrade"}},
						{name: "uninstall-alias", want: []string{"unuse", "uninstall"}},
						{name: "install-alias", want: []string{"info", "install", "include-path"}},
						{name: "current-alias", want: []string{"current", "config", "cd"}},
						{name: "subcommand-partial", want: []string{"set"}},
						{name: "debug-partial", want: []string{"info", "install", "include-path"}},
						{name: "partial-flag", want: []string{"--global"}},
						{name: "single-dash", want: []string{"--global", "--project", "--session", "--unlink", "--help"}},
						{name: "quoted-flag", want: []string{"--global"}},
						{name: "global-flag", want: []string{"--debug"}},
						{name: "install-flag", want: []string{"--yes"}},
						{name: "global-option", want: []string{"--session"}},
						{name: "flag-after-sdk", want: []string{"--project"}},
						{name: "add-flag", want: []string{"--alias"}},
						{name: "quoted-command", want: []string{"info", "install", "include-path"}},
						{name: "unclosed-quote", want: []string{"info", "install", "include-path"}},
						{name: "empty-quote", contains: []string{"install", "use"}},
						{name: "quoted-argument", want: []string{"--format"}},
						{name: "case-variant", want: []string{"info", "install", "include-path"}},
						{name: "cursor-before-end", want: []string{"--global"}},
						{name: "sdk", want: []string{"alpha", "alpha@1.1.0", "alpha@work", "alpha@system"}},
						{name: "sdk-after-flag", want: []string{"alpha", "alpha@1.1.0", "alpha@work", "alpha@system"}},
						{name: "sdk-version", want: []string{"alpha@1.1.0"}},
						{name: "sdk-plugin", want: []string{"alpha"}},
						{name: "sdk-install", want: []string{"alpha", "alpha@latest"}},
						{name: "sdk-second", want: []string{"alpha@work"}},
						{name: "flag-value", absent: []string{"alpha", "alpha@1.1.0"}},
						{name: "exec-command", absent: []string{"alpha", "alpha@1.1.0"}},
					} {
						// Windows PowerShell 5.1 does not call a native completer for a lone dash.
						if tt.name == "single-dash" && !strings.HasPrefix(filepath.Base(shell), "pwsh") {
							continue
						}
						got := candidates[tt.name]
						if tt.want != nil {
							want := slices.Clone(tt.want)
							slices.Sort(want)
							sorted := slices.Clone(got)
							slices.Sort(sorted)
							if !slices.Equal(sorted, want) {
								t.Errorf("PowerShell completion %s = %q, want exactly %q", tt.name, got, tt.want)
							}
						}
						for _, candidate := range tt.contains {
							if !slices.Contains(got, candidate) {
								t.Errorf("PowerShell completion %s = %q, want it to contain %q", tt.name, got, candidate)
							}
						}
						for _, candidate := range tt.absent {
							if slices.Contains(got, candidate) {
								t.Errorf("PowerShell completion %s = %q, want it not to contain %q", tt.name, got, candidate)
							}
						}
					}

					if got := strings.Join(candidates["shell"], ","); got != mode.wantShell {
						t.Errorf("PowerShell left SHELL=%s after completion, want %s (stdout: %s)", got, mode.wantShell, stdout.String())
					}
				})
			}
		})
	}
}

// withoutEnvironment returns environ without the named variables. Names are
// matched without regard to case, as Windows does.
func withoutEnvironment(environ []string, names ...string) []string {
	filtered := make([]string, 0, len(environ))
	for _, entry := range environ {
		key, _, _ := strings.Cut(entry, "=")
		drop := false
		for _, name := range names {
			if strings.EqualFold(key, name) {
				drop = true
				break
			}
		}
		if !drop {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}
