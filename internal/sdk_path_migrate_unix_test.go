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
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/config"
)

type fakeFileInfo struct {
	name string
	mode fs.FileMode
	sys  any
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeFileInfo) Sys() any           { return f.sys }

// Regression test for review point 2: a destination root created by vfox
// inherits the owner, group, and mode of the old root (within one filesystem
// and across filesystems); when chown fails, it keeps the group and mode
// (including setgid), and drops setgid if chgrp also fails.
func TestMigrateCreatedDestRootPreservesOwnerGroupAndMode(t *testing.T) {
	t.Run("preserveOwner keeps setgid on dir when chgrp succeeds and drops it when chgrp fails", func(t *testing.T) {
		info := fakeFileInfo{
			name: "cache",
			mode: fs.ModeDir | 0775 | os.ModeSetgid,
			sys:  &syscall.Stat_t{Uid: 0, Gid: 42},
		}
		origMode := copyMode(info.Mode())

		type chownCall struct {
			uid, gid int
		}
		for _, tc := range []struct {
			name      string
			chown     func(string, int, int) error
			wantCalls []chownCall
			wantMode  fs.FileMode
		}{
			{
				name:      "owner and group preserved",
				chown:     func(string, int, int) error { return nil },
				wantCalls: []chownCall{{0, 42}},
				wantMode:  0775 | os.ModeSetgid,
			},
			{
				name: "owner fails but group preserved keeps setgid",
				chown: func(_ string, uid, _ int) error {
					if uid != -1 {
						return os.ErrPermission
					}
					return nil
				},
				wantCalls: []chownCall{{0, 42}, {-1, 42}},
				wantMode:  0775 | os.ModeSetgid,
			},
			{
				name:      "both owner and group fail drops setgid",
				chown:     func(string, int, int) error { return os.ErrPermission },
				wantCalls: []chownCall{{0, 42}, {-1, 42}},
				wantMode:  0775,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var gotCalls []chownCall
				prevChown := chownEntry
				chownEntry = func(path string, uid, gid int) error {
					gotCalls = append(gotCalls, chownCall{uid: uid, gid: gid})
					return tc.chown(path, uid, gid)
				}
				t.Cleanup(func() { chownEntry = prevChown })

				gotMode := preserveOwner("/dest", info, origMode)
				if !slices.Equal(gotCalls, tc.wantCalls) {
					t.Fatalf("chown calls = %+v, want %+v", gotCalls, tc.wantCalls)
				}
				if gotMode != tc.wantMode {
					t.Fatalf("preserveOwner mode = %v (%o), want %v (%o)", gotMode, gotMode, tc.wantMode, tc.wantMode)
				}
			})
		}
	})

	for _, crossDevice := range []bool{false, true} {
		modeName := "same-fs"
		if crossDevice {
			modeName = "cross-fs"
		}
		t.Run(modeName+" creates dest with source owner, group, and mode", func(t *testing.T) {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
			if err := os.Chmod(installs, 0775|os.ModeSetgid|os.ModeSticky); err != nil {
				t.Fatal(err)
			}
			srcInfo, err := os.Stat(installs)
			if err != nil {
				t.Fatal(err)
			}
			srcUID, srcGID, ok := ownerOf(srcInfo)
			if !ok {
				t.Fatal("ownerOf(installs) = false on Unix")
			}
			wantMode := copyMode(srcInfo.Mode())

			type chownCall struct {
				path     string
				uid, gid int
			}
			var destChowns []chownCall
			dest := filepath.Join(root, "moved")
			prevChown := chownEntry
			chownEntry = func(path string, uid, gid int) error {
				if path == dest {
					destChowns = append(destChowns, chownCall{path: path, uid: uid, gid: gid})
				}
				return prevChown(path, uid, gid)
			}
			t.Cleanup(func() { chownEntry = prevChown })

			if crossDevice {
				prevRename := renameEntry
				renameEntry = func(oldPath, newPath string) error {
					return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
				}
				t.Cleanup(func() { renameEntry = prevRename })
			}
			silenceInstallRootRewrite(t)

			if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
				t.Fatalf("MigrateSdkPath: %v", err)
			}
			if len(destChowns) != 1 || destChowns[0].uid != srcUID || destChowns[0].gid != srcGID {
				t.Fatalf("dest chown calls = %+v, want [(%s, %d, %d)]", destChowns, dest, srcUID, srcGID)
			}
			dstInfo, err := os.Stat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if gotMode := copyMode(dstInfo.Mode()); gotMode != wantMode {
				t.Fatalf("dest mode = %v (%o), want %v (%o)", gotMode, gotMode, wantMode, wantMode)
			}
		})
	}

	t.Run("does not alter mode of pre-existing dest root", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		if err := os.Chmod(installs, 0775); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(root, "existing-dest")
		if err := os.MkdirAll(dest, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dest, 0700); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath: %v", err)
		}
		dstInfo, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := dstInfo.Mode().Perm(); got != 0700 {
			t.Fatalf("existing dest perm = %o, want 0700 (unchanged)", got)
		}
	})

	t.Run("end-to-end fallback keeps setgid when chgrp succeeds and drops setgid when both fail", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			allowChgrp bool
			wantSetgid bool
		}{
			{name: "chown fails chgrp succeeds keeps setgid", allowChgrp: true, wantSetgid: true},
			{name: "chown and chgrp both fail drops setgid", allowChgrp: false, wantSetgid: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				installs := filepath.Join(root, "cache")
				writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
				if err := os.Chmod(installs, 0775|os.ModeSetgid); err != nil {
					t.Fatal(err)
				}
				srcInfo, err := os.Stat(installs)
				if err != nil {
					t.Fatal(err)
				}
				srcHasSetgid := srcInfo.Mode()&os.ModeSetgid != 0

				dest := filepath.Join(root, "moved")
				var destChownCalls [][2]int
				prevChown := chownEntry
				chownEntry = func(path string, uid, gid int) error {
					if path == dest {
						destChownCalls = append(destChownCalls, [2]int{uid, gid})
						if uid != -1 {
							return os.ErrPermission
						}
						if !tc.allowChgrp {
							return os.ErrPermission
						}
					}
					return prevChown(path, uid, gid)
				}
				t.Cleanup(func() { chownEntry = prevChown })
				silenceInstallRootRewrite(t)

				if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
					t.Fatalf("MigrateSdkPath: %v", err)
				}
				srcUID, srcGID, ok := ownerOf(srcInfo)
				if !ok {
					t.Fatal("ownerOf(installs) = false on Unix")
				}
				wantChowns := [][2]int{{srcUID, srcGID}, {-1, srcGID}}
				if !slices.Equal(destChownCalls, wantChowns) {
					t.Fatalf("dest chown calls = %v, want %v", destChownCalls, wantChowns)
				}
				dstInfo, err := os.Stat(dest)
				if err != nil {
					t.Fatal(err)
				}
				if got := dstInfo.Mode().Perm(); got != 0775 {
					t.Fatalf("dest perm = %o, want 0775", got)
				}
				if srcHasSetgid {
					gotSetgid := dstInfo.Mode()&os.ModeSetgid != 0
					if gotSetgid != tc.wantSetgid {
						t.Fatalf("dest setgid = %v, want %v (mode=%v)", gotSetgid, tc.wantSetgid, dstInfo.Mode())
					}
				}
			})
		}
	})
}

func buildTestPOSIXACL(groupObjPerm uint16) []byte {
	// Linux posix_acl_xattr format: 4-byte LE version (2) + 8-byte entries
	// {tag uint16, perm uint16, id uint32}.
	type entry struct {
		tag  uint16
		perm uint16
		id   uint32
	}
	entries := []entry{
		{tag: 0x0001, perm: 7, id: 0xffffffff}, // ACL_USER_OBJ
		{tag: 0x0002, perm: 7, id: 1001},       // ACL_USER
		{tag: 0x0004, perm: groupObjPerm, id: 0xffffffff},
		{tag: 0x0010, perm: 7, id: 0xffffffff}, // ACL_MASK
		{tag: 0x0020, perm: 5, id: 0xffffffff}, // ACL_OTHER
	}
	buf := make([]byte, 4+8*len(entries))
	binary.LittleEndian.PutUint32(buf[:4], 2)
	for i, e := range entries {
		off := 4 + 8*i
		binary.LittleEndian.PutUint16(buf[off:off+2], e.tag)
		binary.LittleEndian.PutUint16(buf[off+2:off+4], e.perm)
		binary.LittleEndian.PutUint32(buf[off+4:off+8], e.id)
	}
	return buf
}

// Regression test for review point 3: cross-device copies preserve extended
// attributes (after chown and chmod so capabilities are not cleared), ignore
// ENOTSUP/EOPNOTSUPP for ordinary user.* attributes, and never silently drop
// POSIX ACLs (refusing in a pre-flight check before anything moves when the
// destination rejects setting an ACL, and narrowing group bits on failure).
func TestMigrateCrossDevicePreservesXattrsCapabilitiesAndACLs(t *testing.T) {
	t.Run("preserves real extended attributes on files, read-only entries, dirs, and symlinks", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		roDir := filepath.Join(ver, "ro-dir")
		if err := os.MkdirAll(roDir, 0755); err != nil {
			t.Fatal(err)
		}
		roFile := filepath.Join(roDir, "ro.txt")
		if err := os.WriteFile(roFile, []byte("read-only"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := platformSetXattr(roFile, "user.vfox.file", []byte("file-val"), false); err != nil {
			if isXattrUnsupportedErr(err) {
				t.Skipf("filesystem does not support user xattrs: %v", err)
			}
			t.Fatal(err)
		}
		if err := platformSetXattr(roDir, "user.vfox.dir", []byte("dir-val"), false); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(ver, "sym")
		if err := os.Symlink("ro-dir/ro.txt", link); err != nil {
			t.Fatal(err)
		}
		hasLinkXattr := false
		if err := platformSetXattr(link, "user.vfox.link", []byte("link-val"), true); err == nil {
			hasLinkXattr = true
		}

		// Make file 0444 and dir 0555 after setting xattrs so copyEntry must
		// restore xattrs even on read-only entries.
		if err := os.Chmod(roFile, 0444); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(roDir, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(roDir, 0755)
			_ = os.Chmod(roFile, 0644)
		})

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath with real xattrs: %v", err)
		}

		movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
		movedRoDir := filepath.Join(movedVer, "ro-dir")
		movedRoFile := filepath.Join(movedRoDir, "ro.txt")
		movedLink := filepath.Join(movedVer, "sym")
		t.Cleanup(func() {
			_ = os.Chmod(movedRoDir, 0755)
			_ = os.Chmod(movedRoFile, 0644)
		})

		if got, found, err := platformGetXattr(movedRoFile, "user.vfox.file", false); err != nil || !found || string(got) != "file-val" {
			t.Errorf("moved file xattr = (%q, %v, %v), want (\"file-val\", true, nil)", got, found, err)
		}
		if got, found, err := platformGetXattr(movedRoDir, "user.vfox.dir", false); err != nil || !found || string(got) != "dir-val" {
			t.Errorf("moved dir xattr = (%q, %v, %v), want (\"dir-val\", true, nil)", got, found, err)
		}
		if hasLinkXattr {
			if got, found, err := platformGetXattr(movedLink, "user.vfox.link", true); err != nil || !found || string(got) != "link-val" {
				t.Errorf("moved symlink xattr = (%q, %v, %v), want (\"link-val\", true, nil)", got, found, err)
			}
		}
		if info, err := os.Lstat(movedRoFile); err != nil || info.Mode().Perm() != 0444 {
			t.Errorf("moved ro file mode = %v, %v; want 0444", info, err)
		}
		if info, err := os.Lstat(movedRoDir); err != nil || info.Mode().Perm() != 0555 {
			t.Errorf("moved ro dir mode = %v, %v; want 0555", info, err)
		}
	})

	t.Run("copies POSIX access ACL before chmod and security.capability after chown and chmod", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		prog := filepath.Join(ver, "prog")
		if err := os.WriteFile(prog, []byte("bin"), 0755); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(root, "moved")
		movedProg := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "prog")

		aclBytes := buildTestPOSIXACL(5)
		capBytes := []byte{0x01, 0x00, 0x00, 0x02}
		userBytes := []byte("note-value")

		var progEvents []string
		prevChown := chownEntry
		chownEntry = func(path string, uid, gid int) error {
			if path == movedProg {
				progEvents = append(progEvents, "chown")
			}
			return prevChown(path, uid, gid)
		}
		t.Cleanup(func() { chownEntry = prevChown })

		prevChmod := chmodEntry
		chmodEntry = func(path string, mode fs.FileMode) error {
			if path == movedProg {
				progEvents = append(progEvents, "chmod")
			}
			return prevChmod(path, mode)
		}
		t.Cleanup(func() { chmodEntry = prevChmod })

		prevList := listXattrsEntry
		listXattrsEntry = func(path string, isSymlink bool) ([]string, error) {
			if path == prog {
				return []string{fileCapabilityXattr, "user.note", posixACLAccessXattr}, nil
			}
			if path == ver {
				return []string{posixACLDefaultXattr}, nil
			}
			return nil, nil
		}
		t.Cleanup(func() { listXattrsEntry = prevList })

		prevGet := getXattrEntry
		getXattrEntry = func(path, name string, isSymlink bool) ([]byte, bool, error) {
			if path == prog {
				switch name {
				case fileCapabilityXattr:
					return capBytes, true, nil
				case posixACLAccessXattr:
					return aclBytes, true, nil
				case "user.note":
					return userBytes, true, nil
				}
			}
			if path == ver && name == posixACLDefaultXattr {
				return aclBytes, true, nil
			}
			return nil, false, nil
		}
		t.Cleanup(func() { getXattrEntry = prevGet })

		written := map[string]map[string][]byte{}
		prevSet := setXattrEntry
		setXattrEntry = func(path, name string, data []byte, isSymlink bool) error {
			if path == movedProg {
				progEvents = append(progEvents, "setxattr:"+name)
			}
			if written[path] == nil {
				written[path] = map[string][]byte{}
			}
			written[path][name] = append([]byte(nil), data...)
			return nil
		}
		t.Cleanup(func() { setXattrEntry = prevSet })

		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath: %v", err)
		}

		wantEvents := []string{
			"chown",
			"setxattr:user.note",
			"setxattr:" + posixACLAccessXattr,
			"chmod",
			"setxattr:" + fileCapabilityXattr,
		}
		if !slices.Equal(progEvents, wantEvents) {
			t.Fatalf("prog attr sequence = %v, want %v", progEvents, wantEvents)
		}
		if !slices.Equal(written[movedProg][fileCapabilityXattr], capBytes) {
			t.Fatalf("security.capability data mismatch")
		}
		if !slices.Equal(written[movedProg][posixACLAccessXattr], aclBytes) {
			t.Fatalf("system.posix_acl_access data mismatch")
		}
		movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
		if !slices.Equal(written[movedVer][posixACLDefaultXattr], aclBytes) {
			t.Fatalf("system.posix_acl_default on dir not copied")
		}
	})

	t.Run("ignores ENOTSUP and EOPNOTSUPP for user.* xattrs", func(t *testing.T) {
		for _, errVal := range []error{syscall.ENOTSUP, syscall.EOPNOTSUPP} {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
			file := filepath.Join(ver, "keep.txt")

			prevList := listXattrsEntry
			listXattrsEntry = func(path string, _ bool) ([]string, error) {
				if path == file {
					return []string{"user.custom"}, nil
				}
				return nil, nil
			}
			prevGet := getXattrEntry
			getXattrEntry = func(path, name string, _ bool) ([]byte, bool, error) {
				if path == file && name == "user.custom" {
					return []byte("v"), true, nil
				}
				return nil, false, nil
			}
			prevSet := setXattrEntry
			setXattrEntry = func(string, string, []byte, bool) error {
				return errVal
			}
			prevRename := renameEntry
			renameEntry = func(oldPath, newPath string) error {
				return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
			}
			silenceInstallRootRewrite(t)

			dest := filepath.Join(root, "moved")
			err := migrateManager(t, installs).MigrateSdkPath(dest)

			listXattrsEntry = prevList
			getXattrEntry = prevGet
			setXattrEntry = prevSet
			renameEntry = prevRename

			if err != nil {
				t.Fatalf("MigrateSdkPath with user.* %v failed: %v", errVal, err)
			}
		}
	})

	for _, aclAttr := range []string{posixACLAccessXattr, posixACLDefaultXattr} {
		t.Run("pre-flight refuses before anything moves when dest rejects "+aclAttr, func(t *testing.T) {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
			writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
			targetEntry := filepath.Join(ver, "keep.txt")
			if aclAttr == posixACLDefaultXattr {
				targetEntry = ver
			}

			prevList := listXattrsEntry
			listXattrsEntry = func(path string, _ bool) ([]string, error) {
				if path == targetEntry {
					return []string{aclAttr}, nil
				}
				return nil, nil
			}
			t.Cleanup(func() { listXattrsEntry = prevList })

			prevGet := getXattrEntry
			getXattrEntry = func(path, name string, _ bool) ([]byte, bool, error) {
				if path == targetEntry && name == aclAttr {
					return buildTestPOSIXACL(5), true, nil
				}
				return nil, false, nil
			}
			t.Cleanup(func() { getXattrEntry = prevGet })

			prevSet := setXattrEntry
			setXattrEntry = func(_, name string, _ []byte, _ bool) error {
				if isPOSIXACLXattr(name) {
					return syscall.ENOTSUP
				}
				return nil
			}
			t.Cleanup(func() { setXattrEntry = prevSet })

			prevSameFS := sameFilesystem
			sameFilesystem = func(string, string) bool { return false }
			t.Cleanup(func() { sameFilesystem = prevSameFS })

			renameCalled := false
			prevRename := renameEntry
			renameEntry = func(oldPath, newPath string) error {
				renameCalled = true
				return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
			}
			t.Cleanup(func() { renameEntry = prevRename })
			silenceInstallRootRewrite(t)

			dest := filepath.Join(root, "noacl-dest")
			m := migrateManager(t, installs)
			err := m.MigrateSdkPath(dest)
			if err == nil || !strings.Contains(err.Error(), aclAttr) {
				t.Fatalf("MigrateSdkPath with unsupported %s = %v, want refusal naming %s", aclAttr, err, aclAttr)
			}
			if renameCalled {
				t.Fatal("renameEntry was called despite pre-flight POSIX ACL refusal")
			}
			if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
				t.Fatalf("dest %s was created despite pre-flight refusal: %v", dest, statErr)
			}
			if _, statErr := os.Lstat(filepath.Join(installs, sdkRootMigratingToName)); !os.IsNotExist(statErr) {
				t.Fatalf("source marker was written despite pre-flight refusal: %v", statErr)
			}
			if _, statErr := os.Lstat(m.RuntimeEnvContext.PathMeta.User.Config); !os.IsNotExist(statErr) {
				t.Fatalf("config was written despite pre-flight refusal: %v", statErr)
			}
			for _, name := range []string{"alpha", "beta"} {
				if _, statErr := os.Stat(filepath.Join(installs, name)); statErr != nil {
					t.Fatalf("source %s missing after refusal: %v", name, statErr)
				}
			}
		})
	}

	t.Run("narrows group bits to ACL_GROUP_OBJ and returns error if ACL set fails during writeXattrs", func(t *testing.T) {
		dir := t.TempDir()
		dst := filepath.Join(dir, "file")
		if err := os.WriteFile(dst, []byte("x"), 0770); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dst, 0770); err != nil {
			t.Fatal(err)
		}
		prevSet := setXattrEntry
		setXattrEntry = func(string, string, []byte, bool) error {
			return syscall.ENOTSUP
		}
		t.Cleanup(func() { setXattrEntry = prevSet })

		// ACL mask widened group bits to 070 (rwx), but ACL_GROUP_OBJ is 050 (r-x).
		acl := buildTestPOSIXACL(5)
		err := writeXattrs(dst, []xattrPair{{name: posixACLAccessXattr, data: acl}}, false, 0770)
		if err == nil {
			t.Fatal("writeXattrs succeeded on ENOTSUP for POSIX ACL, want error")
		}
		info, statErr := os.Stat(dst)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if got := info.Mode().Perm(); got != 0750 {
			t.Fatalf("mode after failed ACL set = %o, want 0750 (narrowed to ACL_GROUP_OBJ)", got)
		}
	})

	t.Run("preserves symlink modification and access times without altering target times", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		subDir := filepath.Join(ver, "sub")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(ver, "target.txt")
		if err := os.WriteFile(target, []byte("target"), 0644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(ver, "sym")
		if err := os.Symlink("target.txt", link); err != nil {
			t.Fatal(err)
		}
		alphaDir := filepath.Join(installs, "alpha")

		targetAtime := time.Date(2021, 7, 1, 10, 0, 0, 0, time.UTC)
		targetMtime := time.Date(2021, 7, 1, 12, 0, 0, 0, time.UTC)
		linkAtime := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
		linkMtime := time.Date(2020, 2, 3, 7, 8, 9, 0, time.UTC)
		dirAtime := time.Date(2019, 4, 5, 6, 7, 8, 0, time.UTC)
		dirMtime := time.Date(2019, 4, 5, 9, 10, 11, 0, time.UTC)
		alphaAtime := time.Date(2018, 3, 4, 5, 6, 7, 0, time.UTC)
		alphaMtime := time.Date(2018, 3, 4, 8, 9, 10, 0, time.UTC)

		if err := os.Chtimes(target, targetAtime, targetMtime); err != nil {
			t.Fatal(err)
		}
		if err := platformSetSymlinkTimes(link, linkAtime, linkMtime); err != nil {
			t.Fatalf("platformSetSymlinkTimes: %v", err)
		}
		if err := os.Chtimes(subDir, dirAtime, dirMtime); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(alphaDir, alphaAtime, alphaMtime); err != nil {
			t.Fatal(err)
		}
		srcLinkInfo, err := os.Lstat(link)
		if err != nil {
			t.Fatal(err)
		}
		if !srcLinkInfo.ModTime().UTC().Truncate(time.Second).Equal(linkMtime) {
			t.Skipf("filesystem does not preserve symlink times (got %v, want %v)", srcLinkInfo.ModTime(), linkMtime)
		}
		checkAtime := fileAtime(srcLinkInfo).UTC().Truncate(time.Second).Equal(linkAtime)

		// Force cross-filesystem pre-flight walks (findSourcePOSIXACLs) as well
		// as cross-device copying so directory and symlink atimes must survive
		// managedInstallRootEntries, findSourcePOSIXACLs, acquireMigrateInstallLocks,
		// copyEntry, and rewritePayloadLinks.
		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath: %v", err)
		}

		movedAlphaDir := filepath.Join(dest, "alpha")
		movedVer := filepath.Join(movedAlphaDir, "v-1.0.0", "alpha-1.0.0")
		dstLinkInfo, err := os.Lstat(filepath.Join(movedVer, "sym"))
		if err != nil {
			t.Fatal(err)
		}
		if got := dstLinkInfo.ModTime().UTC().Truncate(time.Second); !got.Equal(linkMtime) {
			t.Errorf("moved symlink mtime = %v, want %v", got, linkMtime)
		}
		if checkAtime {
			if got := fileAtime(dstLinkInfo).UTC().Truncate(time.Second); !got.Equal(linkAtime) {
				t.Errorf("moved symlink atime = %v, want %v", got, linkAtime)
			}
		}
		dstTargetInfo, err := os.Lstat(filepath.Join(movedVer, "target.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if got := dstTargetInfo.ModTime().UTC().Truncate(time.Second); !got.Equal(targetMtime) {
			t.Errorf("moved target mtime = %v, want %v (symlink time update must not follow link)", got, targetMtime)
		}
		if checkAtime {
			if got := fileAtime(dstTargetInfo).UTC().Truncate(time.Second); !got.Equal(targetAtime) {
				t.Errorf("moved target atime = %v, want %v", got, targetAtime)
			}
		}
		dstSubDirInfo, err := os.Lstat(filepath.Join(movedVer, "sub"))
		if err != nil {
			t.Fatal(err)
		}
		if got := dstSubDirInfo.ModTime().UTC().Truncate(time.Second); !got.Equal(dirMtime) {
			t.Errorf("moved subdir mtime = %v, want %v", got, dirMtime)
		}
		if checkAtime {
			if got := fileAtime(dstSubDirInfo).UTC().Truncate(time.Second); !got.Equal(dirAtime) {
				t.Errorf("moved subdir atime = %v, want %v", got, dirAtime)
			}
		}
		dstAlphaInfo, err := os.Lstat(movedAlphaDir)
		if err != nil {
			t.Fatal(err)
		}
		if got := dstAlphaInfo.ModTime().UTC().Truncate(time.Second); !got.Equal(alphaMtime) {
			t.Errorf("moved alpha dir mtime = %v, want %v", got, alphaMtime)
		}
		if checkAtime {
			if got := fileAtime(dstAlphaInfo).UTC().Truncate(time.Second); !got.Equal(alphaAtime) {
				t.Errorf("moved alpha dir atime = %v, want %v", got, alphaAtime)
			}
		}
	})

	t.Run("ignores EPERM for trusted and security namespaces only when unprivileged", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			asRoot  bool
			attrs   []string
			wantErr bool
		}{
			{
				name:    "unprivileged ignores EPERM on trusted and security namespaces",
				asRoot:  false,
				attrs:   []string{"trusted.vfox", "security.selinux", fileCapabilityXattr},
				wantErr: false,
			},
			{
				name:    "root fails on EPERM for security.capability",
				asRoot:  true,
				attrs:   []string{fileCapabilityXattr},
				wantErr: true,
			},
			{
				name:    "root fails on EPERM for trusted namespace",
				asRoot:  true,
				attrs:   []string{"trusted.vfox"},
				wantErr: true,
			},
			{
				name:    "unprivileged fails on EPERM for user namespace",
				asRoot:  false,
				attrs:   []string{"user.custom"},
				wantErr: true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				installs := filepath.Join(root, "cache")
				ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
				file := filepath.Join(ver, "keep.txt")

				prevRoot := runningAsRoot
				runningAsRoot = func() bool { return tc.asRoot }
				t.Cleanup(func() { runningAsRoot = prevRoot })

				prevList := listXattrsEntry
				listXattrsEntry = func(path string, _ bool) ([]string, error) {
					if path == file {
						return tc.attrs, nil
					}
					return nil, nil
				}
				t.Cleanup(func() { listXattrsEntry = prevList })

				prevGet := getXattrEntry
				getXattrEntry = func(path, name string, _ bool) ([]byte, bool, error) {
					if path == file && slices.Contains(tc.attrs, name) {
						return []byte("val"), true, nil
					}
					return nil, false, nil
				}
				t.Cleanup(func() { getXattrEntry = prevGet })

				prevSet := setXattrEntry
				setXattrEntry = func(string, string, []byte, bool) error {
					return syscall.EPERM
				}
				t.Cleanup(func() { setXattrEntry = prevSet })

				prevRename := renameEntry
				renameEntry = func(oldPath, newPath string) error {
					return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
				}
				t.Cleanup(func() { renameEntry = prevRename })
				silenceInstallRootRewrite(t)

				err := migrateManager(t, installs).MigrateSdkPath(filepath.Join(root, "moved"))
				if tc.wantErr && err == nil {
					t.Fatalf("MigrateSdkPath succeeded for %s, want error", tc.name)
				}
				if !tc.wantErr && err != nil {
					t.Fatalf("MigrateSdkPath failed for %s: %v", tc.name, err)
				}
			})
		}
	})

	t.Run("preserves real POSIX ACL on filesystems that support system.posix_acl_access", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("Linux system.posix_acl_access xattr test runs only on Linux")
		}
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		file := filepath.Join(ver, "acl.txt")
		if err := os.WriteFile(file, []byte("acl"), 0644); err != nil {
			t.Fatal(err)
		}
		wantACL := buildTestPOSIXACL(5)
		if err := platformSetXattr(file, posixACLAccessXattr, wantACL, false); err != nil {
			if isXattrUnsupportedErr(err) || isXattrPermErr(err) {
				t.Skipf("filesystem does not support POSIX ACL xattrs: %v", err)
			}
			t.Fatal(err)
		}

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath with real POSIX ACL: %v", err)
		}
		movedFile := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "acl.txt")
		gotACL, found, err := platformGetXattr(movedFile, posixACLAccessXattr, false)
		if err != nil || !found || !slices.Equal(gotACL, wantACL) {
			t.Fatalf("moved POSIX ACL = (%x, %v, %v), want (%x, true, nil)", gotACL, found, err, wantACL)
		}
	})

	t.Run("defers destination root default POSIX ACL until after copying without stripping destination ACLs", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		dest := filepath.Join(root, "moved")
		movedKeep := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")
		defaultACL := buildTestPOSIXACL(5)

		var events []string
		prevList := listXattrsEntry
		listXattrsEntry = func(path string, _ bool) ([]string, error) {
			if path == installs {
				return []string{posixACLDefaultXattr}, nil
			}
			return nil, nil
		}
		t.Cleanup(func() { listXattrsEntry = prevList })

		prevGet := getXattrEntry
		getXattrEntry = func(path, name string, _ bool) ([]byte, bool, error) {
			if path == installs && name == posixACLDefaultXattr {
				return defaultACL, true, nil
			}
			return nil, false, nil
		}
		t.Cleanup(func() { getXattrEntry = prevGet })

		prevSet := setXattrEntry
		setXattrEntry = func(path, name string, _ []byte, _ bool) error {
			if path == dest && name == posixACLDefaultXattr {
				// When the default ACL is set on dest, the copied file must
				// already exist so it did not inherit the old root's default ACL.
				if _, err := os.Stat(movedKeep); err != nil {
					t.Errorf("dest received %s before %s was copied: %v", name, movedKeep, err)
				}
				events = append(events, "set-dest-default-acl")
			}
			return nil
		}
		t.Cleanup(func() { setXattrEntry = prevSet })

		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath: %v", err)
		}
		_ = ver
		wantEvents := []string{"set-dest-default-acl"}
		if !slices.Equal(events, wantEvents) {
			t.Fatalf("ACL events = %v, want %v", events, wantEvents)
		}
	})

	t.Run("keeps POSIX ACLs granted by pre-existing destination or destination parent", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("Linux system.posix_acl_default xattr test runs only on Linux")
		}
		defaultACL := buildTestPOSIXACL(5)

		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		// Pre-existing destination with a default POSIX ACL grants that ACL
		// to copied files and subdirectories whose sources have no ACL.
		root1 := t.TempDir()
		installs1 := filepath.Join(root1, "cache")
		writeFakeSdkVersion(t, installs1, "alpha", "1.0.0", "alpha-data")
		dest1 := filepath.Join(root1, "existing-dest")
		if err := os.MkdirAll(dest1, 0755); err != nil {
			t.Fatal(err)
		}
		if err := platformSetXattr(dest1, posixACLDefaultXattr, defaultACL, false); err != nil {
			if isXattrUnsupportedErr(err) || isXattrPermErr(err) {
				t.Skipf("filesystem does not support POSIX default ACL xattrs: %v", err)
			}
			t.Fatal(err)
		}
		if err := migrateManager(t, installs1).MigrateSdkPath(dest1); err != nil {
			t.Fatalf("MigrateSdkPath into pre-existing dest with default ACL: %v", err)
		}
		movedFile1 := filepath.Join(dest1, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")
		if _, found, err := platformGetXattr(movedFile1, posixACLAccessXattr, false); err != nil || !found {
			t.Errorf("copied file %s lost destination-granted %s (found=%v, err=%v)", movedFile1, posixACLAccessXattr, found, err)
		}
		movedDir1 := filepath.Join(dest1, "alpha", "v-1.0.0", "alpha-1.0.0")
		if got, found, err := platformGetXattr(movedDir1, posixACLDefaultXattr, false); err != nil || !found || !slices.Equal(got, defaultACL) {
			t.Errorf("copied dir %s %s = (%x, %v, %v), want (%x, true, nil)", movedDir1, posixACLDefaultXattr, got, found, err, defaultACL)
		}

		// Newly-created destination under a parent with a default POSIX ACL
		// keeps that default ACL on dest and on copied entries when the old
		// root has no ACL of its own.
		root2 := t.TempDir()
		installs2 := filepath.Join(root2, "cache")
		writeFakeSdkVersion(t, installs2, "beta", "2.0.0", "beta-data")
		parent2 := filepath.Join(root2, "shared-parent")
		if err := os.MkdirAll(parent2, 0755); err != nil {
			t.Fatal(err)
		}
		if err := platformSetXattr(parent2, posixACLDefaultXattr, defaultACL, false); err != nil {
			t.Fatal(err)
		}
		dest2 := filepath.Join(parent2, "moved")
		if err := migrateManager(t, installs2).MigrateSdkPath(dest2); err != nil {
			t.Fatalf("MigrateSdkPath under parent with default ACL: %v", err)
		}
		if got, found, err := platformGetXattr(dest2, posixACLDefaultXattr, false); err != nil || !found || !slices.Equal(got, defaultACL) {
			t.Errorf("created dest %s %s = (%x, %v, %v), want (%x, true, nil)", dest2, posixACLDefaultXattr, got, found, err, defaultACL)
		}
		movedFile2 := filepath.Join(dest2, "beta", "v-2.0.0", "beta-2.0.0", "keep.txt")
		if _, found, err := platformGetXattr(movedFile2, posixACLAccessXattr, false); err != nil || !found {
			t.Errorf("copied file %s lost parent-granted %s (found=%v, err=%v)", movedFile2, posixACLAccessXattr, found, err)
		}
	})

	t.Run("copied file does not inherit POSIX default ACL added to old root after creation", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("Linux system.posix_acl_default xattr test runs only on Linux")
		}
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		plain := filepath.Join(ver, "plain.txt")
		if err := os.WriteFile(plain, []byte("plain"), 0640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(plain, 0640); err != nil {
			t.Fatal(err)
		}
		// Add a default ACL to the old root AFTER plain.txt already exists, so
		// plain.txt itself carries no POSIX ACL.
		defaultACL := buildTestPOSIXACL(5)
		if err := platformSetXattr(installs, posixACLDefaultXattr, defaultACL, false); err != nil {
			if isXattrUnsupportedErr(err) || isXattrPermErr(err) {
				t.Skipf("filesystem does not support POSIX default ACL xattrs: %v", err)
			}
			t.Fatal(err)
		}
		if _, found, err := platformGetXattr(plain, posixACLAccessXattr, false); err != nil {
			t.Fatal(err)
		} else if found {
			t.Skipf("%s already has %s before migration", plain, posixACLAccessXattr)
		}

		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath with root default POSIX ACL: %v", err)
		}

		// The newly created dest root keeps the old root's default ACL.
		gotRootDefault, found, err := platformGetXattr(dest, posixACLDefaultXattr, false)
		if err != nil || !found || !slices.Equal(gotRootDefault, defaultACL) {
			t.Fatalf("dest default POSIX ACL = (%x, %v, %v), want (%x, true, nil)", gotRootDefault, found, err, defaultACL)
		}
		// The copied file must NOT have inherited an access ACL, and keeps 0640.
		movedPlain := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "plain.txt")
		if got, found, err := platformGetXattr(movedPlain, posixACLAccessXattr, false); err != nil {
			t.Fatal(err)
		} else if found {
			t.Fatalf("copied file %s gained inherited POSIX ACL %x that its source lacked", movedPlain, got)
		}
		if info, err := os.Lstat(movedPlain); err != nil {
			t.Fatal(err)
		} else if info.Mode().Perm() != 0640 {
			t.Errorf("copied file mode = %o, want 0640", info.Mode().Perm())
		}
		// A copied subdirectory whose source had no default ACL must not gain one either.
		movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
		if got, found, err := platformGetXattr(movedVer, posixACLDefaultXattr, false); err != nil {
			t.Fatal(err)
		} else if found {
			t.Fatalf("copied dir %s gained inherited default POSIX ACL %x that its source lacked", movedVer, got)
		}
	})
}

func TestMigrateCrossDevicePreservesHardLinks(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	subDir := filepath.Join(ver, "sub")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("hardlink-payload-", 1024)
	name1 := filepath.Join(ver, "one.bin")
	name2 := filepath.Join(ver, "two.bin")
	name3 := filepath.Join(subDir, "three.bin")
	if err := os.WriteFile(name1, []byte(payload), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(name1, name2); err != nil {
		t.Skipf("filesystem does not support hard links: %v", err)
	}
	if err := os.Link(name1, name3); err != nil {
		t.Skipf("filesystem does not support hard links across subdirectories: %v", err)
	}
	wantTime := time.Date(2021, 5, 6, 7, 8, 9, 0, time.UTC)
	if err := os.Chtimes(name1, wantTime, wantTime); err != nil {
		t.Fatal(err)
	}

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath with hard links: %v", err)
	}

	movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
	movedPaths := []string{
		filepath.Join(movedVer, "one.bin"),
		filepath.Join(movedVer, "two.bin"),
		filepath.Join(movedVer, "sub", "three.bin"),
	}
	var firstInfo fs.FileInfo
	for i, p := range movedPaths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if string(data) != payload {
			t.Fatalf("%s content mismatch (len=%d, want %d)", p, len(data), len(payload))
		}
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatalf("lstat %s: %v", p, err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatalf("%s Sys() is not *syscall.Stat_t", p)
		}
		if stat.Nlink != 3 {
			t.Errorf("%s Nlink = %d, want 3", p, stat.Nlink)
		}
		if got := info.ModTime().UTC().Truncate(time.Second); !got.Equal(wantTime) {
			t.Errorf("%s mtime = %v, want %v", p, got, wantTime)
		}
		if i == 0 {
			firstInfo = info
		} else if !os.SameFile(firstInfo, info) {
			t.Errorf("%s is not the same inode as %s", p, movedPaths[0])
		}
	}
}

func TestMigrateCrossDeviceFallsBackToCopyWhenHardLinkReturnsEPERM(t *testing.T) {
	t.Run("EPERM falls back to copying each link", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		subDir := filepath.Join(ver, "sub")
		if err := os.MkdirAll(subDir, 0755); err != nil {
			t.Fatal(err)
		}
		payload := "hardlink-fallback-payload"
		name1 := filepath.Join(ver, "one.bin")
		name2 := filepath.Join(ver, "two.bin")
		name3 := filepath.Join(subDir, "three.bin")
		if err := os.WriteFile(name1, []byte(payload), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(name1, name2); err != nil {
			t.Skipf("filesystem does not support hard links: %v", err)
		}
		if err := os.Link(name1, name3); err != nil {
			t.Skipf("filesystem does not support hard links across subdirectories: %v", err)
		}
		wantTime := time.Date(2022, 6, 7, 8, 9, 10, 0, time.UTC)
		if err := os.Chtimes(name1, wantTime, wantTime); err != nil {
			t.Fatal(err)
		}

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })

		linkCalls := 0
		prevLink := linkEntry
		linkEntry = func(oldname, newname string) error {
			linkCalls++
			return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EPERM}
		}
		t.Cleanup(func() { linkEntry = prevLink })
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath when link returns EPERM: %v", err)
		}
		if linkCalls < 2 {
			t.Fatalf("linkEntry called %d times, want at least 2", linkCalls)
		}

		movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
		for _, p := range []string{
			filepath.Join(movedVer, "one.bin"),
			filepath.Join(movedVer, "two.bin"),
			filepath.Join(movedVer, "sub", "three.bin"),
		} {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			if string(data) != payload {
				t.Errorf("%s content = %q, want %q", p, data, payload)
			}
			info, err := os.Lstat(p)
			if err != nil {
				t.Fatalf("lstat %s: %v", p, err)
			}
			if got := info.Mode().Perm(); got != 0755 {
				t.Errorf("%s mode = %o, want 0755", p, got)
			}
			if got := info.ModTime().UTC().Truncate(time.Second); !got.Equal(wantTime) {
				t.Errorf("%s mtime = %v, want %v", p, got, wantTime)
			}
		}
	})

	t.Run("non-fallback link error still fails migration", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		name1 := filepath.Join(ver, "one.bin")
		name2 := filepath.Join(ver, "two.bin")
		if err := os.WriteFile(name1, []byte("data"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(name1, name2); err != nil {
			t.Skipf("filesystem does not support hard links: %v", err)
		}

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })

		prevLink := linkEntry
		linkEntry = func(oldname, newname string) error {
			return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EIO}
		}
		t.Cleanup(func() { linkEntry = prevLink })
		silenceInstallRootRewrite(t)

		err := migrateManager(t, installs).MigrateSdkPath(filepath.Join(root, "moved"))
		if !errors.Is(err, syscall.EIO) {
			t.Fatalf("MigrateSdkPath with link EIO = %v, want EIO", err)
		}
	})
}

func TestMigrateWritesMigratingMarkersReadableByRootUsers(t *testing.T) {
	root := t.TempDir()
	probe := filepath.Join(root, "umask-probe")
	if err := os.WriteFile(probe, nil, 0666); err != nil {
		t.Fatal(err)
	}
	probeInfo, err := os.Lstat(probe)
	if err != nil {
		t.Fatal(err)
	}
	wantPerm := probeInfo.Mode().Perm()

	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	dest := filepath.Join(root, "moved")

	checked := false
	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		if !checked {
			checked = true
			for _, markerPath := range []string{
				filepath.Join(installs, sdkRootMigratingToName),
				filepath.Join(dest, sdkRootMigratingName),
			} {
				info, statErr := os.Lstat(markerPath)
				if statErr != nil {
					t.Errorf("stat %s during migration: %v", markerPath, statErr)
					continue
				}
				got := info.Mode().Perm()
				if got != wantPerm {
					t.Errorf("%s mode = %04o, want %04o (0666 less umask, not 0600)", markerPath, got, wantPerm)
				}
				if wantPerm != 0600 && got == 0600 {
					t.Errorf("%s was written with 0600 instead of being readable by other root users", markerPath)
				}
			}
		}
		return prevRename(oldPath, newPath)
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath: %v", err)
	}
	if !checked {
		t.Fatal("renameEntry was never called")
	}
}

func TestMigrateResumedCreatedDestAppliesOldRootSettingsAtFinish(t *testing.T) {
	t.Run("applies old root mode, POSIX ACLs, and macOS ACL on resume when interrupted run created dest", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
		if err := os.Chmod(installs, 0775|os.ModeSetgid); err != nil {
			t.Fatal(err)
		}
		srcInfo, err := os.Stat(installs)
		if err != nil {
			t.Fatal(err)
		}
		wantMode := copyMode(srcInfo.Mode())

		dest := filepath.Join(root, "moved")
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha-data")
		if err := os.Chmod(dest, 0755); err != nil {
			t.Fatal(err)
		}
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{
			Dest:        dest,
			CreatedDest: true,
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:      resolvedSource,
			CreatedDest: true,
			Renamed:     []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		accessACL := buildTestPOSIXACL(5)
		defaultACL := buildTestPOSIXACL(7)
		fakePlatformACL := []byte("fake-platform-acl")
		movedBeta := filepath.Join(dest, "beta", "v-2.0.0", "beta-2.0.0", "keep.txt")

		prevList := listXattrsEntry
		listXattrsEntry = func(path string, _ bool) ([]string, error) {
			if path == installs {
				return []string{posixACLAccessXattr, posixACLDefaultXattr}, nil
			}
			return nil, nil
		}
		t.Cleanup(func() { listXattrsEntry = prevList })

		prevGet := getXattrEntry
		getXattrEntry = func(path, name string, _ bool) ([]byte, bool, error) {
			if path == installs {
				switch name {
				case posixACLAccessXattr:
					return accessACL, true, nil
				case posixACLDefaultXattr:
					return defaultACL, true, nil
				}
			}
			return nil, false, nil
		}
		t.Cleanup(func() { getXattrEntry = prevGet })

		writtenDestXattrs := map[string][]byte{}
		prevSet := setXattrEntry
		setXattrEntry = func(path, name string, data []byte, _ bool) error {
			if path == dest {
				if name == posixACLDefaultXattr {
					if _, statErr := os.Stat(movedBeta); statErr != nil {
						t.Errorf("dest received %s before %s was copied: %v", name, movedBeta, statErr)
					}
				}
				writtenDestXattrs[name] = append([]byte(nil), data...)
			}
			return nil
		}
		t.Cleanup(func() { setXattrEntry = prevSet })

		prevReadACL := readACLEntry
		readACLEntry = func(path string, _ bool) ([]byte, error) {
			if path == installs {
				return fakePlatformACL, nil
			}
			return nil, nil
		}
		t.Cleanup(func() { readACLEntry = prevReadACL })

		var writtenDestACL []byte
		prevWriteACL := writeACLEntry
		writeACLEntry = func(path string, acl []byte, _ bool) error {
			if path == dest {
				if _, statErr := os.Stat(movedBeta); statErr != nil {
					t.Errorf("dest received platform ACL before %s was copied: %v", movedBeta, statErr)
				}
				writtenDestACL = append([]byte(nil), acl...)
			}
			return nil
		}
		t.Cleanup(func() { writeACLEntry = prevWriteACL })

		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("resumed MigrateSdkPath: %v", err)
		}

		dstInfo, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := copyMode(dstInfo.Mode()); got != wantMode {
			t.Errorf("resumed dest mode = %v (%o), want %v (%o)", got, got, wantMode, wantMode)
		}
		if !slices.Equal(writtenDestXattrs[posixACLAccessXattr], accessACL) {
			t.Errorf("resumed dest %s = %x, want %x", posixACLAccessXattr, writtenDestXattrs[posixACLAccessXattr], accessACL)
		}
		if !slices.Equal(writtenDestXattrs[posixACLDefaultXattr], defaultACL) {
			t.Errorf("resumed dest %s = %x, want %x", posixACLDefaultXattr, writtenDestXattrs[posixACLDefaultXattr], defaultACL)
		}
		if !slices.Equal(writtenDestACL, fakePlatformACL) {
			t.Errorf("resumed dest platform ACL = %x, want %x", writtenDestACL, fakePlatformACL)
		}
	})

	t.Run("records CreatedDest in markers and preserves it across interrupted rollback until resume finishes", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
		if err := os.Chmod(installs, 0775); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(root, "moved")
		fakePlatformACL := []byte("preserved-across-interruption")

		prevReadACL := readACLEntry
		readACLEntry = func(path string, _ bool) ([]byte, error) {
			if path == installs {
				return fakePlatformACL, nil
			}
			return nil, nil
		}
		t.Cleanup(func() { readACLEntry = prevReadACL })

		var writtenDestACL []byte
		prevWriteACL := writeACLEntry
		writeACLEntry = func(path string, acl []byte, _ bool) error {
			if path == dest {
				writtenDestACL = append([]byte(nil), acl...)
			}
			return nil
		}
		t.Cleanup(func() { writeACLEntry = prevWriteACL })

		// First run creates dest, moves alpha and beta, fails on saveConfigFile,
		// and fails to roll back alpha so alpha stays renamed in dest.
		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			if oldPath == filepath.Join(dest, "alpha") && newPath == filepath.Join(installs, "alpha") {
				return errors.New("rollback rename blocked")
			}
			return prevRename(oldPath, newPath)
		}
		prevSave := saveConfigFile
		saveConfigFile = func(*config.File) error { return errors.New("save failed") }
		silenceInstallRootRewrite(t)

		m := migrateManager(t, installs)
		if err := m.MigrateSdkPath(dest); err == nil {
			saveConfigFile = prevSave
			renameEntry = prevRename
			t.Fatal("expected first run to fail on saveConfigFile")
		}
		saveConfigFile = prevSave
		renameEntry = prevRename

		if writtenDestACL != nil {
			t.Fatalf("platform ACL was applied to dest before commit: %x", writtenDestACL)
		}
		destMarker, found, err := readMigratingMarker(dest)
		if err != nil || !found || !destMarker.CreatedDest {
			t.Fatalf("dest marker after interrupted run = (%+v, %v, %v), want CreatedDest=true", destMarker, found, err)
		}
		srcMarker, found, err := readMigratingToMarker(installs)
		if err != nil || !found || !srcMarker.CreatedDest {
			t.Fatalf("source marker after interrupted run = (%+v, %v, %v), want CreatedDest=true", srcMarker, found, err)
		}

		// Resuming now commits and applies the old root's deferred ACL to dest.
		if err := m.MigrateSdkPath(dest); err != nil {
			t.Fatalf("resumed MigrateSdkPath: %v", err)
		}
		if !slices.Equal(writtenDestACL, fakePlatformACL) {
			t.Errorf("resumed dest platform ACL = %x, want %x", writtenDestACL, fakePlatformACL)
		}
	})

	t.Run("does not overwrite pre-existing dest settings on resume", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
		if err := os.Chmod(installs, 0775); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(root, "existing-dest")
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha-data")
		if err := os.Chmod(dest, 0700); err != nil {
			t.Fatal(err)
		}
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{
			Dest:        dest,
			CreatedDest: false,
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:      resolvedSource,
			CreatedDest: false,
			Renamed:     []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		prevReadACL := readACLEntry
		readACLEntry = func(path string, _ bool) ([]byte, error) {
			if path == installs {
				return []byte("old-root-acl"), nil
			}
			return nil, nil
		}
		t.Cleanup(func() { readACLEntry = prevReadACL })

		prevWriteACL := writeACLEntry
		writeACLEntry = func(path string, acl []byte, _ bool) error {
			if path == dest {
				t.Errorf("unexpected writeACLEntry on pre-existing dest: %x", acl)
			}
			return nil
		}
		t.Cleanup(func() { writeACLEntry = prevWriteACL })
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("resumed MigrateSdkPath into pre-existing dest: %v", err)
		}
		dstInfo, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := dstInfo.Mode().Perm(); got != 0700 {
			t.Errorf("pre-existing dest mode = %o, want 0700 (unchanged)", got)
		}
	})
}

func TestMigrateCrossDeviceKeepsDestAndCopiedDirsOwnerOnlyWhileCopying(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	subDir := filepath.Join(ver, "sub")
	if err := os.MkdirAll(subDir, 0775); err != nil {
		t.Fatal(err)
	}
	subFile := filepath.Join(subDir, "item.txt")
	if err := os.WriteFile(subFile, []byte("item"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(subDir, 0775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(installs, 0775|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	srcRootInfo, err := os.Stat(installs)
	if err != nil {
		t.Fatal(err)
	}
	wantRootMode := copyMode(srcRootInfo.Mode())

	dest := filepath.Join(root, "moved")
	movedAlpha := filepath.Join(dest, "alpha")
	movedSub := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "sub")
	movedSubFile := filepath.Join(movedSub, "item.txt")

	// ACL mask widens st_mode group bits to 7 (rwx), while ACL_GROUP_OBJ is 5 (r-x).
	accessACL := buildTestPOSIXACL(5)
	defaultACL := buildTestPOSIXACL(5)
	fakePlatformACL := []byte("fake-platform-acl")

	prevList := listXattrsEntry
	listXattrsEntry = func(path string, _ bool) ([]string, error) {
		if path == installs || path == subDir {
			return []string{posixACLAccessXattr, posixACLDefaultXattr}, nil
		}
		return nil, nil
	}
	t.Cleanup(func() { listXattrsEntry = prevList })

	prevGet := getXattrEntry
	getXattrEntry = func(path, name string, _ bool) ([]byte, bool, error) {
		if path == installs || path == subDir {
			switch name {
			case posixACLAccessXattr:
				return accessACL, true, nil
			case posixACLDefaultXattr:
				return defaultACL, true, nil
			}
		}
		return nil, false, nil
	}
	t.Cleanup(func() { getXattrEntry = prevGet })

	writtenXattrs := map[string]map[string][]byte{}
	accessACLWritten := map[string]bool{}
	prevSet := setXattrEntry
	setXattrEntry = func(path, name string, data []byte, _ bool) error {
		if writtenXattrs[path] == nil {
			writtenXattrs[path] = map[string][]byte{}
		}
		writtenXattrs[path][name] = append([]byte(nil), data...)
		if name == posixACLAccessXattr {
			accessACLWritten[path] = true
		}
		return nil
	}
	t.Cleanup(func() { setXattrEntry = prevSet })

	prevChmod := chmodEntry
	chmodEntry = func(path string, mode fs.FileMode) error {
		if (path == dest || path == movedSub) && mode.Perm()&0077 != 0 && !accessACLWritten[path] {
			t.Errorf("chmod(%s, %04o) exposed group/other bits before %s was written", path, mode.Perm(), posixACLAccessXattr)
		}
		return prevChmod(path, mode)
	}
	t.Cleanup(func() { chmodEntry = prevChmod })

	prevReadACL := readACLEntry
	readACLEntry = func(path string, _ bool) ([]byte, error) {
		if path == installs || path == subDir {
			return fakePlatformACL, nil
		}
		return nil, nil
	}
	t.Cleanup(func() { readACLEntry = prevReadACL })

	writtenPlatformACL := map[string][]byte{}
	prevWriteACL := writeACLEntry
	writeACLEntry = func(path string, acl []byte, _ bool) error {
		writtenPlatformACL[path] = append([]byte(nil), acl...)
		return nil
	}
	t.Cleanup(func() { writeACLEntry = prevWriteACL })

	observedDuringCopy := false
	prevChown := chownEntry
	chownEntry = func(path string, uid, gid int) error {
		if path == movedSubFile {
			observedDuringCopy = true
			for _, checkPath := range []string{dest, movedAlpha, movedSub} {
				info, statErr := os.Stat(checkPath)
				if statErr != nil {
					t.Errorf("stat %s while copying %s: %v", checkPath, movedSubFile, statErr)
					continue
				}
				if got := info.Mode().Perm(); got&0077 != 0 {
					t.Errorf("%s mode during copy = %04o, want no group/other permission bits (0700)", checkPath, got)
				}
			}
		}
		return prevChown(path, uid, gid)
	}
	t.Cleanup(func() { chownEntry = prevChown })

	prevSameFS := sameFilesystem
	sameFilesystem = func(string, string) bool { return false }
	t.Cleanup(func() { sameFilesystem = prevSameFS })

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath: %v", err)
	}
	if !observedDuringCopy {
		t.Fatal("copy hook did not run for nested file")
	}

	dstRootInfo, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if got := copyMode(dstRootInfo.Mode()); got != wantRootMode {
		t.Errorf("final dest mode = %v (%o), want %v (%o)", got, got, wantRootMode, wantRootMode)
	}
	dstSubInfo, err := os.Stat(movedSub)
	if err != nil {
		t.Fatal(err)
	}
	if got := dstSubInfo.Mode().Perm(); got != 0775 {
		t.Errorf("final copied dir mode = %04o, want 0775", got)
	}
	for _, p := range []string{dest, movedSub} {
		if !slices.Equal(writtenXattrs[p][posixACLAccessXattr], accessACL) {
			t.Errorf("%s %s = %x, want %x", p, posixACLAccessXattr, writtenXattrs[p][posixACLAccessXattr], accessACL)
		}
		if !slices.Equal(writtenXattrs[p][posixACLDefaultXattr], defaultACL) {
			t.Errorf("%s %s = %x, want %x", p, posixACLDefaultXattr, writtenXattrs[p][posixACLDefaultXattr], defaultACL)
		}
		if !slices.Equal(writtenPlatformACL[p], fakePlatformACL) {
			t.Errorf("%s platform ACL = %x, want %x", p, writtenPlatformACL[p], fakePlatformACL)
		}
	}
}

func TestMigrateResumedCreatedDestAppliesModeAndACLAfterFailedRerun(t *testing.T) {
	t.Run("third run applies old root mode and ACL after interrupted first run and failed rerun", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		if err := os.Chmod(installs, 0775|os.ModeSetgid); err != nil {
			t.Fatal(err)
		}
		srcInfo, err := os.Stat(installs)
		if err != nil {
			t.Fatal(err)
		}
		wantMode := copyMode(srcInfo.Mode())

		// Simulate an interrupted first run that created dest, started copying
		// alpha (so nothing was renamed), and left markers with CreatedDest=true.
		dest := filepath.Join(root, "moved")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "partial-copy")
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{
			Dest:        dest,
			CreatedDest: true,
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:      resolvedSource,
			CreatedDest: true,
			Copied:      []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		// Old root ACL: ACL_GROUP_OBJ=5 (r-x, no group write), ACL_MASK=7.
		accessACL := buildTestPOSIXACL(5)
		defaultACL := buildTestPOSIXACL(5)
		fakePlatformACL := []byte("old-root-platform-acl")

		prevList := listXattrsEntry
		listXattrsEntry = func(path string, _ bool) ([]string, error) {
			if path == installs {
				return []string{posixACLAccessXattr, posixACLDefaultXattr}, nil
			}
			return nil, nil
		}
		t.Cleanup(func() { listXattrsEntry = prevList })

		prevGet := getXattrEntry
		getXattrEntry = func(path, name string, _ bool) ([]byte, bool, error) {
			if path == installs {
				switch name {
				case posixACLAccessXattr:
					return accessACL, true, nil
				case posixACLDefaultXattr:
					return defaultACL, true, nil
				}
			}
			return nil, false, nil
		}
		t.Cleanup(func() { getXattrEntry = prevGet })

		writtenDestXattrs := map[string][]byte{}
		prevSet := setXattrEntry
		setXattrEntry = func(path, name string, data []byte, _ bool) error {
			if path == dest {
				writtenDestXattrs[name] = append([]byte(nil), data...)
			}
			return nil
		}
		t.Cleanup(func() { setXattrEntry = prevSet })

		prevReadACL := readACLEntry
		readACLEntry = func(path string, _ bool) ([]byte, error) {
			if path == installs {
				return fakePlatformACL, nil
			}
			return nil, nil
		}
		t.Cleanup(func() { readACLEntry = prevReadACL })

		var writtenDestACL []byte
		prevWriteACL := writeACLEntry
		writeACLEntry = func(path string, acl []byte, _ bool) error {
			if path == dest {
				writtenDestACL = append([]byte(nil), acl...)
			}
			return nil
		}
		t.Cleanup(func() { writeACLEntry = prevWriteACL })

		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		// Second run fails at saveConfigFile; undoMigration cleans up the
		// markers and removes the empty destination directory that run 1 created.
		m := migrateManager(t, installs)
		prevSave := saveConfigFile
		saveConfigFile = func(*config.File) error { return errors.New("save failed on rerun") }
		err = m.MigrateSdkPath(dest)
		saveConfigFile = prevSave
		if err == nil {
			t.Fatal("expected rerun to fail on saveConfigFile")
		}
		if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
			t.Fatalf("empty created dest %s survived rerun rollback: %v", dest, statErr)
		}
		if _, statErr := os.Lstat(filepath.Join(installs, sdkRootMigratingToName)); !os.IsNotExist(statErr) {
			t.Fatalf("source marker survived rerun rollback: %v", statErr)
		}

		// Third run recreates dest and applies the old root's mode and ACL.
		if err := m.MigrateSdkPath(dest); err != nil {
			t.Fatalf("third MigrateSdkPath: %v", err)
		}
		dstInfo, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := copyMode(dstInfo.Mode()); got != wantMode {
			t.Errorf("final dest mode = %v (%o), want %v (%o)", got, got, wantMode, wantMode)
		}
		if !slices.Equal(writtenDestXattrs[posixACLAccessXattr], accessACL) {
			t.Errorf("final dest %s = %x, want %x", posixACLAccessXattr, writtenDestXattrs[posixACLAccessXattr], accessACL)
		}
		if groupPerm, ok := parsePOSIXACLGroupPerm(writtenDestXattrs[posixACLAccessXattr]); !ok || groupPerm&2 != 0 {
			t.Errorf("final dest ACL group perm = (%o, %v), want no group write", groupPerm, ok)
		}
		if !slices.Equal(writtenDestXattrs[posixACLDefaultXattr], defaultACL) {
			t.Errorf("final dest %s = %x, want %x", posixACLDefaultXattr, writtenDestXattrs[posixACLDefaultXattr], defaultACL)
		}
		if !slices.Equal(writtenDestACL, fakePlatformACL) {
			t.Errorf("final dest platform ACL = %x, want %x", writtenDestACL, fakePlatformACL)
		}
	})

	t.Run("real POSIX ACL preserved after interrupted run and failed rerun", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("Linux POSIX ACL test runs only on Linux")
		}
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		if err := os.Chmod(installs, 0755); err != nil {
			t.Fatal(err)
		}
		// ACL with ACL_GROUP_OBJ=5 (r-x, no group write) and ACL_MASK=7 (rwx).
		wantAccessACL := buildTestPOSIXACL(5)
		wantDefaultACL := buildTestPOSIXACL(5)
		if err := platformSetXattr(installs, posixACLAccessXattr, wantAccessACL, false); err != nil {
			if isXattrUnsupportedErr(err) || isXattrPermErr(err) {
				t.Skipf("filesystem does not support POSIX ACL xattrs: %v", err)
			}
			t.Fatal(err)
		}
		if err := platformSetXattr(installs, posixACLDefaultXattr, wantDefaultACL, false); err != nil {
			if isXattrUnsupportedErr(err) || isXattrPermErr(err) {
				t.Skipf("filesystem does not support POSIX default ACL xattrs: %v", err)
			}
			t.Fatal(err)
		}
		srcInfo, err := os.Stat(installs)
		if err != nil {
			t.Fatal(err)
		}
		wantMode := copyMode(srcInfo.Mode())

		dest := filepath.Join(root, "moved")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "partial-copy")
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{
			Dest:        dest,
			CreatedDest: true,
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:      resolvedSource,
			CreatedDest: true,
			Copied:      []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		prevSameFS := sameFilesystem
		sameFilesystem = func(string, string) bool { return false }
		t.Cleanup(func() { sameFilesystem = prevSameFS })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		m := migrateManager(t, installs)
		prevSave := saveConfigFile
		saveConfigFile = func(*config.File) error { return errors.New("save failed on rerun") }
		err = m.MigrateSdkPath(dest)
		saveConfigFile = prevSave
		if err == nil {
			t.Fatal("expected rerun to fail on saveConfigFile")
		}
		if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
			t.Fatalf("empty created dest %s survived rerun rollback: %v", dest, statErr)
		}

		if err := m.MigrateSdkPath(dest); err != nil {
			t.Fatalf("third MigrateSdkPath: %v", err)
		}
		dstInfo, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := copyMode(dstInfo.Mode()); got != wantMode {
			t.Errorf("final dest mode = %v (%o), want %v (%o)", got, got, wantMode, wantMode)
		}
		gotAccess, found, err := platformGetXattr(dest, posixACLAccessXattr, false)
		if err != nil || !found || !slices.Equal(gotAccess, wantAccessACL) {
			t.Fatalf("final dest %s = (%x, %v, %v), want (%x, true, nil)", posixACLAccessXattr, gotAccess, found, err, wantAccessACL)
		}
		if groupPerm, ok := parsePOSIXACLGroupPerm(gotAccess); !ok || groupPerm&2 != 0 {
			t.Errorf("final dest ACL group perm = (%o, %v), want no group write", groupPerm, ok)
		}
		gotDefault, found, err := platformGetXattr(dest, posixACLDefaultXattr, false)
		if err != nil || !found || !slices.Equal(gotDefault, wantDefaultACL) {
			t.Fatalf("final dest %s = (%x, %v, %v), want (%x, true, nil)", posixACLDefaultXattr, gotDefault, found, err, wantDefaultACL)
		}
	})
}

// The destination is the directory that the system opens for the path: a
// symlink before a "..", which can also be the working directory, is followed
// first. A path that the system cannot open is refused before anything moves.
func TestMigrateFollowsSymlinksBeforeDotDot(t *testing.T) {
	for _, c := range []struct {
		name string
		dest string // {root} is the directory of the test
		want string // empty when the path is refused
	}{
		{"relative", "../sdks", "disk/work/sdks"},
		{"absolute", "{root}/links/proj/../sdks", "disk/work/sdks"},
		{"symlink before the second dotdot", "../far/../sdks", "disk/far/sdks"},
		{"missing parents after the dotdot", "../new/deep/sdks", "disk/work/new/deep/sdks"},
		{"later symlink stays as given", "../current/sdks", "disk/work/current/sdks"},
		{"missing directory before the dotdot", "missing/../sdks", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			silenceInstallRootRewrite(t)
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{"disk/work/proj", "disk/work/v1", "disk/far/sub", "links"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
					t.Fatal(err)
				}
			}
			for link, target := range map[string]string{
				"links/proj":        filepath.Join(root, "disk", "work", "proj"),
				"disk/work/far":     filepath.Join(root, "disk", "far", "sub"),
				"disk/work/current": "v1",
			} {
				if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
					t.Fatal(err)
				}
			}
			installs := filepath.Join(root, "cache")
			payload := writeFakeSdkVersion(t, installs, "demo", "1.0", "demo")
			m := migrateManager(t, installs)
			t.Chdir(filepath.Join(root, "links", "proj"))

			err = m.MigrateSdkPath(strings.ReplaceAll(c.dest, "{root}", root))
			if c.want == "" {
				if err == nil {
					t.Fatal("migrated to a path that the system cannot open")
				}
				if !strings.Contains(err.Error(), "cannot migrate to "+c.dest+":") {
					t.Errorf("the error does not name the path as typed: %v", err)
				}
				if _, err := os.Stat(payload); err != nil {
					t.Errorf("the refused migration moved the SDK: %v", err)
				}
				if _, err := os.Lstat(m.RuntimeEnvContext.PathMeta.User.Config); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the refused migration wrote the config: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(root, c.want)
			if _, err := os.Stat(filepath.Join(want, "demo", "v-1.0", "demo-1.0", "keep.txt")); err != nil {
				t.Errorf("the SDK is not in %s: %v", want, err)
			}
			cfg, err := config.NewConfigWithPath(m.RuntimeEnvContext.PathMeta.User.Config)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Storage.SdkPath != want {
				t.Errorf("storage.sdkPath = %q, want %q", cfg.Storage.SdkPath, want)
			}
		})
	}
}
