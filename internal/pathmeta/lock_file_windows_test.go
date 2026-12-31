//go:build windows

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
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Windows keeps the name of a deleted file until its last handle is closed, and
// refuses a new file under it meanwhile. That is the turn of another call, not a
// directory that allows no new file.
func TestUpdateLockFileWaitsForTheDeletionOfTheHeldFile(t *testing.T) {
	dir := t.TempDir()
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, ".vfox.lock.held"))
	if err != nil {
		t.Fatal(err)
	}
	open := func(flags uint32) windows.Handle {
		t.Helper()
		handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.DELETE,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|flags, 0)
		if err != nil {
			t.Fatal(err)
		}
		return handle
	}
	last := open(0)
	if err := windows.CloseHandle(open(windows.FILE_FLAG_DELETE_ON_CLOSE)); err != nil {
		t.Fatal(err)
	}

	var closed atomic.Bool
	time.AfterFunc(100*time.Millisecond, func() {
		closed.Store(true)
		_ = windows.CloseHandle(last) // The call below times out when this fails.
	})
	updateLock(t, filepath.Join(dir, LockFileName), func(*LockFile) []LockedSDK {
		if !closed.Load() {
			t.Error("the call did not wait")
		}
		if _, err := os.Stat(filepath.Join(dir, ".vfox.lock.held")); err != nil {
			t.Errorf("the call went on without its turn: %v", err)
		}
		return lockedSDKs
	})
}
