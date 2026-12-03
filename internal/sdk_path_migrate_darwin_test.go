//go:build darwin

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

package internal

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// chmodAddACL runs chmod +a on path, the way a user adds an ACL entry.
func chmodAddACL(t *testing.T, spec, path string) {
	t.Helper()
	if out, err := exec.Command("chmod", "+a", spec, path).CombinedOutput(); err != nil {
		t.Skipf("chmod +a on %s failed (%v: %s); filesystem does not keep ACLs", path, err, strings.TrimSpace(string(out)))
	}
}

// aclOf reads the ACL of path, skipping the test when the filesystem keeps
// none even though chmod reported success.
func aclOf(t *testing.T, path string) []byte {
	t.Helper()
	acl, err := platformReadACL(path, false)
	if err != nil {
		t.Skipf("read the ACL of %s: %v", path, err)
	}
	if acl == nil {
		t.Skipf("%s carries no ACL although chmod added one; filesystem does not keep ACLs", path)
	}
	return acl
}

// Regression test for review point 3: macOS keeps the ACL of a file outside
// its extended attributes, so a cross-device copy has to carry it over
// separately, like the config save does. An entry keeps the ACL chmod +a
// put on it, the created destination root keeps the ACL of the old root,
// and an entry whose source has no ACL gains none from a root with
// inheritable entries.
func TestMigrateCrossDeviceKeepsDarwinACLs(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	file := filepath.Join(ver, "keep.txt")

	// An ACL entry on a file inside the payload, and one on the old root.
	chmodAddACL(t, "user:root allow read,write", file)
	wantFileACL := aclOf(t, file)
	chmodAddACL(t, "group:staff allow read", installs)
	wantRootACL := aclOf(t, installs)

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath with ACLs: %v", err)
	}

	movedFile := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")
	gotFileACL, err := platformReadACL(movedFile, false)
	if err != nil {
		t.Fatalf("read the ACL of the copied file: %v", err)
	}
	if !slices.Equal(gotFileACL, wantFileACL) {
		t.Errorf("the copied file's ACL = %x, want the source's %x", gotFileACL, wantFileACL)
	}
	// The created destination root takes the ACL of the old root, applied
	// once every entry is copied.
	gotRootACL, err := platformReadACL(dest, false)
	if err != nil {
		t.Fatalf("read the ACL of the new root: %v", err)
	}
	if !slices.Equal(gotRootACL, wantRootACL) {
		t.Errorf("the new root's ACL = %x, want the old root's %x", gotRootACL, wantRootACL)
	}

	// The same entry copied from a root whose ACL entries are inheritable
	// gains none of them: the entry predates the ACL its source root gained,
	// and the new root gets the entries only after every entry is copied.
	other := t.TempDir()
	installs2 := filepath.Join(other, "cache")
	ver2 := writeFakeSdkVersion(t, installs2, "beta", "2.0.0", "beta-data")
	file2 := filepath.Join(ver2, "keep.txt")
	chmodAddACL(t, "group:staff allow read,file_inherit,directory_inherit", installs2)
	wantInheritableRootACL := aclOf(t, installs2) // Skips when the filesystem keeps no ACL after all.
	if inherited, err := platformReadACL(file2, false); err != nil {
		t.Fatalf("read the ACL of %s: %v", file2, err)
	} else if inherited != nil {
		t.Skipf("the entry carries an ACL already (%x); cannot show the difference", inherited)
	}

	dest2 := filepath.Join(other, "moved")
	if err := migrateManager(t, installs2).MigrateSdkPath(dest2); err != nil {
		t.Fatalf("MigrateSdkPath with an inheritable ACL on the root: %v", err)
	}
	gotRoot2ACL, err := platformReadACL(dest2, false)
	if err != nil {
		t.Fatalf("read the ACL of %s: %v", dest2, err)
	}
	if !slices.Equal(gotRoot2ACL, wantInheritableRootACL) {
		t.Errorf("the new root's inheritable ACL = %x, want %x", gotRoot2ACL, wantInheritableRootACL)
	}
	moved2 := filepath.Join(dest2, "beta", "v-2.0.0", "beta-2.0.0", "keep.txt")
	if gained, err := platformReadACL(moved2, false); err != nil {
		t.Fatalf("read the ACL of the copied file: %v", err)
	} else if gained != nil {
		t.Errorf("the copy gained an inherited ACL its source lacks: %x", gained)
	}

	// Pre-existing destination root with an inheritable ACL must not cause
	// copied files whose source has no ACL to gain one.
	third := t.TempDir()
	installs3 := filepath.Join(third, "cache")
	writeFakeSdkVersion(t, installs3, "gamma", "3.0.0", "gamma-data")
	dest3 := filepath.Join(third, "existing-dest")
	if err := os.MkdirAll(dest3, 0755); err != nil {
		t.Fatal(err)
	}
	chmodAddACL(t, "group:staff allow read,file_inherit,directory_inherit", dest3)
	aclOf(t, dest3)

	if err := migrateManager(t, installs3).MigrateSdkPath(dest3); err != nil {
		t.Fatalf("MigrateSdkPath into pre-existing dest with inheritable ACL: %v", err)
	}
	moved3 := filepath.Join(dest3, "gamma", "v-3.0.0", "gamma-3.0.0", "keep.txt")
	if gained, err := platformReadACL(moved3, false); err != nil {
		t.Fatalf("read the ACL of %s: %v", moved3, err)
	} else if gained != nil {
		t.Errorf("the copy into pre-existing dest gained an inherited ACL its source lacks: %x", gained)
	}
}
