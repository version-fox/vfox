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

package internal

import "io/fs"

// ownerOf reports no owner and group: Windows has none that a move keeps, and
// what a copy creates takes the owner of the directory it is created in.
func ownerOf(fs.FileInfo) (uid, gid int, ok bool) {
	return 0, 0, false
}

// chownEntry matches the signature of the Unix implementation. On Windows
// there is no owner to change, so it does nothing and succeeds.
var chownEntry = func(string, int, int) error { return nil }

// fileID is empty on Windows, where copies do not keep hard links.
type fileID struct{}

// hardLinkID reports no hard-link identity on Windows.
func hardLinkID(fs.FileInfo) (fileID, bool) {
	return fileID{}, false
}

func isHardLinkUnsupportedErr(error) bool {
	return false
}
