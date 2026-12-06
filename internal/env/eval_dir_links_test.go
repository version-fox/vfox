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
