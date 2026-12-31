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
	"math/rand"
	"os"
	"runtime"
	"time"
)

// RenameRetryTimeout bounds how long RenameReplace keeps trying on Windows.
const RenameRetryTimeout = 5 * time.Second

// RenameDirTimeout bounds how long RenameDir keeps trying on Windows when a
// concurrent reader briefly holds a handle on oldPath or one of its entries.
var RenameDirTimeout = 2 * time.Second

// RenameReplace renames oldPath over newPath. On Windows the rename fails
// while another process or goroutine has newPath open, because Go opens files
// without FILE_SHARE_DELETE; on Unix the same rename succeeds. It is meant for
// files that readers hold open only for a moment, so when renameMayBeBusy
// (replace_windows.go) recognizes the error the rename is retried with a short,
// jittered pause until RenameRetryTimeout has passed. Any other error is
// returned at once.
func RenameReplace(oldPath, newPath string) error {
	deadline := time.Now().Add(RenameRetryTimeout)
	for {
		err := os.Rename(oldPath, newPath)
		if err == nil || !renameMayBeBusy(err, newPath) || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(10*time.Millisecond + time.Duration(rand.Int63n(int64(40*time.Millisecond))))
	}
}

// RenameDir renames directory oldPath to newPath. On Windows, os.Rename of a
// directory fails with ERROR_ACCESS_DENIED or ERROR_SHARING_VIOLATION while
// another process or goroutine holds a handle on oldPath or any entry inside it
// (such as concurrent version listing, receipt reading, or antivirus scanning).
// When renameDirMayBeBusy (replace_windows.go) recognizes such a transient
// error, RenameDir retries with bounded backoff until RenameDirTimeout has
// passed. On Unix, or for any other error, it returns at once.
func RenameDir(oldPath, newPath string) error {
	return renameDirWith(oldPath, newPath, os.Rename, renameDirMayBeBusy, RenameDirTimeout)
}

func renameDirWith(
	oldPath, newPath string,
	renameFn func(string, string) error,
	mayBeBusy func(error, string) bool,
	timeout time.Duration,
) error {
	err := renameFn(oldPath, newPath)
	if err == nil || !mayBeBusy(err, oldPath) || timeout <= 0 {
		return err
	}
	deadline := time.Now().Add(timeout)
	wait := 2 * time.Millisecond
	const maxWait = 50 * time.Millisecond
	for attempt := 0; ; attempt++ {
		if attempt == 0 {
			runtime.Gosched()
		} else {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return err
			}
			sleep := wait + time.Duration(rand.Int63n(int64(wait/2+1)))
			if sleep > remaining {
				sleep = remaining
			}
			time.Sleep(sleep)
			if wait < maxWait {
				wait = min(wait*2, maxWait)
			}
		}
		err = renameFn(oldPath, newPath)
		if err == nil || !mayBeBusy(err, oldPath) || !time.Now().Before(deadline) {
			return err
		}
	}
}
