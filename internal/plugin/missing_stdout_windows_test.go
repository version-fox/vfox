//go:build windows

// Copyright 2026 Han Li and contributors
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

package plugin

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
)

const (
	noStdoutPluginDir = "VFOX_TEST_NO_STDOUT_PLUGIN_DIR"
	noStdoutRedirect  = "VFOX_TEST_NO_STDOUT_REDIRECT"
)

// A process on Windows can start without a usable standard output, for example
// with `>&-` in Git Bash. os.Stdout is nil then. gopher-lua reads it when the
// process starts, so the test needs a process of its own.
func TestPluginWritesWithoutStandardOutput(t *testing.T) {
	if dir := os.Getenv(noStdoutPluginDir); dir != "" {
		loadPluginWithoutStandardOutput(dir)
	}

	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
		assert(io.write("write;"))
		assert(io.stdout:write("stdout;"))
		assert(io.output() == io.stdout)
		assert(io.read() == nil and io.input() == io.stdin)
		io.stderr:write("stderr;")`)
	t.Setenv(noStdoutPluginDir, dir)

	for _, tc := range []struct{ name, redirect, want string }{
		{"redirected", "1", "write;stdout;stderr;"},
		{"not redirected", "", "stderr;"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(noStdoutRedirect, tc.redirect)
			code, stderr := runWithoutStandardOutput(t, "^TestPluginWritesWithoutStandardOutput$")
			if code != 0 || stderr != tc.want {
				t.Errorf("exit code %d, stderr %q, want 0 and %q", code, stderr, tc.want)
			}
		})
	}
}

// loadPluginWithoutStandardOutput runs in the child process. It reports on
// stderr, because the testing package writes to the missing stdout.
func loadPluginWithoutStandardOutput(dir string) {
	fail := func(v any) {
		fmt.Fprintln(os.Stderr, v)
		os.Exit(1)
	}
	if os.Stdin != nil || os.Stdout != nil {
		fail("the process has a standard input or output")
	}
	if os.Getenv(noStdoutRedirect) != "" {
		defer RedirectStdIO(func() io.Writer { return os.Stderr })()
	}
	p, err := CreatePlugin(dir, &env.RuntimeEnvContext{UserConfig: config.DefaultConfig})
	if err != nil {
		fail(err)
	}
	p.Close()
	os.Exit(0)
}

// runWithoutStandardOutput runs one test of this binary in a new process and
// returns its exit code and stderr. It has no stdin either. os/exec cannot do this: it opens the null
// device for a nil Stdout, and os.StartProcess leaves the console's handle.
func runWithoutStandardOutput(t *testing.T, test string) (uint32, string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	must(err)
	commandLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{exe, "-test.run=" + test}))
	must(err)

	path := filepath.Join(t.TempDir(), "stderr")
	stderr, err := os.Create(path)
	must(err)
	defer func() { _ = stderr.Close() }()
	handle := windows.Handle(stderr.Fd())
	must(windows.SetHandleInformation(handle, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT))

	startup := windows.StartupInfo{
		Flags:     windows.STARTF_USESTDHANDLES,
		StdInput:  windows.InvalidHandle,
		StdOutput: windows.InvalidHandle,
		StdErr:    handle,
	}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	var process windows.ProcessInformation
	must(windows.CreateProcess(nil, commandLine, nil, nil, true, 0, nil, nil, &startup, &process))
	defer func() {
		_ = windows.CloseHandle(process.Thread)
		_ = windows.CloseHandle(process.Process)
	}()

	event, err := windows.WaitForSingleObject(process.Process, 60_000)
	must(err)
	if event != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(process.Process, 1)
		t.Fatal("the child process did not end within a minute")
	}
	var code uint32
	must(windows.GetExitCodeProcess(process.Process, &code))
	output, err := os.ReadFile(path)
	must(err)
	return code, string(output)
}
