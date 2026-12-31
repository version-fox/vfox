//go:build !windows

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

package pathmeta

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The file comes with the project, so opening it must neither hang nor read on
// without an end.
func TestUpdateLockFileRefusesWhatIsNoRegularFile(t *testing.T) {
	for name, link := range map[string]func(t *testing.T, file string){
		"FIFO": linkToFIFO,
		"device": func(t *testing.T, file string) {
			if err := os.Symlink("/dev/zero", file); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), LockFileName)
			link(t, file)
			err := withTimeout(t, func() error {
				return UpdateLockFile(file, func(*LockFile) []LockedSDK { return lockedSDKs })
			})
			if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
				t.Errorf("error = %v, want one that says it is not a regular file", err)
			}
		})
	}
}

// denyNewFiles makes dir refuse new files until the test ends or allow is called.
func denyNewFiles(t *testing.T, dir string) (allow func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root may create files in any directory")
	}
	allow = func() { _ = os.Chmod(dir, 0755) } // The test notices when this fails.
	t.Cleanup(allow)
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	return allow
}

// A directory that allows no new file is no turn of another call: a lock that is
// right already needs none, and any other is refused with the cause.
func TestUpdateLockFileInAReadOnlyDirectory(t *testing.T) {
	for name, denied := range map[string]time.Duration{"as on Unix": 0, "as on Windows": 50 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			shortenLockFileWait(t, time.Minute, denied)
			dir := t.TempDir()
			file := filepath.Join(dir, LockFileName)
			if err := os.WriteFile(file, []byte(lockedText), 0644); err != nil {
				t.Fatal(err)
			}
			denyNewFiles(t, dir)
			if err := withTimeout(t, func() error {
				return UpdateLockFile(file, func(*LockFile) []LockedSDK { return lockedSDKs })
			}); err != nil {
				t.Errorf("a file that needs no change was refused: %v", err)
			}
			err := withTimeout(t, func() error {
				return UpdateLockFile(file, func(*LockFile) []LockedSDK { return nil })
			})
			if err == nil || !strings.Contains(err.Error(), "does not allow creating") {
				t.Errorf("error = %v, want one that names the directory", err)
			}
			if got := readText(t, file); got != lockedText {
				t.Errorf("the file was changed to:\n%s", got)
			}
		})
	}
}

// Windows refuses a new held file for a moment while it deletes the last one.
func TestUpdateLockFileWaitsWhileNewFilesAreRefused(t *testing.T) {
	shortenLockFileWait(t, time.Minute, time.Minute)
	dir := t.TempDir()
	allow := denyNewFiles(t, dir)
	time.AfterFunc(100*time.Millisecond, allow)
	updateLock(t, filepath.Join(dir, LockFileName), func(*LockFile) []LockedSDK {
		if _, err := os.Stat(filepath.Join(dir, ".vfox.lock.held")); err != nil {
			t.Errorf("the call went on without its turn: %v", err)
		}
		return lockedSDKs
	})
}
