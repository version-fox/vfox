// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pathmeta

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestRecordProject(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "projects")
	web, api := filepath.Join(root, "web"), filepath.Join(root, "my api")

	for _, dir := range []string{web, api, web, api + string(filepath.Separator)} {
		if err := RecordProject(file, dir); err != nil {
			t.Fatalf("RecordProject(%q) = %v", dir, err)
		}
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := web + "\n" + api + "\n"; string(got) != want {
		t.Errorf("projects file = %q, want each project once: %q", got, want)
	}
}

// A file edited by hand may lack the newline at its end, and one saved on
// Windows can have a byte order mark and \r\n.
func TestProjectsFileEditedByHand(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "projects")
	web, api, cli := filepath.Join(root, "web"), filepath.Join(root, "api"), filepath.Join(root, "cli")
	if err := os.WriteFile(file, []byte("\ufeff"+web+"\r\n\r\n"+web+"\r\n"+api), 0644); err != nil {
		t.Fatal(err)
	}
	if err := RecordProject(file, cli); err != nil {
		t.Fatal(err)
	}
	got, err := LoadProjects(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{web, api, cli}; !slices.Equal(got, want) {
		t.Errorf("LoadProjects() = %q, want %q", got, want)
	}
}

func TestRecordProjectRefusesWhatIsNotALine(t *testing.T) {
	file := filepath.Join(t.TempDir(), "projects")
	for _, dir := range []string{"", "web", filepath.Join(t.TempDir(), "a\nb")} {
		if err := RecordProject(file, dir); err == nil {
			t.Errorf("RecordProject(%q) = nil, want an error", dir)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the refused paths made the file: %v", err)
	}
}

func TestLoadProjects(t *testing.T) {
	file := filepath.Join(t.TempDir(), "projects")
	if got, err := LoadProjects(file); err != nil || got != nil {
		t.Errorf("LoadProjects() without a file = %q, %v, want none", got, err)
	}
	// Skipping the line would drop the project without a word.
	if err := os.WriteFile(file, []byte("not/absolute\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadProjects(file); err == nil {
		t.Errorf("LoadProjects() = %q, want an error for a relative path", got)
	}
}

// What stays keeps its spelling and its line ending, and the file its mode.
func TestForgetProjects(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "projects")
	web, api, cli := filepath.Join(root, "web"), filepath.Join(root, "api"), filepath.Join(root, "cli")
	slash := string(filepath.Separator)
	if err := os.WriteFile(file, []byte("\ufeff"+web+"\r\n"+api+slash+"\r\n\r\n"+cli+slash+"\n"+web), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil { // whatever the umask is
		t.Fatal(err)
	}
	if err := ForgetProjects(file, []string{web, cli, filepath.Join(root, "unknown")}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if want := api + slash + "\r\n\r\n"; string(got) != want {
		t.Errorf("projects file = %q, want %q", got, want)
	}
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0644 {
		t.Errorf("mode = %v, %v, want it to stay 0644", info.Mode(), err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Errorf("the directory holds %v, %v, want the projects file only", entries, err)
	}
}

// The projects file can be a link into a directory of dotfiles.
func TestForgetProjectsKeepsALink(t *testing.T) {
	root := t.TempDir()
	web, api := filepath.Join(root, "web"), filepath.Join(root, "api")
	target, file := filepath.Join(t.TempDir(), "vfox-projects"), filepath.Join(root, "projects")
	if err := os.WriteFile(target, []byte(web+"\n"+api+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("a symlink takes a privilege on Windows: %v", err)
		}
		t.Fatal(err)
	}
	if err := ForgetProjects(file, []string{web}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the projects file is no link any more: %v, %v", info, err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != api+"\n" {
		t.Errorf("the file behind the link = %q, %v, want %q", got, err, api+"\n")
	}
}

// A project another shell records while the file is rewritten is not lost, and
// the rewrite is done all the same.
func TestRewriteFileStartsOverWhenTheFileChanged(t *testing.T) {
	file := filepath.Join(t.TempDir(), "projects")
	if err := os.WriteFile(file, []byte("gone\n"), 0644); err != nil {
		t.Fatal(err)
	}
	calls := 0
	err := rewriteFile(file, func(data []byte) []byte {
		if calls++; calls == 1 {
			if err := os.WriteFile(file, append(data, "recorded meanwhile\n"...), 0644); err != nil {
				t.Fatal(err)
			}
		}
		return bytes.Replace(data, []byte("gone\n"), nil, 1)
	})
	if err != nil || calls != 2 {
		t.Errorf("rewriteFile() = %v after %d edits, want 2", err, calls)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "recorded meanwhile\n" {
		t.Errorf("file = %q, %v, want only what was recorded meanwhile", got, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(file)); err != nil || len(entries) != 1 {
		t.Errorf("the directory holds %v, %v, want the projects file only", entries, err)
	}
}
