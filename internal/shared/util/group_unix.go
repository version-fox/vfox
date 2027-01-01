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
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type groupOwnershipEntry struct {
	relative string
	gid      int
	mode     fs.FileMode
	info     os.FileInfo
	modTime  time.Time
	size     int64
	link     string
	identity string
}

// GroupOwnership is a snapshot used to undo group inheritance when an install
// moves a user's local files back after it fails.
type GroupOwnership struct {
	root    string
	entries []groupOwnershipEntry
}

var (
	restoreLchown   = os.Lchown
	restoreChmod    = os.Chmod
	CurrentGroupIDs = func() (map[int]struct{}, error) {
		groups := map[int]struct{}{
			os.Getegid(): {},
		}
		supplementary, err := os.Getgroups()
		if err != nil {
			return nil, err
		}
		for _, g := range supplementary {
			groups[g] = struct{}{}
		}
		return groups, nil
	}
)

// InheritGroup copies the group ownership of parent to path and every
// entry under it, best-effort. Renaming a directory into a setgid
// parent does not change its group, so a plugin moved into a shared
// plugin/ directory would otherwise keep its creator's group and other
// group members could not update or remove it.
func InheritGroup(path, parent string) error {
	return inheritGroup(path, parent, false, true)
}

// InheritGroupSetgid also sets setgid on inherited directories, so directories
// created beneath a moved payload inherit its shared group.
func InheritGroupSetgid(path, parent string) error {
	return inheritGroup(path, parent, true, true)
}

// InheritGroupAll inherits the parent group on every entry, including
// entries owned by groups the caller is not a member of.
func InheritGroupAll(path, parent string) error { return inheritGroup(path, parent, false, false) }

// InheritGroupSetgidAll is InheritGroupAll and also sets setgid on
// inherited directories.
func InheritGroupSetgidAll(path, parent string) error {
	return inheritGroup(path, parent, true, false)
}

func inheritGroup(path, parent string, setgidDirs, skipNonMember bool) error {
	info, err := os.Stat(parent)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	gid := int(stat.Gid)
	var memberGroups map[int]struct{}
	if skipNonMember {
		var err error
		memberGroups, err = CurrentGroupIDs()
		if err != nil {
			return err
		}
	}
	if err := inheritEntryGroup(path, gid, setgidDirs, memberGroups, skipNonMember); err != nil {
		return err
	}
	return filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == path {
			return nil
		}
		_ = inheritEntryGroup(p, gid, setgidDirs, memberGroups, skipNonMember)
		return nil
	})

}

func inheritEntryGroup(path string, gid int, setgidDirs bool, memberGroups map[int]struct{}, skipNonMember bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if ok {
		if _, member := memberGroups[int(stat.Gid)]; skipNonMember && !member && int(stat.Gid) != gid {
			return nil
		}
	}
	if !ok || int(stat.Gid) != gid {
		if err := os.Lchown(path, -1, gid); err != nil {
			return err
		}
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
	if info, statErr := os.Stat(root); statErr == nil && info.IsDir() {
		if resolved, resolveErr := filepath.EvalSymlinks(root); resolveErr == nil {
			root = resolved
		}
	}
	snapshot := GroupOwnership{root: root}
	err = filepath.WalkDir(root, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(entryPath)
		if err != nil {
			return nil
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		relative, err := filepath.Rel(root, entryPath)
		if err != nil {
			return err
		}
		entrySnapshot := groupOwnershipEntry{
			relative: relative,
			gid:      int(stat.Gid),
			mode:     info.Mode().Perm() | info.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky),
			info:     info,
			modTime:  info.ModTime(),
			size:     info.Size(),
			identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino),
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			entrySnapshot.link, _ = os.Readlink(entryPath)
		}
		snapshot.entries = append(snapshot.entries, entrySnapshot)
		return nil
	})
	return snapshot, err
}

// RestoreGroupOwnership restores the captured group and special mode bits only
// for entries that are still the same files or equivalent copies at their original
// paths. A copy made for a cross-device rollback has a new inode.
func RestoreGroupOwnership(snapshot GroupOwnership) error {
	var errs []error
	entries := make(map[string]groupOwnershipEntry, len(snapshot.entries))
	for _, entry := range snapshot.entries {
		entries[filepath.Clean(entry.relative)] = entry
		path := filepath.Join(snapshot.root, entry.relative)
		info, err := os.Lstat(path)
		if err != nil {
			if !os.IsNotExist(err) && !errors.Is(err, fs.ErrPermission) {
				errs = append(errs, err)
			}
			continue
		}
		if !os.SameFile(info, entry.info) && !equivalentGroupOwnershipEntry(info, entry, path) {
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			stat, ok := info.Sys().(*syscall.Stat_t)
			if ok && int(stat.Gid) != entry.gid {
				if err := restoreLchown(path, -1, entry.gid); err != nil {
					errs = append(errs, err)
				}
			}
			continue
		}
		currentGID := -1
		if stat, ok := info.Sys().(*syscall.Stat_t); ok {
			currentGID = int(stat.Gid)
		}
		if currentGID >= 0 && currentGID != entry.gid {
			if err := restoreLchown(path, -1, entry.gid); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		restored, err := os.Lstat(path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		restoredMode := restored.Mode().Perm() | restored.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)
		if restoredMode != entry.mode {
			if err := restoreChmod(path, entry.mode); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if err := restoreUntrackedGroupOwnership(snapshot.root, entries); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func restoreUntrackedGroupOwnership(root string, entries map[string]groupOwnershipEntry) error {
	var errs []error
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		relative = filepath.Clean(relative)
		if relative == "." {
			return nil
		}
		if trackedEntry, tracked := entries[relative]; tracked {
			info, err := os.Lstat(path)
			if err != nil {
				if !os.IsNotExist(err) && !errors.Is(err, fs.ErrPermission) {
					errs = append(errs, err)
				}
				return nil
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || trackedEntry.identity == "" || trackedEntry.identity == fmt.Sprintf("%d:%d", stat.Dev, stat.Ino) {
				return nil
			}
			// Replaced after the snapshot (for example by sed -i): it
			// inherited the shared group like a new file, so restore the
			// original group, preserving its own mode apart from setgid.
			if int(stat.Gid) != trackedEntry.gid {
				if err := restoreLchown(path, -1, trackedEntry.gid); err != nil && !errors.Is(err, fs.ErrPermission) {
					errs = append(errs, err)
				}
			}
			if info.Mode()&fs.ModeSymlink == 0 && info.Mode()&fs.ModeSetgid != 0 && trackedEntry.mode&fs.ModeSetgid == 0 {
				if err := restoreChmod(path, info.Mode()&^fs.ModeSetgid); err != nil && !errors.Is(err, fs.ErrPermission) {
					errs = append(errs, err)
				}
			}
			return nil
		}
		ancestor, ok := nearestSnapshotAncestor(relative, entries)
		if !ok {
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			if !os.IsNotExist(err) && !errors.Is(err, fs.ErrPermission) {
				errs = append(errs, err)
			}
			return nil
		}
		if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Gid) != ancestor.gid {
			if err := restoreLchown(path, -1, ancestor.gid); err != nil && !errors.Is(err, fs.ErrPermission) {
				errs = append(errs, err)
			}
		}
		if info.IsDir() && !ancestor.info.IsDir() {
			return nil
		}
		if info.IsDir() {
			mode := info.Mode()
			if ancestor.mode&fs.ModeSetgid == 0 {
				mode &^= fs.ModeSetgid
			}
			if mode != info.Mode() {
				if err := restoreChmod(path, mode); err != nil && !errors.Is(err, fs.ErrPermission) {
					errs = append(errs, err)
				}
			}
		}
		return nil
	})
	if err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func nearestSnapshotAncestor(relative string, entries map[string]groupOwnershipEntry) (groupOwnershipEntry, bool) {
	for {
		if entry, ok := entries[filepath.Clean(relative)]; ok {
			return entry, true
		}
		parent := filepath.Dir(relative)
		if parent == "." {
			break
		}
		relative = parent
	}
	if entry, ok := entries["."]; ok {
		return entry, true
	}
	return groupOwnershipEntry{}, false
}

func equivalentGroupOwnershipEntry(info os.FileInfo, entry groupOwnershipEntry, path string) bool {
	if (info.Mode()&fs.ModeSymlink != 0) != (entry.info.Mode()&fs.ModeSymlink != 0) {
		return false
	}
	if info.Mode().Type() != entry.info.Mode().Type() {
		return false
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		link, err := os.Readlink(path)
		return err == nil && link == entry.link
	}
	if info.IsDir() {
		return true
	}
	return info.Size() == entry.size && info.ModTime().Equal(entry.modTime)
}
