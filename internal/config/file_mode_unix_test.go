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
	"io/fs"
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

// With the file size limit at 0, no write to the config can succeed, and the
// copy of the original cannot be written either. That copy failing first is
// what keeps the config exactly as it was: a copy that cannot be written in
// full means the file is not touched at all, so the in-place write that
// would truncate it never runs. Before that, this left config.yaml at
// 0 bytes.
func TestSaveKeepsConfigWhenTheBackupCopyCannotBeWritten(t *testing.T) {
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

	cmd := exec.Command(os.Args[0], "-test.run=^TestSaveKeepsConfigWhenTheBackupCopyCannotBeWritten$")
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

// When the in-place write fails and the restore of the original bytes fails
// too, the backup copy is kept and the error names it, and the copy holds
// the original config exactly. The write fails after truncation, and
// openConfigFile refuses to open the config again for the restore.
func TestSaveKeepsTheBackupCopyWhenTheRestoreFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can create files in a read-only directory")
	}
	const original = "# keep me\npath:\n  mode: legacy\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(dir, "tmp")
	if err := os.Mkdir(backupDir, 0o700); err != nil {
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
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "not-there"))

	prevOpen := openConfigFile
	openConfigFile = func(name string, flag int, perm fs.FileMode) (*os.File, error) {
		if flag == os.O_WRONLY|os.O_TRUNC {
			return nil, errors.New("simulated restore open failure")
		}
		// Truncate with the real flags, then force the write to fail.
		truncated, err := prevOpen(name, flag, perm)
		if err != nil {
			return nil, err
		}
		if err := truncated.Close(); err != nil {
			return nil, err
		}
		return prevOpen(name, os.O_RDONLY, perm)
	}
	t.Cleanup(func() { openConfigFile = prevOpen })

	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Set("path.mode", "aggressive"); err != nil {
		t.Fatal(err)
	}
	saveErr := file.Save()
	if saveErr == nil {
		t.Fatal("Save succeeded with the write and the restore both failing")
	}
	if got := readConfigFile(t, path); got != "" {
		t.Fatalf("config after truncation = %q, want empty", got)
	}
	backups, err := filepath.Glob(filepath.Join(backupDir, "vfox-config-backup-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("backup copies = %v, want exactly the one the error names", backups)
	}
	t.Cleanup(func() { _ = os.Remove(backups[0]) })
	if !strings.Contains(saveErr.Error(), backups[0]) {
		t.Errorf("Save error = %v, want it to name the backup copy %s", saveErr, backups[0])
	}
	got, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf("backup copy = %q, want the original config %q", got, original)
	}
}

// A read-only or missing system temp directory sends the backup to the
// vfox temp directory, where it is removed after the save.
func TestSaveSucceedsWhenTheTempDirectoryCannotTakeABackupCopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can create files in a read-only directory")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("# keep me\npath:\n  mode: legacy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(dir, "tmp")
	if err := os.Mkdir(backupDir, 0o700); err != nil {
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
	// Every directory the test needs is made before TMPDIR is replaced.
	readOnly := t.TempDir()
	if err := os.Chmod(readOnly, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(readOnly, 0o755); err != nil {
			t.Error(err)
		}
	})
	missing := filepath.Join(t.TempDir(), "not-there")

	cases := []struct{ name, tmpdir, value string }{
		{"read-only temp directory", readOnly, "aggressive"},
		{"missing temp directory", missing, "baseline"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("TMPDIR", c.tmpdir)
			setKey(t, path, "path.mode", c.value)
			got := readConfigFile(t, path)
			if !strings.Contains(got, "mode: "+c.value) || !strings.Contains(got, "# keep me") {
				t.Fatalf("saved config = %q, want mode %s and the comment kept", got, c.value)
			}
			backups, err := filepath.Glob(filepath.Join(backupDir, "vfox-config-backup-*"))
			if err != nil {
				t.Fatal(err)
			}
			if len(backups) != 0 {
				t.Errorf("backup copies left behind: %v", backups)
			}
		})
	}
}

func TestSaveKeepsConfigWhenNeitherTempDirCanTakeABackupCopy(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can create files in a read-only directory")
	}
	const original = "# keep me\npath:\n  mode: legacy\n"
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
	// The vfox tmp directory is absent under the read-only home.
	readOnly := t.TempDir()
	if err := os.Chmod(readOnly, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(readOnly, 0o755); err != nil {
			t.Error(err)
		}
	})
	missing := filepath.Join(t.TempDir(), "not-there")

	for _, c := range []struct{ name, tmpdir string }{
		{"read-only temp directory", readOnly},
		{"missing temp directory", missing},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("TMPDIR", c.tmpdir)
			file, err := LoadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := file.Set("path.mode", "aggressive"); err != nil {
				t.Fatal(err)
			}
			if err := file.Save(); err == nil {
				t.Error("Save succeeded with neither backup directory writable")
			}
			if got := readConfigFile(t, path); got != original {
				t.Errorf("config after failed save = %q, want %q", got, original)
			}
		})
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
