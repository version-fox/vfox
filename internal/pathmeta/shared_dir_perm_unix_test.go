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

package pathmeta

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Directories under a shared VFOX_HOME must be group-writable when the
// installing user runs with umask 002 (multi-user sharing). Requesting
// 0777 lets the umask decide: 002 yields 0775, the default 022 keeps
// the historical 0755. Umask is process-global, so no t.Parallel.
func TestSharedDirAuthRespectsUmask(t *testing.T) {
	if got := SharedDirAuth &^ 022; got != 0755 {
		t.Fatalf("SharedDirAuth &^ 022 = %04o, want 0755", got)
	}
	old := syscall.Umask(002)
	defer syscall.Umask(old)
	dir := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(dir, SharedDirAuth); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm&0020 == 0 {
		t.Fatalf("shared dir mode = %04o, want group-writable under umask 002", perm)
	}
}

func TestNewPathMetaSharedDirPerms(t *testing.T) {
	old := syscall.Umask(002)
	defer syscall.Umask(old)
	base := t.TempDir()
	userHome := filepath.Join(base, "home")
	shared := filepath.Join(base, "shared")
	for _, d := range []string{userHome, shared} {
		if err := os.MkdirAll(d, 0777); err != nil {
			t.Fatal(err)
		}
	}
	meta := NewPathMeta(userHome, shared, base, os.Getpid())
	if !meta.Shared.Separate {
		t.Fatal("separate shared root not detected")
	}
	for _, dir := range []string{meta.Shared.Installs, meta.Shared.Plugins} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0020 == 0 {
			t.Errorf("%s mode %v is not group-writable under umask 002", dir, info.Mode().Perm())
		}
	}
	// Non-separate layout must stay private (0755) under the same umask.
	probe := filepath.Join(base, "probe")
	if err := os.Mkdir(probe, ReadWriteAuth); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(probe); info.Mode().Perm()&0020 != 0 {
		t.Skip("filesystem ignores umask/mode; cannot assert non-separate privacy")
	}
	home2 := filepath.Join(base, "home2")
	root2 := filepath.Join(home2, ".vfox")
	if err := os.MkdirAll(root2, 0777); err != nil {
		t.Fatal(err)
	}
	meta2 := NewPathMeta(home2, root2, base, os.Getpid())
	if meta2.Shared.Separate {
		t.Fatal("per-user root wrongly detected as separate")
	}
	for _, dir := range []string{meta2.Shared.Installs, meta2.Shared.Plugins} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0020 != 0 {
			t.Errorf("non-separate %s mode %v is group-writable", dir, info.Mode().Perm())
		}
	}
}

func TestApplyStoragePathKeepsSharingPolicy(t *testing.T) {
	old := syscall.Umask(002)
	defer syscall.Umask(old)
	root := t.TempDir()
	home := filepath.Join(root, "home", ".vfox")
	sharedRoot := filepath.Join(root, "shared")

	tests := []struct {
		name        string
		separate    bool
		storagePath string
		wantMode    os.FileMode
	}{
		{
			name:        "custom storage under the user home does not make it shared",
			storagePath: filepath.Join(filepath.Dir(home), "store"),
			wantMode:    0755,
		},
		{
			name:        "custom storage under the vfox home does not make it shared",
			storagePath: filepath.Join(home, "cache"),
			wantMode:    0755,
		},
		{
			name:        "custom storage remains shared when VFOX_HOME is separate",
			separate:    true,
			storagePath: filepath.Join(sharedRoot, "custom-store"),
			wantMode:    0775,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			meta := &PathMeta{
				User: UserPaths{Home: home},
				Shared: SharedPaths{
					Separate: tt.separate,
					Root:     sharedRoot,
				},
			}
			if err := meta.ApplyStoragePath(tt.storagePath); err != nil {
				t.Fatal(err)
			}
			if meta.Shared.Separate != tt.separate {
				t.Fatalf("Separate = %v, want to preserve %v", meta.Shared.Separate, tt.separate)
			}
			info, err := os.Stat(tt.storagePath)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tt.wantMode {
				t.Errorf("custom storage mode = %04o, want %04o", got, tt.wantMode)
			}
		})
	}
}

func TestFirstRunDefaultRootKeepsSingleUserPermissions(t *testing.T) {
	old := syscall.Umask(002)
	defer syscall.Umask(old)
	home := filepath.Join(t.TempDir(), "not-created-yet")
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("test home already exists: %v", err)
	}
	meta := NewPathMeta(home, "", t.TempDir(), os.Getpid())
	if meta.Shared.Separate {
		t.Fatal("a missing default user root was detected as a separate shared root")
	}
	for _, dir := range []string{meta.Shared.Installs, meta.Shared.Plugins} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0755 {
			t.Errorf("default directory %s mode = %04o, want 0755", dir, got)
		}
	}
}
