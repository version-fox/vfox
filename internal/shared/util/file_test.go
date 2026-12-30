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

package util

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestRenameDirKeepsInstallationOnFailure(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "installed")
	dst := filepath.Join(dir, "missing", "removing")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "data"), []byte("payload"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RenameDir(src, dst); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("RenameDir with missing parent returned %v, want fs.ErrNotExist", err)
	}
	if err := os.Mkdir(filepath.Dir(dst), 0755); err != nil {
		t.Fatal(err)
	}
	if err := RenameDir(src, dst); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dst, "data")); err != nil || string(data) != "payload" {
		t.Fatalf("moved file contains %q, err = %v", data, err)
	}
}

func TestMovePathFallsBackOnCrossDeviceRename(t *testing.T) {
	oldRenamePath := renamePath
	renamePath = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() {
		renamePath = oldRenamePath
	})

	srcDir := filepath.Join(t.TempDir(), "src")
	dstDir := filepath.Join(t.TempDir(), "dst")
	nestedDir := filepath.Join(srcDir, "nested")

	if err := os.MkdirAll(nestedDir, 0755); err != nil {
		t.Fatalf("failed to create source directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.lua"), []byte("print('hello')\n"), 0644); err != nil {
		t.Fatalf("failed to write root file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "config.txt"), []byte("ok"), 0600); err != nil {
		t.Fatalf("failed to write nested file: %v", err)
	}
	sourceInfo, err := os.Stat(filepath.Join(nestedDir, "config.txt"))
	if err != nil {
		t.Fatalf("failed to stat source nested file: %v", err)
	}

	if err := MovePath(srcDir, dstDir); err != nil {
		t.Fatalf("MovePath returned error: %v", err)
	}

	if _, err := os.Stat(srcDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected source to be removed, got err=%v", err)
	}

	content, err := os.ReadFile(filepath.Join(dstDir, "main.lua"))
	if err != nil {
		t.Fatalf("failed to read moved root file: %v", err)
	}
	if string(content) != "print('hello')\n" {
		t.Fatalf("unexpected root file content: %q", content)
	}

	info, err := os.Stat(filepath.Join(dstDir, "nested", "config.txt"))
	if err != nil {
		t.Fatalf("failed to stat moved nested file: %v", err)
	}
	if info.Mode().Perm() != sourceInfo.Mode().Perm() {
		t.Fatalf("expected nested file mode %o, got %o", sourceInfo.Mode().Perm(), info.Mode().Perm())
	}
}

func TestMovePathReturnsNonCrossDeviceErrors(t *testing.T) {
	oldRenamePath := renamePath
	renamePath = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: os.ErrPermission}
	}
	t.Cleanup(func() {
		renamePath = oldRenamePath
	})

	srcFile := filepath.Join(t.TempDir(), "plugin.lua")
	dstFile := filepath.Join(t.TempDir(), "plugin-copy.lua")

	if err := os.WriteFile(srcFile, []byte("print('hello')\n"), 0644); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}

	err := MovePath(srcFile, dstFile)
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected permission error, got %v", err)
	}

	if _, statErr := os.Stat(srcFile); statErr != nil {
		t.Fatalf("expected source file to remain in place, got %v", statErr)
	}
	if _, statErr := os.Stat(dstFile); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected destination file to be absent, got %v", statErr)
	}
}

func TestMoveFilesFallsBackOnCrossDeviceRename(t *testing.T) {
	oldRenamePath := renamePath
	renames := 0
	renamePath = func(oldPath, newPath string) error {
		renames++
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() {
		renamePath = oldRenamePath
	})

	srcDir := filepath.Join(t.TempDir(), "payload")
	if err := os.MkdirAll(filepath.Join(srcDir, "bin"), 0755); err != nil {
		t.Fatalf("failed to create source directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "bin", "tool"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}
	srcFile := filepath.Join(t.TempDir(), "tool.bin")
	if err := os.WriteFile(srcFile, []byte("bin"), 0644); err != nil {
		t.Fatalf("failed to write source file: %v", err)
	}
	targetDir := t.TempDir()

	if err := MoveFiles(srcDir, targetDir); err != nil {
		t.Fatalf("MoveFiles(dir) returned error: %v", err)
	}
	if err := MoveFiles(srcFile, targetDir); err != nil {
		t.Fatalf("MoveFiles(file) returned error: %v", err)
	}

	if renames != 2 {
		t.Fatalf("expected MoveFiles to go through the cross-device fallback twice, got %d", renames)
	}
	if content, err := os.ReadFile(filepath.Join(targetDir, "bin", "tool")); err != nil || string(content) != "#!/bin/sh\n" {
		t.Fatalf("unexpected moved directory entry: %q, %v", content, err)
	}
	if content, err := os.ReadFile(filepath.Join(targetDir, "tool.bin")); err != nil || string(content) != "bin" {
		t.Fatalf("unexpected moved file: %q, %v", content, err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected source entry to be removed, got err=%v", err)
	}
	if _, err := os.Stat(srcFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected source file to be removed, got err=%v", err)
	}
}

func forceCrossDeviceRename(t *testing.T) {
	t.Helper()
	oldRenamePath := renamePath
	renamePath = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() {
		renamePath = oldRenamePath
	})
}

func mustWrite(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks not available: %v", err)
		}
		t.Fatal(err)
	}
}

func TestMoveFilesKeepsLinksAcrossDevices(t *testing.T) {
	forceCrossDeviceRename(t)

	srcDir := filepath.Join(t.TempDir(), "payload")
	mustWrite(t, filepath.Join(srcDir, "lib", "npm", "bin", "npm-cli.sh"), "cli", 0755)
	mustWrite(t, filepath.Join(srcDir, "share", "v1", "doc"), "doc", 0644)
	if err := os.MkdirAll(filepath.Join(srcDir, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		filepath.Join("bin", "npm"):        filepath.Join("..", "lib", "npm", "bin", "npm-cli.sh"),
		"lib64":                            "lib",
		filepath.Join("share", "current"):  "v1",
		filepath.Join("share", "dangling"): "missing",
	}
	for link, target := range links {
		mustSymlink(t, target, filepath.Join(srcDir, link))
	}
	targetDir := t.TempDir()

	if err := MoveFiles(srcDir, targetDir); err != nil {
		t.Fatalf("MoveFiles returned error: %v", err)
	}

	for link, want := range links {
		got, err := os.Readlink(filepath.Join(targetDir, link))
		if err != nil || got != want {
			t.Errorf("%s: got link %q, %v; want link to %q", link, got, err, want)
		}
	}
	if content, err := os.ReadFile(filepath.Join(targetDir, "bin", "npm")); err != nil || string(content) != "cli" {
		t.Errorf("bin/npm does not resolve to the copied script: %q, %v", content, err)
	}
	if content, err := os.ReadFile(filepath.Join(targetDir, "share", "current", "doc")); err != nil || string(content) != "doc" {
		t.Errorf("share/current/doc does not resolve through directory link: %q, %v", content, err)
	}
	if entries, err := os.ReadDir(srcDir); err != nil || len(entries) != 0 {
		t.Errorf("expected source to be emptied, got %v, %v", entries, err)
	}
}

func TestMoveFilesLeavesSourceIntactWhenCopyFails(t *testing.T) {
	forceCrossDeviceRename(t)

	srcDir := filepath.Join(t.TempDir(), "payload")
	mustWrite(t, filepath.Join(srcDir, "a", "file"), "a", 0644)
	mustWrite(t, filepath.Join(srcDir, "b", "file"), "b", 0644)
	mustWrite(t, filepath.Join(srcDir, "c"), "c", 0644)
	targetDir := t.TempDir()
	// "a" copies, then "b" collides with what is already in the target.
	mustWrite(t, filepath.Join(targetDir, "b"), "existing", 0644)

	if err := MoveFiles(srcDir, targetDir); err == nil {
		t.Fatal("expected MoveFiles to fail")
	}

	for name, want := range map[string]string{
		filepath.Join("a", "file"): "a",
		filepath.Join("b", "file"): "b",
		"c":                        "c",
	} {
		if content, err := os.ReadFile(filepath.Join(srcDir, name)); err != nil || string(content) != want {
			t.Errorf("source %s changed: %q, %v", name, content, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(targetDir, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected the partial copy of a to be removed, got err=%v", err)
	}
	if content, err := os.ReadFile(filepath.Join(targetDir, "b")); err != nil || string(content) != "existing" {
		t.Errorf("existing target entry changed: %q, %v", content, err)
	}
}

func TestMoveFilesCopiesReadOnlyDirectories(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permission bits are not enforced on Windows")
	}
	forceCrossDeviceRename(t)

	srcDir := filepath.Join(t.TempDir(), "payload")
	roDir := filepath.Join(srcDir, "ro")
	mustWrite(t, filepath.Join(roDir, "sub", "file"), "data", 0644)
	targetDir := t.TempDir()
	for _, dir := range []string{filepath.Join(roDir, "sub"), roDir} {
		if err := os.Chmod(dir, 0555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, root := range []string{srcDir, targetDir} {
			_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err == nil && d.IsDir() {
					_ = os.Chmod(p, 0755)
				}
				return nil
			})
		}
	})

	if err := MoveFiles(srcDir, targetDir); err != nil {
		t.Fatalf("MoveFiles returned error: %v", err)
	}

	if content, err := os.ReadFile(filepath.Join(targetDir, "ro", "sub", "file")); err != nil || string(content) != "data" {
		t.Fatalf("unexpected copied file: %q, %v", content, err)
	}
	for _, dir := range []string{filepath.Join(targetDir, "ro"), filepath.Join(targetDir, "ro", "sub")} {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0555 {
			t.Errorf("%s: expected mode 0555, got %v, %v", dir, info, err)
		}
	}
	if _, err := os.Lstat(roDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected read-only source to be removed, got err=%v", err)
	}
}

func TestMoveFilesRecordedReturnsWhatWasMovedBeforeAnError(t *testing.T) {
	srcDir, targetDir := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(srcDir, "a"), "a", 0644)
	mustWrite(t, filepath.Join(srcDir, "b"), "b", 0644)
	oldRenamePath := renamePath
	renamePath = func(oldPath, newPath string) error {
		if filepath.Base(oldPath) == "b" {
			return os.ErrPermission
		}
		return oldRenamePath(oldPath, newPath)
	}
	t.Cleanup(func() { renamePath = oldRenamePath })

	moved, err := MoveFilesRecorded(srcDir, targetDir)
	if !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected the error of the rename, got %v", err)
	}
	want := Move{Src: filepath.Join(srcDir, "a"), Dst: filepath.Join(targetDir, "a")}
	if len(moved) != 1 || moved[0] != want {
		t.Errorf("expected only %v, got %v", want, moved)
	}
}

// A source that is still there was not taken, so a failed install has nothing to put back.
func TestMoveFilesRecordedLeavesOutWhatIsStillAtTheSource(t *testing.T) {
	forceCrossDeviceRename(t)
	srcDir, targetDir := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(srcDir, "gone"), "a", 0644)
	mustWrite(t, filepath.Join(srcDir, "part", "gone"), "b", 0644)
	mustWrite(t, filepath.Join(srcDir, "part", "left"), "c", 0644)
	mustWrite(t, filepath.Join(srcDir, "stays"), "d", 0644)
	prevRemove, prevWarn := RemoveTree, warnCleanupFn
	RemoveTree = func(path string) error {
		switch filepath.Base(path) {
		case "stays":
			return os.ErrPermission
		case "part":
			return errors.Join(os.Remove(filepath.Join(path, "gone")), os.ErrPermission)
		}
		return removeTree(path)
	}
	warnCleanupFn = func(string, error) {}
	t.Cleanup(func() { RemoveTree, warnCleanupFn = prevRemove, prevWarn })

	moved, err := MoveFilesRecorded(srcDir, targetDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Move{
		{Src: filepath.Join(srcDir, "gone"), Dst: filepath.Join(targetDir, "gone")},
		{Src: filepath.Join(srcDir, "part", "gone"), Dst: filepath.Join(targetDir, "part", "gone")},
	}
	if !slices.Equal(moved, want) {
		t.Errorf("got %v, want %v", moved, want)
	}
	moved, err = MoveFilesRecorded(filepath.Join(srcDir, "stays"), t.TempDir())
	if err != nil || len(moved) != 0 {
		t.Errorf("a file that is still there: got %v, %v", moved, err)
	}
}

func TestMoveFilesKeepsCopyWhenSourceRemovalFails(t *testing.T) {
	forceCrossDeviceRename(t)

	srcDir := filepath.Join(t.TempDir(), "payload")
	mustWrite(t, filepath.Join(srcDir, "bin", "tool"), "tool", 0755)
	mustWrite(t, filepath.Join(srcDir, "share", "notes"), "notes", 0644)
	targetDir := t.TempDir()

	prevRemove := RemoveTree
	prevWarn := warnCleanupFn
	var warned []string
	RemoveTree = func(path string) error {
		if filepath.Base(path) == "share" {
			return os.ErrPermission
		}
		return removeTree(path)
	}
	warnCleanupFn = func(path string, err error) {
		warned = append(warned, filepath.Base(path))
	}
	t.Cleanup(func() {
		RemoveTree = prevRemove
		warnCleanupFn = prevWarn
	})

	if err := MoveFiles(srcDir, targetDir); err != nil {
		t.Fatalf("MoveFiles returned error on source cleanup failure: %v", err)
	}
	if len(warned) != 1 || warned[0] != "share" {
		t.Errorf("expected warning for share, got %v", warned)
	}
	for rel, want := range map[string]string{
		filepath.Join("bin", "tool"):    "tool",
		filepath.Join("share", "notes"): "notes",
	} {
		if content, err := os.ReadFile(filepath.Join(targetDir, rel)); err != nil || string(content) != want {
			t.Errorf("copied %s missing or changed: %q, %v", rel, content, err)
		}
	}
}

func TestMoveFilesPreservesModTimeAndSpecialBits(t *testing.T) {
	forceCrossDeviceRename(t)

	srcDir := filepath.Join(t.TempDir(), "payload")
	subDir := filepath.Join(srcDir, "sub")
	filePath := filepath.Join(subDir, "item")
	mustWrite(t, filePath, "payload", 0755)

	oldTime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filePath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(subDir, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(subDir, 0777|fs.ModeSticky); err != nil {
			t.Fatal(err)
		}
	}

	targetDir := t.TempDir()
	if err := MoveFiles(srcDir, targetDir); err != nil {
		t.Fatalf("MoveFiles returned error: %v", err)
	}

	gotFile, err := os.Stat(filepath.Join(targetDir, "sub", "item"))
	if err != nil {
		t.Fatal(err)
	}
	if !gotFile.ModTime().Truncate(time.Second).Equal(oldTime) {
		t.Errorf("file mtime = %v, want %v", gotFile.ModTime(), oldTime)
	}

	gotDir, err := os.Stat(filepath.Join(targetDir, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if !gotDir.ModTime().Truncate(time.Second).Equal(oldTime) {
		t.Errorf("dir mtime = %v, want %v", gotDir.ModTime(), oldTime)
	}
	if runtime.GOOS != "windows" && gotDir.Mode()&fs.ModeSticky == 0 {
		t.Errorf("expected sticky bit to be preserved on %s, got mode %v", gotDir.Name(), gotDir.Mode())
	}
}

func TestMoveFilesKeepsSpecialBitsAndTimesAroundLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no setuid or setgid bits")
	}
	forceCrossDeviceRename(t)
	src := filepath.Join(t.TempDir(), "payload")
	mustWrite(t, filepath.Join(src, "bin", "suid"), "x", 0755)
	mustWrite(t, filepath.Join(src, "bin", "sgid"), "x", 0755)
	mustSymlink(t, "suid", filepath.Join(src, "bin", "alias"))
	modes := map[string]fs.FileMode{
		"bin/suid": 0755 | fs.ModeSetuid,
		"bin/sgid": 0755 | fs.ModeSetgid,
	}
	for rel, mode := range modes {
		if err := os.Chmod(filepath.Join(src, rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(src, "bin"), old, old); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := MoveFiles(src, dst); err != nil {
		t.Fatal(err)
	}
	for rel, want := range modes {
		info, err := os.Stat(filepath.Join(dst, rel))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode() & copyModeMask; got != want {
			t.Errorf("%s: mode %v, want %v", rel, got, want)
		}
	}
	info, err := os.Stat(filepath.Join(dst, "bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Errorf("bin: time %v, want %v", info.ModTime(), old)
	}
}

func TestMoveFilesRemovesWhatItCopiedWhenACopyFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a file that cannot be read needs a Unix user that is not root")
	}
	forceCrossDeviceRename(t)
	src := filepath.Join(t.TempDir(), "payload")
	mustWrite(t, filepath.Join(src, "a", "file"), "a", 0644)
	mustWrite(t, filepath.Join(src, "b", "secret"), "b", 0)
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(src, "b", "secret"), 0644)
	})
	dst := t.TempDir()
	if err := MoveFiles(src, dst); err == nil {
		t.Fatal("expected MoveFiles to fail")
	}
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
		t.Errorf("the failed move left %v in the target, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(src, "a", "file")); err != nil {
		t.Errorf("the source changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(src, "b", "secret")); err != nil {
		t.Errorf("the source changed: %v", err)
	}
}
