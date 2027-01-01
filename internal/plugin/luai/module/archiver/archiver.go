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

package archiver

import (
	"fmt"
	"path/filepath"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/shared/util"
)

// Preload adds strings to the given Lua state's package.preload table. After it
// has been preloaded, it can be loaded using require:
//
//	local strings = require("vfox.archiver")
func Preload(L *lua.LState) {
	L.PreloadModule("vfox.archiver", Loader)
}

// Loader is the module loader function.
func Loader(L *lua.LState) int {
	t := L.NewTable()
	L.SetFuncs(t, api)
	L.Push(t)
	return 1
}

var api = map[string]lua.LGFunction{
	"decompress": decompress,
}

// decompress lua archiver.decompress(sourceFile, targetPath): port of go string.decompress() returns error
func decompress(L *lua.LState) int {
	archiverPath := L.CheckString(1)
	targetPath := L.CheckString(2)

	d := util.NewDecompressor(archiverPath, util.KeepModTimes)
	if d == nil {
		L.Push(lua.LString(fmt.Sprintf("unsupported archive type: %s", filepath.Ext(archiverPath))))
		return 1
	}
	err := d.Decompress(targetPath)
	if err != nil {
		L.Push(lua.LString(err.Error()))
		return 1
	} else {
		L.Push(lua.LNil)
	}
	return 1
}
