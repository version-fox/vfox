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
	"time"
)

// RenameRetryTimeout bounds how long RenameReplace keeps trying on Windows.
const RenameRetryTimeout = 5 * time.Second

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
