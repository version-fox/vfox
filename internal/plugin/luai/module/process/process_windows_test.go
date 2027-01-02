//go:build windows

// Copyright 2027 Han Li and contributors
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

package process

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
	"golang.org/x/sys/windows"
)

func platformChild(mode string, args []string, check func(error)) {
	switch mode {
	case "leak-stdout": // leak-stdout <pid> <file>: gives stdout to a process outside the job
		pid, err := strconv.ParseUint(args[0], 10, 32)
		check(err)
		target, err := windows.OpenProcess(windows.PROCESS_DUP_HANDLE, false, uint32(pid))
		check(err)
		var copied windows.Handle
		check(windows.DuplicateHandle(windows.CurrentProcess(), windows.Handle(os.Stdout.Fd()), target, &copied, 0, false, windows.DUPLICATE_SAME_ACCESS))
		check(os.WriteFile(args[1], []byte(strconv.FormatUint(uint64(copied), 10)), 0600))
		_, err = os.Stdout.WriteString("started")
		check(err)
		time.Sleep(time.Minute)
	default:
		check(errors.New("unknown mode"))
	}
}

func TestRunReturnsAtTheTimeoutWhenAnotherProcessHoldsThePipe(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "handle")
	L := newState(t, Options{})
	L.SetGlobal("pid", lua.LString(strconv.Itoa(os.Getpid())))
	L.SetGlobal("file", lua.LString(file))
	start := time.Now()
	must(t, L.DoString(`
		local r = child({"leak-stdout", pid, file}, {timeout = 4})
		assert(r.timed_out and r.code == nil and r.stdout == "started", r.stderr)`))
	if elapsed := time.Since(start); elapsed < 4*time.Second+killGrace || elapsed > 4*time.Second+2*killGrace {
		t.Errorf("run returned after %s", elapsed)
	}
	data, err := os.ReadFile(file)
	must(t, err)
	handle, err := strconv.ParseUint(string(data), 10, 64)
	must(t, err)
	must(t, windows.CloseHandle(windows.Handle(handle)))
}

func TestJobEndsWithVfox(t *testing.T) {
	t.Parallel()
	b := newBeacon(t)
	vfox := startVfox(t, spawnScript(t, b, ", timeout = 60"))
	b.wait(t)
	must(t, vfox.Process.Kill())
	_ = vfox.Wait()
	if b.alive(t, 10*time.Second) {
		t.Error("the program outlived vfox")
	}
}

func TestRunBatchFile(t *testing.T) {
	exe, err := os.Executable()
	must(t, err)
	dir := filepath.Join(t.TempDir(), "R&D with space")
	must(t, os.Mkdir(dir, 0755))
	for _, ext := range []string{".cmd", ".bat"} {
		must(t, os.WriteFile(filepath.Join(dir, "tool"+ext), []byte("@\""+exe+"\" args %*\r\n"), 0755))
	}
	t.Setenv("PATH", dir)
	want := []string{"with space", "a&b", "a;b", "$HOME", "x|y", "", `c:\dir\`}
	L := newState(t, Options{})
	list := L.NewTable()
	for _, arg := range want {
		list.Append(lua.LString(arg))
	}
	L.SetGlobal("list", list)
	L.SetGlobal("dir", lua.LString(dir))
	for _, program := range []string{`program = "tool.cmd"`, `program = "tool.bat", timeout = 30`, `program = "./tool.cmd", cwd = dir`} {
		must(t, L.DoString(`local r = assert(child(list, {`+program+`})); assert(r.ok, r.stderr); out = r.stdout`))
		var got []string
		must(t, json.Unmarshal([]byte(L.GetGlobal("out").String()), &got))
		if !slices.Equal(got, want) {
			t.Errorf("%s: arguments = %q, want %q", program, got, want)
		}
	}
	// The rule of vfox exec, with the argument in the message.
	must(t, L.DoString(`
		for _, name in ipairs({"tool", "tool.cmd", "tool.bat"}) do
			for _, bad in ipairs({"%", "!", '"', "\r", "\n"}) do
				local r, err = child({"fine", "bad" .. bad .. "arg"}, {program = name})
				assert(r == nil and err:find("refusing", 1, true), err)
				assert(err:find('argument "bad', 1, true) and err:find('arg"', 1, true), err)
			end
		end`))
}

// msiexec reads its command line itself. When it cannot, it shows its usage in a
// window, even with /qn, and waits. When it can, it finds that there is no such
// package: this test installs nothing.
func TestRunGivesMsiexecAPathWithSpaces(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "with space")
	must(t, os.Mkdir(dir, 0755))
	L := newState(t, Options{})
	L.SetGlobal("dir", lua.LString(dir))
	must(t, L.DoString(`
		for _, target in ipairs({"plain", dir, dir .. "\\", 'say "hi" now', ""}) do
			local r = assert(process.run({
				program = "msiexec",
				args = {"/a", dir .. "\\missing.msi", "/qn", "TARGETDIR=" .. target},
				timeout = 20,
			}))
			assert(not r.timed_out, "msiexec did not understand TARGETDIR=" .. target)
			assert(r.code == 1619, "TARGETDIR=" .. target .. ": status " .. tostring(r.code)) -- ERROR_INSTALL_PACKAGE_OPEN_FAILED
		end`))
}

func TestEnvironmentNamesIgnoreCaseOnWindows(t *testing.T) {
	t.Setenv("Vfox_Test_Mixed", "old")
	dir, _ := installTool(t, "alphatool")
	L := newState(t, Options{})
	L.SetGlobal("dir", lua.LString(dir))
	must(t, L.DoString(`
		local r = child({"env", "VFOX_TEST_MIXED"}, {env = {VFOX_TEST_MIXED = "new"}})
		assert(r.stdout == "VFOX_TEST_MIXED=new,true\n", r.stdout)
		r = child({"env", "VFOX_TEST_MIXED"}, {env = {vfox_test_mixed = false}})
		assert(r.stdout == "VFOX_TEST_MIXED=,false\n", r.stdout)
		r = child({"environ", "VFOX_TEST_MIXED"}, {env = {vfox_Test_miXed = "new"}})
		assert(r.stdout == "vfox_Test_miXed=new\n", r.stdout)
		assert(child({"exit", "0"}, {program = "alphatool", env = {Path = dir}}).ok)
		local ok, err = pcall(child, {}, {env = {Path = dir, PATH = dir}})
		assert(not ok and err:find("PATH twice", 1, true), err)`))
}
