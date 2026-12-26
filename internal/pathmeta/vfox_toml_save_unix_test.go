//go:build linux || darwin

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

package pathmeta

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
)

// TestSaveToPathKeepsTheFileWhenTheWriteFails is the report of issue #1009:
// with a file size limit of 0 every write fails, as on a full disk, and the
// project file must keep what it had instead of being truncated. The limit is
// set in a child process so that it does not reach the rest of the tests.
func TestSaveToPathKeepsTheFileWhenTheWriteFails(t *testing.T) {
	const content = "[tools]\njava = \"21\"\n"
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestSaveTomlWithAFileSizeLimitOfZero$")
	child.Env = append(os.Environ(), "VFOX_TEST_SAVE_TOML_WITHOUT_FILE_SPACE="+path)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("the child process failed: %v\n%s", err, out)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf("the file was changed: %q", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != ".vfox.toml" {
		t.Errorf("the directory holds %v, want only .vfox.toml", entries)
	}
}

// TestSaveTomlWithAFileSizeLimitOfZero runs only as the child process of
// TestSaveToPathKeepsTheFileWhenTheWriteFails. It ends with os.Exit so that
// the test binary writes no file, such as coverage data, under the limit.
func TestSaveTomlWithAFileSizeLimitOfZero(t *testing.T) {
	path := os.Getenv("VFOX_TEST_SAVE_TOML_WITHOUT_FILE_SPACE")
	if path == "" {
		return
	}
	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	// Exceeding the limit sends SIGXFSZ, which ends the process unless it is
	// ignored; ignored, the write returns EFBIG instead.
	signal.Ignore(syscall.SIGXFSZ)
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	limit.Cur = 0
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(); err == nil {
		_, _ = os.Stderr.WriteString("Save succeeded although no byte could be written\n")
		os.Exit(1)
	}
	os.Exit(0)
}

// A first save that cannot write must not leave an empty .vfox.toml behind:
// the new file goes through the temporary file and rename too (#1009).
func TestSaveToPathCreatesNoFileWhenTheWriteFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestSaveTomlWithAFileSizeLimitOfZero$")
	child.Env = append(os.Environ(), "VFOX_TEST_SAVE_TOML_WITHOUT_FILE_SPACE="+path)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("the child process failed: %v\n%s", err, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the directory holds %v, want it empty", entries)
	}
}

func TestSaveToPathRefusesHardLinkedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	const content = "[tools]\njava = \"21\"\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other.toml")
	if err := os.Link(path, other); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	if err := config.Save(); err == nil {
		t.Fatal("Save succeeded on a hard-linked file")
	}
	for _, name := range []string{path, other} {
		got, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != content {
			t.Errorf("%s was changed: %q", name, got)
		}
	}
}

func TestSaveToPathRefusesReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	const content = "[tools]\njava = \"21\"\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	if err := config.Save(); err == nil {
		t.Fatal("Save succeeded in a read-only directory")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf("the file was changed: %q", got)
	}
}

func TestSaveToPathRefusesReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	const content = "[tools]\njava = \"21\"\n"
	if err := os.WriteFile(path, []byte(content), 0444); err != nil {
		t.Fatal(err)
	}
	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	if err := config.Save(); err == nil {
		t.Fatal("Save succeeded on a read-only file")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf("the file was changed: %q", got)
	}
}

// A file the save creates takes the mode the umask gives a new file, as
// writing it in place did, instead of 0644 whatever the umask says.
func TestSaveToPathNewFileRespectsUmask(t *testing.T) {
	for _, tc := range []struct {
		umask int
		want  os.FileMode
	}{
		{0077, 0600},
		{0027, 0640},
		{0022, 0644},
	} {
		old := syscall.Umask(tc.umask)
		dir := t.TempDir()
		path := filepath.Join(dir, ".vfox.toml")
		config := NewVfoxToml()
		config.SetTool("java", "21")
		err := config.SaveToPath(path)
		syscall.Umask(old)
		if err != nil {
			t.Fatalf("umask %04o: %v", tc.umask, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != tc.want {
			t.Errorf("umask %04o: mode = %v, want %v", tc.umask, info.Mode().Perm(), tc.want)
		}
	}
}

// The replacement keeps the group of the file it replaces, not the
// saver's primary group.
func TestSaveToPathKeepsGroup(t *testing.T) {
	gid := -1
	if os.Geteuid() == 0 {
		gid = 2000
	} else {
		groups, err := os.Getgroups()
		if err != nil {
			t.Skipf("cannot list groups: %v", err)
		}
		for _, g := range groups {
			if g != os.Getegid() {
				gid = g
				break
			}
		}
	}
	if gid < 0 {
		t.Skip("no second group to keep")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	if err := os.WriteFile(path, []byte("[tools]\njava = \"21\"\n"), 0664); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0664); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, -1, gid); err != nil {
		t.Skipf("cannot set the group: %v", err)
	}
	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	if err := config.Save(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("no syscall.Stat_t here")
	}
	if int(stat.Gid) != gid {
		t.Errorf("group = %d, want %d", stat.Gid, gid)
	}
	if info.Mode().Perm() != 0664 {
		t.Errorf("mode = %v, want 0664", info.Mode().Perm())
	}
}

// A file mounted on its own name lives on another device than its
// directory; an ordinary file in a directory does not. Mounting needs
// privileges the test does not have, so the mounted case uses
// /etc/resolv.conf where the system mounts it there, and skips elsewhere.
func TestIsMountPoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	if err := os.WriteFile(path, []byte("[tools]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mount, err := checkMountPoint(path, info)
	if err != nil {
		t.Fatal(err)
	}
	if mount {
		t.Errorf("%s reported as a mount point", path)
	}

	const mounted = "/etc/resolv.conf"
	info, err = os.Stat(mounted)
	if err != nil {
		t.Skipf("no %s here", mounted)
	}
	mount, err = checkMountPoint(mounted, info)
	if err != nil {
		t.Fatal(err)
	}
	if !mount {
		t.Skipf("%s is not mounted on its own name here", mounted)
	}
}
