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
	"context"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestProtectedCalls(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"closure sees the assignment of its function", `
local flag = false
local function check() return flag end
pcall(function() error("boom") end)
flag = true
assert(check() == true)`},
		{"function sees the assignment of its closure", `
local count = 0
local function increment() count = count + 1 end
pcall(error, "boom")
increment()
assert(count == 1)`},
		{"xpcall", `
local flag = false
local function check() return flag end
xpcall(function() pcall(error, "inner") error("boom") end, function() end)
flag = true
assert(check() == true)`},
		{"error caught in a helper", `
local function try(fn) return pcall(fn) end
local flag = false
local function check() return flag end
try(function() error({}) end)
flag = true
assert(check() == true)`},
		{"error of a Go function", `
local flag = false
local function check() return flag end
pcall(string.rep)
flag = true
assert(check() == true)`},
		{"error caught in a coroutine", `
local seen = coroutine.wrap(function()
  local flag = false
  local function check() return flag end
  pcall(error, "boom")
  coroutine.yield()
  flag = true
  return check()
end)
seen()
assert(seen() == true)`},
		{"called function shares the locals of its caller", `
local count = 0
local ok = pcall(function() count = count + 1 error("boom") end)
assert(not ok and count == 1)`},
		{"closure outlives the function that failed", `
local get
pcall(function() local x = 1 get = function() return x end error("boom") end)
pcall(function() local y = 2 error("again") end)
assert(get() == 1)`},
		{"arguments and results", `
local function count(...) return select("#", ...), ... end
local n, ok, args, a, b, c = count(pcall(count, 1, nil, nil))
assert(n == 5 and ok == true and args == 3 and a == 1 and b == nil and c == nil)
assert(select("#", pcall(function() end)) == 1)
assert(select(2, xpcall(function() return "x" end, print)) == "x")`},
		{"error values", `
local raised = {}
local ok, err = pcall(error, raised)
assert(not ok and err == raised)
ok, err = pcall(nil)
assert(not ok and err == "attempt to call a nil value", err)
ok, err = xpcall(function() error("boom", 0) end, function(m) return "handled " .. m end)
assert(not ok and err == "handled boom", err)`},
		{"position of an error of a Go function",
			"\n\nlocal ok, err = pcall(error, 'boom')\nassert(err == 'chunk:3: boom', err)"},
		{"traceback starts at the error",
			"local _, trace = xpcall(function()\nerror('boom') end, debug.traceback)\n" +
				"assert(trace:find('chunk:2: in function', 1, true), trace)"},
		{"coroutine.running", `
assert(select(2, pcall(coroutine.running)) == nil)
local co
co = coroutine.create(function()
  pcall(function()
    coroutine.wrap(function() end)()
  end)
  return coroutine.running() == co and select(2, pcall(coroutine.running)) == co
end)
assert(select(2, coroutine.resume(co)) == true)`},
		{"coroutine resumed inside", `
local ok, first, second = pcall(function()
  local add = coroutine.wrap(function(a) local b = coroutine.yield(a + 1) return b * 2 end)
  return add(1), add(10)
end)
assert(ok and first == 2 and second == 20)`},
		{"yield across pcall is an error", `
local co = coroutine.create(function() return pcall(coroutine.yield, 1) end)
local resumed, ok, err = coroutine.resume(co)
assert(resumed and not ok and err:find("can not yield", 1, true), err)`},
		{"depth of nested calls", `
local depth = 0
local function recurse() depth = depth + 1 local ok, err = pcall(recurse) if not ok then error(err, 0) end end
local ok, err = pcall(recurse)
assert(not ok and err:find("stack overflow", 1, true), err)
assert(depth == 200, depth)
assert(pcall(function() end))`},
		{"closure outlives the function that failed under xpcall", `
local get, set
local function reuse(...) local a, b, c, d = 1, 2, 3, 4 return a + b + c + d end
xpcall(function() local x = "kept" get = function() return x end set = function(v) x = v end error("boom") end,
  function(m) return m end)
reuse(1, 2, 3)
assert(get() == "kept", tostring(get()))
set("new")
assert(get() == "new")`},
		{"error of a handler", `
local get
local ok, err = xpcall(function() local x = "kept" get = function() return x end error("boom") end,
  function() error("handler", 0) end)
assert(not ok and err == "handler", err)
assert(get() == "kept")`},
		{"panic of a Go function", `
local get
local ok, err = xpcall(function() local x = "kept" get = function() return x end gopanic() end,
  function(m) return "handled " .. m end)
assert(not ok and err == "handled boom", err)
assert(get() == "kept")
ok, err = pcall(gopanic)
assert(not ok and err == "boom", err)`},
		{"callable table", `
local callable = setmetatable({}, {__call = function(_, a, b) return a, b end})
local ok, a, b = pcall(callable, 1, 2)
assert(ok and a == 1 and b == 2)`},
		{"coroutine created inside outlives the call", `
local gen, co
pcall(function()
  gen = coroutine.wrap(function() coroutine.yield("one") return "two" end)
  assert(gen() == "one")
  co = coroutine.create(function() return "three" end)
end)
assert(gen() == "two")
assert(select(2, coroutine.resume(co)) == "three")`},
		{"coroutine that makes the call stays the running one", `
local co, wrapped
local function check()
  coroutine.wrap(function() end)()
  assert(coroutine.running() == co)
  assert(coroutine.status(co) == "running")
  local ok, err = coroutine.resume(co)
  assert(not ok and err == "can not resume a running thread", err)
end
co = coroutine.create(function()
  local ok, err = pcall(check)
  assert(ok, err)
  ok, err = pcall(pcall, check)
  assert(ok, err)
  check()
end)
assert(coroutine.resume(co))
assert(coroutine.status(co) == "dead")
wrapped = coroutine.wrap(function()
  return pcall(function()
    coroutine.wrap(function() end)()
    wrapped()
  end)
end)
local ok, err = wrapped()
assert(not ok and err:find("can not resume a running thread", 1, true), err)`},
		{"wrapped coroutine that failed is dead", `
local function refused(fn, protect)
  local co
  local wrapped = coroutine.wrap(function() co = coroutine.running() return fn() end)
  local ok, err = protect(wrapped)
  while ok do ok, err = protect(wrapped) end
  assert(coroutine.status(co) == "dead", coroutine.status(co))
  for _ = 1, 2 do
    ok, err = pcall(wrapped)
    assert(not ok and err:find("can not resume a dead thread", 1, true), err)
  end
  ok, err = pcall(coroutine.resume, co)
  assert(not ok and err:find("can not resume a dead thread", 1, true), err)
end
local function handled(fn) return xpcall(fn, function(m) return m end) end
for _, protect in ipairs({pcall, handled}) do
  refused(function() local t = nil local x = t.field return "ran past error " .. tostring(x) end, protect)
  refused(function() error("boom") return "ran past error" end, protect)
  refused(function() coroutine.yield(1) coroutine.yield(2) error({}) end, protect)
  refused(function() gopanic() end, protect)
end
local co
coroutine.wrap(function() co = coroutine.running() coroutine.yield() error("boom") end)()
assert(not pcall(coroutine.resume, co))
assert(coroutine.status(co) == "dead")
local ok, err = pcall(coroutine.resume, co)
assert(not ok and err:find("can not resume a dead thread", 1, true), err)`},
		{"coroutine that waits for another cannot be resumed", `
local outer, wrapped
outer = coroutine.create(function()
  wrapped = coroutine.wrap(function()
    assert(coroutine.resume(coroutine.create(function()
      local ok, err = coroutine.resume(outer)
      assert(not ok and err == "can not resume a normal thread", err)
      ok, err = pcall(wrapped)
      assert(not ok and err:find("can not resume a normal thread", 1, true), err)
    end)))
    coroutine.yield("first")
    return "second"
  end)
  assert(pcall(function() assert(wrapped() == "first") end))
  return wrapped()
end)
local ok, result = coroutine.resume(outer)
assert(ok and result == "second", result)`},
		{"status of the coroutine that resumed this one", `
local a, b
local inside, outside
b = coroutine.create(function()
  inside = select(2, pcall(coroutine.status, a))
  outside = coroutine.status(a)
end)
a = coroutine.create(function() assert(pcall(function() assert(coroutine.resume(b)) end)) end)
assert(coroutine.resume(a))
assert(inside == "normal", inside)
assert(outside == "normal", outside)
assert(coroutine.status(b) == "dead")`},
	} {
		for _, withContext := range []bool{false, true} {
			name := tc.name
			if withContext {
				name += " with a context"
			}
			t.Run(name, func(t *testing.T) {
				vm := NewLuaVM()
				defer vm.Close()
				if withContext {
					vm.Instance.SetContext(t.Context())
				}
				if err := vm.Prepare(nil); err != nil {
					t.Fatal(err)
				}
				vm.Instance.SetGlobal("gopanic", vm.Instance.NewFunction(func(*lua.LState) int { panic("boom") }))
				fn, err := vm.Instance.Load(strings.NewReader(tc.script), "chunk")
				if err != nil {
					t.Fatal(err)
				}
				if err := vm.Instance.CallByParam(lua.P{Fn: fn, Protect: true}); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

func TestProtectedCallRejectsArgument(t *testing.T) {
	for script, want := range map[string]string{
		"pcall()":       ":1: bad argument #1 to pcall",
		"xpcall(3)":     ":1: bad argument #1 to xpcall",
		"xpcall(print)": ":1: bad argument #2 to xpcall",
	} {
		vm := NewLuaVM()
		if err := vm.Prepare(nil); err != nil {
			t.Fatal(err)
		}
		if err := vm.Instance.DoString(script); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", script, err, want)
		}
		vm.Close()
	}
}

func TestProtectedCallStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	vm := NewLuaVM()
	defer vm.Close()
	vm.Instance.SetContext(ctx)
	if err := vm.Prepare(nil); err != nil {
		t.Fatal(err)
	}
	vm.Instance.SetGlobal("cancel", vm.Instance.NewFunction(func(*lua.LState) int {
		cancel()
		return 0
	}))
	err := vm.Instance.DoString(`pcall(function() cancel() while true do end end) while true do end`)
	if err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) {
		t.Errorf("error = %v, want %v", err, context.Canceled)
	}
}
