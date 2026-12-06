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
	"fmt"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// keepAttributes gives the temporary file the ACL and the extended attributes
// of the config, which writing the config in place kept. It also removes those
// that the temporary file has and the config does not: a file created in a
// directory with inheritable ACL entries gets them, which would give the saved
// config access rules it did not have. When the ACL or an attribute cannot be
// copied or removed, the save is refused and the config stays as it was.
//
// macOS keeps ACLs outside the extended attributes, so the ACL is read with
// getattrlist and set with setattrlist (ATTR_CMN_EXTENDED_SECURITY), which
// need no cgo. The owner of a file can always change its ACL, but an ACL entry
// that denies writeextattr applies to the owner too. So the temporary file
// first loses the ACL it got from its directory, then gets the attributes, and
// gets the config's ACL last.
//
// Call it after keepOwner, so that the ACL is set on a file with the config's
// owner. The chmod that follows does not change the ACL.
//
// A temporary file with an entry that denies delete cannot be removed by a save
// that fails, whether it got the entry from the config or from its directory
// when it was created: makeRemovable takes the ACL off first. The function
// keepAttributes returns holds nothing here, so it does nothing.
func keepAttributes(tmpName, target string) (func(remove bool), error) {
	if err := copyAttributes(tmpName, target); err != nil {
		return nil, err
	}
	return func(bool) {}, nil
}

// makeRemovable takes the ACL off the temporary file of a save that failed, so
// that it can be removed. An entry that denies delete applies to the owner of a
// file too, and decides whatever the directory allows, but the owner can always
// change the ACL. A file created in a directory with an inheritable entry has
// it from the start, so every step of the save that can fail needs this.
func makeRemovable(tmpName string) {
	_ = setFileACL(tmpName, nil) // Best effort; the save returns its own error.
}

// copyAttributes gives tmpName the ACL and the extended attributes of target.
func copyAttributes(tmpName, target string) error {
	want, err := fileACL(target)
	if err != nil {
		return fmt.Errorf("read the ACL of the config: %w", err)
	}
	have, err := fileACL(tmpName)
	if err != nil {
		return fmt.Errorf("read the ACL of the temporary file: %w", err)
	}
	if have != nil {
		if err := setConfigACL(tmpName, nil); err != nil {
			return fmt.Errorf("the config is unchanged, because the new file got an ACL from its directory, and it could not be removed: %w", err)
		}
	}
	if err := keepExtendedAttributes(tmpName, target); err != nil {
		return err
	}
	if want != nil {
		if err := setConfigACL(tmpName, want); err != nil {
			return fmt.Errorf("the config is unchanged, because the save could not give the new file the ACL of the config: %w", err)
		}
	}
	return nil
}

// keepExtendedAttributes copies the extended attributes that a save keeps from
// target to tmpName, and removes those that tmpName has and target does not.
func keepExtendedAttributes(tmpName, target string) error {
	want, err := keptAttributes(target)
	if err != nil {
		return fmt.Errorf("read the extended attributes of the config: %w", err)
	}
	have, err := keptAttributes(tmpName)
	if err != nil {
		return fmt.Errorf("read the extended attributes of the temporary file: %w", err)
	}
	for _, name := range have {
		if !slices.Contains(want, name) {
			if err := removeConfigAttribute(tmpName, name); err != nil && !errors.Is(err, unix.ENOATTR) {
				return fmt.Errorf("the config is unchanged, because the new file got the extended attribute %s, which the config does not have, and it could not be removed: %w", name, err)
			}
		}
	}
	for _, name := range want {
		value, err := getAttribute(target, name)
		if errors.Is(err, unix.ENOATTR) {
			continue // Removed since the list was read: there is nothing to keep.
		}
		if err != nil {
			return fmt.Errorf("read the extended attribute %s of the config: %w", name, err)
		}
		if err := setConfigAttribute(tmpName, name, value, 0); err != nil {
			return fmt.Errorf("the config is unchanged, because the save could not give the new file the extended attribute %s: %w", name, err)
		}
	}
	return nil
}

// setConfigAttribute, removeConfigAttribute and setConfigACL change the
// temporary file. Tests replace them to make a copy fail.
var (
	setConfigAttribute    = unix.Setxattr
	removeConfigAttribute = unix.Removexattr
	setConfigACL          = setFileACL
)

// isKeptAttribute reports whether a save keeps the extended attribute name.
// It keeps all of them but those that the system manages: it sets
// com.apple.provenance on a new file and ignores changes to it,
// com.apple.rootless marks a file that System Integrity Protection guards and
// cannot be set, and com.apple.system.* attributes are not listed.
func isKeptAttribute(name string) bool {
	switch {
	case name == "", name == "com.apple.provenance", name == "com.apple.rootless":
		return false
	case strings.HasPrefix(name, "com.apple.system."):
		return false
	}
	return true
}

// keptAttributes lists the extended attributes of path that a save keeps. A
// file system without extended attributes has none. A file without any costs
// one system call.
func keptAttributes(path string) ([]string, error) {
	var buf []byte
	for {
		size, err := unix.Listxattr(path, nil)
		if errors.Is(err, unix.ENOTSUP) {
			return nil, nil
		}
		if err != nil || size == 0 {
			return nil, err
		}
		buf = make([]byte, size)
		size, err = unix.Listxattr(path, buf)
		if errors.Is(err, unix.ERANGE) {
			continue // An attribute was added since the size was read.
		}
		if err != nil {
			return nil, err
		}
		buf = buf[:size]
		break
	}
	var names []string
	for _, name := range strings.Split(string(buf), "\x00") {
		if isKeptAttribute(name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// getAttribute reads the value of the extended attribute name of path.
func getAttribute(path, name string) ([]byte, error) {
	for {
		size, err := unix.Getxattr(path, name, nil)
		if err != nil {
			return nil, err
		}
		value := make([]byte, size)
		size, err = unix.Getxattr(path, name, value)
		if errors.Is(err, unix.ERANGE) {
			continue // The value grew since its size was read.
		}
		if err != nil {
			return nil, err
		}
		return value[:size], nil
	}
}

// The ACL of a file is a struct kauth_filesec (sys/kauth.h): a magic number,
// the owner's and the group's UUIDs, the number of entries, the flags of the
// ACL, and the entries of 24 bytes each. A file has at most
// kauthACLMaxEntries entries.
const (
	kauthFilesecMagic  = 0x012cc16d
	kauthFilesecNoACL  = 0xffffffff
	kauthFilesecSize   = 44 // The size of a kauth_filesec without entries.
	kauthACECount      = 36 // The offset of the number of entries.
	kauthACESize       = 24
	kauthACLMaxEntries = 128
)

// fileACL returns the ACL of path as a kauth_filesec, or nil when the file has
// none.
func fileACL(path string) ([]byte, error) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return nil, err
	}
	attrs := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  unix.ATTR_CMN_RETURNED_ATTRS | unix.ATTR_CMN_EXTENDED_SECURITY,
	}
	// The buffer holds the length of what getattrlist returns (4 bytes), the
	// attributes it returned (attribute_set_t, 20 bytes) and an attrreference
	// (8 bytes) to the ACL, then room for the largest ACL.
	const refOffset = 4 + 20
	buf := make([]byte, refOffset+8+kauthFilesecSize+kauthACLMaxEntries*kauthACESize)
	// x/sys/unix has a libSystem wrapper for setattrlist but none for
	// getattrlist, and vfox is built without cgo, so it is called directly.
	//nolint:staticcheck // SA1019: SYS_GETATTRLIST is deprecated in favour of a wrapper that does not exist.
	_, _, errno := unix.Syscall6(unix.SYS_GETATTRLIST,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&attrs)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), unix.FSOPT_NOFOLLOW, 0)
	if errno != 0 {
		return nil, errno
	}
	returned := binary.NativeEndian.Uint32(buf[4:])
	if returned&unix.ATTR_CMN_EXTENDED_SECURITY == 0 {
		return nil, nil
	}
	// attr_dataoffset counts from the attrreference itself.
	start := refOffset + int(int32(binary.NativeEndian.Uint32(buf[refOffset:])))
	end := start + int(binary.NativeEndian.Uint32(buf[refOffset+4:]))
	if start < refOffset+8 || end > len(buf) || end-start < kauthFilesecSize {
		return nil, fmt.Errorf("getattrlist returned an ACL that does not fit its buffer")
	}
	return bytes.Clone(buf[start:end]), nil
}

// setFileACL gives path the ACL acl, a kauth_filesec as fileACL returns it.
// A nil acl removes the ACL of path.
func setFileACL(path string, acl []byte) error {
	if acl == nil {
		acl = make([]byte, kauthFilesecSize)
		binary.NativeEndian.PutUint32(acl, kauthFilesecMagic)
		binary.NativeEndian.PutUint32(acl[kauthACECount:], kauthFilesecNoACL)
	}
	// An attrreference to the ACL, which follows it.
	buf := make([]byte, 8+len(acl))
	binary.NativeEndian.PutUint32(buf, 8)
	binary.NativeEndian.PutUint32(buf[4:], uint32(len(acl)))
	copy(buf[8:], acl)
	attrs := unix.Attrlist{
		Bitmapcount: unix.ATTR_BIT_MAP_COUNT,
		Commonattr:  unix.ATTR_CMN_EXTENDED_SECURITY,
	}
	return unix.Setattrlist(path, &attrs, buf, unix.FSOPT_NOFOLLOW)
}
