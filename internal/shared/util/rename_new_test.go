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
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestRenameNew(t *testing.T) {
	dir := t.TempDir()
	first, second, target := filepath.Join(dir, "first"), filepath.Join(dir, "second"), filepath.Join(dir, "target")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte(filepath.Base(path)), 0644); err != nil {
			t.Fatal(err)
		}
	}

	if err := RenameNew(first, target); err != nil {
		t.Fatal(err)
	}
	if err := RenameNew(second, target); !errors.Is(err, fs.ErrExist) {
		t.Errorf("RenameNew over an existing file returned %v, want fs.ErrExist", err)
	}
	if content, err := os.ReadFile(target); err != nil || string(content) != "first" {
		t.Errorf("the existing file holds %q (%v), want it as it was", content, err)
	}
	if _, err := os.Stat(second); err != nil {
		t.Errorf("the file that was not renamed is gone: %v", err)
	}
}
