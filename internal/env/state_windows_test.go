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

package env

import (
	"os"
	"path/filepath"
	"strings"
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

// TestWriteFileAtomicWaitsForOpenReader holds the target open exclusively
// (share mode 0, harder than a reader of env-state.json) while
// writeFileAtomic starts; while that handle is open no rename over the
// target can succeed, and once it is closed the write must succeed in full.
// Synchronization is by observation, not by hoping the goroutine was
// scheduled: the writer is known to be inside writeFileAtomic once its
// temporary file exists in the target's directory, and a further locked
// wait guarantees its first rename attempts happen while still locked. The
// remaining theoretical gap is the writer pausing for more than a second
// between closing its temporary file and its first rename (never observed
// in practice; the behavior is also pinned by the TestRenameMayBeBusy unit
// tests and by CI's TestConfigStateConcurrentSavesKeepTheFileWhole).
func TestWriteFileAtomicWaitsForOpenReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "env-state.json")
	if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	openPath := path
	if len(openPath) >= windows.MAX_PATH && !strings.HasPrefix(openPath, `\\?\`) {
		if strings.HasPrefix(openPath, `\\`) {
			openPath = `\\?\UNC\` + strings.TrimPrefix(openPath, `\\`)
		} else {
			openPath = `\\?\` + openPath
		}
	}
	name, err := windows.UTF16PtrFromString(openPath)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("opening target exclusively: %v", err)
	}
	defer func() {
		if handle != windows.InvalidHandle {
			_ = windows.CloseHandle(handle)
		}
	}()

	done := make(chan error, 1)
	go func() {
		done <- writeFileAtomic(path, []byte("new content"), 0644)
	}()

	// Wait until the writer's temporary file appears: from that moment the
	// writer is provably inside writeFileAtomic, ahead of its rename.
	for deadline := time.Now().Add(5 * time.Second); ; {
		if len(writeAtomicTmpFiles(t, path)) > 0 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("writeFileAtomic returned before creating its temporary file: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("writer goroutine did not create its temporary file")
		}
		time.Sleep(time.Millisecond)
	}

	// Keep the target locked for a second, checking throughout that the
	// writer has not finished, so its first rename attempts certainly
	// happen while it is locked, not merely probably.
	for lockedDeadline := time.Now().Add(time.Second); time.Now().Before(lockedDeadline); {
		select {
		case err := <-done:
			t.Fatalf("writeFileAtomic completed while the target was locked: %v", err)
		default:
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("writeFileAtomic completed while the target was locked: %v", err)
	default:
	}
	if err := windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	handle = windows.InvalidHandle

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("writeFileAtomic: %v", err)
		}
	case <-time.After(renameRetryTimeout + 2*time.Second):
		t.Fatal("writeFileAtomic did not finish after the target was closed")
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "new content" {
		t.Fatalf("content = %q, %v", got, err)
	}
	if matches := writeAtomicTmpFiles(t, path); len(matches) != 0 {
		t.Fatalf("temporary files left: %v", matches)
	}
}

// writeAtomicTmpFiles lists the temporary files writeFileAtomic creates
// for path in path's directory, failing the test if the directory cannot
// be read. It reads the directory instead of globbing the full path: a
// pattern would not match in a TMP directory containing '[' (a glob
// metacharacter), and Glob would swallow the directory read error.
func writeAtomicTmpFiles(t *testing.T, path string) []string {
	t.Helper()
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading directory %q for temporary files of %q: %v", dir, path, err)
	}
	prefix := filepath.Base(path) + "."
	var matches []string
	for _, entry := range entries {
		if name := entry.Name(); strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".tmp") {
			matches = append(matches, filepath.Join(dir, name))
		}
	}
	return matches
}

// TestReadStateFileWaitsForRename holds the state file open without sharing,
// as Windows does for the moment a rename replaces it, and checks that
// readStateFile waits for the handle to close instead of failing with
// ERROR_SHARING_VIOLATION (#957).
func TestReadStateFileWaitsForRename(t *testing.T) {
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
	data, err := readStateFile(path)
	<-released
	if err != nil {
		t.Fatalf("readStateFile() error = %v", err)
	}
	if string(data) != `{"output":"x"}` {
		t.Fatalf("readStateFile() = %q", data)
	}
}
