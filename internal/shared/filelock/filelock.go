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

// Package filelock locks files across processes, with flock on Unix and
// LockFileEx on Windows.
package filelock

import (
	"fmt"
	"os"
	"time"
)

// Mode says which holders of a lock file keep each other out.
type Mode int

const (
	// Exclusive keeps every other holder out.
	Exclusive Mode = iota
	// Shared keeps out only an exclusive holder.
	Shared
)

// How long Acquire waits for another holder, and how often it tries the lock
// meanwhile. Variables so that tests can shorten them.
var (
	acquireWait = 30 * time.Second
	acquirePoll = 10 * time.Millisecond
)

// Open opens the lock file at path, and creates it when it does not exist.
//
// The file is created writable by the group as far as the umask allows, so that
// members of a group sharing its directory can open it. One that this user cannot
// write, as another user may have created it, is opened for reading: flock and
// LockFileEx lock a descriptor that is open for reading too, and nothing is
// written to the file.
func Open(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0666)
	if IsReadOnlyOpenError(err) {
		// If that fails too, the first error is the one to report: a file that
		// could not be created is merely missing for the second attempt.
		if readOnly, openErr := os.Open(path); openErr == nil {
			return readOnly, nil
		}
	}
	return file, err
}

// Acquire takes the exclusive lock at path, and waits a while for a process that
// holds it. It is meant for a short load, change and save of a file, so that no
// change made in between is lost. Closing the returned file releases the lock,
// and so does the end of the process. The directory of path has to exist.
//
// The lock belongs to the returned file, not to the process: taking the same
// lock again before closing it waits like any other holder. The lock file stays
// in place, because unlinking it could let another process lock a different inode.
func Acquire(path string) (*os.File, error) {
	file, err := Open(path)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	deadline := time.Now().Add(acquireWait)
	for {
		err := TryLock(file, Exclusive)
		if err == nil {
			return file, nil
		}
		if !IsHeld(err) {
			_ = file.Close() // No lock was acquired; preserve the locking error.
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			_ = file.Close()
			return nil, fmt.Errorf("another vfox process still holds %s after %s: try again when it has finished", path, acquireWait)
		}
		time.Sleep(acquirePoll)
	}
}
