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
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

var renamePath = os.Rename

func FileExists(filename string) bool {
	_, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return false
	}
	return err == nil
}

func CopyFile(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = srcFile.Close() }()
	dstFile, err := os.Create(dst)
	if err != nil {
		return err
	}
	// Only for the error paths: the success path closes it and checks the error.
	defer func() { _ = dstFile.Close() }()

	_, err = io.Copy(dstFile, srcFile)
	if err != nil {
		return err
	}
	err = dstFile.Sync()
	if err != nil {
		return err
	}

	return dstFile.Close()
}

// MovePath moves a file or directory to the target path.
// If a cross-device rename fails, it falls back to copy and remove.
func MovePath(src, dst string) error {
	if err := renamePath(src, dst); err == nil {
		return nil
	} else if !isCrossDeviceRenameError(err) {
		return err
	}
	return copyThenRemove([]string{src}, []string{dst})
}

// MoveFiles Move a folder or file to a specified directory
func MoveFiles(src, targetDir string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return MovePath(src, filepath.Join(targetDir, filepath.Base(src)))
	}
	files, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for i, file := range files {
		oldPath := filepath.Join(src, file.Name())
		newPath := filepath.Join(targetDir, file.Name())
		err := renamePath(oldPath, newPath)
		if err == nil {
			continue
		}
		if !isCrossDeviceRenameError(err) {
			return err
		}
		// The rest live on the same file system, so copy them as one payload:
		// a link may point at a sibling that must not be gone yet.
		var srcs, dsts []string
		for _, rest := range files[i:] {
			srcs = append(srcs, filepath.Join(src, rest.Name()))
			dsts = append(dsts, filepath.Join(targetDir, rest.Name()))
		}
		return copyThenRemove(srcs, dsts)
	}
	return nil
}

// copyThenRemove copies each src to its dst and only then removes the
// sources. If any copy fails, the copies made so far are removed and the
// sources are left as they were.
func copyThenRemove(srcs, dsts []string) error {
	var copied []string
	for i, src := range srcs {
		if _, err := os.Lstat(dsts[i]); err == nil {
			removeCopies(copied)
			return &os.PathError{Op: "copy", Path: dsts[i], Err: os.ErrExist}
		}
		err := copyEntry(src, dsts[i])
		copied = append(copied, dsts[i])
		if err != nil {
			removeCopies(copied)
			return err
		}
	}
	for _, src := range srcs {
		if err := removeTree(src); err != nil {
			return err
		}
	}
	return nil
}

func removeCopies(paths []string) {
	for _, p := range paths {
		_ = removeTree(p)
	}
}

// removeTree is os.RemoveAll that also removes the contents of read-only
// directories, which a copied payload may have.
func removeTree(path string) error {
	err := os.RemoveAll(path)
	if err == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr == nil && d.IsDir() {
			if info, err := d.Info(); err == nil {
				_ = os.Chmod(p, info.Mode().Perm()|0700)
			}
		}
		return nil
	})
	return os.RemoveAll(path)
}

// copyEntry copies src to dst without following links, so a link is copied
// as a link. A directory is written to while writable and gets its own mode
// once its contents are in.
func copyEntry(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case mode&os.ModeIrregular != 0:
		// A Windows junction is reported as irregular, and Readlink reads it.
		target, err := os.Readlink(src)
		if err != nil {
			return fmt.Errorf("cannot copy %s: %w", src, err)
		}
		return MkSymlink(target, dst)
	case mode.IsDir():
		if err := os.Mkdir(dst, mode.Perm()|0700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyEntry(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return os.Chmod(dst, mode.Perm())
	case mode.IsRegular():
		if err := CopyFile(src, dst); err != nil {
			return err
		}
		return os.Chmod(dst, mode.Perm())
	default:
		return fmt.Errorf("cannot copy %s: unsupported file type %s", src, mode.Type())
	}
}

// ChangeModeIfNot Change the permission mode of a file if it is not the same as the specified mode
func ChangeModeIfNot(src string, mode os.FileMode) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.Mode() != mode {
		err = os.Chmod(src, mode)
		if err != nil {
			return err
		}
	}
	return nil
}

// IsExecutable Check if a file is executable
func IsExecutable(src string) bool {
	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(src))
		return ext == ".exe" || ext == ".bat" || ext == ".cmd" || ext == ".ps1"
	} else {
		info, err := os.Stat(src)
		if err != nil {
			return false
		}
		return info.Mode()&0111 != 0
	}
}

// MkSymlink Create a symbolic link. On Windows this uses PowerShell's
// New-Item -ItemType Junction, invoked via -EncodedCommand, so paths
// containing spaces, quotes, or backslashes survive the cmd-line layer.
// (The previous implementation shelled out to `cmd.exe /c mklink /j`,
// which Go's exec.Command escapes in a way cmd.exe misinterprets.)
func MkSymlink(oldname, newname string) (err error) {
	if !FileExists(oldname) {
		return fmt.Errorf("source directory '%s' does not exist", oldname)
	}
	if FileExists(newname) {
		return fmt.Errorf("destination '%s' already exists", newname)
	}
	if IsWindows() {
		script := fmt.Sprintf("New-Item -ItemType Junction -Path %s -Target %s -Force",
			psSingleQuote(newname), psSingleQuote(oldname))
		out, err := RunPowerShellScript(script)
		if err != nil {
			return fmt.Errorf("failed to create junction '%s' -> '%s': %w (%s)", newname, oldname, err, strings.TrimSpace(out))
		}
		return nil
	}
	err = os.Symlink(oldname, newname)
	if err != nil {
		return fmt.Errorf("failed to create symlink: %w", err)
	}
	return nil
}

func isCrossDeviceRenameError(err error) bool {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		err = linkErr.Err
	}

	if errors.Is(err, syscall.EXDEV) {
		return true
	}

	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cross-device link") ||
		strings.Contains(msg, "different disk drive") ||
		strings.Contains(msg, "not same device")
}
