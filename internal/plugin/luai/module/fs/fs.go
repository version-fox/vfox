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
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/util"
)

type Operation struct {
	rootPath string
}

// path is rawPath for the operations that change files, so that they reach the
// file that exists and stat saw: outside Windows a ".." after a link leads out of
// the directory the link points to. What comes after the last ".." is cleaned,
// so a trailing separator still names a link and not its target.
func (f *Operation) path(L *lua.LState, path string) string {
	if runtime.GOOS == "windows" || !strings.Contains("/"+path+"/", "/../") {
		return filepath.Join(f.rootPath, path)
	}
	resolved, err := env.AbsPhysical(f.rawPath(path))
	raiseOnError(L, err)
	return resolved
}

// pathToTake is path for an operation that takes away what is there. Like rm and
// mv, it refuses a path that ends in "..", which names a directory above: with
// "sub/.." that is the one the command runs in, normally the user's project.
func (f *Operation) pathToTake(L *lua.LState, path string) string {
	isSeparator := func(r rune) bool { return r == '/' || r == filepath.Separator }
	elements := strings.FieldsFunc(path[len(filepath.VolumeName(path)):], isSeparator)
	for _, element := range slices.Backward(elements) {
		if element == ".." {
			L.RaiseError("refusing to remove or move %q: the path ends in \"..\"", path)
		}
		if element != "." {
			break
		}
	}
	return f.path(L, path)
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
	srcPath := f.path(L, src)
	destPath := f.path(L, dest)
	info, err := os.Stat(srcPath)
	raiseOnError(L, err)
	if info.IsDir() {
		raiseOnError(L, copyDirectory(srcPath, destPath))
		return returnTrue(L)
	}
	content, err := os.ReadFile(srcPath)
	raiseOnError(L, err)
	raiseOnError(L, os.WriteFile(destPath, content, info.Mode().Perm()))
	return returnTrue(L)
}

// copyDirectory preserves symlinks without following them, including on Go 1.24.
// Like os.CopyFS, it does not overwrite existing files.
func copyDirectory(src, dest string) error {
	// The source itself may name a directory through a symlink or junction.
	src, err := env.EvalDirLinks(src)
	if err != nil {
		return err
	}
	if err := refuseCopyIntoItself(src, dest); err != nil {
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
		// Go reports a Windows junction as ModeIrregular. Recreate it with its
		// stored target and do not walk into it, as a symlink is not walked.
		if entry.Type()&os.ModeIrregular != 0 {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return env.NewDirSymlink(link, target)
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

// refuseCopyIntoItself returns an error when dest is the directory src or is
// below it. The walk would find the copy that it is making and copy that too,
// until the path is too long. dest need not exist yet.
func refuseCopyIntoItself(src, dest string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	// Not filepath.Abs: outside Windows, "../copy" starts at the directory that the
	// working directory links to, and that is where the copy would be written.
	dir, err := env.AbsPhysical(dest)
	if err != nil {
		return err
	}
	for {
		// A link can lead into src: go up from the directory that it reaches.
		if resolved, err := env.EvalDirLinks(dir); err == nil {
			dir = resolved
		}
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, srcInfo) {
			return fmt.Errorf("cannot copy directory %s into itself: %s", src, dest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func (f *Operation) remove(L *lua.LState) int {
	path := f.pathToTake(L, L.CheckString(1))
	info, err := os.Lstat(path)
	raiseOnError(L, err)
	if info.IsDir() {
		raiseOnError(L, os.RemoveAll(path))
	} else {
		raiseOnError(L, os.Remove(path))
	}
	return returnTrue(L)
}

func (f *Operation) move(L *lua.LState) int {
	src := L.CheckString(1)
	dest := L.CheckString(2)
	srcPath := f.pathToTake(L, src)
	destPath := f.path(L, dest)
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
	srcPath, err := filepath.Abs(f.path(L, src))
	raiseOnError(L, err)
	raiseOnError(L, os.Symlink(srcPath, f.path(L, dest)))
	return returnTrue(L)
}

// Keep trailing separators and ".." after a link for the OS to resolve.
// filepath.Join would clean them before the lookup.
func (f *Operation) rawPath(path string) string {
	if f.rootPath == "" || filepath.IsAbs(path) || path == "" {
		return path
	}
	return f.rootPath + string(filepath.Separator) + path
}

func queryError(L *lua.LState, err error) int {
	L.Push(lua.LNil)
	L.Push(lua.LString(err.Error()))
	return 2
}

// Win32 normalizes the entire path (including junction\..) before
// traversal. Keep device paths out of ordinary drive resolution.
func windowsListPath(path string) (string, error) {
	p := filepath.FromSlash(path)
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\??\`) {
		return path, nil
	}
	return filepath.Abs(path)
}

func (f *Operation) list(L *lua.LState) int {
	raw := f.rawPath(L.CheckString(1))
	if raw == "" {
		return queryError(L, errors.New("fs.list: empty path"))
	}
	if runtime.GOOS == "windows" {
		absolute, err := windowsListPath(raw)
		if err != nil {
			return queryError(L, err)
		}
		raw = absolute
	}
	dir, err := env.AbsDirPathText(raw)
	if err != nil {
		return queryError(L, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return queryError(L, err)
	}
	paths := L.CreateTable(len(entries), 0)
	for _, entry := range entries {
		paths.Append(lua.LString(filepath.Join(dir, entry.Name())))
	}
	L.Push(paths)
	return 1
}

func (f *Operation) exists(L *lua.LState) int {
	_, err := os.Stat(f.rawPath(L.ToString(1)))
	L.Push(lua.LBool(err == nil))
	return 1
}

func missing(err error) bool {
	// Windows returns ERROR_DIRECTORY for a trailing separator on a regular file.
	const windowsErrorDirectory = syscall.Errno(267)
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) ||
		(runtime.GOOS == "windows" && errors.Is(err, windowsErrorDirectory))
}

func (f *Operation) stat(L *lua.LState) int {
	path := f.rawPath(L.CheckString(1))
	info, err := os.Lstat(path)
	if missing(err) {
		L.Push(lua.LNil)
		return 1
	}
	if err != nil {
		return queryError(L, err)
	}

	result := L.NewTable()
	link := info.Mode()&os.ModeSymlink != 0
	// Windows junctions may lack ModeSymlink. With a trailing separator,
	// Lstat has already followed the link; do not probe the link itself.
	if !link && runtime.GOOS == "windows" && !os.IsPathSeparator(path[len(path)-1]) {
		link = env.IsDirSymlink(path)
	}
	if link {
		target, err := env.ReadDirSymlink(path)
		if missing(err) {
			L.Push(lua.LNil)
			return 1
		}
		if err != nil {
			return queryError(L, err)
		}
		result.RawSetString("link_target", lua.LString(target))
		info, err = os.Stat(path)
		if err != nil && !missing(err) {
			return queryError(L, err)
		}
	}
	result.RawSetString("is_symlink", lua.LBool(link))
	result.RawSetString("is_dir", lua.LBool(info != nil && info.IsDir()))
	result.RawSetString("is_file", lua.LBool(info != nil && info.Mode().IsRegular()))
	result.RawSetString("executable", lua.LBool(info != nil && env.IsExecutable(path, info)))
	L.Push(result)
	return 1
}

func (f *Operation) mkdir(L *lua.LState) int {
	raiseOnError(L, os.MkdirAll(f.rawPath(L.CheckString(1)), 0777))
	return returnTrue(L)
}

func (f *Operation) realpath(L *lua.LState) int {
	raw := f.rawPath(L.CheckString(1))
	// EvalSymlinks alone accepts an empty path as the current directory.
	if _, err := os.Stat(raw); err != nil {
		return queryError(L, err)
	}
	// Resolve links in PWD before ".." in the argument. Abs and Join
	// would clean the path first. Windows resolves the open handle.
	if runtime.GOOS != "windows" && !filepath.IsAbs(raw) {
		cwd, err := os.Getwd()
		if err != nil {
			return queryError(L, err)
		}
		raw = cwd + string(filepath.Separator) + raw
	}
	path, err := env.EvalDirLinks(raw)
	if err != nil {
		return queryError(L, err)
	}
	L.Push(lua.LString(path))
	return 1
}

func (f *Operation) chmod(L *lua.LState) int {
	path := f.rawPath(L.CheckString(1))
	L.CheckType(2, lua.LTString)
	mode, err := strconv.ParseUint(L.CheckString(2), 8, 9)
	if err != nil {
		L.ArgError(2, "expected octal permissions from 000 to 777")
	}
	if runtime.GOOS != "windows" {
		raiseOnError(L, os.Chmod(path, os.FileMode(mode)))
	}
	return returnTrue(L)
}

func (f *Operation) luaMap() map[string]lua.LGFunction {
	return map[string]lua.LGFunction{
		"list":     f.list,
		"exists":   f.exists,
		"stat":     f.stat,
		"mkdir":    f.mkdir,
		"realpath": f.realpath,
		"chmod":    f.chmod,
		"copy":     f.copy,
		"remove":   f.remove,
		"move":     f.move,
		"symlink":  f.symlink,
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
