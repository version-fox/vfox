//go:build windows

/*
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
 */

package util

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestRenameMayBeBusy(t *testing.T) {
	dir := t.TempDir()
	writable := filepath.Join(dir, "writable")
	readOnly := filepath.Join(dir, "readonly")
	missing := filepath.Join(dir, "missing")
	for _, p := range []string{writable, readOnly} {
		if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(readOnly, 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0644) })

	// os.Rename reports failures as *os.LinkError around the Errno.
	linkErr := func(errno error) error {
		return &os.LinkError{Op: "rename", Old: "a", New: "b", Err: errno}
	}
	tests := []struct {
		name string
		err  error
		path string
		want bool
	}{
		{"sharing violation", linkErr(windows.ERROR_SHARING_VIOLATION), missing, true},
		{"access denied, writable target", linkErr(windows.ERROR_ACCESS_DENIED), writable, true},
		{"access denied, read-only target", linkErr(windows.ERROR_ACCESS_DENIED), readOnly, false},
		{"access denied, target missing", linkErr(windows.ERROR_ACCESS_DENIED), missing, false},
		{"other errno", linkErr(windows.ERROR_FILE_NOT_FOUND), writable, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := renameMayBeBusy(tc.err, tc.path); got != tc.want {
				t.Fatalf("renameMayBeBusy = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestReadReplacedFileWaitsForRename holds the file open without sharing,
// as Windows does for the moment a rename replaces it, and checks that
// ReadReplacedFile waits for the handle to close instead of failing with
// ERROR_SHARING_VIOLATION (#957).
func TestReadReplacedFileWaitsForRename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env-state.json")
	if err := os.WriteFile(path, []byte(`{"output":"x"}`), 0644); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = windows.CloseHandle(handle)
		close(released)
	}()
	data, err := ReadReplacedFile(path)
	<-released
	if err != nil {
		t.Fatalf("ReadReplacedFile() error = %v", err)
	}
	if string(data) != `{"output":"x"}` {
		t.Fatalf("ReadReplacedFile() = %q", data)
	}
}

func TestRenameDirMayBeBusy(t *testing.T) {
	dir := t.TempDir()
	existingDir := filepath.Join(dir, "v-1.0.0")
	readOnlyDir := filepath.Join(dir, "v-2.0.0")
	missing := filepath.Join(dir, "missing")
	for _, p := range []string{existingDir, readOnlyDir} {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(readOnlyDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnlyDir, 0755) })

	linkErr := func(errno error) error {
		return &os.LinkError{Op: "rename", Old: "a", New: "b", Err: errno}
	}
	tests := []struct {
		name string
		err  error
		path string
		want bool
	}{
		{"sharing violation", linkErr(windows.ERROR_SHARING_VIOLATION), missing, true},
		{"access denied, existing dir", linkErr(windows.ERROR_ACCESS_DENIED), existingDir, true},
		{"access denied, read-only dir", linkErr(windows.ERROR_ACCESS_DENIED), readOnlyDir, true},
		{"access denied, missing source", linkErr(windows.ERROR_ACCESS_DENIED), missing, false},
		{"other errno", linkErr(windows.ERROR_FILE_NOT_FOUND), existingDir, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := renameDirMayBeBusy(tc.err, tc.path); got != tc.want {
				t.Fatalf("renameDirMayBeBusy = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestRenameDirWaitsForTransientOpenHandle holds a file open inside a version
// directory, which causes Windows MoveFileEx to fail with ERROR_ACCESS_DENIED,
// and verifies that RenameDir succeeds once the handle closes.
func TestRenameDirWaitsForTransientOpenHandle(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "v-1.0.0")
	dst := filepath.Join(dir, ".v-1.0.0.removing")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(src, ".vfox-receipt.json")
	if err := os.WriteFile(child, []byte(`{}`), 0644); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(child)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = windows.CloseHandle(handle)
		close(released)
	}()
	err = RenameDir(src, dst)
	<-released
	if err != nil {
		t.Fatalf("RenameDir() error = %v", err)
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Fatalf("src still exists or unexpected err: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dst, ".vfox-receipt.json")); err != nil {
		t.Fatalf("moved receipt missing: %v", err)
	}
}
