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
	"math"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// installSleep adds os.sleep(seconds), which Lua's os library does not have.
func installSleep(L *lua.LState) {
	osLib, ok := L.GetGlobal("os").(*lua.LTable)
	if !ok {
		return
	}
	osLib.RawSetString("sleep", L.NewFunction(sleep))
}

// sleep waits for the given number of seconds. It raises a Lua error when the
// context of the VM ends first, because Lua itself checks the context only
// between two instructions. Installed plugins run without a context.
func sleep(L *lua.LState) int {
	seconds := float64(L.CheckNumber(1))
	nanoseconds := seconds * float64(time.Second)
	switch {
	case math.IsNaN(seconds):
		L.ArgError(1, "seconds must not be NaN")
	case seconds < 0:
		L.ArgError(1, "seconds must not be negative")
	case nanoseconds >= math.MaxInt64: // also infinity
		L.ArgError(1, "seconds is too large")
	}

	var done <-chan struct{}
	ctx := L.Context()
	if ctx != nil {
		done = ctx.Done()
	}
	timer := time.NewTimer(time.Duration(nanoseconds))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-done:
		L.RaiseError("%s", ctx.Err())
	}
	return 0
}
