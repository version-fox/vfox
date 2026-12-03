//go:build !linux && !darwin && !windows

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

package internal

import (
	"io/fs"
	"time"
)

func fileAtime(info fs.FileInfo) time.Time {
	return info.ModTime()
}

// platformSameFilesystem reports no device it can compare, so a migration
// assumes the roots are on different file systems and checks what it can.
func platformSameFilesystem(a, b string) bool {
	return false
}

func platformSetSymlinkTimes(string, time.Time, time.Time) error {
	return nil
}

func platformListXattrs(string, bool) ([]string, error) {
	return nil, nil
}

func platformGetXattr(string, string, bool) ([]byte, bool, error) {
	return nil, false, nil
}

func platformSetXattr(string, string, []byte, bool) error {
	return nil
}

func platformRemoveXattr(string, string, bool) error {
	return nil
}

func isXattrNotFoundErr(error) bool {
	return false
}

func isXattrUnsupportedErr(error) bool {
	return false
}

func isXattrPermErr(error) bool {
	return false
}
