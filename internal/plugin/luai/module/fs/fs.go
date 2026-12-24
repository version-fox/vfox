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

package fs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/version-fox/vfox/internal/shared/util"
	lua "github.com/yuin/gopher-lua"
)

type Operation struct {
	rootPath string
}

func (f *Operation) path(path string) string {
	return filepath.Join(f.rootPath, path)
}

func raiseOnError(L *lua.LState, err error) {
	if err != nil {
		L.RaiseError("%s", err.Error())
	}
}

func returnTrue(L *lua.LState) int {
	L.Push(lua.LTrue)
	return 1
}

func (f *Operation) copy(L *lua.LState) int {
	src := L.CheckString(1)
	dest := L.CheckString(2)
	info, err := os.Stat(f.path(src))
	raiseOnError(L, err)
	if info.IsDir() {
		raiseOnError(L, copyDirectory(f.path(src), f.path(dest)))
		return returnTrue(L)
	}
	content, err := os.ReadFile(f.path(src))
	raiseOnError(L, err)
	raiseOnError(L, os.WriteFile(f.path(dest), content, info.Mode().Perm()))
	return returnTrue(L)
}

// copyDirectory preserves symlinks without following them, including on Go 1.24.
// Like os.CopyFS, it does not overwrite existing files.
func copyDirectory(src, dest string) error {
	// The source itself may name a directory through a symlink.
	src, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0777)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		if !entry.Type().IsRegular() {
			return &os.PathError{Op: "copy", Path: path, Err: os.ErrInvalid}
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = input.Close() }()
		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666|info.Mode().Perm())
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(output, input)
		closeErr := output.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

func (f *Operation) remove(L *lua.LState) int {
	path := L.CheckString(1)
	info, err := os.Lstat(f.path(path))
	raiseOnError(L, err)
	if info.IsDir() {
		raiseOnError(L, os.RemoveAll(f.path(path)))
	} else {
		raiseOnError(L, os.Remove(f.path(path)))
	}
	return returnTrue(L)
}

func (f *Operation) move(L *lua.LState) int {
	src := L.CheckString(1)
	dest := L.CheckString(2)
	srcPath := f.path(src)
	destPath := f.path(dest)
	if info, err := os.Stat(destPath); err == nil && info.IsDir() {
		destPath = filepath.Join(destPath, filepath.Base(srcPath))
	}
	raiseOnError(L, movePath(srcPath, destPath))
	return returnTrue(L)
}

// movePath is util.MovePath with mv's destination rules: an existing
// destination file is replaced, but only once the move is known to work.
// The destination is never removed up front, so a move that fails (a
// source that cannot be renamed or read, for example) leaves it as it
// was, and a same-file-system move stays a single rename.
func movePath(srcPath, destPath string) error {
	srcInfo, srcErr := os.Lstat(srcPath)
	destInfo, destErr := os.Lstat(destPath)
	if srcErr == nil && destErr == nil && srcInfo.IsDir() && !destInfo.IsDir() {
		// Refuse before renaming: on Windows the rename would replace
		// the file with the directory, where mv (and a Unix rename)
		// refuse and leave the file in place.
		return fmt.Errorf("cannot move directory %s onto existing file %s", srcPath, destPath)
	}
	if srcErr != nil || destErr != nil || srcInfo.IsDir() || destInfo.IsDir() {
		// No destination to replace, or a directory is involved:
		// MovePath renames, copies across file systems, and reports
		// a directory moved onto a directory.
		return util.MovePath(srcPath, destPath)
	}
	if os.SameFile(srcInfo, destInfo) {
		// Moving a file onto itself, or onto another hard link of
		// itself, changes nothing.
		return nil
	}
	if err := os.Rename(srcPath, destPath); err == nil {
		return nil
	} else if !isCrossDevice(err) {
		return err
	}
	// Across file systems: copy next to the destination first, rename
	// the copy over it, and only then remove the source, so a failed
	// copy leaves the old destination file in place.
	tmpPath, err := copyNextTo(srcPath, srcInfo, destPath)
	if err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Remove(srcPath)
}

func isCrossDevice(err error) bool {
	if errors.Is(err, syscall.EXDEV) {
		return true
	}
	// Windows reports a move to another drive without EXDEV.
	msg := err.Error()
	return strings.Contains(msg, "different disk drive") ||
		strings.Contains(msg, "cannot move the file to a different disk")
}

// copyNextTo copies the non-directory srcPath to a temporary name in the
// destination's directory and returns that name.
func copyNextTo(srcPath string, srcInfo os.FileInfo, destPath string) (string, error) {
	dir := filepath.Dir(destPath)
	if srcInfo.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(srcPath)
		if err != nil {
			return "", err
		}
		tmp, err := os.CreateTemp(dir, ".vfox-move-*")
		if err != nil {
			return "", err
		}
		tmpName := tmp.Name()
		_ = tmp.Close()
		if err := os.Remove(tmpName); err != nil {
			return "", err
		}
		if err := os.Symlink(target, tmpName); err != nil {
			return "", err
		}
		return tmpName, nil
	}
	if !srcInfo.Mode().IsRegular() {
		return "", &os.PathError{Op: "move", Path: srcPath, Err: os.ErrInvalid}
	}
	input, err := os.Open(srcPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = input.Close() }()
	tmp, err := os.CreateTemp(dir, ".vfox-move-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	fail := func(err error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if _, err := io.Copy(tmp, input); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(srcInfo.Mode().Perm()); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}

func (f *Operation) symlink(L *lua.LState) int {
	src := L.CheckString(1)
	dest := L.CheckString(2)
	srcPath, err := filepath.Abs(f.path(src))
	raiseOnError(L, err)
	raiseOnError(L, os.Symlink(srcPath, f.path(dest)))
	return returnTrue(L)
}

func (f *Operation) luaMap() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"copy":    f.copy,
		"remove":  f.remove,
		"move":    f.move,
		"symlink": f.symlink,
	}
}

func (f *Operation) loader(L *lua.LState) int {
	t := L.NewTable()
	L.SetFuncs(t, f.luaMap())
	L.Push(t)
	return 1
}

func Preload(L *lua.LState, rootPath string) {
	operation := &Operation{rootPath: rootPath}
	L.PreloadModule("fs", operation.loader)
}
