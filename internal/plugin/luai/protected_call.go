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
	"fmt"
	"strings"
	"sync"

	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

// maxProtectedCalls is how deep pcall and xpcall may nest, the limit Lua 5.1 has
// for C calls. Each level has a call stack of its own, so the limit gopher-lua
// has for one stack does not end a function that calls itself through pcall.
const maxProtectedCalls = 200

// protectedCalls runs the functions of pcall and xpcall on call stacks of their own.
type protectedCalls struct {
	// owners maps the thread of each running call to the coroutine that made
	// the call, or to the main thread. Lua code must not see these threads.
	owners map[*lua.LState]*lua.LState
}

// isolateProtectedCalls makes pcall and xpcall run their function on a call
// stack of its own, in the same VM. gopher-lua closes the open upvalues of the
// whole stack when an error is raised, also of the functions below the pcall
// that go on running, and so disconnects them from the closures they created:
// https://github.com/yuin/gopher-lua/issues/448.
func isolateProtectedCalls(L *lua.LState) {
	calls := &protectedCalls{owners: map[*lua.LState]*lua.LState{}}
	L.SetGlobal("pcall", L.NewFunction(calls.pcall))
	L.SetGlobal("xpcall", L.NewFunction(calls.xpcall))

	if coroutines, ok := L.GetGlobal(lua.CoroutineLibName).(*lua.LTable); ok {
		coroutines.RawSetString("running", L.NewFunction(calls.running))
		coroutines.RawSetString("status", L.NewFunction(calls.status))
		for name, replace := range map[string]func(lua.LGFunction) lua.LGFunction{"resume": calls.resume, "wrap": calls.wrap} {
			if original, ok := coroutines.RawGetString(name).(*lua.LFunction); ok {
				coroutines.RawSetString(name, L.NewFunction(replace(original.GFunction)))
			}
		}
	}
}

func (c *protectedCalls) pcall(L *lua.LState) int {
	fn := L.CheckAny(1)
	if fn.Type() != lua.LTFunction && L.GetMetaField(fn, "__call").Type() != lua.LTFunction {
		L.Push(lua.LFalse)
		L.Push(lua.LString("attempt to call a " + fn.Type().String() + " value"))
		return 2
	}
	return c.call(L, L.GetTop(), nil)
}

func (c *protectedCalls) xpcall(L *lua.LState) int {
	fn, handler := L.CheckFunction(1), L.CheckFunction(2)
	L.SetTop(0)
	L.Push(fn)
	return c.call(L, 1, handler)
}

// call runs the function on the stack of L, which is followed by its arguments,
// on a new Lua thread. n counts the function and the arguments. It returns the
// results of pcall and xpcall.
func (c *protectedCalls) call(L *lua.LState, n int, handler *lua.LFunction) int {
	if len(c.owners) >= maxProtectedCalls {
		L.RaiseError("stack overflow")
	}
	caller, err := callerFrame(L)
	if err != nil {
		L.RaiseError("%s", err)
	}

	thread, cancel := L.NewThread()
	if cancel != nil {
		// Use the context of L itself. That of the new thread would end with the
		// call, and with it every coroutine that was created during the call.
		thread.SetContext(L.Context())
		cancel()
	}
	// Leave the stack trace to the handler.
	thread.Panic = func(L *lua.LState) {
		panic(&lua.ApiError{Type: lua.ApiErrorRun, Object: L.Get(-1)})
	}

	// A coroutine that was resumed on the new thread leaves that as the current one.
	currentThread := L.G.CurrentThread
	c.owners[thread] = c.owner(L)
	defer func() {
		delete(c.owners, thread)
		L.G.CurrentThread = currentThread
	}()

	thread.Push(caller)
	L.XMoveTo(thread, n)
	if raised, failed := runToEnd(thread, n, handler); failed {
		L.Push(lua.LFalse)
		L.Push(raised)
		return 2
	}
	results := thread.GetTop()
	thread.XMoveTo(L, results)
	return results
}

// runToEnd calls the function on the stack of thread with n arguments. When that
// raises an error, it returns the error value, or what handler makes of it.
//
// It does not use LState.PCall with the handler: gopher-lua then leaves the
// upvalues of the functions that failed open but clears their registers, which
// breaks the closures that outlive them. Here raising the error closes all
// upvalues of the thread, which is right as all its functions fail together,
// and nothing uses its registers again.
func runToEnd(thread *lua.LState, n int, handler *lua.LFunction) (raised lua.LValue, failed bool) {
	defer func() {
		rcv := recover()
		if rcv == nil {
			return
		}
		failed = true
		if apiErr, ok := rcv.(*lua.ApiError); ok {
			raised = apiErr.Object
		} else {
			raised = lua.LString(fmt.Sprint(rcv)) // a Go function panicked
		}
		if handler == nil {
			return
		}
		// The functions that failed are still on the stack, for debug.traceback.
		thread.Push(handler)
		thread.Push(raised)
		if err := thread.PCall(1, 1, nil); err == nil {
			raised = thread.Get(-1)
		} else if apiErr, ok := err.(*lua.ApiError); ok && apiErr.Object != nil {
			raised = apiErr.Object
		} else {
			raised = lua.LString(err.Error())
		}
	}()
	thread.Call(n, lua.MultRet)
	return nil, false
}

// owner returns the coroutine that L runs for, or the main thread.
func (c *protectedCalls) owner(L *lua.LState) *lua.LState {
	if owner, ok := c.owners[L]; ok {
		return owner
	}
	return L
}

func (c *protectedCalls) running(L *lua.LState) int {
	if owner := c.owner(L); owner != L.G.MainThread {
		L.Push(owner)
	} else {
		L.Push(lua.LNil)
	}
	return 1
}

func (c *protectedCalls) status(L *lua.LState) int {
	thread, owner := L.CheckThread(1), c.owner(L)
	status := "suspended"
	switch {
	case thread.Dead:
		status = "dead"
	case thread == owner:
		status = "running"
	case owner.Parent != nil && c.owner(owner.Parent) == thread:
		status = "normal"
	}
	L.Push(lua.LString(status))
	return 1
}

// refusal says why L cannot resume thread: it is the running coroutine, or one
// that waits for it. It returns "" for any other, which gopher-lua checks itself.
func (c *protectedCalls) refusal(L, thread *lua.LState) string {
	running := c.owner(L)
	if thread == running {
		return "can not resume a running thread"
	}
	for parent := running.Parent; parent != nil; {
		waiting := c.owner(parent)
		if thread == waiting {
			return "can not resume a normal thread"
		}
		parent = waiting.Parent
	}
	return ""
}

func (c *protectedCalls) resume(original lua.LGFunction) lua.LGFunction {
	return func(L *lua.LState) int {
		thread := L.CheckThread(1)
		if refusal := c.refusal(L, thread); refusal != "" {
			L.Push(lua.LFalse)
			L.Push(lua.LString(refusal))
			return 2
		}
		return resumeOrKill(L, thread, original)
	}
}

func (c *protectedCalls) wrap(original lua.LGFunction) lua.LGFunction {
	return func(L *lua.LState) int {
		original(L)
		wrapped := L.CheckFunction(L.GetTop())
		thread := wrapped.Upvalues[0].Value().(*lua.LState)
		resume := wrapped.GFunction
		L.Push(L.NewClosure(func(L *lua.LState) int {
			if refusal := c.refusal(L, thread); refusal != "" {
				L.RaiseError("%s", refusal)
			}
			return resumeOrKill(L, thread, resume)
		}, thread))
		return 1
	}
}

// resumeOrKill runs resume, which resumes thread, and marks the thread as dead when
// that raises an error. gopher-lua does not do so for a coroutine of
// coroutine.wrap. It only leaves it as the current thread, which protectedCalls.call
// resets, and the coroutine could then go on after the statement that failed.
func resumeOrKill(L, thread *lua.LState, resume lua.LGFunction) int {
	failed := true
	defer func() {
		if failed {
			thread.Dead = true
		}
	}()
	results := resume(L)
	failed = false
	return results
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
