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
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// tryLockFile takes the lock for file, or fails with errLockFileHeld. The lock is
// one on the directory that file is in: file itself is replaced by each write, and
// a separate lock file would stay behind in the project, where git shows it.
func tryLockFile(file string) (unlock func(), err error) {
	dir, err := os.Open(filepath.Dir(file))
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = dir.Close() // No lock was acquired; preserve the locking error.
		if errors.Is(err, unix.EWOULDBLOCK) {
			err = errLockFileHeld
		}
		return nil, err
	}
	return func() { _ = dir.Close() }, nil // Nothing was written to it; this only releases the lock.
}
