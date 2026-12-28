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

package process

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// childMode makes this test binary act as the program that the tests run.
const childMode = "VFOX_TEST_PROCESS_CHILD"

func TestMain(m *testing.M) {
	marked := os.Getenv(childMode) != ""
	hasMode := len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") // go test passes only flags
	// A child that lost its arguments or its env must not run the tests again, without end.
	if marked != hasMode {
		os.Exit(99)
	}
	if marked {
		child(os.Args[1], os.Args[2:])
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func child(mode string, args []string) {
	check := func(err error) {
		if err != nil {
			fmt.Fprintln(os.Stderr, mode, err)
			os.Exit(99)
		}
	}
	switch mode {
	case "args":
		check(json.NewEncoder(os.Stdout).Encode(args))
	case "exit":
		code, err := strconv.Atoi(args[0])
		check(err)
		os.Exit(code)
	case "streams":
		fmt.Fprint(os.Stdout, "to-stdout")
		fmt.Fprint(os.Stderr, "to-stderr")
	case "env":
		for _, name := range args {
			value, set := os.LookupEnv(name)
			fmt.Printf("%s=%s,%t\n", name, value, set)
		}
	case "environ": // the entries as they are spelled
		for _, entry := range os.Environ() {
			if strings.HasPrefix(strings.ToUpper(entry), args[0]) {
				fmt.Println(entry)
			}
		}
	case "cwd":
		dir, err := os.Getwd()
		check(err)
		fmt.Print(dir)
	case "stdin":
		data, err := io.ReadAll(os.Stdin)
		check(err)
		fmt.Printf("read %q", data)
	case "late": // what a background process writes after the program has ended
		time.Sleep(700 * time.Millisecond)
		fmt.Print("late")
	case "beacon": // holds a connection for as long as it lives
		conn, err := net.Dial("tcp", args[0])
		check(err)
		_, err = conn.Write([]byte("x"))
		check(err)
		check(conn.SetReadDeadline(time.Now().Add(time.Minute)))
		_, _ = conn.Read(make([]byte, 1)) // until the test closes it
	case "spawn": // spawn exit|stay <mode> <args>: start this binary again in the background
		grandchild := exec.Command(os.Args[0], args[1:]...)
		grandchild.Stdout = os.Stdout
		check(grandchild.Start())
		if args[0] == "stay" {
			_ = grandchild.Wait()
		}
	case "lua": // stands for vfox: runs a script that uses the module
		L := lua.NewState()
		defer L.Close()
		Preload(L, Options{})
		check(L.DoString(args[0]))
	default:
		platformChild(mode, args, check)
	}
}

func newState(t *testing.T, options Options) *lua.LState {
	t.Helper()
	L := lua.NewState()
	t.Cleanup(L.Close)
	Preload(L, options)
	exe, err := os.Executable()
	must(t, err)
	L.SetGlobal("exe", lua.LString(exe))
	must(t, L.DoString(`
		process = require("vfox.process")
		-- child runs the test binary in one of its modes, with more options.
		function child(args, options)
			options = options or {}
			options.program, options.args = options.program or exe, args
			options.env = options.env or {}
			options.env.`+childMode+` = "1"
			return process.run(options)
		end`))
	return L
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func luaString(s string) string { return "[==[" + s + "]==]" }

// beacon waits for the "beacon" mode of the child.
type beacon struct {
	listener net.Listener
	accepted chan net.Conn
	conn     net.Conn
}

func newBeacon(t *testing.T) *beacon {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	b := &beacon{listener: listener, accepted: make(chan net.Conn, 1)}
	go func() {
		defer close(b.accepted)
		// At once: Windows drops the connection of a killed process, and what it sent.
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
			_ = conn.Close()
			return
		}
		b.accepted <- conn
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		if conn := <-b.accepted; conn != nil {
			b.conn = conn
		}
		if b.conn != nil {
			_ = b.conn.Close() // ends the process if it still runs
		}
	})
	return b
}

func (b *beacon) address() string { return b.listener.Addr().String() }

func (b *beacon) wait(t *testing.T) {
	t.Helper()
	select {
	case b.conn = <-b.accepted:
	case <-time.After(20 * time.Second):
	}
	if b.conn == nil {
		t.Fatal("the process did not start")
	}
}

// alive reports whether the process still runs. The system closes the connection
// of a dead one, whatever ended it.
func (b *beacon) alive(t *testing.T, patience time.Duration) bool {
	t.Helper()
	must(t, b.conn.SetReadDeadline(time.Now().Add(patience)))
	_, err := b.conn.Read(make([]byte, 1))
	timeout, ok := err.(net.Error)
	return ok && timeout.Timeout()
}

func TestRunReportsHowTheProgramEnded(t *testing.T) {
	t.Parallel()
	L := newState(t, Options{})
	must(t, L.DoString(`
		local r = assert(child({"exit", "0"}))
		assert(r.ok == true and r.code == 0 and r.signal == nil and r.timed_out == false)
		assert(r.stdout == "" and r.stderr == "")
		r = assert(child({"exit", "7"}, {timeout = 30}))
		assert(r.ok == false and r.code == 7 and r.signal == nil and r.timed_out == false)
	`))
}

func TestRunPassesArgumentsUnchanged(t *testing.T) {
	t.Parallel()
	want := []string{
		"", "with space", `"double" 'single'`, "a;b", "$HOME ${HOME} $(id) `id`", "%PATH%", "line\nbreak",
		`back\slash\`, `C:\dir with space\`, `\"`, "a&b|c>d<e^f", "*?[x]", "--flag=-x", "\u4e2d\u6587",
	}
	L := newState(t, Options{})
	list := L.NewTable()
	list.Append(lua.LString("args"))
	for _, arg := range want {
		list.Append(lua.LString(arg))
	}
	L.SetGlobal("list", list)
	must(t, L.DoString(`local r = assert(child(list)); assert(r.ok, r.stderr); out = r.stdout`))
	var got []string
	must(t, json.Unmarshal([]byte(L.GetGlobal("out").String()), &got))
	if !slices.Equal(got, want) {
		t.Fatalf("arguments = %q, want %q", got, want)
	}
}

func TestRunStreams(t *testing.T) {
	t.Parallel()
	L := newState(t, Options{})
	must(t, L.DoString(`
		local r = child({"streams"})
		assert(r.stdout == "to-stdout" and r.stderr == "to-stderr")
		r = child({"streams"}, {stderr = "stdout"})
		assert(r.stdout == "to-stdoutto-stderr" and r.stderr == nil)
		r = child({"streams"}, {stdout = "discard"})
		assert(r.stdout == nil and r.stderr == "to-stderr")
		r = child({"streams"}, {stdout = "discard", stderr = "stdout"})
		assert(r.stdout == nil and r.stderr == nil)
		r = child({"stdin"})
		assert(r.stdout == 'read ""', r.stdout)
	`))
}

// inherit means the streams of vfox at the time of the call, which some commands
// have swapped by then.
func TestRunInheritsTheStreamsOfVfox(t *testing.T) {
	L := newState(t, Options{})
	dir := t.TempDir()
	open := func(name, content string) *os.File {
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, []byte(content), 0644))
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		must(t, err)
		return file
	}
	stdin, stdout, stderr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = open("in", "typed"), open("out", ""), open("err", "")
	err := L.DoString(`
		local r = child({"streams"}, {stdout = "inherit", stderr = "inherit"})
		assert(r.ok and r.stdout == nil and r.stderr == nil)
		local r = child({"stdin"}, {stdin = "inherit"})
		assert(r.stdout == 'read "typed"', r.stdout)`)
	for _, file := range []*os.File{os.Stdin, os.Stdout, os.Stderr} {
		_ = file.Close()
	}
	os.Stdin, os.Stdout, os.Stderr = stdin, stdout, stderr
	must(t, err)
	for name, want := range map[string]string{"out": "to-stdout", "err": "to-stderr"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s = (%q, %v), want %q", name, got, err, want)
		}
	}
}

func TestRunCwd(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	dir := filepath.Join(parent, "work")
	must(t, os.Mkdir(dir, 0755))
	must(t, os.WriteFile(filepath.Join(parent, "file"), nil, 0644))
	exe, err := os.Executable()
	must(t, err)
	name := "tool"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	data, err := os.ReadFile(exe)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, name), data, 0755))
	t.Chdir(parent)
	L := newState(t, Options{})
	L.SetGlobal("dir", lua.LString(dir))
	must(t, L.DoString(`
		for _, cwd in ipairs({dir, "work", "./work"}) do
			local r = assert(child({"cwd"}, {cwd = cwd}))
			assert(r.stdout == dir, r.stdout)
			-- a program with a separator is relative to cwd
			r = assert(child({"cwd"}, {cwd = cwd, program = "./tool"}))
			assert(r.stdout == dir, r.stdout)
		end
		local r, err = child({"cwd"}, {program = "./tool"})
		assert(r == nil and type(err) == "string")
		for _, cwd in ipairs({"missing", "file"}) do
			local r, err = child({"cwd"}, {cwd = cwd})
			assert(r == nil and err:find("^cwd: ") and err:find(cwd, 1, true), err)
		end
	`))
}

func TestRunEnvironment(t *testing.T) {
	t.Setenv("VFOX_TEST_KEPT", "kept")
	t.Setenv("VFOX_TEST_CHANGED", "old")
	t.Setenv("VFOX_TEST_REMOVED", "old")
	L := newState(t, Options{})
	must(t, L.DoString(`
		local r = child({"env", "VFOX_TEST_KEPT", "VFOX_TEST_CHANGED", "VFOX_TEST_REMOVED", "VFOX_TEST_EMPTY"},
			{env = {VFOX_TEST_CHANGED = "new=1", VFOX_TEST_REMOVED = false, VFOX_TEST_EMPTY = ""}})
		assert(r.stdout == "VFOX_TEST_KEPT=kept,true\nVFOX_TEST_CHANGED=new=1,true\n" ..
			"VFOX_TEST_REMOVED=,false\nVFOX_TEST_EMPTY=,true\n", r.stdout)
	`))
	if os.Getenv("VFOX_TEST_REMOVED") != "old" {
		t.Error("run changed the environment of vfox")
	}
}

// installTool puts this test binary on a directory of its own, under a name.
func installTool(t *testing.T, name string) (dir, path string) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	data, err := os.ReadFile(exe)
	must(t, err)
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dir = t.TempDir()
	path = filepath.Join(dir, name)
	must(t, os.WriteFile(path, data, 0755))
	return dir, path
}

// run searches the PATH it passes on, and which that of vfox.
func TestLookupUsesThePathOfTheEnvironment(t *testing.T) {
	ownDir, ownPath := installTool(t, "alphatool")
	envDir, _ := installTool(t, "betatool")
	t.Setenv("PATH", ownDir)
	L := newState(t, Options{})
	L.SetGlobal("own", lua.LString(ownPath))
	L.SetGlobal("env_dir", lua.LString(envDir))
	must(t, L.DoString(`
		-- On Windows the extension is spelled as in PATHEXT.
		assert(process.which("alphatool"):lower() == own:lower(), process.which("alphatool"))
		assert(process.which(own) == own)
		assert(select("#", process.which("betatool")) == 1 and process.which("betatool") == nil)

		assert(child({"exit", "0"}, {program = "alphatool"}).ok)
		local r = assert(child({"exit", "0"}, {program = "betatool", env = {PATH = env_dir}}))
		assert(r.ok)
		for _, path in ipairs({env_dir, false}) do
			local r, err = child({"exit", "0"}, {program = "alphatool", env = {PATH = path}})
			assert(r == nil and err:find("alphatool", 1, true) and err:find("not found", 1, true), err)
		end
	`))
}

func TestWhichReturnsAnAbsolutePathForARelativeEntry(t *testing.T) {
	dir, path := installTool(t, "alphatool")
	t.Chdir(filepath.Dir(dir))
	t.Setenv("PATH", filepath.Base(dir))
	L := newState(t, Options{})
	must(t, L.DoString(`found = process.which("alphatool")`))
	got := L.GetGlobal("found").String()
	gotInfo, err := os.Stat(got)
	must(t, err)
	wantInfo, err := os.Stat(path)
	must(t, err)
	if !filepath.IsAbs(got) || !os.SameFile(gotInfo, wantInfo) {
		t.Errorf("which = %q, want the absolute path of %q", got, path)
	}
}

func TestRunRaisesForWrongOptions(t *testing.T) {
	t.Parallel()
	L := newState(t, Options{})
	for _, tc := range []struct{ options, want string }{
		{`"git"`, "table expected"},
		{`{}`, "program must be a string, got nil"},
		{`{program=1}`, "program must be a string, got number"},
		{`{program=""}`, "program must not be empty"},
		{`{program="a\000b"}`, "program must not contain a NUL byte"},
		{`{program="vfox-no-such-tool", args="x"}`, "args must be a table"},
		{`{program="vfox-no-such-tool", args={"a", 1}}`, "args[2] must be a string, got number"},
		{`{program="vfox-no-such-tool", args={"a", nil, "b"}}`, "args[2] is nil"},
		{`{program="vfox-no-such-tool", args={a="b"}}`, "args[1] is nil"},
		{`{program="vfox-no-such-tool", args={"a\000b"}}`, "args[1] must not contain a NUL byte"},
		{`{program="vfox-no-such-tool", cwd=true}`, "cwd must be a string"},
		{`{program="vfox-no-such-tool", cwd=""}`, "cwd must not be empty"},
		{`{program="vfox-no-such-tool", cwd="a\000"}`, "cwd must not contain a NUL byte"},
		{`{program="vfox-no-such-tool", env="A=1"}`, "env must be a table"},
		{`{program="vfox-no-such-tool", env={"A=1"}}`, "a name in env must be a string"},
		{`{program="vfox-no-such-tool", env={A=1}}`, "env.A must be a string, got number"},
		{`{program="vfox-no-such-tool", env={A=true}}`, "env.A must be a string or false"},
		{`{program="vfox-no-such-tool", env={A="\000"}}`, "env.A must not contain a NUL byte"},
		{`{program="vfox-no-such-tool", env={["A=B"]="1"}}`, "must not contain ="},
		{`{program="vfox-no-such-tool", stdin="capture"}`, `stdin must be "inherit"`},
		{`{program="vfox-no-such-tool", stdout="stdout"}`, `stdout must be one of "capture", "inherit", "discard"`},
		{`{program="vfox-no-such-tool", stderr=false}`, `stderr must be one of "capture", "inherit", "discard", "stdout"`},
		{`{program="vfox-no-such-tool", timeout="5"}`, "timeout must be a number"},
		{`{program="vfox-no-such-tool", timeout=0}`, "timeout must be greater than 0"},
		{`{program="vfox-no-such-tool", timeout=-1}`, "timeout must be greater than 0"},
		{`{program="vfox-no-such-tool", timeout=0/0}`, "timeout must be greater than 0"},
		{`{program="vfox-no-such-tool", timeout=math.huge}`, "timeout is too large"},
		{`{program="vfox-no-such-tool", timout=5}`, "unknown option timout"},
	} {
		err := L.DoString(`process.run(` + tc.options + `)`)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("run(%s) = %v, want an error with %q", tc.options, err, tc.want)
		}
	}
	for _, name := range []string{`nil`, `1`, `""`, `"a\000"`} {
		if err := L.DoString(`process.which(` + name + `)`); err == nil {
			t.Errorf("which(%s) raised no error", name)
		}
	}
}

func TestRunReturnsAnErrorForAProgramItCannotStart(t *testing.T) {
	notAProgram := filepath.Join(t.TempDir(), "data.exe")
	must(t, os.WriteFile(notAProgram, []byte("data"), 0644))
	L := newState(t, Options{})
	L.SetGlobal("data", lua.LString(notAProgram))
	must(t, L.DoString(`
		for _, timeout in ipairs({false, 30}) do
			for _, program in ipairs({"vfox-no-such-tool", "./vfox-no-such-tool", data}) do
				local r, err = process.run({program = program, timeout = timeout or nil})
				assert(r == nil and type(err) == "string" and err ~= "", program)
			end
		end`))
}

func TestRunTimeoutKillsTheTree(t *testing.T) {
	t.Parallel()
	for _, parent := range []string{"stay", "exit"} {
		t.Run("parent="+parent, func(t *testing.T) {
			t.Parallel()
			b := newBeacon(t)
			L := newState(t, Options{})
			start := time.Now()
			// The grandchild has the captured stdout open, so run waits for it
			// even when its parent is gone.
			must(t, L.DoString(`r = assert(child({"spawn", "`+parent+`", "beacon", "`+b.address()+`"}, {timeout = 3}))`))
			elapsed := time.Since(start)
			b.wait(t)
			if b.alive(t, 10*time.Second) {
				t.Error("the grandchild outlived the timeout")
			}
			if elapsed < 3*time.Second || elapsed > 3*time.Second+killGrace {
				t.Errorf("run returned after %s", elapsed)
			}
			must(t, L.DoString(`assert(r.timed_out == true and r.ok == false)`))
			switch {
			case parent == "exit": // it had ended by itself
				must(t, L.DoString(`assert(r.code == 0 and r.signal == nil)`))
			case runtime.GOOS == "windows":
				must(t, L.DoString(`assert(r.code == nil and r.signal == nil)`))
			default:
				must(t, L.DoString(`assert(r.code == nil and r.signal == "SIGKILL")`))
			}
		})
	}
}

// What the program leaves running goes on when the program ends in time: a build
// daemon, for example.
func TestRunLeavesABackgroundProcessAlone(t *testing.T) {
	t.Parallel()
	b := newBeacon(t)
	L := newState(t, Options{})
	must(t, L.DoString(`
		local r = child({"spawn", "exit", "beacon", "`+b.address()+`"}, {stdout = "discard", timeout = 30})
		assert(r.ok and not r.timed_out)`))
	b.wait(t)
	if !b.alive(t, 500*time.Millisecond) {
		t.Error("the background process was killed with the program")
	}
}

// The output of a process that the program left behind counts until the timeout.
// With exec.Cmd.WaitDelay it would be cut off that long after the program ended.
func TestRunCapturesWhatABackgroundProcessWritesLate(t *testing.T) {
	t.Parallel()
	L := newState(t, Options{})
	must(t, L.DoString(`
		for _, timeout in ipairs({false, 30}) do
			local r = child({"spawn", "exit", "late"}, {timeout = timeout or nil})
			assert(r.ok and r.stdout == "late", r.stdout)
		end`))
}

// The deadline of `vfox plugin run` and `vfox plugin test` ends the program too.
func TestRunStopsWithTheContext(t *testing.T) {
	t.Parallel()
	for _, option := range []string{"", ", {timeout = 60}"} {
		b := newBeacon(t)
		L := newState(t, Options{})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		L.SetContext(ctx)
		failed := make(chan error, 1)
		go func() { failed <- L.DoString(`child({"beacon", "` + b.address() + `"}` + option + `)`) }()
		b.wait(t)
		cancel()
		select {
		case err := <-failed:
			if err == nil || !strings.Contains(err.Error(), "context canceled") {
				t.Errorf("run%s = %v, want the error of the context", option, err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("run did not return")
		}
		if b.alive(t, 10*time.Second) {
			t.Error("the program outlived the context")
		}
	}
}

func TestMergeEnv(t *testing.T) {
	value := "new"
	got := mergeEnv([]string{"A=1", "=C:=C:\\dir", "B=2", "A=3"}, map[string]*string{"A": &value, "B": nil})
	if want := []string{"=C:=C:\\dir", "A=new"}; !slices.Equal(got, want) {
		t.Errorf("mergeEnv = %q, want %q", got, want)
	}
}

// startVfox runs a script with the module in a process of its own.
func startVfox(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	vfox := exec.Command(exe, "lua", script)
	vfox.Env = append(os.Environ(), childMode+"=1")
	vfox.Stderr = os.Stderr
	must(t, vfox.Start())
	t.Cleanup(func() {
		if vfox.ProcessState == nil {
			_ = vfox.Process.Kill()
			_ = vfox.Wait()
		}
	})
	return vfox
}

// spawnScript runs a program that starts a beacon and waits for it.
func spawnScript(t *testing.T, b *beacon, options string) string {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	return `require("vfox.process").run({program = ` + luaString(exe) +
		`, args = {"spawn", "stay", "beacon", "` + b.address() + `"}` + options + `})`
}
