//go:build !windows

// Copyright 2026 vfox project contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// InheritGroup copies the group ownership of parent to path and every
// entry under it, best-effort. Renaming a directory into a setgid
// parent does not change its group, so a plugin moved into a shared
// plugin/ directory would otherwise keep its creator's group and other
// group members could not update or remove it.
func InheritGroup(path, parent string) error {
	info, err := os.Stat(parent)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	gid := int(stat.Gid)
	if err := inheritEntryGroup(path, gid); err != nil {
		return err
	}
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == path {
			return nil
		}
		_ = inheritEntryGroup(p, gid)
		return nil
	})
}

func inheritEntryGroup(path string, gid int) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if err := os.Lchown(path, -1, gid); err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	mode := info.Mode().Perm() | info.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)
	return os.Chmod(path, mode)
}
