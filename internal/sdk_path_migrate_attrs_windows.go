//go:build windows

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
	"io/fs"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

func fileAtime(info fs.FileInfo) time.Time {
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return time.Unix(0, data.LastAccessTime.Nanoseconds())
	}
	return info.ModTime()
}

// platformSameFilesystem reports whether a and b sit on one volume: a rename
// between two paths on one volume preserves every attribute.
func platformSameFilesystem(a, b string) bool {
	va, ok := volumeSerialNumber(a)
	if !ok {
		return false
	}
	vb, ok := volumeSerialNumber(b)
	if !ok {
		return false
	}
	return va == vb
}

// volumeSerialNumber returns the serial number of the volume path sits on. A
// directory opens without reading it, so the volume of a destination that
// does not exist yet cannot be told and reports false.
func volumeSerialNumber(path string) (uint32, bool) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer func() { _ = file.Close() }() // Opened only for its information.
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return 0, false
	}
	return info.VolumeSerialNumber, true
}

func platformSetSymlinkTimes(string, time.Time, time.Time) error {
	return nil
}

func platformListXattrs(string, bool) ([]string, error) {
	return nil, nil
}

func platformGetXattr(string, string, bool) ([]byte, bool, error) {
	return nil, false, nil
}

func platformSetXattr(string, string, []byte, bool) error {
	return nil
}

func platformRemoveXattr(string, string, bool) error {
	return nil
}

func isXattrNotFoundErr(error) bool {
	return false
}

func isXattrUnsupportedErr(error) bool {
	return false
}

func isXattrPermErr(error) bool {
	return false
}
