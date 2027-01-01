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

// Package process is the Lua module vfox.process: it runs a program from a list
// of arguments, without a shell.
package process

import (
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/shared/util"
)

// Options differ only for the plugin development commands.
type Options struct {
	// Output receives what a child with inherited streams writes. Nil stands for
	// the streams of vfox itself.
	Output io.Writer
	// RunDisabled makes run raise an error, as in `vfox plugin test`.
	RunDisabled bool
}

// The values of the stdout and stderr options.
const (
	streamCapture = "capture"
	streamInherit = "inherit"
	streamDiscard = "discard"
	streamStdout  = "stdout" // stderr only: where stdout goes
)

type command struct {
	program        string
	args           []string
	cwd            string
	env            map[string]*string // nil removes the variable
	stdinInherit   bool
	stdout, stderr string
	timeout        time.Duration // 0 means none
}

// Preload registers the module.
func Preload(L *lua.LState, options Options) {
	L.PreloadModule("vfox.process", func(L *lua.LState) int {
		runFunction := options.run
		if options.RunDisabled {
			runFunction = func(L *lua.LState) int {
				L.RaiseError("process.run is disabled in plugin tests; replace it with a Lua stub or use disposable CI")
				return 0
			}
		}
		L.Push(L.SetFuncs(L.NewTable(), map[string]lua.LGFunction{
			"run":   runFunction,
			"which": which,
		}))
		return 1
	})
}

// run returns a result table for a program that ran, however it ended, and nil
// and a message for one that could not be started. It raises an error for a wrong
// option, and when vfox itself has to stop.
func (o Options) run(L *lua.LState) int {
	cmd := parseCommand(L, L.CheckTable(1))
	r, err := cmd.run(L.Context(), o.Output)
	if err != nil {
		if stop, ok := err.(*stopError); ok {
			L.RaiseError("process.run: %s", stop.err)
		}
		L.Push(lua.LNil)
		L.Push(lua.LString(err.Error()))
		return 2
	}

	table := L.NewTable()
	table.RawSetString("ok", lua.LBool(r.code != nil && *r.code == 0 && !r.timedOut))
	table.RawSetString("timed_out", lua.LBool(r.timedOut))
	if r.code != nil {
		table.RawSetString("code", lua.LNumber(*r.code))
	}
	if r.signal != "" {
		table.RawSetString("signal", lua.LString(r.signal))
	}
	if cmd.stdout == streamCapture {
		table.RawSetString("stdout", lua.LString(r.stdout))
	}
	if cmd.stderr == streamCapture {
		table.RawSetString("stderr", lua.LString(r.stderr))
	}
	L.Push(table)
	return 1
}

// which returns the absolute path of the program that run starts for a name, or nil.
func which(L *lua.LState) int {
	name := checkString(L, "process.which: name", L.Get(1), false)
	found, err := findProgram(name, "", os.Getenv("PATH"), os.Getenv("PATHEXT"))
	if err != nil {
		L.Push(lua.LNil)
		return 1
	}
	L.Push(lua.LString(found))
	return 1
}

// checkString raises an error unless value is a string without a NUL byte, which
// no operating system can pass on. A number is refused too: tostring says how it
// is to be written.
func checkString(L *lua.LState, what string, value lua.LValue, allowEmpty bool) string {
	text, ok := value.(lua.LString)
	switch {
	case !ok:
		L.RaiseError("%s must be a string, got %s", what, value.Type())
	case text == "" && !allowEmpty:
		L.RaiseError("%s must not be empty", what)
	case strings.ContainsRune(string(text), 0):
		L.RaiseError("%s must not contain a NUL byte", what)
	}
	return string(text)
}

func parseCommand(L *lua.LState, options *lua.LTable) *command {
	cmd := &command{stdout: streamCapture, stderr: streamCapture}
	// Lua leaves out a key whose value is nil, so a missing program is found here.
	cmd.program = checkString(L, "process.run: program", options.RawGetString("program"), false)
	options.ForEach(func(key, value lua.LValue) {
		what := "process.run: " + key.String()
		switch key.String() {
		case "program":
		case "args":
			cmd.args = parseArgs(L, value)
		case "cwd":
			cmd.cwd = checkString(L, what, value, false)
		case "env":
			cmd.env = parseEnv(L, value)
		case "stdin":
			if value != lua.LString(streamInherit) {
				L.RaiseError(`%s must be "inherit" or left out`, what)
			}
			cmd.stdinInherit = true
		case "stdout":
			cmd.stdout = checkStream(L, what, value, streamCapture, streamInherit, streamDiscard)
		case "stderr":
			cmd.stderr = checkStream(L, what, value, streamCapture, streamInherit, streamDiscard, streamStdout)
		case "timeout":
			cmd.timeout = parseTimeout(L, value)
		default:
			L.RaiseError("process.run: unknown option %s", key)
		}
	})
	return cmd
}

func parseArgs(L *lua.LState, value lua.LValue) []string {
	list, ok := value.(*lua.LTable)
	if !ok {
		L.RaiseError("process.run: args must be a table, got %s", value.Type())
	}
	size := 0
	list.ForEach(func(lua.LValue, lua.LValue) { size++ })
	args := make([]string, size)
	for i := range args {
		item := list.RawGetInt(i + 1)
		if item == lua.LNil {
			// A key that is not a position, or a nil before the last argument.
			L.RaiseError("process.run: args must be a list without gaps: args[%d] is nil", i+1)
		}
		args[i] = checkString(L, "process.run: args["+lua.LNumber(i+1).String()+"]", item, true)
	}
	return args
}

func parseEnv(L *lua.LState, value lua.LValue) map[string]*string {
	table, ok := value.(*lua.LTable)
	if !ok {
		L.RaiseError("process.run: env must be a table, got %s", value.Type())
	}
	env := make(map[string]*string)
	seen := make(map[string]bool)
	table.ForEach(func(key, value lua.LValue) {
		name := checkString(L, "process.run: a name in env", key, false)
		if strings.Contains(name, "=") {
			L.RaiseError("process.run: the name %q in env must not contain =", name)
		}
		if seen[envKey(name)] {
			L.RaiseError("process.run: env names the variable %s twice", envKey(name))
		}
		seen[envKey(name)] = true
		if value == lua.LFalse {
			env[name] = nil
			return
		}
		if value == lua.LTrue {
			L.RaiseError("process.run: env.%s must be a string or false", name)
		}
		text := checkString(L, "process.run: env."+name, value, true)
		env[name] = &text
	})
	return env
}

func checkStream(L *lua.LState, what string, value lua.LValue, allowed ...string) string {
	for _, name := range allowed {
		if value == lua.LString(name) {
			return name
		}
	}
	L.RaiseError(`%s must be one of "%s"`, what, strings.Join(allowed, `", "`))
	return ""
}

func parseTimeout(L *lua.LState, value lua.LValue) time.Duration {
	seconds, ok := value.(lua.LNumber)
	if !ok {
		L.RaiseError("process.run: timeout must be a number of seconds, got %s", value.Type())
	}
	nanoseconds := float64(seconds) * float64(time.Second)
	switch {
	case math.IsNaN(nanoseconds) || nanoseconds < 1:
		L.RaiseError("process.run: timeout must be greater than 0")
	case nanoseconds >= math.MaxInt64: // also infinity
		L.RaiseError("process.run: timeout is too large")
	}
	return time.Duration(nanoseconds)
}

// envKey is the name under which two spellings of a variable are the same one:
// Windows ignores the case.
func envKey(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name)
	}
	return name
}

func hasSeparator(path string) bool {
	return strings.Contains(path, "/") || runtime.GOOS == "windows" && strings.Contains(path, `\`)
}

// findProgram finds program as `vfox exec` does, but only on the PATH it is
// given, and returns an absolute path. A program with a path separator is taken
// from dir, which is absolute, or empty for the working directory of vfox.
func findProgram(program, dir, path, pathExt string) (string, error) {
	if hasSeparator(program) {
		absolute, err := absoluteIn(dir, program)
		if err != nil {
			return "", err
		}
		program = absolute
	}
	found, err := util.LookPathInEnv(program, path, pathExt)
	if err != nil {
		return "", err
	}
	return absoluteIn("", found)
}

// absoluteIn makes path absolute. On Unix it is not cleaned, because a ".." after
// a symlink is for the system to resolve; Windows cleans every path itself.
func absoluteIn(dir, path string) (string, error) {
	path = filepath.FromSlash(path)
	if filepath.IsAbs(path) {
		return path, nil
	}
	if filepath.VolumeName(path) != "" { // C:name, relative to the directory of drive C
		return filepath.Abs(path)
	}
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = wd
	}
	if runtime.GOOS != "windows" {
		return strings.TrimSuffix(dir, "/") + "/" + path, nil
	}
	if os.IsPathSeparator(path[0]) { // \name, relative to the drive
		return filepath.VolumeName(dir) + path, nil
	}
	return filepath.Join(dir, path), nil
}
