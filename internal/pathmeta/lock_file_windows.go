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
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// tryLockFile takes the lock for file, or fails with errLockFileHeld. Windows
// cannot lock a directory, so the lock is an open handle of a file next to file
// that nobody else may open meanwhile. Windows deletes that file with the handle,
// also when the process is killed, so none stays behind in the project.
func tryLockFile(file string) (unlock func(), err error) {
	dir := filepath.Dir(file)
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, "."+filepath.Base(file)+".held"))
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	switch {
	case err == nil:
		return func() { _ = windows.CloseHandle(handle) }, nil
	case errors.Is(err, windows.ERROR_SHARING_VIOLATION):
		return nil, errLockFileHeld
	case errors.Is(err, windows.ERROR_ACCESS_DENIED) && canCreateIn(dir):
		return nil, errLockFileHeld // Windows is deleting the file of the last holder.
	default:
		return nil, err
	}
}

// canCreateIn tells a directory that this user may not write to from a file in it
// that is being deleted: Windows denies the access to both.
func canCreateIn(dir string) bool {
	tmp, err := os.CreateTemp(dir, "."+LockFileName+".tmp-*")
	if err != nil {
		return false
	}
	_ = tmp.Close() // Nothing was written to it.
	_ = os.Remove(tmp.Name())
	return true
}
