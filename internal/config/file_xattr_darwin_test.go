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

package config

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// aclEntry is one entry of an ACL as the kernel stores it (struct kauth_ace):
// the UUID of a user or group, the flags of the entry and the rights it allows
// or denies.
type aclEntry struct {
	who           [16]byte
	flags, rights uint32
}

// The UUIDs of the user nobody and of the group everyone, the flags of ACL
// entries (KAUTH_ACE_PERMIT and so on), and the rights they name
// (KAUTH_VNODE_READ_DATA and so on).
var (
	nobodyUUID   = [16]byte{0xff, 0xff, 0xee, 0xee, 0xdd, 0xdd, 0xcc, 0xcc, 0xbb, 0xbb, 0xaa, 0xaa, 0xff, 0xff, 0xff, 0xfe}
	everyoneUUID = [16]byte{0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0xab, 0xcd, 0xef, 0x00, 0x00, 0x00, 0x0c}
)

const (
	acePermit      = 1 << 0
	aceDeny        = 1 << 1
	aceFileInherit = 1 << 5
	aceOnlyInherit = 1 << 8

	rightReadData     = 1 << 1
	rightWriteData    = 1 << 2
	rightDelete       = 1 << 4
	rightWriteExtAttr = 1 << 10
)

// aclValue encodes entries as the kauth_filesec that fileACL returns.
func aclValue(entries ...aclEntry) []byte {
	acl := make([]byte, kauthFilesecSize, kauthFilesecSize+len(entries)*kauthACESize)
	binary.NativeEndian.PutUint32(acl, kauthFilesecMagic)
	binary.NativeEndian.PutUint32(acl[kauthACECount:], uint32(len(entries)))
	for _, e := range entries {
		acl = append(acl, e.who[:]...)
		acl = binary.NativeEndian.AppendUint32(acl, e.flags)
		acl = binary.NativeEndian.AppendUint32(acl, e.rights)
	}
	return acl
}

// nobodyMayRead gives the user nobody read access, as
// `chmod +a "nobody allow read"` does.
func nobodyMayRead() []byte {
	return aclValue(aclEntry{nobodyUUID, acePermit, rightReadData})
}

// setACLOrSkip gives path an ACL, and skips the test on a file system that has
// no ACLs.
func setACLOrSkip(t *testing.T, path string, acl []byte) {
	t.Helper()
	err := setFileACL(path, acl)
	if errors.Is(err, unix.ENOTSUP) {
		t.Skipf("the file system of %s does not support ACLs", filepath.Dir(path))
	}
	if err != nil {
		t.Fatalf("set the ACL of %s: %v", path, err)
	}
	if got := aclOf(t, path); !bytes.Equal(got, acl) {
		t.Skipf("the file system of %s does not keep ACLs: got %x", filepath.Dir(path), got)
	}
}

// setAttributeOrSkip sets an extended attribute, and skips the test on a file
// system that has no extended attributes.
func setAttributeOrSkip(t *testing.T, path, name string, value []byte) {
	t.Helper()
	err := unix.Setxattr(path, name, value, 0)
	if errors.Is(err, unix.ENOTSUP) {
		t.Skipf("the file system of %s does not support extended attributes", filepath.Dir(path))
	}
	if err != nil {
		t.Fatalf("set %s: %v", name, err)
	}
}

func aclOf(t *testing.T, path string) []byte {
	t.Helper()
	acl, err := fileACL(path)
	if err != nil {
		t.Fatalf("read the ACL of %s: %v", path, err)
	}
	return acl
}

// attribute returns the value of an extended attribute, or nil when the file
// does not have it.
func attribute(t *testing.T, path, name string) []byte {
	t.Helper()
	value, err := getAttribute(path, name)
	if errors.Is(err, unix.ENOATTR) {
		return nil
	}
	if err != nil {
		t.Fatalf("get %s: %v", name, err)
	}
	return value
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// An ACL that gives another user access is kept, and so is the mode. main
// kept it by writing in place.
func TestSaveKeepsTheACLOfTheFile(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	setACLOrSkip(t, path, nobodyMayRead())
	mode := modeOf(t, path)

	setKey(t, path, "path.mode", "baseline")

	if got := aclOf(t, path); !bytes.Equal(got, nobodyMayRead()) {
		t.Errorf("ACL = %x, want %x", got, nobodyMayRead())
	}
	if got := modeOf(t, path); got != mode {
		t.Errorf("mode = %v, want %v", got, mode)
	}
	if got := readConfigFile(t, path); !strings.Contains(got, "baseline") {
		t.Errorf("the change was not saved: %q", got)
	}
}

func TestSaveKeepsTheExtendedAttributesOfTheFile(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	setAttributeOrSkip(t, path, "user.vfox.test", []byte("kept"))
	setAttributeOrSkip(t, path, "com.apple.metadata:_kMDItemUserTags", []byte("tags"))
	setAttributeOrSkip(t, path, "user.empty", nil)

	setKey(t, path, "path.mode", "baseline")

	if got := attribute(t, path, "user.vfox.test"); string(got) != "kept" {
		t.Errorf("user.vfox.test = %q, want %q", got, "kept")
	}
	if got := attribute(t, path, "com.apple.metadata:_kMDItemUserTags"); string(got) != "tags" {
		t.Errorf("com.apple.metadata:_kMDItemUserTags = %q, want %q", got, "tags")
	}
	names, err := keptAttributes(path)
	slices.Sort(names)
	want := []string{"com.apple.metadata:_kMDItemUserTags", "user.empty", "user.vfox.test"}
	if err != nil || !slices.Equal(names, want) {
		t.Errorf("kept attributes = %q (%v), want %q", names, err, want)
	}
}

// A file created in a directory with an inheritable ACL entry gets it. A
// config without an ACL must not get one from the save, which would give the
// named user access that the config did not give.
func TestSaveGivesTheFileNoACLFromItsDirectory(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	setACLOrSkip(t, filepath.Dir(path), aclValue(aclEntry{nobodyUUID, acePermit | aceFileInherit, rightReadData}))
	if got := aclOf(t, path); got != nil {
		t.Fatalf("the config has an ACL before the save: %x", got)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}

	setKey(t, path, "path.mode", "baseline")

	if got := aclOf(t, path); got != nil {
		t.Errorf("the config got the directory's ACL: %x", got)
	}
	if got := modeOf(t, path); got != 0644 {
		t.Errorf("mode = %v, want 0644", got)
	}
}

// A config with its own ACL in a directory with another inheritable ACL keeps
// its own.
func TestSaveKeepsTheACLOfTheFileOverItsDirectorys(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	own := aclValue(aclEntry{nobodyUUID, aceDeny, rightWriteData})
	setACLOrSkip(t, filepath.Dir(path), aclValue(aclEntry{nobodyUUID, acePermit | aceFileInherit, rightReadData}))
	setACLOrSkip(t, path, own)

	setKey(t, path, "path.mode", "baseline")

	if got := aclOf(t, path); !bytes.Equal(got, own) {
		t.Errorf("ACL = %x, want the config's own %x", got, own)
	}
}

// An ACL entry that denies writing extended attributes applies to the owner
// too. The save gives the new file the attributes before that ACL.
func TestSaveKeepsAttributesThatTheACLDeniesWriting(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	denied := aclValue(aclEntry{everyoneUUID, aceDeny, rightWriteExtAttr})
	setAttributeOrSkip(t, path, "user.vfox.test", []byte("kept"))
	setACLOrSkip(t, path, denied)

	setKey(t, path, "path.mode", "baseline")

	if got := attribute(t, path, "user.vfox.test"); string(got) != "kept" {
		t.Errorf("user.vfox.test = %q, want %q", got, "kept")
	}
	if got := aclOf(t, path); !bytes.Equal(got, denied) {
		t.Errorf("ACL = %x, want %x", got, denied)
	}
}

// When an attribute cannot be copied, the save is refused before it touches
// the config, and no temporary file is left.
func TestSaveRefusesWhenAnAttributeCannotBeCopied(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	setAttributeOrSkip(t, path, "user.vfox.test", []byte("kept"))
	saved := setConfigAttribute
	setConfigAttribute = func(string, string, []byte, int) error { return unix.EIO }
	t.Cleanup(func() { setConfigAttribute = saved })

	err := saveKey(t, path, "path.mode", "baseline")

	if err == nil || !strings.Contains(err.Error(), "user.vfox.test") || !strings.Contains(err.Error(), "unchanged") {
		t.Fatalf("Save = %v, want a refusal that names user.vfox.test", err)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the config was changed: %q", got)
	}
	if got := attribute(t, path, "user.vfox.test"); string(got) != "kept" {
		t.Errorf("user.vfox.test = %q, want %q", got, "kept")
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

// When the ACL cannot be copied, the save is refused too.
func TestSaveRefusesWhenTheACLCannotBeCopied(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	setACLOrSkip(t, path, nobodyMayRead())
	saved := setConfigACL
	setConfigACL = func(string, []byte) error { return unix.EIO }
	t.Cleanup(func() { setConfigACL = saved })

	err := saveKey(t, path, "path.mode", "baseline")

	if err == nil || !strings.Contains(err.Error(), "ACL of the config") || !strings.Contains(err.Error(), "unchanged") {
		t.Fatalf("Save = %v, want a refusal that names the ACL", err)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the config was changed: %q", got)
	}
	if got := aclOf(t, path); !bytes.Equal(got, nobodyMayRead()) {
		t.Errorf("ACL = %x, want %x", got, nobodyMayRead())
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

// When an ACL inherited from the directory cannot be removed, the save is
// refused too.
func TestSaveRefusesWhenAnInheritedACLCannotBeRemoved(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	setACLOrSkip(t, filepath.Dir(path), aclValue(aclEntry{nobodyUUID, acePermit | aceFileInherit, rightReadData}))
	saved := setConfigACL
	setConfigACL = func(string, []byte) error { return unix.EIO }
	t.Cleanup(func() { setConfigACL = saved })

	err := saveKey(t, path, "path.mode", "baseline")

	if err == nil || !strings.Contains(err.Error(), "ACL from its directory") {
		t.Fatalf("Save = %v, want a refusal that names the inherited ACL", err)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the config was changed: %q", got)
	}
	if got := aclOf(t, path); got != nil {
		t.Errorf("the config got an ACL: %x", got)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

// takeACLsOffAtTheEnd removes the ACLs of dir and of everything in it when the
// test ends. An entry that denies delete applies to the owner too, so without
// this t.TempDir could not remove what the test leaves. Register it after
// writeConfigFile, so that it runs first.
func takeACLsOffAtTheEnd(t *testing.T, dir string) {
	t.Helper()
	t.Cleanup(func() {
		_ = setFileACL(dir, nil) // Best effort; t.TempDir reports what it cannot remove.
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			_ = setFileACL(filepath.Join(dir, entry.Name()), nil) // Best effort, as above.
		}
	})
}

// A config with an entry that denies delete cannot be replaced, so the rename
// fails. The temporary file has the config's ACL by then, which denies its
// delete too: the save takes the ACL off it again, so that it can be removed.
func TestAFailedRenameRemovesTheTemporaryFileWithTheConfigsACL(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the ACL of a file does not stop root from deleting it")
	}
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	takeACLsOffAtTheEnd(t, filepath.Dir(path))
	noDelete := aclValue(aclEntry{everyoneUUID, aceDeny, rightDelete})
	setACLOrSkip(t, path, noDelete)

	err := saveKey(t, path, "path.mode", "baseline")

	if err == nil {
		t.Fatal("Save succeeded, want the rename over a config that denies delete to fail")
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the config was changed: %q", got)
	}
	if got := aclOf(t, path); !bytes.Equal(got, noDelete) {
		t.Errorf("ACL = %x, want %x", got, noDelete)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

// A directory whose inheritable entry denies delete gives it to the temporary
// file. When the save is refused before that entry is taken off, the entry
// is still taken off, so that the temporary file can be removed.
func TestARefusalRemovesTheTemporaryFileWithAnInheritedACL(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	dir := filepath.Dir(path)
	takeACLsOffAtTheEnd(t, dir)
	setACLOrSkip(t, dir, aclValue(aclEntry{everyoneUUID, aceDeny | aceFileInherit | aceOnlyInherit, rightDelete}))
	saved := setConfigACL
	setConfigACL = func(string, []byte) error { return unix.EIO }
	t.Cleanup(func() { setConfigACL = saved })

	err := saveKey(t, path, "path.mode", "baseline")

	if err == nil || !strings.Contains(err.Error(), "ACL from its directory") {
		t.Fatalf("Save = %v, want a refusal that names the inherited ACL", err)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the config was changed: %q", got)
	}
	assertOnlyEntry(t, dir, "config.yaml")
}

// The temporary file gets the inheritable entries of its directory when it is
// created, so the steps before keepAttributes leave it with an entry that
// denies its delete too. A save that keepOwner refuses still takes it off.
func TestARefusalBeforeTheCopyRemovesTheTemporaryFileWithAnInheritedACL(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	dir := filepath.Dir(path)
	takeACLsOffAtTheEnd(t, dir)
	_, gid := ownerOf(t, path)
	group, ok := otherGroup(t, gid)
	if !ok {
		t.Skip("the test user belongs to no group other than the one config.yaml has")
	}
	if err := os.Chown(path, -1, group); err != nil {
		t.Fatal(err)
	}
	setACLOrSkip(t, dir, aclValue(aclEntry{everyoneUUID, aceDeny | aceFileInherit | aceOnlyInherit, rightDelete}))
	chownConfigFile = func(string, int, int) error { return nil }
	t.Cleanup(func() { chownConfigFile = os.Chown })

	err := saveKey(t, path, "path.mode", "baseline")

	if err == nil || !strings.Contains(err.Error(), "the file belongs to group") {
		t.Fatalf("Save = %v, want a refusal that names the group", err)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the config was changed: %q", got)
	}
	assertOnlyEntry(t, dir, "config.yaml")
}

// The same directory does not stop a save that succeeds: the temporary file
// loses the inherited entry before the rename, which needs delete on it.
func TestSaveSucceedsInADirectoryThatDeniesDeletingNewFiles(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	dir := filepath.Dir(path)
	takeACLsOffAtTheEnd(t, dir)
	setACLOrSkip(t, dir, aclValue(aclEntry{everyoneUUID, aceDeny | aceFileInherit | aceOnlyInherit, rightDelete}))

	setKey(t, path, "path.mode", "baseline")

	if got := readConfigFile(t, path); !strings.Contains(got, "baseline") {
		t.Errorf("the change was not saved: %q", got)
	}
	if got := aclOf(t, path); got != nil {
		t.Errorf("the config got the directory's ACL: %x", got)
	}
	assertOnlyEntry(t, dir, "config.yaml")
}

func TestIsKeptAttribute(t *testing.T) {
	for name, want := range map[string]bool{
		"user.vfox.test":                      true,
		"com.apple.quarantine":                true,
		"com.apple.metadata:_kMDItemUserTags": true,
		"com.apple.FinderInfo":                true,
		"com.apple.provenance":                false,
		"com.apple.rootless":                  false,
		"com.apple.system.Security":           false,
		"":                                    false,
	} {
		if got := isKeptAttribute(name); got != want {
			t.Errorf("isKeptAttribute(%q) = %v, want %v", name, got, want)
		}
	}
}

// saveKey sets key and saves, and returns the error of the save.
func saveKey(t *testing.T, path, key, value string) error {
	t.Helper()
	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Set(key, value); err != nil {
		t.Fatalf("set %s %s: %v", key, value, err)
	}
	return file.Save()
}
