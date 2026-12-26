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
package pathmeta

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// linkCount returns the number of names (hard links) the file has.
func linkCount(_ string, info fs.FileInfo) (uint64, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 1, nil
	}
	return uint64(stat.Nlink), nil
}

// keepOwnership gives the replacement file the owner and group of the file
// it replaces. When they cannot be kept the save is refused and the old
// file stays as it was, as config.yaml does, instead of silently leaving
// the file in the saver's primary group.
func keepOwnership(name string, info fs.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	tmpInfo, err := os.Stat(name)
	if err != nil {
		return err
	}
	if tmpStat, ok := tmpInfo.Sys().(*syscall.Stat_t); ok && tmpStat.Uid == stat.Uid && tmpStat.Gid == stat.Gid {
		return nil
	}
	if err := os.Chown(name, int(stat.Uid), int(stat.Gid)); err != nil {
		return fmt.Errorf("the file is unchanged, because its owner and group cannot be kept on the replacement: %w", err)
	}
	return nil
}

// checkMountPoint reports whether the file is mounted on its own name, as a
// single-file bind mount in a container is: it then lives on a different
// device than the directory holding the name, and no other file can be
// renamed over it.
func checkMountPoint(target string, info fs.FileInfo) (bool, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return false, nil
	}
	dirInfo, err := os.Stat(filepath.Dir(target))
	if err != nil {
		return false, err
	}
	dirStat, ok := dirInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return false, nil
	}
	return stat.Dev != dirStat.Dev, nil
}
