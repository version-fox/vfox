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
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func elfFixture(t *testing.T, loader string) string {
	t.Helper()
	h := elf.Header64{Version: 1, Machine: uint16(elf.EM_X86_64), Ehsize: 64, Phentsize: 56, Shentsize: 64}
	copy(h.Ident[:], []byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)})
	if loader != "" {
		h.Phoff = 64
		h.Phnum = 1
	}
	var b bytes.Buffer
	if err := binary.Write(&b, binary.LittleEndian, h); err != nil {
		t.Fatal(err)
	}
	if loader != "" {
		pg := elf.Prog64{Type: uint32(elf.PT_INTERP), Off: 120, Filesz: uint64(len(loader) + 1)}
		if err := binary.Write(&b, binary.LittleEndian, pg); err != nil {
			t.Fatal(err)
		}
		b.WriteString(loader)
		b.WriteByte(0)
	}
	f := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(f, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestEnvTypeFromELF(t *testing.T) {
	for path, want := range map[string]string{
		"/lib/ld-musl-i386.so.1":               "musl",
		"/lib/ld-musl-x86_64.so.1":             "musl",
		"/lib/ld-musl-aarch64.so.1":            "musl",
		"/lib/ld-musl-armhf.so.1":              "musl",
		"/lib/ld-musl-loongarch64.so.1":        "musl",
		"/lib/ld-linux.so.2":                   "gnu",
		"/lib64/ld-linux-x86-64.so.2":          "gnu",
		"/lib/ld-linux-aarch64.so.1":           "gnu",
		"/lib/ld-linux-armhf.so.3":             "gnu",
		"/lib64/ld-linux-loongarch-lp64d.so.1": "gnu",
		"/lib64/ld64.so.2":                     "gnu",
		"/system/bin/linker64":                 "",
		"":                                     "",
	} {
		if got := detectEnvType(elfFixture(t, path)); got != want {
			t.Errorf("interpreter %q: got %q, want %q", path, got, want)
		}
	}
	gnu := elfFixture(t, "/lib/ld-linux.so.2")
	if got := detectEnvType(elfFixture(t, ""), gnu); got != "gnu" {
		t.Errorf("static shell fallback: %q", got)
	}
	if got := detectEnvType(elfFixture(t, "/system/bin/linker64"), gnu); got != "" {
		t.Errorf("unknown userland mistaken for %q", got)
	}
}

func TestEnvTypeIsLazy(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	tab := L.NewTable()
	calls := 0
	installEnvType(L, tab, func() string { calls++; return "musl" })
	for _, key := range []string{"archType", "absent"} {
		_ = L.GetField(tab, key)
	}
	if calls != 0 || tab.RawGetString("envType") != lua.LNil {
		t.Fatal("read host eagerly")
	}
	for range 3 {
		if L.GetField(tab, "envType") != lua.LString("musl") {
			t.Fatal("lookup failed")
		}
	}
	if calls != 1 {
		t.Errorf("%d queries, want one", calls)
	}
}

// Set the expected value only when the userland is known (the Alpine CI step).
func TestHostEnvType(t *testing.T) {
	want := os.Getenv("VFOX_TEST_EXPECT_ENV_TYPE")
	if want == "" {
		t.Skip("host libc not specified")
	}
	p := newTestPlugin(t, `function PLUGIN:Available(ctx) return {{version=RUNTIME.envType or "unknown"}} end`)
	got, err := p.Available(&AvailableHookCtx{})
	if err != nil || len(got) != 1 || got[0].Version != want {
		t.Fatalf("host envType = %v, %v; want %s", got, err, want)
	}
}

func TestDevelopmentEnvType(t *testing.T) {
	d := t.TempDir()
	writePluginFile(t, d, "main.lua", minimalPlugin+`function PLUGIN:Available(ctx) return {{version=RUNTIME.envType or "unknown"}} end`)
	for _, tc := range []struct{ opts, want string }{
		{"{}", "unknown"},
		{`{os="linux"}`, "unknown"},
		{`{os="windows"}`, "unknown"},
		{`{envType="musl", os="linux"}`, "musl"},
		{`{os="linux", envType="gnu"}`, "gnu"},
	} {
		writePluginFile(t, d, "case.lua", fmt.Sprintf(`local p=require("vfox.test").load(%s); assert(p:Available({})[1].version==%q)`, tc.opts, tc.want))
		if err := TestDevelopmentFile(t.Context(), d, filepath.Join(d, "case.lua"), developmentOptions()); err != nil {
			t.Errorf("%s: %v", tc.opts, err)
		}
	}
}
