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
package pathmeta

import (
	"io/fs"
	"os"

	"golang.org/x/sys/windows"
)

// linkCount returns the number of names (hard links) the file has, which
// Windows reports for an open handle.
func linkCount(path string, _ fs.FileInfo) (uint64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }() // Opened only to read the link count.
	var data windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &data); err != nil {
		return 0, err
	}
	return uint64(data.NumberOfLinks), nil
}

// keepOwnership has nothing to keep on Windows, which has no POSIX owner
// and group for the replacement to take.
func keepOwnership(_ string, _ fs.FileInfo) error {
	return nil
}

// checkMountPoint is always false on Windows: a file there is not mounted on
// its own name the way a bind mount is.
func checkMountPoint(_ string, _ fs.FileInfo) (bool, error) {
	return false, nil
}
