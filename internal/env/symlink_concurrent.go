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
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const dirSymlinkRetries = 10

// EnsureDirSymlink creates a directory link for an SDK. If another process
// creates the same link concurrently, a link to the wanted target is accepted;
// otherwise creation is retried a bounded number of times.
func EnsureDirSymlink(target, link string) error {
	return ensureDirSymlink(target, link, CreateDirSymlink)
}

func ensureDirSymlink(target, link string, create func(string, string) error) error {
	err := create(target, link)
	if err == nil {
		return nil
	}
	for attempt := 1; attempt <= dirSymlinkRetries; attempt++ {
		if !isDirSymlinkConflict(err, link) {
			return err
		}
		if dirSymlinkPointsTo(target, link) {
			return nil
		}
		time.Sleep(time.Duration(attempt) * 2 * time.Millisecond)
		if dirSymlinkPointsTo(target, link) {
			return nil
		}
		if runtime.GOOS == "windows" {
			// A Windows junction first appears as an ordinary directory.
			// Wait for the other process to finish instead of removing it.
			if info, statErr := os.Lstat(link); statErr == nil && info.IsDir() {
				if _, readErr := os.Readlink(link); readErr != nil {
					continue
				}
			}
		}
		err = create(target, link)
		if err == nil {
			return nil
		}
	}
	if isDirSymlinkConflict(err, link) && dirSymlinkPointsTo(target, link) {
		return nil
	}
	return err
}

func isDirSymlinkConflict(err error, link string) bool {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return linkErr.Op == "symlink" && linkErr.New == link && errors.Is(err, fs.ErrExist)
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) && pathErr.Path == link {
		switch pathErr.Op {
		case "mkdir":
			return errors.Is(err, fs.ErrExist)
		case "remove":
			// Another process removed the existing link first.
			return errors.Is(err, fs.ErrNotExist)
		}
	}
	return false
}

func dirSymlinkPointsTo(target, link string) bool {
	current, err := ReadDirSymlink(link)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		abs, err := filepath.Abs(target)
		if err != nil {
			return false
		}
		return strings.EqualFold(current, abs)
	}
	return current == target
}
