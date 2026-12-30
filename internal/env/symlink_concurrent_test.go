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
	"testing"
)

func conflictError(target, link string) error {
	if runtime.GOOS == "windows" {
		return &os.PathError{Op: "mkdir", Path: link, Err: fs.ErrExist}
	}
	return &os.LinkError{Op: "symlink", Old: target, New: link, Err: fs.ErrExist}
}

func TestEnsureDirSymlinkAcceptsConcurrentLink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err := ensureDirSymlink(target, link, func(target, link string) error {
		calls++
		if err := CreateDirSymlink(target, link); err != nil {
			return err
		}
		return conflictError(target, link)
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("creation called %d times, want 1", calls)
	}
	if !dirSymlinkPointsTo(target, link) {
		t.Fatal("link does not point to the wanted target")
	}
}

func TestEnsureDirSymlinkRetriesDifferentTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	other := filepath.Join(root, "other")
	link := filepath.Join(root, "link")
	for _, dir := range []string{target, other} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	err := ensureDirSymlink(target, link, func(target, link string) error {
		calls++
		if calls == 1 {
			if err := CreateDirSymlink(other, link); err != nil {
				return err
			}
			return conflictError(target, link)
		}
		return CreateDirSymlink(target, link)
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("creation called %d times, want 2", calls)
	}
	if !dirSymlinkPointsTo(target, link) {
		t.Fatal("link does not point to the wanted target")
	}
}

func TestEnsureDirSymlinkReturnsPersistentErrors(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	// A regular file is not a link, even when creation reports a conflict.
	if err := os.WriteFile(link, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	conflict := conflictError(target, link)
	calls := 0
	err := ensureDirSymlink(target, link, func(string, string) error {
		calls++
		return conflict
	})
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("error = %v, want a conflict error", err)
	}
	if calls != dirSymlinkRetries+1 {
		t.Fatalf("creation called %d times, want %d", calls, dirSymlinkRetries+1)
	}

	permission := &os.PathError{Op: "remove", Path: link, Err: fs.ErrPermission}
	calls = 0
	err = ensureDirSymlink(target, link, func(string, string) error {
		calls++
		return permission
	})
	if !errors.Is(err, fs.ErrPermission) || calls != 1 {
		t.Fatalf("permission error = %v after %d calls, want the original error after 1 call", err, calls)
	}
}
