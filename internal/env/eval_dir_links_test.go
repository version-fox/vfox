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

package env

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// EvalDirLinks must follow the links CreateDirSymlink makes, which are
// junctions on Windows. filepath.EvalSymlinks stopped following junctions in
// Go 1.23, so a path through one compared as if it were a plain directory.
func TestEvalDirLinksFollowsCreateDirSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(filepath.Join(target, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := CreateDirSymlink(target, link); err != nil {
		t.Fatal(err)
	}
	want, err := EvalDirLinks(filepath.Join(target, "sub"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := EvalDirLinks(filepath.Join(link, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("EvalDirLinks(link/sub) = %q, want %q", got, want)
	}

	if _, err := EvalDirLinks(filepath.Join(link, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("EvalDirLinks(missing) err = %v, want fs.ErrNotExist", err)
	}
}

// On Unix, CreateDirSymlink must not RemoveAll a filled directory: clearing
// one is reserved for the addition-link repair path in env (which removes
// the filled directory itself before calling this helper, so a filled
// directory never reaches the helper on that path), so a main SDK link path
// that became a real directory is not wiped by every caller.
//
// This is Unix-only by design and must not be inverted into a negative test
// on Windows: the Windows helper keeps its pre-existing behaviour (RemoveAll
// for a directory at the link path), and this change must not alter the
// wider vfox use/activate scope on Windows.
func TestCreateDirSymlinkDoesNotRemoveFilledDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows CreateDirSymlink intentionally keeps its pre-existing RemoveAll behaviour; the filled-directory guard is Unix-only, with filled addition paths cleared by the env repair path")
	}
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Mkdir(link, 0755); err != nil {
		t.Fatal(err)
	}
	occupant := filepath.Join(link, "occupant")
	if err := os.WriteFile(occupant, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := CreateDirSymlink(target, link); err == nil {
		t.Fatal("CreateDirSymlink over a filled directory: want error, got nil")
	}
	if IsDirSymlink(link) {
		t.Fatalf("%s became a directory link; CreateDirSymlink must leave filled dirs alone", link)
	}
	if _, err := os.Stat(occupant); err != nil {
		t.Fatalf("occupant was removed: %v", err)
	}
}
