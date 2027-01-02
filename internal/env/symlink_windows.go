//go:build windows

/*
 *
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
 *
 */

package env

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/version-fox/vfox/internal/shared/util"
)

// CreateDirSymlink creates a directory junction on Windows systems
// Junctions don't require administrator privileges
func CreateDirSymlink(target, link string) error {
	// If link already exists, remove it first
	// Use Lstat instead of Stat to check the link itself, not its target
	if fileInfo, err := os.Lstat(link); err == nil {
		// Remove existing file/directory/symlink
		if fileInfo.IsDir() {
			if err := os.RemoveAll(link); err != nil {
				return fmt.Errorf("failed to remove existing directory: %w", err)
			}
		} else {
			if err := os.Remove(link); err != nil {
				return fmt.Errorf("failed to remove existing file: %w", err)
			}
		}
	}

	return NewDirSymlink(target, link)
}

// NewDirSymlink is CreateDirSymlink that never replaces what is at link: it
// returns an error that matches fs.ErrExist then.
func NewDirSymlink(target, link string) error {
	return util.CreateJunction(target, link)
}

// RemoveDirSymlink removes a directory junction on Windows systems
func RemoveDirSymlink(link string) error {
	return os.RemoveAll(link)
}

// IsDirSymlink checks if the given path is a directory junction or symlink
func IsDirSymlink(path string) bool {
	// Readlink recognizes both junctions and symbolic links, including dangling
	// links. Since Go 1.23, junctions no longer have os.ModeSymlink set.
	_, err := os.Readlink(path)
	return err == nil
}

// ReadDirSymlink reads the target of a directory junction or symlink
func ReadDirSymlink(link string) (string, error) {
	return os.Readlink(link)
}

// EvalDirLinks returns path with every symlink and directory junction in it
// resolved. Since Go 1.23, filepath.EvalSymlinks no longer follows junctions,
// which CreateDirSymlink creates on Windows, so the path is opened and the
// final path of the handle is read instead. A missing path returns an error
// that matches fs.ErrNotExist.
func EvalDirLinks(path string) (string, error) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", &os.PathError{Op: "EvalDirLinks", Path: path, Err: err}
	}
	handle, err := windows.CreateFile(pathPtr, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", &os.PathError{Op: "EvalDirLinks", Path: path, Err: err}
	}
	defer func() { _ = windows.CloseHandle(handle) }()

	buf := make([]uint16, windows.MAX_PATH)
	for {
		// Flags 0 is FILE_NAME_NORMALIZED | VOLUME_NAME_DOS.
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", &os.PathError{Op: "EvalDirLinks", Path: path, Err: err}
		}
		if n < uint32(len(buf)) {
			return stripExtendedPathPrefix(windows.UTF16ToString(buf[:n])), nil
		}
		buf = make([]uint16, n)
	}
}

// stripExtendedPathPrefix turns \\?\C:\x into C:\x and \\?\UNC\host\share into
// \\host\share, the forms the rest of vfox compares paths in.
func stripExtendedPathPrefix(path string) string {
	if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + rest
	}
	return strings.TrimPrefix(path, `\\?\`)
}
