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
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

type groupOwnershipEntry struct {
	relative string
	gid      int
	special  fs.FileMode
	info     os.FileInfo
}

// GroupOwnership is a snapshot used to undo group inheritance when an install
// moves a user's local files back after it fails.
type GroupOwnership struct {
	root    string
	entries []groupOwnershipEntry
}

// InheritGroup copies the group ownership of parent to path and every
// entry under it, best-effort. Renaming a directory into a setgid
// parent does not change its group, so a plugin moved into a shared
// plugin/ directory would otherwise keep its creator's group and other
// group members could not update or remove it.
func InheritGroup(path, parent string) error {
	return inheritGroup(path, parent, false)
}

// InheritGroupSetgid also sets setgid on inherited directories, so directories
// created beneath a moved payload inherit its shared group.
func InheritGroupSetgid(path, parent string) error {
	return inheritGroup(path, parent, true)
}

func inheritGroup(path, parent string, setgidDirs bool) error {
	info, err := os.Stat(parent)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	gid := int(stat.Gid)
	if err := inheritEntryGroup(path, gid, setgidDirs); err != nil {
		return err
	}
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == path {
			return nil
		}
		_ = inheritEntryGroup(p, gid, setgidDirs)
		return nil
	})
}

func inheritEntryGroup(path string, gid int, setgidDirs bool) error {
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
	if setgidDirs && info.IsDir() {
		mode |= fs.ModeSetgid
	}
	return os.Chmod(path, mode)
}

// SnapshotGroupOwnership records the group and special mode bits of path and
// its contents so a failed move can restore the source entries after moving them
// back. Entries replaced at their original paths are left alone.
func SnapshotGroupOwnership(path string) (GroupOwnership, error) {
	root, err := filepath.Abs(path)
	if err != nil {
		return GroupOwnership{}, err
	}
	snapshot := GroupOwnership{root: root}
	err = filepath.WalkDir(root, func(entryPath string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(entryPath)
		if err != nil {
			return err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		relative, err := filepath.Rel(root, entryPath)
		if err != nil {
			return err
		}
		snapshot.entries = append(snapshot.entries, groupOwnershipEntry{
			relative: relative,
			gid:      int(stat.Gid),
			special:  info.Mode() & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky),
			info:     info,
		})
		return nil
	})
	return snapshot, err
}

// RestoreGroupOwnership restores the captured group and special mode bits only
// for entries that are still the same files at their original paths.
func RestoreGroupOwnership(snapshot GroupOwnership) error {
	var errs []error
	for _, entry := range snapshot.entries {
		path := filepath.Join(snapshot.root, entry.relative)
		info, err := os.Lstat(path)
		if err != nil {
			if !os.IsNotExist(err) {
				errs = append(errs, err)
			}
			continue
		}
		if !os.SameFile(info, entry.info) {
			continue
		}
		if err := os.Lchown(path, -1, entry.gid); err != nil {
			errs = append(errs, err)
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		mode := info.Mode().Perm() | entry.special
		if err := os.Chmod(path, mode); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
