//go:build linux || darwin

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
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// platformSameFilesystem reports whether a and b sit on one device, where a
// rename preserves every attribute.
func platformSameFilesystem(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	sa, ok := ai.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	sb, ok := bi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return sa.Dev == sb.Dev
}

func platformSetSymlinkTimes(path string, atime, mtime time.Time) error {
	aSpec, err := unix.TimeToTimespec(atime)
	if err != nil {
		return err
	}
	mSpec, err := unix.TimeToTimespec(mtime)
	if err != nil {
		return err
	}
	err = unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{aSpec, mSpec}, unix.AT_SYMLINK_NOFOLLOW)
	if err != nil && (errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS)) {
		return nil
	}
	return err
}

func platformListXattrs(path string, isSymlink bool) ([]string, error) {
	listFn := unix.Listxattr
	if isSymlink {
		listFn = unix.Llistxattr
	}
	for attempt := 0; attempt < 4; attempt++ {
		sz, err := listFn(path, nil)
		if err != nil {
			if isXattrUnsupportedErr(err) || isXattrNotFoundErr(err) {
				return nil, nil
			}
			return nil, err
		}
		if sz == 0 {
			return nil, nil
		}
		buf := make([]byte, sz)
		n, err := listFn(path, buf)
		if err != nil {
			if errors.Is(err, unix.ERANGE) {
				continue
			}
			if isXattrUnsupportedErr(err) || isXattrNotFoundErr(err) {
				return nil, nil
			}
			return nil, err
		}
		return parseXattrNames(buf[:n]), nil
	}
	return nil, fmt.Errorf("list extended attributes of %s: attribute list kept changing", path)
}

func parseXattrNames(buf []byte) []string {
	var names []string
	for len(buf) > 0 {
		idx := bytes.IndexByte(buf, 0)
		if idx < 0 {
			names = append(names, string(buf))
			break
		}
		if idx > 0 {
			names = append(names, string(buf[:idx]))
		}
		buf = buf[idx+1:]
	}
	return names
}

func platformGetXattr(path, name string, isSymlink bool) ([]byte, bool, error) {
	getFn := unix.Getxattr
	if isSymlink {
		getFn = unix.Lgetxattr
	}
	for attempt := 0; attempt < 4; attempt++ {
		sz, err := getFn(path, name, nil)
		if err != nil {
			if isXattrNotFoundErr(err) || isXattrUnsupportedErr(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		if sz == 0 {
			return []byte{}, true, nil
		}
		buf := make([]byte, sz)
		n, err := getFn(path, name, buf)
		if err != nil {
			if errors.Is(err, unix.ERANGE) {
				continue
			}
			if isXattrNotFoundErr(err) || isXattrUnsupportedErr(err) {
				return nil, false, nil
			}
			return nil, false, err
		}
		return buf[:n], true, nil
	}
	return nil, false, fmt.Errorf("read extended attribute %s of %s: value kept changing", name, path)
}

func platformSetXattr(path, name string, data []byte, isSymlink bool) error {
	if isSymlink {
		return unix.Lsetxattr(path, name, data, 0)
	}
	return unix.Setxattr(path, name, data, 0)
}

func platformRemoveXattr(path, name string, isSymlink bool) error {
	if isSymlink {
		return unix.Lremovexattr(path, name)
	}
	return unix.Removexattr(path, name)
}

func isXattrUnsupportedErr(err error) bool {
	return errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EOPNOTSUPP)
}

func isXattrPermErr(err error) bool {
	return errors.Is(err, unix.EPERM)
}
