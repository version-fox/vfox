/*
 *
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
 *
 */

package plugin

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/plugin/luai"
	"github.com/version-fox/vfox/internal/plugin/luai/module"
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
	t.Run("caches non-empty value", func(t *testing.T) {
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
	})

	t.Run("empty result stays nil", func(t *testing.T) {
		L := lua.NewState()
		defer L.Close()
		tab := L.NewTable()
		calls := 0
		installEnvType(L, tab, func() string { calls++; return "" })
		if got := L.GetField(tab, "envType"); got != lua.LNil {
			t.Fatalf("L.GetField(tab, %q) = %v (%s), want nil", "envType", got, got.Type())
		}
		if got := tab.RawGetString("envType"); got != lua.LNil {
			t.Fatalf("tab.RawGetString(%q) = %v (%s), want nil", "envType", got, got.Type())
		}
		if calls != 1 {
			t.Errorf("%d queries, want one", calls)
		}
	})
}

func writeELFFixture(t *testing.T, progs []elf.Prog64, payload []byte) string {
	t.Helper()
	h := elf.Header64{
		Version:   1,
		Machine:   uint16(elf.EM_X86_64),
		Ehsize:    64,
		Phoff:     64,
		Phentsize: 56,
		Phnum:     uint16(len(progs)),
		Shentsize: 64,
	}
	copy(h.Ident[:], []byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)})
	var b bytes.Buffer
	if err := binary.Write(&b, binary.LittleEndian, h); err != nil {
		t.Fatal(err)
	}
	for _, pg := range progs {
		if err := binary.Write(&b, binary.LittleEndian, pg); err != nil {
			t.Fatal(err)
		}
	}
	b.Write(payload)
	f := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(f, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestEnvTypeInterpreterEdgeCases(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	nonELF := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(nonELF, []byte("#!/bin/sh\necho hi\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gnu := elfFixture(t, "/lib/ld-linux.so.2")

	for _, tc := range []struct {
		name  string
		paths []string
		want  string
	}{
		{"missing file", []string{missing}, ""},
		{"non-ELF file", []string{nonELF}, ""},
		{"missing and non-ELF fall back", []string{missing, nonELF, gnu}, "gnu"},
		{
			name: "skips non-PT_INTERP header",
			paths: []string{writeELFFixture(t, []elf.Prog64{
				{Type: uint32(elf.PT_LOAD)},
				{Type: uint32(elf.PT_INTERP), Off: 64 + 2*56, Filesz: uint64(len("/lib/ld-musl-x86_64.so.1\x00"))},
			}, []byte("/lib/ld-musl-x86_64.so.1\x00"))},
			want: "musl",
		},
		{
			name: "PT_INTERP too short",
			paths: []string{writeELFFixture(t, []elf.Prog64{
				{Type: uint32(elf.PT_INTERP), Off: 64 + 56, Filesz: 0},
			}, nil)},
			want: "",
		},
		{
			name: "PT_INTERP single NUL byte",
			paths: []string{writeELFFixture(t, []elf.Prog64{
				{Type: uint32(elf.PT_INTERP), Off: 64 + 56, Filesz: 1},
			}, []byte{0})},
			want: "",
		},
		{
			name: "PT_INTERP too large",
			paths: []string{writeELFFixture(t, []elf.Prog64{
				{Type: uint32(elf.PT_INTERP), Off: 64 + 56, Filesz: 4097},
			}, nil)},
			want: "",
		},
		{
			name: "PT_INTERP truncated payload",
			paths: []string{writeELFFixture(t, []elf.Prog64{
				{Type: uint32(elf.PT_INTERP), Off: 64 + 56, Filesz: 32},
			}, []byte("/lib/ld-linux.so.2\x00"))},
			want: "",
		},
		{
			name: "PT_INTERP missing NUL terminator",
			paths: []string{writeELFFixture(t, []elf.Prog64{
				{Type: uint32(elf.PT_INTERP), Off: 64 + 56, Filesz: uint64(len("/lib/ld-linux.so.2"))},
			}, []byte("/lib/ld-linux.so.2"))},
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectEnvType(tc.paths...); got != tc.want {
				t.Errorf("detectEnvType() = %q, want %q", got, tc.want)
			}
		})
	}
}

func loadTestLuaPlugin(t *testing.T, body, osType string, envType func() string) *LuaPlugin {
	t.Helper()
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+body)
	vm := luai.NewLuaVM()
	if err := vm.Prepare(&module.PreloadOptions{}); err != nil {
		vm.Close()
		t.Fatal(err)
	}
	p, _, err := loadLuaPlugin(vm, dir, newRuntimeInfo(osType, "amd64", "1.0.12", dir, nil), envType)
	if err != nil {
		vm.Close()
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestLoadLuaPluginEnvTypeIsLazy(t *testing.T) {
	calls := 0
	p := loadTestLuaPlugin(t,
		`function PLUGIN:Available(ctx) return {{version = (RUNTIME.envType or "nil") .. ":" .. (RUNTIME.envType or "nil")}} end`,
		"linux",
		func() string { calls++; return "musl" },
	)
	if calls != 0 {
		t.Fatalf("loadLuaPlugin called envType %d times, want 0", calls)
	}
	got, err := p.Available(&AvailableHookCtx{})
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Available returned %d items, want 1", len(got))
	}
	if got[0].Version != "musl:musl" {
		t.Fatalf("RUNTIME.envType reads = %q, want %q", got[0].Version, "musl:musl")
	}
	if calls != 1 {
		t.Fatalf("envType called %d times after two reads, want 1", calls)
	}
}

func TestLoadLuaPluginIgnoresEnvTypeOutsideLinux(t *testing.T) {
	calls := 0
	p := loadTestLuaPlugin(t,
		`function PLUGIN:Available(ctx) return {{version = RUNTIME.envType or "unknown"}} end`,
		"windows",
		func() string { calls++; return "musl" },
	)
	got, err := p.Available(&AvailableHookCtx{})
	if err != nil {
		t.Fatalf("Available error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Available returned %d items, want 1", len(got))
	}
	if got[0].Version != "unknown" {
		t.Fatalf("windows envType = %q, want %q", got[0].Version, "unknown")
	}
	if calls != 0 {
		t.Fatalf("windows loadLuaPlugin called envType %d times, want 0", calls)
	}
}

func TestHostEnvTypeDefault(t *testing.T) {
	want := "unknown"
	if runtime.GOOS == "linux" {
		if detected := detectEnvType("/bin/sh", "/usr/bin/env"); detected != "" {
			want = detected
		}
	}
	p := newTestPlugin(t, `function PLUGIN:Available(ctx) return {{version=RUNTIME.envType or "unknown"}} end`)
	got, err := p.Available(&AvailableHookCtx{})
	if err != nil {
		t.Fatalf("host envType error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("host envType returned %d items, want 1", len(got))
	}
	if got[0].Version != want {
		t.Fatalf("host envType = %q, want %q", got[0].Version, want)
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
	if err != nil {
		t.Fatalf("host envType error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("host envType returned %d items, want 1", len(got))
	}
	if got[0].Version != want {
		t.Fatalf("host envType = %q, want %q", got[0].Version, want)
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

	for _, tc := range []struct{ opts, wantErr string }{
		{`{os="linux", envType=123}`, "test.load envType must be a string"},
		{`{os="linux", envType="bsd"}`, "envType must be gnu or musl"},
		{`{os="windows", envType="musl"}`, "envType requires Linux"},
	} {
		writePluginFile(t, d, "err_case.lua", fmt.Sprintf(`require("vfox.test").load(%s)`, tc.opts))
		err := TestDevelopmentFile(t.Context(), d, filepath.Join(d, "err_case.lua"), developmentOptions())
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("TestDevelopmentFile(%s): err = %v, want substring %q", tc.opts, err, tc.wantErr)
		}
	}

	for _, tc := range []struct {
		os, envType string
		want        string
		wantErr     string
	}{
		{os: "linux", envType: "musl", want: "musl"},
		{os: "linux", envType: "gnu", want: "gnu"},
		{os: "linux", envType: "bsd", wantErr: "envType must be gnu or musl"},
		{os: "darwin", envType: "musl", wantErr: "envType requires Linux"},
	} {
		res, err := RunDevelopmentHook(t.Context(), d, "Available", nil, DevelopmentOptions{
			RuntimeVersion: "1.0.12",
			OS:             tc.os,
			EnvType:        tc.envType,
			Output:         io.Discard,
		})
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("RunDevelopmentHook(os=%q, envType=%q): err = %v, want substring %q", tc.os, tc.envType, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("RunDevelopmentHook(os=%q, envType=%q): %v", tc.os, tc.envType, err)
		}
		items := res.([]*AvailableHookResultItem)
		if len(items) != 1 {
			t.Errorf("RunDevelopmentHook(os=%q, envType=%q) returned %d items, want 1", tc.os, tc.envType, len(items))
			continue
		}
		if items[0].Version != tc.want {
			t.Errorf("RunDevelopmentHook(os=%q, envType=%q) = %q, want %q", tc.os, tc.envType, items[0].Version, tc.want)
		}
	}

	t.Run("RunDevelopmentHook defaults to host envType on Linux", func(t *testing.T) {
		want := hostEnvType()
		if want == "" {
			t.Skip("host libc not detected")
		}
		res, err := RunDevelopmentHook(t.Context(), d, "Available", nil, DevelopmentOptions{
			RuntimeVersion: "1.0.12",
			OS:             "linux",
			Output:         io.Discard,
		})
		if err != nil {
			t.Fatalf("RunDevelopmentHook(os=%q): %v", "linux", err)
		}
		items := res.([]*AvailableHookResultItem)
		if len(items) != 1 {
			t.Fatalf("RunDevelopmentHook(os=%q) returned %d items, want 1", "linux", len(items))
		}
		if items[0].Version != want {
			t.Fatalf("RunDevelopmentHook(os=%q) = %q, want %q", "linux", items[0].Version, want)
		}
	})
}
