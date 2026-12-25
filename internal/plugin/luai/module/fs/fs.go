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
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/env"
)

type Operation struct {
	rootPath string
}

func (f *Operation) path(path string) string {
	return filepath.Join(f.rootPath, path)
}

// rawPath resolves path like path, but keeps the text as given: filepath.Join
// cleans it, and the cleaned "hop/../y" names another file than the kernel
// reaches when hop is a link.
func (f *Operation) rawPath(path string) string {
	if f.rootPath == "" || filepath.IsAbs(path) {
		return path
	}
	return f.rootPath + string(filepath.Separator) + path
}

// joinRaw appends name to dir without cleaning dir.
func joinRaw(dir, name string) string {
	if strings.HasSuffix(dir, string(filepath.Separator)) || (runtime.GOOS == "windows" && strings.HasSuffix(dir, "/")) {
		return dir + name
	}
	return dir + string(filepath.Separator) + name
}

// isNotFound reports whether err says that nothing is at the path, including
// a parent that is a file (ENOTDIR on Unix, which os.IsNotExist does not match).
func isNotFound(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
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

// returnNilAndError is how the queries fail: a missing directory is an
// ordinary answer for them, and plugins should not need pcall to get it.
func returnNilAndError(L *lua.LState, err error) int {
	L.Push(lua.LNil)
	L.Push(lua.LString(err.Error()))
	return 2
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
	raiseOnError(L, os.Rename(srcPath, destPath))
	return returnTrue(L)
}

func (f *Operation) symlink(L *lua.LState) int {
	src := L.CheckString(1)
	dest := L.CheckString(2)
	srcPath, err := filepath.Abs(f.path(src))
	raiseOnError(L, err)
	raiseOnError(L, os.Symlink(srcPath, f.path(dest)))
	return returnTrue(L)
}

// list returns the paths of the entries of a directory, sorted by name, dot
// files included and links not followed, or nil and a message.
func (f *Operation) list(L *lua.LState) int {
	dir := f.rawPath(L.CheckString(1))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return returnNilAndError(L, err)
	}
	paths := L.CreateTable(len(entries), 0)
	for _, entry := range entries {
		paths.Append(lua.LString(joinRaw(dir, entry.Name())))
	}
	L.Push(paths)
	return 1
}

// exists reports whether something is at path, following links as test -e
// does: a dangling link is false. It never raises.
func (f *Operation) exists(L *lua.LState) int {
	_, err := os.Stat(f.rawPath(L.CheckString(1)))
	L.Push(lua.LBool(err == nil))
	return 1
}

// stat describes what is at path: nil when nothing is, nil and a message when
// that cannot be told, else a table. is_dir, is_file and executable follow
// links; is_symlink and link_target describe path itself. Directory junctions
// count as links on Windows, which os.Lstat no longer reports since Go 1.23.
func (f *Operation) stat(L *lua.LState) int {
	path := f.rawPath(L.CheckString(1))
	if _, err := os.Lstat(path); err != nil {
		if isNotFound(err) {
			L.Push(lua.LNil)
			return 1
		}
		return returnNilAndError(L, err)
	}
	isLink := env.IsDirSymlink(path)
	// A link whose target is missing leaves info nil: neither a directory nor
	// a file. Any other failure means the answer cannot be told.
	info, err := os.Stat(path)
	if err != nil && (!isLink || !isNotFound(err)) {
		return returnNilAndError(L, err)
	}
	result := L.NewTable()
	result.RawSetString("is_symlink", lua.LBool(isLink))
	if isLink {
		if target, err := env.ReadDirSymlink(path); err == nil {
			result.RawSetString("link_target", lua.LString(target))
		}
	}
	result.RawSetString("is_dir", lua.LBool(info != nil && info.IsDir()))
	result.RawSetString("is_file", lua.LBool(info != nil && info.Mode().IsRegular()))
	result.RawSetString("executable", lua.LBool(info != nil && env.IsCommand(path, info)))
	L.Push(result)
	return 1
}

func (f *Operation) luaMap() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"copy":    f.copy,
		"remove":  f.remove,
		"move":    f.move,
		"symlink": f.symlink,
		"list":    f.list,
		"exists":  f.exists,
		"stat":    f.stat,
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
