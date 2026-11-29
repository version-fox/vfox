//go:build unix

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

package config

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestSaveRestoresConfigAfterInPlaceWriteFails(t *testing.T) {
	const original = "# keep me\npath:\n  mode: legacy\n"
	const childEnv = "VFOX_TEST_FSIZE_CHILD"
	const limit = 32 // One byte more than the original config.

	if dir := os.Getenv(childEnv); dir != "" {
		f, err := LoadFile(filepath.Join(dir, "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Set("path.mode", "aggressive"); err != nil {
			t.Fatal(err)
		}
		// Only the soft limit is lowered, and it is put back right after
		// Save: the test binary writes files of its own when it exits, such
		// as coverage data under go test -coverprofile.
		var old syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limit, Max: old.Max}); err != nil {
			t.Fatal(err)
		}
		err = f.Save()
		if rerr := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); rerr != nil {
			t.Fatal(rerr)
		}
		if !errors.Is(err, syscall.EFBIG) {
			t.Fatalf("Save error = %v, want EFBIG", err)
		}
		fmt.Printf("Save failed: %v\n", err)
		return
	}

	if os.Geteuid() == 0 {
		t.Skip("root can create files in a read-only directory")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Error(err)
		}
	})

	cmd := exec.Command(os.Args[0], "-test.run=^TestSaveRestoresConfigAfterInPlaceWriteFails$")
	cmd.Env = append(os.Environ(), childEnv+"="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child test failed: %v\n%s", err, out)
	}
	if !strings.Contains(strings.ToLower(string(out)), "file too large") {
		t.Fatalf("child did not report the file size error:\n%s", out)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf("config after failed save = %q, want %q", got, original)
	}
}

// With the file size limit at 0, no write to the config can succeed: the
// in-place write and the restore of the original bytes both fail. Save still
// leaves the config exactly as it was: the original is copied out before the
// file is truncated, and a copy that cannot be written means the file is not
// touched at all. Before that, this left config.yaml at 0 bytes.
func TestSaveKeepsConfigWhenInPlaceWriteAndRestoreBothFail(t *testing.T) {
	const original = "# keep me\npath:\n  mode: legacy\n"
	const childEnv = "VFOX_TEST_FSIZE_ZERO_CHILD"

	if dir := os.Getenv(childEnv); dir != "" {
		f, err := LoadFile(filepath.Join(dir, "config.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Set("path.mode", "aggressive"); err != nil {
			t.Fatal(err)
		}
		// The soft limit is put back when the child returns, before the
		// test binary writes files of its own, such as coverage data under
		// go test -coverprofile.
		var old syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 0, Max: old.Max}); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
				t.Error(err)
			}
		}()
		if err := f.Save(); err == nil {
			t.Fatal("Save succeeded with the file size limit at 0, want an error")
		} else {
			fmt.Printf("Save failed: %v\n", err)
		}
		return
	}

	if os.Geteuid() == 0 {
		t.Skip("root can create files in a read-only directory")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Error(err)
		}
	})

	cmd := exec.Command(os.Args[0], "-test.run=^TestSaveKeepsConfigWhenInPlaceWriteAndRestoreBothFail$")
	cmd.Env = append(os.Environ(), childEnv+"="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("child test failed: %v\n%s", err, out)
	}
	if !strings.Contains(strings.ToLower(string(out)), "file too large") {
		t.Fatalf("child did not report the file size error:\n%s", out)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf("config after failed save = %q, want %q", got, original)
	}
}

// A config file vfox creates is as private as the umask makes the 0666 it is
// created with: under umask 077 the new file is 0600, as it was when the file
// was written with os.WriteFile. A file that already exists keeps its mode,
// which the umask of the moment does not narrow either.
func TestSaveCreatesANewFileWithTheUmaskApplied(t *testing.T) {
	// The existing file is made before the umask changes, so it really has
	// 0644 and not what the umask below would leave of it.
	existing := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(existing, []byte("cache:\n  availableHookDuration: 1h\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	path := filepath.Join(t.TempDir(), "config.yaml")
	setKey(t, path, "path.mode", "baseline")

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode of the new file = %o, want 0600 (0666 masked by umask 077)", got)
	}

	setKey(t, existing, "path.mode", "baseline")
	info, err = os.Stat(existing)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("mode of an existing file = %o, want the 0644 it had", got)
	}
}
