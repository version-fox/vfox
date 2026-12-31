//go:build !windows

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

package filelock

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// TryLock locks file without waiting. Closing the file releases the lock.
func TryLock(file *os.File, mode Mode) error {
	how := unix.LOCK_NB
	if mode == Shared {
		how |= unix.LOCK_SH
	} else {
		how |= unix.LOCK_EX
	}
	return unix.Flock(int(file.Fd()), how)
}

// IsHeld reports whether TryLock failed because another
// descriptor holds the lock.
func IsHeld(err error) bool {
	return errors.Is(err, unix.EWOULDBLOCK)
}

// IsReadOnlyOpenError reports whether opening a lock file failed because the
// user cannot write it or the filesystem is mounted read-only.
func IsReadOnlyOpenError(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, unix.EROFS)
}
