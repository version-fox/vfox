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
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

// `vfox exec cmake@4.5` must run the installed 4.5.0, as `vfox use cmake@4.5`
// selects it, instead of trying to install a version called 4.5.
func TestExecResolvesAPartialVersionToTheInstalledOne(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "4.5.0", "alphatool")
	f.installOnDisk(t, "alpha", "4.6.1", "alphatool")
	manager := f.manager(t)

	for _, tt := range []struct {
		typed, want sdk.Version
		why         string
	}{
		{"4.5.0", "4.5.0", "an exact version is taken as is"},
		{"4.5", "4.5.0", "a partial version stands for the installed version it extends"},
		{"4", "4.6.1", "the newest installed version wins, as with use"},
		{"4.7", "4.7", "nothing installed extends it, so it is left to be installed"},
		{"4.5.0-rc1", "4.5.0-rc1", "a longer name is not a prefix of the installed one"},
	} {
		got, _, err := resolveExecSDKVersion(manager, execSDKSpec{Name: "alpha", Version: tt.typed})
		if err != nil || got != tt.want {
			t.Errorf("exec alpha@%s resolved to (%q, %v), want %q: %s", tt.typed, got, err, tt.want, tt.why)
		}
	}
}

const execOutputPlugin = `PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}, {version="2.0.0"}} end
function PLUGIN:PreInstall(ctx)
  print("lua-preinstall-print")
  io.write("lua-preinstall-iowrite\n")
  io.stdout:write("lua-preinstall-stdout\n")
  io.stderr:write("lua-preinstall-stderr\n")
  return {version=ctx.version}
end
function PLUGIN:PostInstall(ctx)
  print("lua-postinstall-print")
  io.write("lua-postinstall-iowrite\n")
  io.stdout:write("lua-postinstall-stdout\n")
end
function PLUGIN:EnvKeys(ctx)
  print("lua-envkeys-print")
  return {{key="PATH", value=ctx.path .. "/bin"}}
end
`

func writeExecTestTool(t *testing.T, dir, name string) {
	t.Helper()
	path := filepath.Join(dir, commandFile(name))
	content := "#!/bin/sh\nprintf 'cmd-stdout\\n'\nprintf 'cmd-stderr\\n' >&2\n"
	if runtime.GOOS == "windows" {
		content = "@echo off\r\necho cmd-stdout\r\necho cmd-stderr>&2\r\n"
	}
	must(t, os.WriteFile(path, []byte(content), 0755))
}

func assertExecStreamsSeparated(t *testing.T, res cliResult) {
	t.Helper()
	if got := strings.TrimSpace(res.stdout); got != "cmd-stdout" {
		t.Errorf("exec stdout = %q, want %q (stderr:\n%s)", res.stdout, "cmd-stdout", res.stderr)
	}
	mustNotContain(t, "exec stdout", res.stdout,
		"not found, installing",
		"Preinstalling",
		"success!",
		"lua-preinstall",
		"lua-postinstall",
		"lua-envkeys",
		"cmd-stderr",
	)
	mustContain(t, "exec stderr", res.stderr,
		"SDK alpha@1.0.0 not found, installing...",
		"Preinstalling alpha@1.0.0...",
		"Install ",
		"success!",
		"lua-preinstall-print",
		"lua-preinstall-iowrite",
		"lua-preinstall-stdout",
		"lua-preinstall-stderr",
		"lua-postinstall-print",
		"lua-postinstall-iowrite",
		"lua-postinstall-stdout",
		"lua-envkeys-print",
		"cmd-stderr",
	)
}

func TestExecAutoInstallSeparatesStdoutAndStderr(t *testing.T) {
	t.Run("process", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "alpha", execOutputPlugin)
		writeExecTestTool(t, f.system, "alphatool")

		res := f.runProcess(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "exec auto-install")
		assertExecStreamsSeparated(t, res)
	})

	t.Run("in-process restores streams", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "alpha", execOutputPlugin)
		writeExecTestTool(t, f.system, "alphatool")

		// A command that is not there keeps the run in the test process: a
		// command that starts replaces the test binary on Unix, so nothing
		// after the call would run.
		res := f.runHere(t, "exec", "alpha@1.0.0", "--", "nosuchtool").mustFail(t, "exec of a command that is not there")
		mustContain(t, "exec stderr", res.stderr, "SDK alpha@1.0.0 not found, installing...", "Preinstalling alpha@1.0.0...")
		mustNotContain(t, "exec stdout", res.stdout, "Preinstalling", "lua-preinstall", "success!")

		inst := f.runHere(t, "install", "alpha@2.0.0").mustSucceed(t, "subsequent install")
		mustContain(t, "install stdout after exec", inst.stdout, "Preinstalling alpha@2.0.0...", "success!")
		mustNotContain(t, "install stderr after exec", inst.stderr, "Preinstalling alpha@2.0.0...", "success!")
	})

	t.Run("error restores streams", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "alpha", execOutputPlugin)
		writeExecTestTool(t, f.system, "alphatool")

		f.runHere(t, "exec", "missing@1.0.0", "--", "alphatool").mustFail(t, "exec missing sdk")

		inst := f.runHere(t, "install", "alpha@2.0.0").mustSucceed(t, "install after failed exec")
		mustContain(t, "install stdout after failed exec", inst.stdout, "Preinstalling alpha@2.0.0...", "success!")
		mustNotContain(t, "install stderr after failed exec", inst.stderr, "Preinstalling alpha@2.0.0...", "success!")
	})
}

func writeStubClipboardTool(t *testing.T, binDir, markerPath string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		content := "@echo off\r\necho called>\"" + markerPath + "\"\r\n"
		must(t, os.WriteFile(filepath.Join(binDir, "clip.cmd"), []byte(content), 0755))
		return
	}
	script := "#!/bin/sh\necho called > \"" + markerPath + "\"\n"
	for _, name := range []string{"xclip", "xsel", "pbcopy"} {
		must(t, os.WriteFile(filepath.Join(binDir, name), []byte(script), 0755))
	}
}

func TestExecAutoInstallNeverWritesClipboard(t *testing.T) {
	t.Run("forced TTY cross-platform", func(t *testing.T) {
		origIsTTY := util.IsTTY
		util.IsTTY = func() bool { return true }
		t.Cleanup(func() { util.IsTTY = origIsTTY })

		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "alpha", execOutputPlugin)
		writeExecTestTool(t, f.system, "alphatool")
		marker := filepath.Join(f.root, "clipboard.called")
		writeStubClipboardTool(t, f.system, marker)

		res := f.runHere(t, "exec", "alpha@1.0.0", "--", "nosuchtool").mustFail(t, "exec auto-install under forced TTY")
		mustContain(t, "exec stderr", res.stderr, "SDK alpha@1.0.0 not found, installing...", "Preinstalling alpha@1.0.0...")
		mustNotContain(t, "exec clipboard message", res.output(), "Copied to clipboard")
		if exists(marker) {
			t.Fatalf("exec auto-install invoked clipboard utility unexpectedly (marker %q created)", marker)
		}
	})
}

func runExecSubprocess(t *testing.T, f *cliFixture, stdin string, stderrFile *os.File, args ...string) cliResult {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := f.command(ctx, exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if stderrFile == nil {
		return runCommand(t, cmd)
	}
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = stderrFile
	res := cliResult{}
	if runErr := cmd.Run(); runErr != nil {
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			res.code = exitErr.ExitCode()
		} else {
			t.Fatalf("%v: %v", cmd.Args, runErr)
		}
	}
	res.stdout = stdout.String()
	return res
}

func TestExecAutoInstallStdioCloseRefusalAndFileErrors(t *testing.T) {
	writeIORoundtripTool := func(t *testing.T, dir, name string) {
		t.Helper()
		path := filepath.Join(dir, commandFile(name))
		content := "#!/bin/sh\nIFS= read -r line\nprintf 'read: [%s]\\n' \"$line\"\nprintf 'cmd-stdout\\n'\nprintf 'cmd-stderr\\n' >&2\n"
		if runtime.GOOS == "windows" {
			content = "@echo off\r\nset /p line=\r\necho read: [%line%]\r\necho cmd-stdout\r\necho cmd-stderr>&2\r\n"
		}
		must(t, os.WriteFile(path, []byte(content), 0755))
	}

	for _, tc := range []struct {
		name      string
		closeStmt string
	}{
		{name: "io_stdin_close", closeStmt: `local ok, err = io.stdin:close(); assert(ok == nil and err == "cannot close standard input")`},
		{name: "io_stdout_close", closeStmt: `local ok, err = io.stdout:close(); assert(ok == nil and err == "cannot close standard output")`},
		{name: "io_stderr_close", closeStmt: `local ok, err = io.stderr:close(); assert(ok == nil and err == "cannot close standard error")`},
		{name: "io_close", closeStmt: `local ok, err = io.close(); assert(ok == nil and err == "cannot close standard output")`},
		{name: "io_output_close", closeStmt: `local ok, err = io.output():close(); assert(ok == nil and err == "cannot close standard output")`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			pluginSrc := `PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  ` + tc.closeStmt + `
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`
			f.writePlugin(t, "alpha", pluginSrc)
			writeIORoundtripTool(t, f.system, "iotool")

			res := runExecSubprocess(t, f, "hello\n", nil, "exec", "alpha@1.0.0", "--", "iotool").mustSucceed(t, tc.name)
			mustContain(t, tc.name+" stdout", res.stdout, "read: [hello]", "cmd-stdout")
			mustContain(t, tc.name+" stderr", res.stderr, "cmd-stderr")
			mustNotContain(t, tc.name+" stdout", res.stdout, "cmd-stderr", "Preinstalling")
		})
	}

	t.Run("ordinary closed file error during auto-install matches non-exec output", func(t *testing.T) {
		probeTarget := filepath.Join(t.TempDir(), "probe.txt")
		escaped := strings.ReplaceAll(probeTarget, `\`, `\\`)
		pluginSrc := `PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local f = assert(io.open("` + escaped + `", "w"))
  f:close()
  f:write("x")
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`
		fExec := newCLIFixtureWithoutRegistryGuard(t, false)
		fExec.writePlugin(t, "alpha", pluginSrc)
		writeExecTestTool(t, fExec.system, "alphatool")
		execRes := fExec.runProcess(t, "exec", "alpha@1.0.0", "--", "alphatool").mustFail(t, "exec failing PreInstall")

		fInst := newCLIFixtureWithoutRegistryGuard(t, false)
		fInst.writePlugin(t, "alpha", pluginSrc)
		instRes := fInst.runProcess(t, "install", "alpha@1.0.0").mustFail(t, "install failing PreInstall")

		mustContain(t, "exec stderr closed-file error", execRes.stderr, "bad argument #1 to write", "file is closed")
		if strings.Contains(execRes.stderr, "(anonymous)") {
			t.Fatalf("exec stderr rewrote method name to anonymous:\n%s", execRes.stderr)
		}
		if count := strings.Count(execRes.stderr, "stack traceback:"); count != 1 {
			t.Fatalf("expected 1 stack traceback, got %d:\n%s", count, execRes.stderr)
		}
		if !strings.Contains(instRes.output(), "bad argument #1 to write") {
			t.Fatalf("install output baseline mismatch:\n%s", instRes.output())
		}
	})

	t.Run("write error on failing stderr returns nil msg 1 and hook succeeds", func(t *testing.T) {
		errSinkPath := filepath.Join(t.TempDir(), "ro-sink")
		must(t, os.WriteFile(errSinkPath, nil, 0644))
		errSink, err := os.Open(errSinkPath)
		if err != nil {
			t.Fatal(err)
		}
		defer errSink.Close()

		f := newCLIFixtureWithoutRegistryGuard(t, false)
		pluginSrc := `PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local ok1, msg1, code1 = io.write("a")
  assert(ok1 == nil and type(msg1) == "string" and code1 == 1)
  local ok2, msg2, code2 = io.stderr:write("b")
  assert(ok2 == nil and type(msg2) == "string" and code2 == 1)
  print("ignored-print")
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`
		f.writePlugin(t, "alpha", pluginSrc)
		toolPath := filepath.Join(f.system, commandFile("oktool"))
		toolSrc := "#!/bin/sh\nprintf 'cmd-stdout\\n'\n"
		if runtime.GOOS == "windows" {
			toolSrc = "@echo off\r\necho cmd-stdout\r\n"
		}
		must(t, os.WriteFile(toolPath, []byte(toolSrc), 0755))

		res := runExecSubprocess(t, f, "", errSink, "exec", "alpha@1.0.0", "--", "oktool").mustSucceed(t, "exec with unwritable stderr")
		if got := strings.TrimSpace(res.stdout); got != "cmd-stdout" {
			t.Fatalf("exec stdout = %q, want %q", res.stdout, "cmd-stdout")
		}
	})
}

// A tool typed by its bare name is found in the bin directory of an installed
// SDK, on Windows as well, where the file is alphatool.cmd (#787).
func TestExecFindsABareCommandNameInTheInstalledSDK(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")

	f.runProcess(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "exec with a bare command name")
	f.runHere(t, "exec", "alpha@1.0.0", "--", "nosuchtool").mustFail(t, "exec with a command that is not there")
}

func TestExecSkipsANonExecutableSDKCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable permissions")
	}
	f := newCLIFixture(t, false)
	sdkPath := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.Chmod(filepath.Join(sdkPath, "bin", "alphatool"), 0644))
	writeExecTestTool(t, f.system, "alphatool")

	res := f.runProcess(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "exec skips non-executable SDK file")
	mustContain(t, "system command stdout", res.stdout, "cmd-stdout")
}

// `vfox exec -- cmd` runs with every tool the version files configure, as an
// activated shell would (#1254).
func TestExecWithoutSDKNamesUsesTheConfiguredTools(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "plain", "1.0.0", "plaintool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nplain = \"1.0.0\"\n"), 0644))

	f.runProcess(t, "exec", "--", "alphatool").mustSucceed(t, "exec of the project's first tool")
	f.runProcess(t, "exec", "--", "plaintool").mustSucceed(t, "exec of the project's second tool")
}

// A tool named only by the project's legacy version file is configured too, as
// `vfox env` reads it.
func TestExecWithoutSDKNamesReadsLegacyVersionFiles(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))

	f.runProcess(t, "exec", "--", "alphatool").mustSucceed(t, "exec of a tool named by .tool-versions")
}

// The plugin's own legacy file is read when it is the only source of the tool,
// so replacing loadToolChain with the scope-only loader loses the tool.
func TestExecWithoutSDKNamesReadsAPluginsLegacyFileOnly(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "plain", sharedProbeLegacyPlugin("plain", ".plain-version"))
	writeSharedProbe(t, f, "plain")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("plain true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".plain-version"), []byte("1.0.0\n"), 0644))

	res := f.runProcess(t, "exec", "--", "commonprobe").mustSucceed(t, "exec of a tool named only by a plugin legacy file")
	if got := strings.TrimSpace(res.stdout); got != "plain:plain" {
		t.Errorf("exec stdout = %q, want %q", got, "plain:plain")
	}
}

// A tool named only by the session file is configured as well.
func TestExecWithoutSDKNamesReadsTheSessionFile(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	session := filepath.Join(f.userHome, "tmp", "test-session")
	must(t, os.MkdirAll(session, 0755))
	must(t, os.WriteFile(filepath.Join(session, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))

	f.runProcess(t, "exec", "--", "alphatool").mustSucceed(t, "exec of a tool named by the session file")
}

// A configured tool whose plugin is not added fails the run instead of being
// left out of the environment silently. It runs as a separate process: in this
// one, a run that wrongly went on would replace the test binary with alphatool
// and exit 0, which reads as a pass.
func TestExecWithoutSDKNamesFailsOnAMissingPlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nghost = \"1.0.0\"\n"), 0644))

	res := f.runProcess(t, "exec", "--", "alphatool").mustFail(t, "exec with a configured tool whose plugin is missing")
	mustContain(t, "exec with a configured tool whose plugin is missing", res.stderr, "ghost")
}

// A tool with a blank version configures nothing, as `vfox env` reads the
// chain, so the unnamed form leaves it out rather than failing every other
// tool. A blank entry for a plugin that is not added is left out too.
func TestExecWithoutSDKNamesLeavesBlankEntriesOut(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "plain", "1.0.0", "plaintool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"),
		[]byte("[tools]\nalpha = \"1.0.0\"\nplain = \"\"\nspaced = \"  \"\nvendored = { vendor = \"x\" }\nghost = \"\"\n"), 0644))

	res := f.runProcess(t, "exec", "--", "alphatool").mustSucceed(t, "exec with blank tool entries")
	mustNotContain(t, "exec with blank tool entries", res.stderr, "plain", "spaced", "vendored", "ghost")
}

// Each tool runs the version its highest-priority scope names, as `vfox exec
// <sdk>` picks it: the project's file wins over the global one.
func TestExecWithoutSDKNamesUsesTheScopePrecedence(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphaone")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatwo")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644))

	f.runProcess(t, "exec", "--", "alphatwo").mustSucceed(t, "exec of the project's version")
	f.runHere(t, "exec", "--", "alphaone").mustFail(t, "exec of the global version the project overrides")
}

// sharedProbePlugin provides commonprobe and sets QK_SHARED, so the order
// between two such SDKs decides both the command that runs and the variable's
// value.
func sharedProbePlugin(name string) string {
	return `PLUGIN = {name="` + name + `", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx)
  return {{key="PATH", value=ctx.path .. "/bin"}, {key="QK_SHARED", value="` + name + `"}}
end
`
}

// sharedProbeLegacyPlugin is sharedProbePlugin with a legacy version file it can
// read, so the unnamed form meets a tool that only that file names.
func sharedProbeLegacyPlugin(name, file string) string {
	return sharedProbePlugin(name) + `PLUGIN.legacyFilenames = {"` + file + `"}
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  return {version=(content:gsub("%s+", ""))}
end
`
}

// writeSharedProbe installs commonprobe so that it prints the SDK that owns it
// and the value QK_SHARED arrived with.
func writeSharedProbe(t *testing.T, f *cliFixture, sdk string) {
	t.Helper()
	main := f.installOnDisk(t, sdk, "1.0.0")
	path := filepath.Join(main, "bin", commandFile("commonprobe"))
	content := "#!/bin/sh\nprintf '" + sdk + ":%s\\n' \"$QK_SHARED\"\n"
	if runtime.GOOS == "windows" {
		content = "@echo off\r\necho " + sdk + ":%QK_SHARED%\r\n"
	}
	must(t, os.WriteFile(path, []byte(content), 0755))
}

func writeToolsFile(t *testing.T, path string, tools ...string) {
	t.Helper()
	if len(tools) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("[tools]\n")
	for _, tool := range tools {
		b.WriteString(tool + " = \"1.0.0\"\n")
	}
	must(t, os.WriteFile(path, []byte(b.String()), 0644))
}

// Two SDKs that provide the same command and set the same variable merge the
// way `vfox env` merges them, so the unnamed form and an activated shell pick
// the same tool and the same value (#1254). The expected values are what
// `vfox env -s bash` gives for each configuration.
func TestExecWithoutSDKNamesMatchesTheEnvPrecedence(t *testing.T) {
	cases := []struct {
		name    string
		global  []string
		project []string
		want    string
	}{
		{"the project's tool comes first", []string{"alpha"}, []string{"plain"}, "plain:plain"},
		{"two project tools", nil, []string{"alpha", "plain"}, "alpha:plain"},
		{"two global tools", []string{"alpha", "plain"}, nil, "alpha:plain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.writePlugin(t, "alpha", sharedProbePlugin("alpha"))
			f.writePlugin(t, "plain", sharedProbePlugin("plain"))
			writeSharedProbe(t, f, "alpha")
			writeSharedProbe(t, f, "plain")
			writeToolsFile(t, filepath.Join(f.userHome, ".vfox.toml"), tc.global...)
			writeToolsFile(t, filepath.Join(f.work, ".vfox.toml"), tc.project...)

			res := f.runProcess(t, "exec", "--", "commonprobe").mustSucceed(t, "exec of two configured tools")
			if got := strings.TrimSpace(res.stdout); got != tc.want {
				t.Errorf("exec stdout = %q, want %q", got, tc.want)
			}
		})
	}
}

// Naming the SDKs keeps its leftmost-first precedence: the named order decides
// the command and the variable, not the order the two unnamed forms merge in.
func TestExecNamedSDKsKeepTheirOrder(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", sharedProbePlugin("alpha"))
	f.writePlugin(t, "plain", sharedProbePlugin("plain"))
	writeSharedProbe(t, f, "alpha")
	writeSharedProbe(t, f, "plain")
	writeToolsFile(t, filepath.Join(f.work, ".vfox.toml"), "alpha", "plain")

	res := f.runProcess(t, "exec", "plain", "alpha", "--", "commonprobe").mustSucceed(t, "exec plain alpha")
	if got := strings.TrimSpace(res.stdout); got != "plain:plain" {
		t.Errorf("exec plain alpha stdout = %q, want %q", got, "plain:plain")
	}
	res = f.runProcess(t, "exec", "alpha", "plain", "--", "commonprobe").mustSucceed(t, "exec alpha plain")
	if got := strings.TrimSpace(res.stdout); got != "alpha:alpha" {
		t.Errorf("exec alpha plain stdout = %q, want %q", got, "alpha:alpha")
	}
}

// `vfox env` merges a Project tool marked unlink at the Session scope, and a
// tool whose project version is not installed in the scope that supplies the
// installed one. The unnamed form orders its tools the same way, so an
// activated shell and `vfox exec -- <command>` choose the same tool and the same
// value (#1254).
func TestExecWithoutSDKNamesOrdersToolsLikeEnv(t *testing.T) {
	t.Run("a project tool marked unlink merges at the session scope", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.writePlugin(t, "alpha", sharedProbePlugin("alpha"))
		f.writePlugin(t, "plain", sharedProbePlugin("plain"))
		writeSharedProbe(t, f, "alpha")
		writeSharedProbe(t, f, "plain")
		project := "[tools]\nalpha = \"1.0.0\"\nplain = { version = \"1.0.0\", unlink = true }\n"
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte(project), 0644))

		res := f.runProcess(t, "exec", "--", "commonprobe").mustSucceed(t, "exec with a project tool marked unlink")
		if got := strings.TrimSpace(res.stdout); got != "alpha:alpha" {
			t.Errorf("exec stdout = %q, want %q", got, "alpha:alpha")
		}
	})

	t.Run("an uninstalled project version merges at the scope that has one", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.writePlugin(t, "alpha", sharedProbePlugin("alpha"))
		f.writePlugin(t, "plain", sharedProbeLegacyPlugin("plain", ".plain-version"))
		writeSharedProbe(t, f, "alpha")
		writeSharedProbe(t, f, "plain")
		writeToolsFile(t, filepath.Join(f.work, ".vfox.toml"), "alpha")
		writeToolsFile(t, filepath.Join(f.userHome, ".vfox.toml"), "plain")
		must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("plain true\n"), 0644))
		must(t, os.WriteFile(filepath.Join(f.work, ".plain-version"), []byte("2.0.0\n"), 0644))

		res := f.runProcess(t, "exec", "--", "commonprobe").mustSucceed(t, "exec with a legacy version that is not installed")
		if got := strings.TrimSpace(res.stdout); got != "alpha:alpha" {
			t.Errorf("exec stdout = %q, want %q", got, "alpha:alpha")
		}
	})
}

func TestExecWithoutSDKNamesNeedsAConfiguredTool(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")

	res := f.runHere(t, "exec", "--", "alphatool").mustFail(t, "exec with nothing configured")
	mustContain(t, "exec with nothing configured", res.stderr, "vfox use")
}

// A configured version that is not installed fails the run and installs nothing:
// a CI step that asked for the project's tools must not fall through to another
// version on PATH.
func TestExecWithoutSDKNamesDoesNotInstallAMissingVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nplain = \"1.0.0\"\n"), 0644))

	res := f.runHere(t, "exec", "--", "alphatool").mustFail(t, "exec with a configured version that is not installed")
	mustContain(t, "exec with a configured version that is not installed", res.stderr, "plain@1.0.0")

	entries, err := os.ReadDir(filepath.Join(f.shared, "cache", "plain"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("exec installed %v for plain, want nothing installed", entries)
	}
}

// A script that runs a command through exec sees what it would see without
// vfox: the command's own output and the exit status a shell would give.
func TestExecEndsLikeTheCommand(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")

	type ending struct {
		script string
		code   int
	}
	shell, option := "/bin/sh", "-c"
	endings := []ending{{"exit 0", 0}, {"exit 1", 1}, {"exit 42", 42}}
	if runtime.GOOS == "windows" {
		shell, option = os.Getenv("ComSpec"), "/c"
	} else {
		endings = append(endings, ending{"kill -TERM $$", 143}, ending{"kill -KILL $$", 137})
	}
	for _, e := range endings {
		r := f.run(t, "exec", "alpha@1.0.0", "--", shell, option, e.script)
		if r.code != e.code || r.output() != "" {
			t.Errorf("exec of %q exited with %d and printed %q, want %d and nothing", e.script, r.code, r.output(), e.code)
		}
	}

	r := f.run(t, "exec", "alpha@1.0.0", "--", "nosuchtool").mustFail(t, "exec of a command that is not there")
	mustContain(t, "exec of a command that is not there", r.stderr, "nosuchtool")

	// A file that is found but is not a program never runs, so there is no exit
	// status to pass on: this is an error of vfox.
	bad := filepath.Join(f.root, "bad")
	if runtime.GOOS == "windows" {
		bad += ".exe"
	}
	must(t, os.WriteFile(bad, []byte("garbage"), 0755))
	r = f.run(t, "exec", "alpha@1.0.0", "--", bad).mustFail(t, "exec of a file that is not a program")
	mustContain(t, "exec of a file that is not a program", r.stderr, "exec "+bad)
}
