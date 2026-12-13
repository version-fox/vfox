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
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// renameMayBeBusy reports whether a failed rename of a temporary file over
// newPath may be because another handle keeps newPath open.
//
// ERROR_SHARING_VIOLATION is that cause outright. A rename over an open file
// usually reports ERROR_ACCESS_DENIED, though, which is also what a permanent
// ACL denial reports and cannot be told apart by the code. The directory is
// known to be writable (the temporary file was just created in it), so
// ACCESS_DENIED is retried only while newPath exists and is not read-only; a
// read-only attribute is the permanent case that can be detected. A denial by
// ACL on the file itself still waits out renameRetryTimeout once.
func renameMayBeBusy(err error, newPath string) bool {
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		info, statErr := os.Stat(newPath)
		return statErr == nil && info.Mode().Perm()&0200 != 0
	}
	return false
}
