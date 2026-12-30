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
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
)

func busyInstallation(t *testing.T, dir string) (string, *os.File) {
	t.Helper()
	src := filepath.Join(dir, "installed")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(src, "busy.exe"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	return src, file
}

func TestRenameDirGivesUpWhenFileStaysOpen(t *testing.T) {
	dir := t.TempDir()
	src, _ := busyInstallation(t, dir)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		err := RenameDir(src, filepath.Join(dir, "removing"))
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			t.Fatalf("RenameDir returned %v, want the Windows rename error", err)
		}
		if elapsed := time.Since(start); elapsed < RenameRetryTimeout || elapsed > RenameRetryTimeout+time.Second {
			t.Fatalf("waited %s, want about %s", elapsed, RenameRetryTimeout)
		}
	})
}

func TestRenameDirWaitsForOpenDirectory(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "installed"), filepath.Join(dir, "removing")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(src)
	if err != nil {
		t.Fatal(err)
	}
	// Hold the directory itself without FILE_SHARE_DELETE. Holding a file
	// inside it can give ERROR_ACCESS_DENIED instead.
	handle, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, dst); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		_ = windows.CloseHandle(handle)
		t.Fatalf("rename with open directory returned %v, want sharing violation", err)
	}

	synctest.Test(t, func(t *testing.T) {
		result := make(chan error, 1)
		go func() { result <- RenameDir(src, dst) }()
		synctest.Wait()
		if err := windows.CloseHandle(handle); err != nil {
			t.Fatal(err)
		}
		if err := <-result; err != nil {
			t.Fatalf("RenameDir after releasing directory: %v", err)
		}
		if _, err := os.Stat(dst); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRenameDirLeavesReplacementAlone(t *testing.T) {
	dir := t.TempDir()
	src, file := busyInstallation(t, dir)
	synctest.Test(t, func(t *testing.T) {
		result := make(chan error, 1)
		go func() { result <- RenameDir(src, filepath.Join(dir, "removing")) }()
		synctest.Wait()

		// Another install reuses the path while the first rename is waiting.
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(src, filepath.Join(dir, "previous")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(src, 0755); err != nil {
			t.Fatal(err)
		}
		if err := <-result; err == nil {
			t.Fatal("renamed the replacement directory")
		}
		if _, err := os.Stat(src); err != nil {
			t.Fatal(err)
		}
	})
}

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
