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

package luai

import (
	"strings"
	"sync"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

// maxProtectedCalls is how deep pcall and xpcall may nest, the limit Lua 5.1 has
// for C calls. Each level has a call stack of its own, so the limit gopher-lua
// has for one stack does not end a function that calls itself through pcall.
const maxProtectedCalls = 200

// isolateProtectedCalls makes pcall and xpcall run their function on a call
// stack of its own, in the same VM. gopher-lua closes the open upvalues of the
// whole stack when an error is raised, also of the functions below the pcall
// that go on running, and so disconnects them from the closures they created:
// https://github.com/yuin/gopher-lua/issues/448.
func isolateProtectedCalls(L *lua.LState) {
	depth := 0
	for name, functions := range map[string]int{"pcall": 0, "xpcall": 2} {
		original := L.GetGlobal(name)
		L.SetGlobal(name, L.NewFunction(func(L *lua.LState) int {
			// Report a wrong argument here, with the position of the caller.
			L.CheckAny(1)
			for i := 1; i <= functions; i++ {
				L.CheckFunction(i)
			}
			if depth >= maxProtectedCalls {
				L.RaiseError("stack overflow")
			}
			depth++
			defer func() { depth-- }()
			return callOnNewStack(L, original)
		}))
	}
}

// callerScript is the function at the bottom of a new stack, see callerFrame.
// The first result keeps this from being a tail call, which would drop the frame.
const callerScript = "local call = ... return true, call(select(2, ...))"

// Only the compiled code is shared. callerFrame copies it for each call.
var compileCaller = sync.OnceValues(func() (*lua.FunctionProto, error) {
	chunk, err := parse.Parse(strings.NewReader(callerScript), "<pcall>")
	if err != nil {
		return nil, err
	}
	return lua.Compile(chunk, "<pcall>")
})

// callOnNewStack calls fn with the arguments of the running Go function on a
// new Lua thread, and returns its results as those of the Go function.
func callOnNewStack(L *lua.LState, fn lua.LValue) int {
	caller, err := callerFrame(L)
	if err != nil {
		L.RaiseError("%s", err)
	}
	thread, cancel := L.NewThread()
	if cancel != nil {
		defer cancel()
	}

	// The new thread is no coroutine: coroutine.running must not show it, and
	// a coroutine that was resumed on it leaves it as the current thread.
	mainThread, currentThread := L.G.MainThread, L.G.CurrentThread
	if mainThread == L {
		L.G.MainThread = thread
	}
	defer func() { L.G.MainThread, L.G.CurrentThread = mainThread, currentThread }()

	args := L.GetTop()
	thread.Push(caller)
	thread.Push(fn)
	L.XMoveTo(thread, args)
	thread.Call(args+1, lua.MultRet)
	results := thread.GetTop() - 1
	thread.XMoveTo(L, results)
	return results
}

// callerFrame returns a Lua function that calls its first argument with the
// others and reports the source and line of the running Lua code as its own, so
// that an error raised by a Go function, as in pcall(error, "x"), still names
// the line of the pcall.
func callerFrame(L *lua.LState) (*lua.LFunction, error) {
	compiled, err := compileCaller()
	if err != nil {
		return nil, err
	}
	proto := *compiled
	for level := 1; ; level++ {
		frame, ok := L.GetStack(level)
		if !ok {
			break
		}
		if _, err := L.GetInfo("Sl", frame, lua.LNil); err != nil {
			return nil, err
		}
		if frame.CurrentLine < 0 {
			continue // a Go function
		}
		proto.SourceName = frame.Source
		proto.DbgSourcePositions = make([]int, len(compiled.DbgSourcePositions))
		for i := range proto.DbgSourcePositions {
			proto.DbgSourcePositions[i] = frame.CurrentLine
		}
		break
	}
	return L.NewFunctionFromProto(&proto), nil
}
