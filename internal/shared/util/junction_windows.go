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

package util

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// CreateJunction creates a Windows NTFS directory junction at link pointing to
// target without invoking PowerShell or cmd.exe. It supports both existing and
// dangling targets and never replaces an existing entry at link, returning an
// error matching fs.ErrExist if link already exists.
func CreateJunction(target, link string) error {
	// Ensure target is an absolute path.
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return fmt.Errorf("failed to resolve target path: %w", err)
	}

	// Ensure link parent directory exists.
	linkParent := filepath.Dir(link)
	if err := os.MkdirAll(linkParent, 0755); err != nil {
		return fmt.Errorf("failed to create parent directory: %w", err)
	}

	// Create the directory for the junction.
	if err := os.Mkdir(link, 0777); err != nil {
		return fmt.Errorf("failed to create junction directory: %w", err)
	}

	success := false
	defer func() {
		if !success {
			// Clean up on failure, best effort: the error above is the one to report.
			_ = os.Remove(link)
		}
	}()

	// Open the directory with GENERIC_WRITE access.
	linkPtr, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return fmt.Errorf("failed to convert link path: %w", err)
	}

	handle, err := windows.CreateFile(
		linkPtr,
		windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_EXISTING,
		// FILE_FLAG_OPEN_REPARSE_POINT tells Windows we want the junction itself, not its target.
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return fmt.Errorf("failed to open directory: %w", err)
	}
	// Closing only releases the handle: the reparse point is set or the error returned.
	defer func() { _ = windows.CloseHandle(handle) }()

	// Create reparse point data.
	rp := winio.ReparsePoint{
		Target:       targetAbs,
		IsMountPoint: true,
	}

	data := winio.EncodeReparsePoint(&rp)

	// Set the reparse point.
	var bytesReturned uint32
	err = windows.DeviceIoControl(
		handle,
		windows.FSCTL_SET_REPARSE_POINT,
		&data[0],
		uint32(len(data)),
		nil,
		0,
		&bytesReturned,
		nil,
	)
	if err != nil {
		return fmt.Errorf("failed to set reparse point: %w", err)
	}

	success = true
	return nil
}

func createJunction(target, link string) error {
	return CreateJunction(target, link)
}
