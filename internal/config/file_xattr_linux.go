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
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// keepAttributes gives the temporary file the extended attributes of the config
// that are part of what it is, which writing the config in place kept: its
// access and default ACLs (system.posix_acl_access, system.posix_acl_default)
// and its user.* and trusted.* attributes. It also removes those that the
// temporary file has and the config does not: a file created in a directory
// with a default ACL inherits it as its access ACL, which would give the saved
// config access rules it did not have. When an attribute cannot be copied or
// removed, the save is refused and the config stays as it was.
//
// security.* labels (SELinux, SMACK, IMA) are left as the system sets them on
// a new file, and other system.* attributes are not touched. trusted.*
// attributes are visible to root only, so for anyone else there are none to
// copy.
//
// Call it after keepOwner, so that the ACL is set on a file with the config's
// owner, and before the chmod: writing the access ACL sets the group bits of
// the mode from its mask, and the chmod then sets the mode the config has.
//
// The function it returns is for a platform where keepAttributes holds
// something that removing the temporary file needs. On Linux it holds nothing,
// so the function does nothing.
func keepAttributes(tmpName, target string) (func(remove bool), error) {
	want, err := keptAttributes(target)
	if err != nil {
		return nil, fmt.Errorf("read the extended attributes of the config: %w", err)
	}
	have, err := keptAttributes(tmpName)
	if err != nil {
		return nil, fmt.Errorf("read the extended attributes of the temporary file: %w", err)
	}
	for _, name := range have {
		if !slices.Contains(want, name) {
			if err := removeConfigAttribute(tmpName, name); err != nil && !errors.Is(err, unix.ENODATA) {
				return nil, fmt.Errorf("the config is unchanged, because the new file got %s, which the config does not have, and it could not be removed: %w", describeAttribute(name), err)
			}
		}
	}
	for _, name := range want {
		value, err := getAttribute(target, name)
		if errors.Is(err, unix.ENODATA) {
			continue // Removed since the list was read: there is nothing to keep.
		}
		if err != nil {
			return nil, fmt.Errorf("read %s of the config: %w", describeAttribute(name), err)
		}
		if slices.Contains(have, name) {
			if current, err := getAttribute(tmpName, name); err == nil && bytes.Equal(current, value) {
				continue // Inherited with the same value.
			}
		}
		if err := setConfigAttribute(tmpName, name, value, 0); err != nil {
			return nil, fmt.Errorf("the config is unchanged, because the save could not give the new file %s: %w", describeAttribute(name), err)
		}
	}
	return func(bool) {}, nil
}

// makeRemovable does nothing on Linux: deleting a file depends on its
// directory only.
func makeRemovable(string) {}

// setConfigAttribute and removeConfigAttribute change an extended attribute of
// the temporary file. Tests replace them to make a copy fail.
var (
	setConfigAttribute    = unix.Setxattr
	removeConfigAttribute = unix.Removexattr
)

// isKeptAttribute reports whether a save keeps the extended attribute name.
func isKeptAttribute(name string) bool {
	switch {
	case name == "system.posix_acl_access", name == "system.posix_acl_default":
		return true
	case strings.HasPrefix(name, "user."), strings.HasPrefix(name, "trusted."):
		return true
	}
	return false
}

// describeAttribute names an attribute in an error message.
func describeAttribute(name string) string {
	switch name {
	case "system.posix_acl_access":
		return "its access ACL (system.posix_acl_access)"
	case "system.posix_acl_default":
		return "its default ACL (system.posix_acl_default)"
	}
	return "the extended attribute " + name
}

// keptAttributes lists the extended attributes of path that a save keeps. A
// file system without extended attributes has none. A file without any costs
// one system call.
func keptAttributes(path string) ([]string, error) {
	var buf []byte
	for {
		size, err := unix.Listxattr(path, nil)
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) {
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
