//go:build windows

/*
 *    Copyright 2027 Han Li and contributors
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
	"io"
	"math/rand"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// renameMayBeBusy reports whether a failed rename of a temporary file over
// newPath may be because another handle keeps newPath open.
//
// ERROR_SHARING_VIOLATION is that cause outright. A rename over an open file
// usually reports ERROR_ACCESS_DENIED, though, which is also what a permanent
// ACL denial reports and cannot be told apart by the code. The directory is
// known to be writable (the temporary file was just created in it), so
// ACCESS_DENIED is retried only while newPath exists and is not read-only; a
// read-only attribute is the permanent case that can be detected. A denial by
// ACL on the file itself still waits out RenameRetryTimeout once.
func renameMayBeBusy(err error, newPath string) bool {
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		info, statErr := os.Stat(newPath)
		return statErr == nil && info.Mode().Perm()&0200 != 0
	}
	return false
}

// renameDirMayBeBusy reports whether a failed rename of directory oldPath to a
// new path may be because another handle keeps oldPath or an entry inside it
// open.
//
// On Windows, renaming a directory while any handle is open on it or any of its
// descendants fails with ERROR_ACCESS_DENIED or ERROR_SHARING_VIOLATION.
// ERROR_SHARING_VIOLATION is that cause outright. ERROR_ACCESS_DENIED is also
// returned for a permanent ACL denial and cannot be distinguished by error code
// alone, so it is retried only while oldPath itself can still be lstat'd
// (meaning it exists and the parent directory allows inspecting it). Unlike
// files, Windows directories may carry FILE_ATTRIBUTE_READONLY without blocking
// renames, so the mode bits are not checked here. A permanent ACL denial or
// long-lived open handle still stops once RenameDirTimeout elapses.
func renameDirMayBeBusy(err error, oldPath string) bool {
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		_, statErr := os.Lstat(oldPath)
		return statErr == nil
	}
	return false
}

// readRetryTimeout bounds how long ReadReplacedFile waits for a rename over the
// file to finish.
const readRetryTimeout = 2 * time.Second

// ReadReplacedFile reads path the way os.ReadFile does, with two differences
// that let vfox processes take turns on a file that RenameReplace replaces, such
// as env-state.json, config.yaml and .vfox.toml.
//
// It opens the file with FILE_SHARE_DELETE as well, which os.ReadFile leaves
// out, so a writer can rename its new file over it while this process reads the
// old one, instead of waiting in RenameReplace.
//
// And while a writer's rename is replacing the file, Windows holds the target
// without sharing for that moment, so the open fails with
// ERROR_SHARING_VIOLATION, or with ERROR_ACCESS_DENIED once the old file is
// marked for deletion. Both clear as soon as the rename is done, so the open
// is tried again with a short, jittered pause until readRetryTimeout has
// passed (#957). A missing file is reported at once.
func ReadReplacedFile(path string) ([]byte, error) {
	file, err := OpenReplacedFile(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(file)
}

// OpenReplacedFile is the open of ReadReplacedFile, for a caller that does not
// read the whole file at once.
func OpenReplacedFile(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	deadline := time.Now().Add(readRetryTimeout)
	for {
		handle, err := windows.CreateFile(name, windows.GENERIC_READ,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			return os.NewFile(uintptr(handle), path), nil
		}
		if !openMayBeBusy(err) || !time.Now().Before(deadline) {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		time.Sleep(time.Millisecond + time.Duration(rand.Int63n(int64(10*time.Millisecond))))
	}
}

// openMayBeBusy reports whether a failed open of the file may be because
// a rename is replacing it at that moment.
func openMayBeBusy(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
