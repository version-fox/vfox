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
	"os"
	"path/filepath"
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
