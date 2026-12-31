/*
 *
 *    Copyright 2026 Han Li and contributors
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
 *
 */

package plugin

import (
	"debug/elf"
	"io"
	"path"
	"runtime"
	"strings"
	"sync"

	lua "github.com/yuin/gopher-lua"
)

// vfox releases are static binaries. Inspect a host utility instead of vfox itself.
// A missing answer is cached as well; creating a plugin never opens these files.
var hostEnvType = sync.OnceValue(func() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	return detectEnvType("/bin/sh", "/usr/bin/env")
})

// HostEnvType is what plugins read in RUNTIME.envType: the C library of a Linux
// host, "gnu" or "musl". It is "" elsewhere and when it cannot be told.
func HostEnvType() string {
	return hostEnvType()
}

func detectEnvType(paths ...string) string {
	for _, file := range paths {
		loader := interpreter(file)
		if loader == "" {
			continue
		}
		switch name := path.Base(loader); {
		case strings.HasPrefix(name, "ld-musl-"):
			return "musl"
		case strings.HasPrefix(name, "ld-linux"), strings.HasPrefix(name, "ld64.so"):
			return "gnu"
		default:
			// The shell has an interpreter, but not one we recognize.
			return ""
		}
	}
	return ""
}

func interpreter(file string) string {
	f, err := elf.Open(file)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	for _, p := range f.Progs {
		if p.Type != elf.PT_INTERP {
			continue
		}
		if p.Filesz < 2 || p.Filesz > 4096 {
			return ""
		}
		b := make([]byte, int(p.Filesz))
		if _, err := io.ReadFull(p.Open(), b); err != nil || b[len(b)-1] != 0 {
			return ""
		}
		return string(b[:len(b)-1])
	}
	return ""
}

func installEnvType(L *lua.LState, table *lua.LTable, resolve func() string) {
	meta := L.NewTable()
	meta.RawSetString("__index", L.NewFunction(func(L *lua.LState) int {
		if L.Get(2) == lua.LString("envType") {
			if value := resolve(); value != "" {
				text := lua.LString(value)
				table.RawSetString("envType", text)
				L.Push(text)
				return 1
			}
		}
		L.Push(lua.LNil)
		return 1
	}))
	L.SetMetatable(table, meta)
}
