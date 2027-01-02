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
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestSnapshotGroupOwnershipSkipsInaccessibleSubtree(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "secret")
	if err := os.Mkdir(secret, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secret, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secret, 0o755) })

	if _, err := SnapshotGroupOwnership(root); err != nil {
		t.Fatalf("SnapshotGroupOwnership: %v", err)
	}
}

func TestRestoreGroupOwnershipDoesNotFollowSymlinks(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("target"), 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(source, "nested-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	snapshot, err := SnapshotGroupOwnership(source)
	if err != nil {
		t.Fatalf("SnapshotGroupOwnership: %v", err)
	}
	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("external target mode = %04o, want 0600 unchanged", info.Mode().Perm())
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("symlink no longer exists: %v", err)
	}
}

func TestMoveLinkedSourceAndRestoreOwnership(t *testing.T) {
	targetParent := t.TempDir()
	target := filepath.Join(targetParent, "payload")
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(target, "tool")
	if err := os.WriteFile(file, []byte("tool"), 0o640); err != nil {
		t.Fatal(err)
	}
	linkParent := t.TempDir()
	link := filepath.Join(linkParent, "payload-link")
	relativeTarget, err := filepath.Rel(linkParent, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relativeTarget, link); err != nil {
		t.Fatal(err)
	}

	snapshot, err := SnapshotGroupOwnership(link)
	if err != nil {
		t.Fatalf("SnapshotGroupOwnership: %v", err)
	}
	if want := resolvedTestPath(t, target); snapshot.root != want {
		t.Fatalf("snapshot root = %q, want resolved target %q", snapshot.root, want)
	}

	destination := t.TempDir()
	forceCrossDeviceRename(t)
	if _, err := MoveFilesRecorded(link, destination); err != nil {
		t.Fatalf("MoveFilesRecorded linked source: %v", err)
	}
	movedFile := filepath.Join(destination, "tool")
	content, err := os.ReadFile(movedFile)
	if err != nil || string(content) != "tool" {
		t.Fatalf("linked source content = %q, %v", content, err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("source link should remain: %v", err)
	}

	if err := InheritGroupSetgid(destination, destination); err != nil {
		t.Fatalf("InheritGroupSetgid destination: %v", err)
	}
	if err := os.Mkdir(target, 0o750); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
	if _, err := MoveFilesRecorded(destination, target); err != nil {
		t.Fatalf("MoveFilesRecorded linked source back: %v", err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership: %v", err)
	}

	for _, path := range []string{target, file} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			continue
		}
		originalGID := -1
		for _, entry := range snapshot.entries {
			if filepath.Join(snapshot.root, entry.relative) == path {
				originalGID = entry.gid
				break
			}
		}
		if originalGID >= 0 && int(stat.Gid) != originalGID {
			t.Errorf("%s gid = %d, want %d", path, stat.Gid, originalGID)
		}
	}
	targetInfo, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if targetInfo.Mode().Perm() != 0o750 {
		t.Errorf("linked target mode = %04o, want 0750", targetInfo.Mode().Perm())
	}
	fileInfo, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o640 {
		t.Errorf("linked target file mode = %04o, want 0640", fileInfo.Mode().Perm())
	}
}

func TestRestoreGroupOwnershipCrossDeviceRestoresChangedDirectory(t *testing.T) {
	src := filepath.Join(t.TempDir(), "payload")
	dst := filepath.Join(t.TempDir(), "destination")
	if err := os.Mkdir(src, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dst, 0o750); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(src, "bin")
	if err := os.Mkdir(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "tool")
	if err := os.WriteFile(file, []byte("tool"), 0o640); err != nil {
		t.Fatal(err)
	}

	snapshot, err := SnapshotGroupOwnership(src)
	if err != nil {
		t.Fatalf("SnapshotGroupOwnership: %v", err)
	}
	forceCrossDeviceRename(t)
	if _, err := MoveFilesRecorded(src, dst); err != nil {
		t.Fatalf("MoveFilesRecorded to destination: %v", err)
	}
	if err := InheritGroupSetgid(dst, dst); err != nil {
		t.Fatalf("InheritGroupSetgid destination: %v", err)
	}
	if err := os.Chtimes(filepath.Join(dst, "bin"), time.Unix(100, 0), time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveFilesRecorded(dst, src); err != nil {
		t.Fatalf("MoveFilesRecorded back to source: %v", err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership: %v", err)
	}

	for _, path := range []string{src, sub} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o700 == 0 {
			t.Fatalf("%s lost owner directory permissions: %04o", path, info.Mode().Perm())
		}
		if info.Mode()&os.ModeSetgid != 0 {
			t.Errorf("%s setgid = true, want false", path)
		}
	}
}

func TestRestoreGroupOwnershipRestoresNewSameFilesystemFileToAncestor(t *testing.T) {
	src := filepath.Join(t.TempDir(), "payload")
	sub := filepath.Join(src, "bin")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "tool"), []byte("tool"), 0o640); err != nil {
		t.Fatal(err)
	}

	snapshot, err := SnapshotGroupOwnership(src)
	if err != nil {
		t.Fatalf("SnapshotGroupOwnership: %v", err)
	}
	shared := t.TempDir()
	if err := InheritGroupSetgid(src, shared); err != nil {
		t.Fatalf("InheritGroupSetgid payload: %v", err)
	}
	newFile := filepath.Join(sub, "new-tool")
	if err := os.WriteFile(newFile, []byte("new"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership: %v", err)
	}

	ancestorGID := -1
	for _, entry := range snapshot.entries {
		if filepath.Join(snapshot.root, entry.relative) == sub {
			ancestorGID = entry.gid
			break
		}
	}
	info, err := os.Stat(newFile)
	if err != nil {
		t.Fatal(err)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && ancestorGID >= 0 && int(stat.Gid) != ancestorGID {
		t.Errorf("new file gid = %d, want nearest snapshot ancestor gid %d", stat.Gid, ancestorGID)
	}
}

func TestRestoreGroupOwnershipCrossDeviceCopyAndNoOp(t *testing.T) {
	shared, sharedGID := sharedRoot(t)
	src := filepath.Join(t.TempDir(), "payload")
	dst := filepath.Join(t.TempDir(), "destination")
	if err := os.Mkdir(src, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(src); err != nil {
		t.Fatal(err)
	} else if info.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve setgid on source directories")
	}
	if err := os.Mkdir(dst, 0o750); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(src, "bin")
	if err := os.Mkdir(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	setgidDir := filepath.Join(src, "setgid")
	if err := os.Mkdir(setgidDir, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(setgidDir, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(setgidDir); err != nil {
		t.Fatal(err)
	} else if info.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve setgid on source directories")
	}
	file := filepath.Join(bin, "tool")
	if err := os.WriteFile(file, []byte("tool"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	heldOriginal := filepath.Join(t.TempDir(), "held-tool")
	if err := os.Link(file, heldOriginal); err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotGroupOwnership(src)
	if err != nil {
		t.Fatalf("SnapshotGroupOwnership: %v", err)
	}
	forceCrossDeviceRename(t)

	if _, err := MoveFilesRecorded(src, dst); err != nil {
		t.Fatalf("MoveFilesRecorded to destination: %v", err)
	}
	if err := InheritGroupSetgid(dst, shared); err != nil {
		t.Fatalf("InheritGroupSetgid destination: %v", err)
	}
	movedBin := filepath.Join(dst, "bin")
	movedSetgidDir := filepath.Join(dst, "setgid")
	movedFile := filepath.Join(movedBin, "tool")
	if err := os.Chmod(movedBin, 0o700|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(movedBin, time.Unix(100, 0), time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(movedFile, 0o640|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(movedFile); err != nil {
		t.Fatal(err)
	} else if info.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve setgid on files")
	}
	if err := os.Chtimes(movedFile, time.Unix(100, 0), time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{movedBin, movedSetgidDir, movedFile} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if stat := info.Sys().(*syscall.Stat_t); int(stat.Gid) != sharedGID {
			t.Fatalf("%s gid = %d, want shared %d before rollback", path, stat.Gid, sharedGID)
		}
	}
	if _, err := MoveFilesRecorded(dst, src); err != nil {
		t.Fatalf("MoveFilesRecorded back to source: %v", err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership: %v", err)
	}

	for _, path := range []string{src, bin, setgidDir, file} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if ok {
			originalGID := -1
			for _, entry := range snapshot.entries {
				if filepath.Join(snapshot.root, entry.relative) == path {
					originalGID = entry.gid
					break
				}
			}
			if originalGID >= 0 && int(stat.Gid) != originalGID {
				t.Errorf("%s gid = %d, want %d", path, stat.Gid, originalGID)
			}
		}
	}
	srcInfo, err := os.Lstat(src)
	if err != nil {
		t.Fatal(err)
	}
	if srcInfo.Mode().Perm() != 0o750 {
		t.Errorf("source mode = %04o, want 0750", srcInfo.Mode().Perm())
	}
	if srcInfo.Mode()&os.ModeSetgid == 0 {
		t.Error("source setgid = false, want preserved")
	}
	binInfo, err := os.Lstat(bin)
	if err != nil {
		t.Fatal(err)
	}
	if binInfo.Mode().Perm() != 0o750 || binInfo.Mode()&os.ModeSetgid != 0 {
		t.Errorf("bin mode = %v, want 0750 without setgid", binInfo.Mode())
	}
	setgidInfo, err := os.Lstat(setgidDir)
	if err != nil {
		t.Fatal(err)
	}
	if setgidInfo.Mode().Perm() != 0o750 || setgidInfo.Mode()&os.ModeSetgid == 0 {
		t.Errorf("setgid directory mode = %v, want 0750 with setgid", setgidInfo.Mode())
	}
	fileInfo, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Mode().Perm() != 0o640 || fileInfo.Mode()&os.ModeSetgid != 0 {
		t.Errorf("file mode = %v, want 0640 without setgid", fileInfo.Mode())
	}
	for _, entry := range snapshot.entries {
		if filepath.Join(snapshot.root, entry.relative) == file {
			if os.SameFile(fileInfo, entry.info) {
				t.Error("cross-device rollback unexpectedly reused the original file inode")
			}
			break
		}
	}
	lchownCalls := 0
	chmodCalls := 0
	oldLchown := restoreLchown
	oldChmod := restoreChmod
	restoreLchown = func(string, int, int) error {
		lchownCalls++
		return nil
	}
	restoreChmod = func(string, os.FileMode) error {
		chmodCalls++
		return nil
	}
	t.Cleanup(func() {
		restoreLchown = oldLchown
		restoreChmod = oldChmod
	})
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership unchanged: %v", err)
	}
	if lchownCalls != 0 || chmodCalls != 0 {
		t.Fatalf("unchanged restore calls = lchown %d, chmod %d; want 0, 0", lchownCalls, chmodCalls)
	}
}

func TestInheritGroup(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "plugin")
	if err := os.MkdirAll(filepath.Join(child, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "sub", "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InheritGroup(child, parent); err != nil {
		t.Fatalf("InheritGroup: %v", err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	wantGid := parentInfo.Sys().(*syscall.Stat_t).Gid
	for _, path := range []string{child, filepath.Join(child, "sub"), filepath.Join(child, "sub", "file")} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if gid := info.Sys().(*syscall.Stat_t).Gid; gid != wantGid {
			t.Errorf("%s gid = %d, want %d", path, gid, wantGid)
		}
	}
	if err := InheritGroup(child, filepath.Join(parent, "missing")); err == nil {
		t.Fatal("InheritGroup with missing parent: want error, got nil")
	}
}

func TestInheritGroupPreservesSetgid(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "plugin")
	if err := os.Mkdir(child, 0o755|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(child, 0o755|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(child); err != nil {
		t.Fatal(err)
	} else if info.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve setgid on directories")
	}
	if err := InheritGroup(child, parent); err != nil {
		t.Fatalf("InheritGroup: %v", err)
	}
	info, err := os.Stat(child)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSetgid == 0 {
		t.Fatalf("directory mode = %v, want setgid preserved", info.Mode())
	}
}

func TestInheritGroupSetgidPropagatesToNewDirectories(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "payload")
	bin := filepath.Join(child, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o755|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := InheritGroupSetgid(child, parent); err != nil {
		t.Fatalf("InheritGroupSetgid: %v", err)
	}
	created := filepath.Join(bin, "built")
	if err := os.Mkdir(created, 0o755); err != nil {
		t.Fatal(err)
	}
	parentInfo, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	createdInfo, err := os.Stat(created)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := createdInfo.Sys().(*syscall.Stat_t).Gid, parentInfo.Sys().(*syscall.Stat_t).Gid; got != want {
		t.Errorf("new directory gid = %d, want inherited parent gid %d", got, want)
	}
	if runtime.GOOS == "linux" && createdInfo.Mode()&os.ModeSetgid == 0 {
		t.Errorf("new directory mode = %v, want inherited setgid", createdInfo.Mode())
	}
}

func TestInheritGroupSupplementary(t *testing.T) {
	gid := -1
	groups, err := os.Getgroups()
	if err != nil {
		t.Skipf("Getgroups: %v", err)
	}
	for _, g := range groups {
		if g != os.Getgid() {
			gid = g
			break
		}
	}
	if gid < 0 {
		t.Skip("no supplementary group different from primary gid")
	}
	base := t.TempDir()
	parent := filepath.Join(base, "plugin")
	child := filepath.Join(parent, "example")
	if err := os.MkdirAll(child, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(parent, -1, gid); err != nil {
		t.Skipf("cannot chown parent to supplementary group: %v", err)
	}
	if err := InheritGroup(child, parent); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(child)
	if err != nil {
		t.Fatal(err)
	}
	if got := int(info.Sys().(*syscall.Stat_t).Gid); got != gid {
		t.Errorf("child gid = %d, want supplementary gid %d", got, gid)
	}
}

// resolvedTestPath resolves symlinks in a test path so it can be compared
// with paths returned by ownership snapshot/restore helpers, which resolve
// symlinks (for example /var -> /private/var for t.TempDir() on macOS).
func resolvedTestPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks(%q) error = %v", path, err)
	}
	return resolved
}

func supplementaryGID(t *testing.T) int {
	t.Helper()
	groups, err := os.Getgroups()
	if err != nil {
		t.Skipf("Getgroups: %v", err)
	}
	for _, gid := range groups {
		if gid != os.Getegid() {
			return gid
		}
	}
	t.Skip("no supplementary group different from primary group")
	return 0
}

func sharedRoot(t *testing.T) (string, int) {
	t.Helper()
	gid := supplementaryGID(t)
	root := t.TempDir()
	if err := os.Chown(root, -1, gid); err != nil {
		t.Skipf("Chown shared root: %v", err)
	}
	if err := os.Chmod(root, os.ModeSetgid|0o775); err != nil {
		t.Fatal(err)
	}
	return root, gid
}

func TestRestoreGroupOwnershipKeepsPrivateDirectoryMode(t *testing.T) {
	root, gid := sharedRoot(t)
	if err := os.Chmod(root, 0o775); err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotGroupOwnership(root)
	if err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(root, "private")
	if err := os.Mkdir(private, 0o700|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(private, 0o700|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(private); err != nil {
		t.Fatal(err)
	} else if info.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve setgid on directories")
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(private)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 || info.Mode()&os.ModeSetgid != 0 {
		t.Fatalf("private mode = %v, want 0700 without setgid", info.Mode())
	}
	if stat := info.Sys().(*syscall.Stat_t); int(stat.Gid) != gid {
		t.Fatalf("private gid = %d, want shared %d", stat.Gid, gid)
	}
}

func TestRestoreGroupOwnershipPreservesStickyAndInheritedSetgid(t *testing.T) {
	root, _ := sharedRoot(t)
	snapshot, err := SnapshotGroupOwnership(root)
	if err != nil {
		t.Fatal(err)
	}
	sticky := filepath.Join(root, "drop")
	if err := os.Mkdir(sticky, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sticky, 0o777|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	inherited := filepath.Join(root, "inherited")
	if err := os.Mkdir(inherited, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(inherited, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	stickyInfo, err := os.Stat(sticky)
	if err != nil {
		t.Fatal(err)
	}
	if stickyInfo.Mode()&os.ModeSticky == 0 {
		t.Skip("filesystem does not preserve the sticky bit on directories")
	}
	inheritedInfo, err := os.Stat(inherited)
	if err != nil {
		t.Fatal(err)
	}
	if inheritedInfo.Mode()&os.ModeSetgid == 0 {
		t.Skip("filesystem does not preserve setgid on directories")
	}

	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatal(err)
	}
	stickyInfo, err = os.Stat(sticky)
	if err != nil {
		t.Fatal(err)
	}
	if stickyInfo.Mode().Perm() != 0o777 || stickyInfo.Mode()&os.ModeSticky == 0 {
		t.Errorf("sticky directory mode = %v, want 01777", stickyInfo.Mode())
	}
	inheritedInfo, err = os.Stat(inherited)
	if err != nil {
		t.Fatal(err)
	}
	if inheritedInfo.Mode()&os.ModeSetgid == 0 {
		t.Errorf("inherited directory mode = %v, want setgid preserved", inheritedInfo.Mode())
	}
}

func TestRestoreGroupOwnershipRestoresReplacedFileGroup(t *testing.T) {
	root, _ := sharedRoot(t)
	file := filepath.Join(root, "config")
	if err := os.WriteFile(file, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(file, -1, os.Getegid()); err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotGroupOwnership(root)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(root, ".config.tmp")
	if err := os.WriteFile(tmp, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, file); err != nil {
		t.Fatal(err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if stat := info.Sys().(*syscall.Stat_t); int(stat.Gid) != os.Getegid() {
		t.Fatalf("replaced file gid = %d, want original %d", stat.Gid, os.Getegid())
	}
}

func TestRestoreGroupOwnershipIgnoresNoExecDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission bits")
	}
	root := t.TempDir()
	snapshot, err := SnapshotGroupOwnership(root)
	if err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership with no-exec directory: %v", err)
	}
}

func TestMoveFilesRecordedKeepsLinkedFileTarget(t *testing.T) {
	external := filepath.Join(t.TempDir(), "external.conf")
	if err := os.WriteFile(external, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	link := filepath.Join(source, "config")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	if _, err := MoveFilesRecorded(link, destination); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(external); err != nil {
		t.Fatalf("external target moved away: %v", err)
	}
	moved := filepath.Join(destination, "config")
	target, err := os.Readlink(moved)
	if err != nil {
		t.Fatalf("moved entry is not a symlink: %v", err)
	}
	if target != external {
		t.Fatalf("moved link target = %q, want %q", target, external)
	}
}

func TestSnapshotGroupOwnershipKeepsSymlinkToFileRoot(t *testing.T) {
	shared, sharedGID := sharedRoot(t)
	target := filepath.Join(t.TempDir(), "external.conf")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	link := filepath.Join(source, "config")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotGroupOwnership(link)
	if err != nil {
		t.Fatalf("SnapshotGroupOwnership: %v", err)
	}
	absoluteLink, err := filepath.Abs(link)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.root != absoluteLink {
		t.Fatalf("snapshot root = %q, want symlink path %q", snapshot.root, absoluteLink)
	}

	destination := t.TempDir()
	if _, err := MoveFilesRecorded(link, destination); err != nil {
		t.Fatalf("MoveFilesRecorded symlink: %v", err)
	}
	movedLink := filepath.Join(destination, filepath.Base(link))
	if err := InheritGroupSetgid(movedLink, shared); err != nil {
		t.Fatalf("InheritGroupSetgid moved symlink: %v", err)
	}
	if stat := mustLstatStat(t, movedLink); int(stat.Gid) != sharedGID {
		t.Fatalf("moved symlink gid = %d, want shared %d", stat.Gid, sharedGID)
	}
	if _, err := MoveFilesRecorded(movedLink, source); err != nil {
		t.Fatalf("MoveFilesRecorded symlink back: %v", err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership: %v", err)
	}
	for _, entry := range snapshot.entries {
		if filepath.Join(snapshot.root, entry.relative) == link {
			if stat := mustLstatStat(t, link); int(stat.Gid) != entry.gid {
				t.Errorf("restored symlink gid = %d, want %d", stat.Gid, entry.gid)
			}
			break
		}
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Fatalf("restored link target = %q, %v; want %q", got, err, target)
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if stat := targetInfo.Sys().(*syscall.Stat_t); int(stat.Gid) == sharedGID {
		t.Fatalf("external target unexpectedly acquired shared gid %d", sharedGID)
	}
}

func mustLstatStat(t *testing.T, path string) *syscall.Stat_t {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("%s has no Unix stat data", path)
	}
	return stat
}

func TestRestoreGroupOwnershipRecreatedCopy(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "file.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o600|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(src, "setgid")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	fileInfo, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotGroupOwnership(src)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a cross-device copy: new inodes, group-writable modes.
	// The file copy preserves size and mtime; the directory copy does not preserve mtime.
	newFile := file + ".new"
	if err := os.WriteFile(newFile, []byte("hello"), 0o620); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(newFile, 0o620); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newFile, fileInfo.ModTime(), fileInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newFile, file); err != nil {
		t.Fatal(err)
	}
	recreatedInfo, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(fileInfo, recreatedInfo) {
		t.Fatal("recreated file shares the original inode")
	}
	newDir := dir + ".new"
	if err := os.Mkdir(newDir, 0o770); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(newDir, 0o770); err != nil {
		t.Fatal(err)
	}
	later := dirInfo.ModTime().Add(time.Hour)
	if err := os.Chtimes(newDir, later, later); err != nil {
		t.Fatal(err)
	}
	oldDir := dir + ".old"
	if err := os.Rename(dir, oldDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newDir, dir); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(oldDir); err != nil {
		t.Fatal(err)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatal(err)
	}
	gotFile, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if gotFile.Mode().Perm() != 0o600 {
		t.Fatalf("file perm = %o, want 600", gotFile.Mode().Perm())
	}
	gotDir, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if gotDir.Mode().Perm() != 0o750 {
		t.Fatalf("dir perm = %o, want 750", gotDir.Mode().Perm())
	}
}

func TestInheritGroupSkipsNonMemberEntries(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "shared")
	if err := os.Mkdir(parent, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	nonMemberDir := filepath.Join(parent, "nonmember-dir")
	if err := os.Mkdir(nonMemberDir, 0o750); err != nil {
		t.Fatal(err)
	}
	nonMemberFile := filepath.Join(nonMemberDir, "nonmember.txt")
	if err := os.WriteFile(nonMemberFile, []byte("keep"), 0o640); err != nil {
		t.Fatal(err)
	}
	memberDir := filepath.Join(parent, "member-dir")
	if err := os.Mkdir(memberDir, 0o750); err != nil {
		t.Fatal(err)
	}
	memberFile := filepath.Join(memberDir, "member.txt")
	if err := os.WriteFile(memberFile, []byte("inherit"), 0o640); err != nil {
		t.Fatal(err)
	}
	gid := supplementaryGID(t)
	if err := os.Lchown(parent, -1, gid); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(memberDir, -1, gid); err != nil {
		t.Fatal(err)
	}
	if err := os.Lchown(memberFile, -1, gid); err != nil {
		t.Fatal(err)
	}
	origNonMemberStat := mustLstatStat(t, nonMemberFile)
	origNonMemberInfo, err := os.Lstat(nonMemberFile)
	if err != nil {
		t.Fatal(err)
	}
	origCurrentGroupIDs := CurrentGroupIDs
	defer func() { CurrentGroupIDs = origCurrentGroupIDs }()
	CurrentGroupIDs = func() (map[int]struct{}, error) {
		return map[int]struct{}{}, nil
	}
	if err := InheritGroup(nonMemberFile, parent); err != nil {
		t.Fatalf("InheritGroup(nonMemberFile, parent) returned error: %v", err)
	}
	gotNonMemberInfo, err := os.Lstat(nonMemberFile)
	if err != nil {
		t.Fatal(err)
	}
	if gotNonMemberInfo.Mode() != origNonMemberInfo.Mode() {
		t.Fatalf("non-member file mode = %v, want unchanged %v", gotNonMemberInfo.Mode(), origNonMemberInfo.Mode())
	}
	if got := mustLstatStat(t, nonMemberFile).Gid; got != origNonMemberStat.Gid {
		t.Fatalf("non-member file gid = %d, want unchanged %d", got, origNonMemberStat.Gid)
	}
	CurrentGroupIDs = origCurrentGroupIDs
	if err := InheritGroupSetgid(memberDir, parent); err != nil {
		t.Fatalf("InheritGroupSetgid(memberDir, parent) returned error: %v", err)
	}
	gotMemberDirInfo, err := os.Lstat(memberDir)
	if err != nil {
		t.Fatal(err)
	}
	if gotMemberDirInfo.Mode()&os.ModeSetgid == 0 {
		t.Fatalf("member dir mode = %v, want setgid applied", gotMemberDirInfo.Mode())
	}
	gotMemberFileInfo, err := os.Lstat(memberFile)
	if err != nil {
		t.Fatal(err)
	}
	if gotMemberFileInfo.Mode().Perm() != 0o640 {
		t.Fatalf("member file mode = %v, want perm 0640", gotMemberFileInfo.Mode())
	}
}

func TestRestoreGroupOwnershipIgnoresUntrackedPermissionError(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tracked := filepath.Join(root, "tracked.txt")
	if err := os.WriteFile(tracked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapshot, err := SnapshotGroupOwnership(root)
	if err != nil {
		t.Fatal(err)
	}
	untracked := filepath.Join(root, "untracked.txt")
	if err := os.WriteFile(untracked, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	gid := supplementaryGID(t)
	if err := os.Lchown(untracked, -1, gid); err != nil {
		t.Fatal(err)
	}
	if mustLstatStat(t, untracked).Gid == mustLstatStat(t, root).Gid {
		t.Skip("untracked entry group matches ancestor group on this platform")
	}
	orig := restoreLchown
	defer func() { restoreLchown = orig }()
	called := false
	restoreLchown = func(name string, uid, gid int) error {
		if filepath.Base(name) == filepath.Base(untracked) {
			called = true
			return &os.PathError{Op: "lchown", Path: name, Err: syscall.EPERM}
		}
		return orig(name, uid, gid)
	}
	if err := RestoreGroupOwnership(snapshot); err != nil {
		t.Fatalf("RestoreGroupOwnership() error = %v, want nil", err)
	}
	if !called {
		t.Fatal("restoreLchown seam was not invoked for untracked entry")
	}
}

func TestInheritGroupAllIncludesNonMemberEntries(t *testing.T) {
	suppGID := supplementaryGID(t)
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	path := filepath.Join(root, "payload")
	for _, dir := range []string{parent, path} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chown(parent, -1, suppGID); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(path, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := CurrentGroupIDs
	defer func() { CurrentGroupIDs = orig }()
	CurrentGroupIDs = func() (map[int]struct{}, error) { return map[int]struct{}{suppGID: {}}, nil }
	if err := InheritGroupAll(path, parent); err != nil {
		t.Fatal(err)
	}
	if got := mustLstatStat(t, file).Gid; got != uint32(suppGID) {
		t.Fatalf("file gid = %d, want %d", got, suppGID)
	}
	if err := os.Chown(file, -1, os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if err := InheritGroupSetgidAll(path, parent); err != nil {
		t.Fatal(err)
	}
	if got := mustLstatStat(t, file).Gid; got != uint32(suppGID) {
		t.Fatalf("file gid after SetgidAll = %d, want %d", got, suppGID)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSetgid == 0 {
		t.Fatalf("payload mode = %v, want setgid", info.Mode())
	}
}
