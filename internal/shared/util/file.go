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
	"time"
)

var (
	renamePath    = os.Rename
	warnCleanupFn = func(path string, err error) {
		fmt.Fprintf(os.Stderr, "warning: failed to remove source %s after copy: %v\n", path, err)
	}
)

// RemoveTree is os.RemoveAll that also removes the contents of read-only
// directories, which a payload may have, for example a Go module cache. Tests
// replace it with one that fails.
var RemoveTree = removeTree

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

// A Move is an entry that goes from Src to Dst.
type Move struct {
	Src, Dst string
}

// MoveFiles Move a folder or file to a specified directory
func MoveFiles(src, targetDir string) error {
	_, err := MoveFilesRecorded(src, targetDir)
	return err
}

// MoveFilesRecorded is MoveFiles that also returns the entries it took from the source,
// those moved before an error included. An entry that was copied but could not be
// removed from the source is not one of them.
func MoveFilesRecorded(src, targetDir string) ([]Move, error) {
	info, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	source := src
	if link, lstatErr := os.Lstat(src); lstatErr == nil &&
		link.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 && info.IsDir() {
		if resolved, resolveErr := filepath.EvalSymlinks(src); resolveErr == nil {
			source = resolved
			info, err = os.Stat(source)
			if err != nil {
				return nil, err
			}
		}
	}
	if !info.IsDir() {
		moved, err := MoveAll([]Move{{Src: source, Dst: filepath.Join(targetDir, filepath.Base(src))}})
		return taken(moved), err
	}
	files, err := os.ReadDir(source)
	if err != nil {
		return nil, err
	}
	var moves []Move
	for _, file := range files {
		moves = append(moves, Move{Src: filepath.Join(source, file.Name()), Dst: filepath.Join(targetDir, file.Name())})
	}
	moved, err := MoveAll(moves)
	return taken(moved), err
}

// taken returns the moves whose source is gone. Of a directory that could be removed
// only in part, it returns the entries that are gone.
func taken(moves []Move) []Move {
	var gone []Move
	for _, move := range moves {
		source, err := os.Lstat(move.Src)
		if err != nil {
			gone = append(gone, move)
			continue
		}
		if !source.IsDir() {
			continue
		}
		entries, _ := os.ReadDir(move.Dst)
		var children []Move
		for _, entry := range entries {
			children = append(children, Move{Src: filepath.Join(move.Src, entry.Name()), Dst: filepath.Join(move.Dst, entry.Name())})
		}
		gone = append(gone, taken(children)...)
	}
	return gone
}

// MoveAll moves entries of one directory to another and returns those it moved, which
// are the first ones when there is an error.
func MoveAll(moves []Move) ([]Move, error) {
	for i, move := range moves {
		err := renamePath(move.Src, move.Dst)
		if err == nil {
			continue
		}
		if !isCrossDeviceRenameError(err) {
			return moves[:i], err
		}
		// The rest live on the same file system, so copy them as one payload:
		// a link may point at a sibling that must not be gone yet.
		var srcs, dsts []string
		for _, rest := range moves[i:] {
			srcs = append(srcs, rest.Src)
			dsts = append(dsts, rest.Dst)
		}
		if err := copyThenRemove(srcs, dsts); err != nil {
			return moves[:i], err
		}
		break
	}
	return moves, nil
}

const copyModeMask = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

type deferredLink struct {
	dst        string
	target     string
	isJunction bool
}

type deferredDir struct {
	dst     string
	mode    fs.FileMode
	modTime time.Time
}

type copyPlan struct {
	links []deferredLink
	dirs  []deferredDir
}

// copyThenRemove copies each src to its dst and only then removes the
// sources. If any copy fails, the copies made so far are removed and the
// sources are left as they were. Once every copy succeeds, a failure while
// removing a source is logged as a warning so the completed copy is kept.
func copyThenRemove(srcs, dsts []string) error {
	var copied []string
	var plan copyPlan
	for i, src := range srcs {
		if _, err := os.Lstat(dsts[i]); err == nil {
			removeCopies(copied)
			return &os.PathError{Op: "copy", Path: dsts[i], Err: os.ErrExist}
		}
		err := copyEntry(src, dsts[i], &plan)
		copied = append(copied, dsts[i])
		if err != nil {
			removeCopies(copied)
			return err
		}
	}
	// Create links only after all directories and files exist so Windows
	// creates directory symlinks when targets sort after the link name.
	for _, link := range plan.links {
		var err error
		if link.isJunction {
			err = copyJunction(link.target, link.dst)
		} else {
			err = os.Symlink(link.target, link.dst)
		}
		if err != nil {
			removeCopies(copied)
			return err
		}
	}
	// Restore directory timestamps and final modes bottom-up after all
	// children and deferred links are in place.
	for _, dir := range plan.dirs {
		if err := os.Chtimes(dir.dst, dir.modTime, dir.modTime); err != nil {
			removeCopies(copied)
			return err
		}
		if err := os.Chmod(dir.dst, dir.mode&copyModeMask); err != nil {
			removeCopies(copied)
			return err
		}
	}
	for _, src := range srcs {
		if err := RemoveTree(src); err != nil {
			warnCleanupFn(src, err)
		}
	}
	return nil
}

func copyJunction(target, dst string) error {
	if IsWindows() {
		if FileExists(target) {
			return MkSymlink(target, dst)
		}
		script := fmt.Sprintf("$p = Start-Process -FilePath cmd.exe -ArgumentList ('/c mklink /J \"' + %s + '\" \"' + %s + '\"') -NoNewWindow -Wait -PassThru; exit $p.ExitCode",
			psSingleQuote(dst), psSingleQuote(target))
		out, err := RunPowerShellScript(script)
		if err != nil {
			return fmt.Errorf("failed to create junction '%s' -> '%s': %w (%s)", dst, target, err, strings.TrimSpace(out))
		}
		return nil
	}
	return os.Symlink(target, dst)
}

func removeCopies(paths []string) {
	for _, p := range paths {
		_ = removeTree(p)
	}
}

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

// copyEntry copies directories and regular files into dst while deferring
// symlinks/junctions and final directory modes/timestamps into plan.
func copyEntry(src, dst string, plan *copyPlan) error {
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
		plan.links = append(plan.links, deferredLink{dst: dst, target: target})
		return nil
	case mode&os.ModeIrregular != 0:
		// A Windows junction is reported as irregular, and Readlink reads it.
		target, err := os.Readlink(src)
		if err != nil {
			return fmt.Errorf("cannot copy %s: %w", src, err)
		}
		plan.links = append(plan.links, deferredLink{dst: dst, target: target, isJunction: true})
		return nil
	case mode.IsDir():
		if err := os.Mkdir(dst, mode.Perm()|0700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyEntry(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), plan); err != nil {
				return err
			}
		}
		// Append after children so plan.dirs is naturally deepest-first.
		plan.dirs = append(plan.dirs, deferredDir{dst: dst, mode: mode, modTime: info.ModTime()})
		return nil
	case mode.IsRegular():
		if err := CopyFile(src, dst); err != nil {
			return err
		}
		if err := os.Chtimes(dst, info.ModTime(), info.ModTime()); err != nil {
			return err
		}
		return os.Chmod(dst, mode&copyModeMask)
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
