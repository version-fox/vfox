/*
 *    Copyright 2027 Han Li and contributors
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
	"strings"
	"testing"
)

func TestFileRecordSaveFailureKeepsOldContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".legacy_filenames")
	const original = "existing true\n"
	if err := os.WriteFile(path, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	record, err := NewFileRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	record.Record["new"] = "true"
	isMountPoint = func(string, fs.FileInfo) (bool, error) { return true, nil }
	t.Cleanup(func() { isMountPoint = checkMountPoint })

	err = record.Save()
	if err == nil || !strings.Contains(err.Error(), "mount point") {
		t.Fatalf("Save error = %v, want a mount point refusal", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Errorf("the failed save changed the record: %q", got)
	}
}
