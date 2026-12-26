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
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A .vfox.toml that is a symlink (a dotfiles repository, for example) stays a
// link when it is saved: the file it points to is replaced, with its mode.
func TestSaveToPathKeepsSymlinkAndMode(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles.toml")
	if err := os.WriteFile(target, []byte("[tools]\njava = \"21\"\n"), 0640); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".vfox.toml")
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}

	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	if err := config.Save(); err != nil {
		t.Fatal(err)
	}

	link, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if link.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink", path)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no POSIX permission bits to preserve.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0640 {
		t.Errorf("mode = %v, want 0640", info.Mode().Perm())
	}
	saved, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := saved.GetToolVersion("java"); !ok || v != "22" {
		t.Errorf("saved java = %q, %v; want \"22\", true", v, ok)
	}
}

// A .vfox.toml symlink whose target does not exist yet stays a link: the
// target is created, through the same temporary-file save.
func TestSaveToPathCreatesDanglingSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles.toml")
	path := filepath.Join(dir, ".vfox.toml")
	if err := os.Symlink("dotfiles.toml", path); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}
	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	if err := config.Save(); err != nil {
		t.Fatal(err)
	}
	link, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if link.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink", path)
	}
	saved, err := LoadVfoxToml(target)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := saved.GetToolVersion("java"); !ok || v != "22" {
		t.Errorf("saved java = %q, %v; want \"22\", true", v, ok)
	}
}

// A file mounted on its own name cannot have another file renamed over
// it, so the save is refused and the file keeps what it had. Mounting a
// file needs privileges the test does not have, so the device check is
// replaced by one that reports a mount.
func TestSaveToPathRefusesMountPoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	const content = "[tools]\njava = \"21\"\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	isMountPoint = func(string, fs.FileInfo) (bool, error) { return true, nil }
	t.Cleanup(func() { isMountPoint = checkMountPoint })

	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	config.SetTool("java", "22")
	err = config.Save()
	if err == nil || !strings.Contains(err.Error(), "mount point") {
		t.Fatalf("Save error = %v, want a mount point refusal", err)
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
	if len(entries) != 1 {
		t.Errorf("the refused save left %d entries, want only the file", len(entries))
	}
}
