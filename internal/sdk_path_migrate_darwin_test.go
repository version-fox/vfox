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
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/version-fox/vfox/internal/config"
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

	// Pre-existing destination root with an inheritable ACL grants that ACL
	// to copied entries whose source has no ACL: migration keeps the ACL the
	// destination grants.
	third := t.TempDir()
	installs3 := filepath.Join(third, "cache")
	writeFakeSdkVersion(t, installs3, "gamma", "3.0.0", "gamma-data")
	dest3 := filepath.Join(third, "existing-dest")
	if err := os.MkdirAll(dest3, 0755); err != nil {
		t.Fatal(err)
	}
	chmodAddACL(t, "group:staff allow read,file_inherit,directory_inherit", dest3)
	aclOf(t, dest3)
	probe3 := filepath.Join(dest3, "probe.txt")
	if err := os.WriteFile(probe3, []byte("probe"), 0644); err != nil {
		t.Fatal(err)
	}
	wantGrantedFileACL := aclOf(t, probe3)
	if err := os.Remove(probe3); err != nil {
		t.Fatal(err)
	}

	if err := migrateManager(t, installs3).MigrateSdkPath(dest3); err != nil {
		t.Fatalf("MigrateSdkPath into pre-existing dest with inheritable ACL: %v", err)
	}
	moved3 := filepath.Join(dest3, "gamma", "v-3.0.0", "gamma-3.0.0", "keep.txt")
	got3, err := platformReadACL(moved3, false)
	if err != nil {
		t.Fatalf("read the ACL of %s: %v", moved3, err)
	}
	if !slices.Equal(got3, wantGrantedFileACL) {
		t.Errorf("copy into pre-existing dest ACL = %x, want destination-granted %x", got3, wantGrantedFileACL)
	}

	// Newly-created destination root inside a parent directory with an
	// inheritable ACL keeps the ACL the destination parent grants on both
	// the created destination root and copied entries when the old root has
	// no ACL of its own.
	fourth := t.TempDir()
	installs4 := filepath.Join(fourth, "cache")
	writeFakeSdkVersion(t, installs4, "delta", "4.0.0", "delta-data")
	parent4 := filepath.Join(fourth, "shared-parent")
	if err := os.MkdirAll(parent4, 0755); err != nil {
		t.Fatal(err)
	}
	chmodAddACL(t, "group:staff allow read,file_inherit,directory_inherit", parent4)
	aclOf(t, parent4)
	probeDir4 := filepath.Join(parent4, "probe-dir")
	if err := os.Mkdir(probeDir4, 0755); err != nil {
		t.Fatal(err)
	}
	wantParentDirACL := aclOf(t, probeDir4)
	probeFile4 := filepath.Join(probeDir4, "probe.txt")
	if err := os.WriteFile(probeFile4, []byte("probe"), 0644); err != nil {
		t.Fatal(err)
	}
	wantParentFileACL := aclOf(t, probeFile4)
	if err := os.RemoveAll(probeDir4); err != nil {
		t.Fatal(err)
	}

	dest4 := filepath.Join(parent4, "moved")
	if err := migrateManager(t, installs4).MigrateSdkPath(dest4); err != nil {
		t.Fatalf("MigrateSdkPath under parent with inheritable ACL: %v", err)
	}
	gotDest4ACL, err := platformReadACL(dest4, false)
	if err != nil {
		t.Fatalf("read the ACL of %s: %v", dest4, err)
	}
	if !slices.Equal(gotDest4ACL, wantParentDirACL) {
		t.Errorf("created dest under ACL parent ACL = %x, want parent-granted %x", gotDest4ACL, wantParentDirACL)
	}
	moved4 := filepath.Join(dest4, "delta", "v-4.0.0", "delta-4.0.0", "keep.txt")
	gotFile4ACL, err := platformReadACL(moved4, false)
	if err != nil {
		t.Fatalf("read the ACL of %s: %v", moved4, err)
	}
	if !slices.Equal(gotFile4ACL, wantParentFileACL) {
		t.Errorf("copy under ACL parent ACL = %x, want parent-granted %x", gotFile4ACL, wantParentFileACL)
	}
}

func TestMigrateResumedCreatedDestAppliesDarwinACLAtFinish(t *testing.T) {
	t.Run("resumed migration to dest created by interrupted run applies old root ACL at finish without leaking to copies", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		verBeta := writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
		fileBeta := filepath.Join(verBeta, "keep.txt")
		chmodAddACL(t, "group:staff allow read,file_inherit,directory_inherit", installs)
		wantRootACL := aclOf(t, installs)
		if inherited, err := platformReadACL(fileBeta, false); err != nil {
			t.Fatalf("read ACL of %s: %v", fileBeta, err)
		} else if inherited != nil {
			t.Skipf("%s already carries an ACL (%x); cannot verify deferral", fileBeta, inherited)
		}

		// Simulate an interrupted run that created dest, already renamed alpha
		// into dest, and died before finishDestRootAttrs could apply the old
		// root's ACL to dest.
		dest := filepath.Join(root, "moved")
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha-data")
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{
			Dest:        dest,
			CreatedDest: true,
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:      resolvedSource,
			CreatedDest: true,
			Renamed:     []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("resumed MigrateSdkPath: %v", err)
		}

		gotRootACL, err := platformReadACL(dest, false)
		if err != nil {
			t.Fatalf("read ACL of %s: %v", dest, err)
		}
		if !slices.Equal(gotRootACL, wantRootACL) {
			t.Errorf("resumed dest ACL = %x, want old root ACL %x", gotRootACL, wantRootACL)
		}
		movedBeta := filepath.Join(dest, "beta", "v-2.0.0", "beta-2.0.0", "keep.txt")
		if leaked, err := platformReadACL(movedBeta, false); err != nil {
			t.Fatalf("read ACL of %s: %v", movedBeta, err)
		} else if leaked != nil {
			t.Errorf("copied %s gained old root's inheritable ACL: %x", movedBeta, leaked)
		}
	})

	t.Run("resumed migration to pre-existing dest keeps dest's own ACL", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
		chmodAddACL(t, "group:staff allow read", installs)
		aclOf(t, installs)

		dest := filepath.Join(root, "existing-dest")
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha-data")
		chmodAddACL(t, "user:root allow read,write", dest)
		wantDestACL := aclOf(t, dest)

		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{
			Dest:        dest,
			CreatedDest: false,
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:      resolvedSource,
			CreatedDest: false,
			Renamed:     []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("resumed MigrateSdkPath: %v", err)
		}
		gotDestACL, err := platformReadACL(dest, false)
		if err != nil {
			t.Fatalf("read ACL of %s: %v", dest, err)
		}
		if !slices.Equal(gotDestACL, wantDestACL) {
			t.Errorf("pre-existing dest ACL = %x, want unchanged %x", gotDestACL, wantDestACL)
		}
	})

	t.Run("third run applies old root mode and Darwin ACL after interrupted run and failed rerun", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		if err := os.Chmod(installs, 0755); err != nil {
			t.Fatal(err)
		}
		chmodAddACL(t, "group:staff allow read", installs)
		wantRootACL := aclOf(t, installs)

		dest := filepath.Join(root, "moved")
		if err := os.Mkdir(dest, 0700); err != nil {
			t.Fatal(err)
		}
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "partial-copy")
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{
			Dest:        dest,
			CreatedDest: true,
		}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:      resolvedSource,
			CreatedDest: true,
			Copied:      []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		m := migrateManager(t, installs)
		prevSave := saveConfigFile
		saveConfigFile = func(*config.File) error { return errors.New("save failed on rerun") }
		err = m.MigrateSdkPath(dest)
		saveConfigFile = prevSave
		if err == nil {
			t.Fatal("expected rerun to fail on saveConfigFile")
		}
		if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
			t.Fatalf("empty created dest %s survived rerun rollback: %v", dest, statErr)
		}

		if err := m.MigrateSdkPath(dest); err != nil {
			t.Fatalf("third MigrateSdkPath: %v", err)
		}
		dstInfo, err := os.Stat(dest)
		if err != nil {
			t.Fatal(err)
		}
		if got := dstInfo.Mode().Perm(); got != 0755 {
			t.Errorf("final dest perm = %04o, want 0755 (no group write)", got)
		}
		gotRootACL, err := platformReadACL(dest, false)
		if err != nil {
			t.Fatalf("read ACL of %s: %v", dest, err)
		}
		if !slices.Equal(gotRootACL, wantRootACL) {
			t.Errorf("final dest ACL = %x, want old root ACL %x", gotRootACL, wantRootACL)
		}
	})
}
