//go:build !windows

// Copyright 2026 vfox project contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

func TestInheritGroup(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "plugin")
	if err := os.MkdirAll(filepath.Join(child, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "sub", "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InheritGroup(child, parent); err != nil {
		t.Fatalf("InheritGroup: %v", err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	wantGid := parentInfo.Sys().(*syscall.Stat_t).Gid
	for _, path := range []string{child, filepath.Join(child, "sub"), filepath.Join(child, "sub", "file")} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if gid := info.Sys().(*syscall.Stat_t).Gid; gid != wantGid {
			t.Errorf("%s gid = %d, want %d", path, gid, wantGid)
		}
	}
	if err := InheritGroup(child, filepath.Join(parent, "missing")); err == nil {
		t.Fatal("InheritGroup with missing parent: want error, got nil")
	}
}

func TestInheritGroupPreservesSetgid(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "plugin")
	if err := os.Mkdir(child, 0o755|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(child, 0o755|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(child); err != nil {
		t.Fatal(err)
	} else if info.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve setgid on directories")
	}
	if err := InheritGroup(child, parent); err != nil {
		t.Fatalf("InheritGroup: %v", err)
	}
	info, err := os.Stat(child)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSetgid == 0 {
		t.Fatalf("directory mode = %v, want setgid preserved", info.Mode())
	}
}

func TestInheritGroupSetgidPropagatesToNewDirectories(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "payload")
	bin := filepath.Join(child, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o755|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := InheritGroupSetgid(child, parent); err != nil {
		t.Fatalf("InheritGroupSetgid: %v", err)
	}
	created := filepath.Join(bin, "built")
	if err := os.Mkdir(created, 0o755); err != nil {
		t.Fatal(err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	createdInfo, err := os.Stat(created)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := createdInfo.Sys().(*syscall.Stat_t).Gid, parentInfo.Sys().(*syscall.Stat_t).Gid; got != want {
		t.Errorf("new directory gid = %d, want inherited parent gid %d", got, want)
	}
	if runtime.GOOS == "linux" && createdInfo.Mode()&os.ModeSetgid == 0 {
		t.Errorf("new directory mode = %v, want inherited setgid", createdInfo.Mode())
	}
}

func TestInheritGroupSupplementary(t *testing.T) {
	gid := -1
	groups, err := os.Getgroups()
	if err != nil {
		t.Skipf("Getgroups: %v", err)
	}
	for _, g := range groups {
		if g != os.Getgid() {
			gid = g
			break
		}
	}
	if gid < 0 {
		t.Skip("no supplementary group different from primary gid")
	}
	base := t.TempDir()
	parent := filepath.Join(base, "plugin")
	child := filepath.Join(parent, "example")
	if err := os.MkdirAll(child, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(parent, -1, gid); err != nil {
		t.Skipf("cannot chown parent to supplementary group: %v", err)
	}
	if err := InheritGroup(child, parent); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(child)
	if err != nil {
		t.Fatal(err)
	}
	if got := int(info.Sys().(*syscall.Stat_t).Gid); got != gid {
		t.Errorf("child gid = %d, want supplementary gid %d", got, gid)
	}
}
