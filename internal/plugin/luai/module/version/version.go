/*
 *    Copyright 2027 Han Li and contributors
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

// Package version exposes the version order of vfox to plugins as `vfox.version`.
package version

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/shared/util"
)

// Preload adds the module to the given Lua state's package.preload table. After it
// has been preloaded, it can be loaded using require:
//
//	local version = require("vfox.version")
//	version.compare("3.14.0", "3.9.4")  -- 1, the order of `vfox list`
//	version.has_prefix("21.0.8", "21")  -- true, what `vfox use java@21` accepts
func Preload(L *lua.LState) {
	L.PreloadModule("vfox.version", Loader)
}

// Loader is the module loader function.
func Loader(L *lua.LState) int {
	t := L.NewTable()
	L.SetFuncs(t, map[string]lua.LGFunction{
		"compare":    compare,
		"has_prefix": hasPrefix,
	})
	L.Push(t)
	return 1
}

func compare(L *lua.LState) int {
	L.Push(lua.LNumber(util.CompareInstalled(checkVersion(L, 1), checkVersion(L, 2))))
	return 1
}

func hasPrefix(L *lua.LState) int {
	L.Push(lua.LBool(util.ExtendsVersion(checkVersion(L, 1), checkVersion(L, 2))))
	return 1
}

// checkVersion returns argument n, which has to be a string. L.CheckString also
// takes a number, and the number 3.10 is 3.1.
func checkVersion(L *lua.LState, n int) string {
	s, ok := L.Get(n).(lua.LString)
	if !ok {
		L.TypeError(n, lua.LTString)
	}
	return string(s)
}
