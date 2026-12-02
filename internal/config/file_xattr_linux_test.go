//go:build linux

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

const (
	accessACL  = "system.posix_acl_access"
	defaultACL = "system.posix_acl_default"
)

// aclEntry is one entry of a POSIX ACL as the kernel stores it in an extended
// attribute (struct posix_acl_xattr_entry).
type aclEntry struct {
	tag, perm uint16
	id        uint32
}

// The tags of ACL entries (ACL_USER_OBJ and so on), and the id of an entry
// that names no user or group.
const (
	aclUserObj  = 0x01
	aclUser     = 0x02
	aclGroupObj = 0x04
	aclMask     = 0x10
	aclOther    = 0x20
	aclNoID     = 0xFFFFFFFF
)

// aclValue encodes entries as the value of system.posix_acl_access or
// system.posix_acl_default, as setfacl does.
func aclValue(entries ...aclEntry) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint32(2)) // POSIX_ACL_XATTR_VERSION
	for _, e := range entries {
		_ = binary.Write(&buf, binary.LittleEndian, e)
	}
	return buf.Bytes()
}

// namedUserACL gives the owner read and write, the user nobody (65534) read and
// write, the group read and others nothing: the mode reads 0660.
func namedUserACL() []byte {
	return aclValue(
		aclEntry{aclUserObj, 6, aclNoID},
		aclEntry{aclUser, 6, 65534},
		aclEntry{aclGroupObj, 4, aclNoID},
		aclEntry{aclMask, 6, aclNoID},
		aclEntry{aclOther, 0, aclNoID},
	)
}

// setAttributeOrSkip sets an extended attribute, and skips the test on a file
// system that has no extended attributes or no ACLs.
func setAttributeOrSkip(t *testing.T, path, name string, value []byte) {
	t.Helper()
	err := unix.Setxattr(path, name, value, 0)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
		t.Skipf("the file system of %s does not support %s", filepath.Dir(path), name)
	}
	if err != nil {
		t.Fatalf("set %s: %v", name, err)
	}
}

// attribute returns the value of an extended attribute, or nil when the file
// does not have it.
func attribute(t *testing.T, path, name string) []byte {
	t.Helper()
	value, err := getAttribute(path, name)
	if errors.Is(err, unix.ENODATA) {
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

// An ACL that gives another user access is kept, with the mode it shows.
// main kept it by writing in place.
func TestSaveKeepsTheACLOfTheFile(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	setAttributeOrSkip(t, path, accessACL, namedUserACL())
	mode := modeOf(t, path)

	setKey(t, path, "path.mode", "baseline")

	if got := attribute(t, path, accessACL); !bytes.Equal(got, namedUserACL()) {
		t.Errorf("access ACL = %x, want %x", got, namedUserACL())
	}
	if got := modeOf(t, path); got != mode {
		t.Errorf("mode = %v, want %v", got, mode)
	}
	if got := readConfigFile(t, path); !strings.Contains(got, "baseline") {
		t.Errorf("the change was not saved: %q", got)
	}
}

func TestSaveKeepsTheUserAttributesOfTheFile(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	setAttributeOrSkip(t, path, "user.vfox.test", []byte("kept"))
	setAttributeOrSkip(t, path, "user.empty", nil)

	setKey(t, path, "path.mode", "baseline")

	if got := attribute(t, path, "user.vfox.test"); string(got) != "kept" {
		t.Errorf("user.vfox.test = %q, want %q", got, "kept")
	}
	names, err := keptAttributes(path)
	slices.Sort(names)
	if err != nil || !slices.Equal(names, []string{"user.empty", "user.vfox.test"}) {
		t.Errorf("kept attributes = %q (%v), want user.vfox.test and user.empty", names, err)
	}
}

// A file created in a directory with a default ACL inherits it. A config
// without an ACL must not get one from the save, which would give the named
// user access that the config did not give.
func TestSaveGivesTheFileNoACLFromItsDirectory(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	setAttributeOrSkip(t, filepath.Dir(path), defaultACL, namedUserACL())
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}

	setKey(t, path, "path.mode", "baseline")

	if got := attribute(t, path, accessACL); got != nil {
		t.Errorf("the config got the directory's ACL: %x", got)
	}
	if got := modeOf(t, path); got != 0644 {
		t.Errorf("mode = %v, want 0644", got)
	}
}

// A config with its own ACL in a directory with another default ACL keeps its
// own.
func TestSaveKeepsTheACLOfTheFileOverItsDirectorys(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	own := aclValue(
		aclEntry{aclUserObj, 6, aclNoID},
		aclEntry{aclUser, 4, 65534},
		aclEntry{aclGroupObj, 4, aclNoID},
		aclEntry{aclMask, 4, aclNoID},
		aclEntry{aclOther, 4, aclNoID},
	)
	setAttributeOrSkip(t, filepath.Dir(path), defaultACL, namedUserACL())
	setAttributeOrSkip(t, path, accessACL, own)

	setKey(t, path, "path.mode", "baseline")

	if got := attribute(t, path, accessACL); !bytes.Equal(got, own) {
		t.Errorf("access ACL = %x, want the config's own %x", got, own)
	}
	if got := modeOf(t, path); got != 0644 {
		t.Errorf("mode = %v, want 0644", got)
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

// When an ACL inherited from the directory cannot be removed, the save is
// refused too.
func TestSaveRefusesWhenAnInheritedACLCannotBeRemoved(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	setAttributeOrSkip(t, filepath.Dir(path), defaultACL, namedUserACL())
	saved := removeConfigAttribute
	removeConfigAttribute = func(string, string) error { return unix.EIO }
	t.Cleanup(func() { removeConfigAttribute = saved })

	err := saveKey(t, path, "path.mode", "baseline")

	if err == nil || !strings.Contains(err.Error(), accessACL) {
		t.Fatalf("Save = %v, want a refusal that names %s", err, accessACL)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the config was changed: %q", got)
	}
	if got := attribute(t, path, accessACL); got != nil {
		t.Errorf("the config got an ACL: %x", got)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

func TestIsKeptAttribute(t *testing.T) {
	for name, want := range map[string]bool{
		"system.posix_acl_access":  true,
		"system.posix_acl_default": true,
		"user.vfox.test":           true,
		"trusted.overlay.origin":   true,
		"security.selinux":         false,
		"security.capability":      false,
		"security.ima":             false,
		"system.data":              false,
		"system.nfs4_acl":          false,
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
