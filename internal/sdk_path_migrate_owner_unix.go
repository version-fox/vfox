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

package internal

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// ownerOf returns the user and group that own the file info describes.
func ownerOf(info fs.FileInfo) (uid, gid int, ok bool) {
	stat, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}
	return int(stat.Uid), int(stat.Gid), true
}

// chownEntry gives path the owner and group uid and gid without following a
// link at path, as the copy of what it copies does. Tests replace it to
// simulate a file system that refuses the change.
var chownEntry = os.Lchown

// fileID identifies a file by its device and inode.
type fileID struct {
	dev uint64
	ino uint64
}

// hardLinkID returns the device and inode of a regular file that has more than
// one hard link, so cross-device copies can hard-link later names to the first
// copy instead of duplicating the file data.
func hardLinkID(info fs.FileInfo) (fileID, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink <= 1 {
		return fileID{}, false
	}
	return fileID{dev: uint64(stat.Dev), ino: uint64(stat.Ino)}, true
}

func isHardLinkUnsupportedErr(err error) bool {
	return errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EMLINK) || errors.Is(err, syscall.EPERM)
}
