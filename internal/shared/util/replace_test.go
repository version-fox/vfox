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
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRenameDirWithRetriesTransientErrors(t *testing.T) {
	busyErr := errors.New("access is denied")
	otherErr := errors.New("file not found")
	isBusy := func(err error, path string) bool {
		return errors.Is(err, busyErr) && path == "src"
	}

	t.Run("immediate success", func(t *testing.T) {
		calls := 0
		err := renameDirWith("src", "dst", func(oldPath, newPath string) error {
			calls++
			return nil
		}, isBusy, 100*time.Millisecond)
		if err != nil {
			t.Fatalf("renameDirWith() error = %v, want nil", err)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
	})

	t.Run("recovers after transient busy errors", func(t *testing.T) {
		calls := 0
		err := renameDirWith("src", "dst", func(oldPath, newPath string) error {
			calls++
			if calls < 4 {
				return busyErr
			}
			return nil
		}, isBusy, 200*time.Millisecond)
		if err != nil {
			t.Fatalf("renameDirWith() error = %v, want nil", err)
		}
		if calls != 4 {
			t.Fatalf("calls = %d, want 4", calls)
		}
	})

	t.Run("stops immediately on non-busy error", func(t *testing.T) {
		calls := 0
		err := renameDirWith("src", "dst", func(oldPath, newPath string) error {
			calls++
			return otherErr
		}, isBusy, 200*time.Millisecond)
		if !errors.Is(err, otherErr) {
			t.Fatalf("renameDirWith() error = %v, want %v", err, otherErr)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
	})

	t.Run("stops when busy error turns non-busy", func(t *testing.T) {
		calls := 0
		err := renameDirWith("src", "dst", func(oldPath, newPath string) error {
			calls++
			if calls == 1 {
				return busyErr
			}
			return otherErr
		}, isBusy, 200*time.Millisecond)
		if !errors.Is(err, otherErr) {
			t.Fatalf("renameDirWith() error = %v, want %v", err, otherErr)
		}
		if calls != 2 {
			t.Fatalf("calls = %d, want 2", calls)
		}
	})

	t.Run("bounds retries by timeout on persistent busy error", func(t *testing.T) {
		calls := 0
		start := time.Now()
		err := renameDirWith("src", "dst", func(oldPath, newPath string) error {
			calls++
			return busyErr
		}, isBusy, 25*time.Millisecond)
		elapsed := time.Since(start)
		if !errors.Is(err, busyErr) {
			t.Fatalf("renameDirWith() error = %v, want %v", err, busyErr)
		}
		if calls < 2 {
			t.Fatalf("calls = %d, want >= 2", calls)
		}
		if elapsed > 500*time.Millisecond {
			t.Fatalf("elapsed = %v, want bounded near 25ms", elapsed)
		}
	})

	t.Run("zero timeout does not retry", func(t *testing.T) {
		calls := 0
		err := renameDirWith("src", "dst", func(oldPath, newPath string) error {
			calls++
			return busyErr
		}, isBusy, 0)
		if !errors.Is(err, busyErr) {
			t.Fatalf("renameDirWith() error = %v, want %v", err, busyErr)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1", calls)
		}
	})
}

func TestRenameDirMovesDirectory(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "v-1.0.0")
	dst := filepath.Join(dir, ".v-1.0.0.removing")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "marker.txt"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RenameDir(src, dst); err != nil {
		t.Fatalf("RenameDir() error = %v", err)
	}
	if _, err := os.Lstat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("src still exists or unexpected err: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "marker.txt"))
	if err != nil {
		t.Fatalf("read moved file: %v", err)
	}
	if string(data) != "ok" {
		t.Fatalf("moved file content = %q, want %q", data, "ok")
	}
}
