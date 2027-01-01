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

func TestNewDirSymlinkReplacesNothing(t *testing.T) {
	root := t.TempDir()
	first, second, link := filepath.Join(root, "first"), filepath.Join(root, "second"), filepath.Join(root, "link")
	for _, dir := range []string{first, second} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := NewDirSymlink(first, link); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{link, first} {
		if err := NewDirSymlink(second, taken); !errors.Is(err, fs.ErrExist) {
			t.Errorf("NewDirSymlink at %s: %v, want fs.ErrExist", taken, err)
		}
	}
	linked, err := os.Stat(link)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(linked, want) {
		t.Error("the link leads elsewhere, want it left alone")
	}
}
