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
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func fileAtime(info fs.FileInfo) time.Time {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return time.Unix(int64(stat.Atimespec.Sec), int64(stat.Atimespec.Nsec))
	}
	return info.ModTime()
}

func isXattrNotFoundErr(err error) bool {
	return errors.Is(err, unix.ENOATTR)
}

// macOS keeps ACLs outside extended attributes, so they are read with
// getattrlist and written with setattrlist (ATTR_CMN_EXTENDED_SECURITY),
// matching internal/config/file_xattr_darwin.go without requiring cgo.
const (
	kauthFilesecMagic  = 0x012cc16d
	kauthFilesecNoACL  = 0xffffffff
	kauthFilesecSize   = 44 // The size of a kauth_filesec without entries.
	kauthACECount      = 36 // The offset of the number of entries.
	kauthACESize       = 24
	kauthACLMaxEntries = 128
)

// platformReadACL returns the macOS ACL of path as a raw kauth_filesec, or nil
// when path has no ACL or the filesystem does not support ACLs.
func platformReadACL(path string, _ bool) ([]byte, error) {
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
		if errno == unix.ENOTSUP || errno == unix.EOPNOTSUPP {
			return nil, nil
		}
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

// platformWriteACL sets the macOS ACL of path to acl (a kauth_filesec as
// returned by platformReadACL), or removes any ACL on path when acl is nil.
func platformWriteACL(path string, acl []byte, _ bool) error {
	clearing := acl == nil
	if clearing {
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
	err := unix.Setattrlist(path, &attrs, buf, unix.FSOPT_NOFOLLOW)
	if clearing && (errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP)) {
		return nil
	}
	return err
}
