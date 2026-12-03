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

package config

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// keepAttributes gives the temporary file the access list (DACL) of the config,
// which writing the config in place kept (#868). A new file gets the access
// list its folder gives it, so explicit entries on the config, such as a grant
// to another account or a deny entry, would be lost on save.
//
// The copy is exact: the same entries in the same order, each with the same
// flags, inherited entries included, and the same protected (inheritance
// turned off) and auto-inherited bits. When the access list cannot be copied,
// or the new file does not end up with it, the save is refused and the config
// stays as it was.
//
// The two lists are compared with only the right to read them. When they are
// equal, which is the case for a config created in its folder, nothing is
// opened and nothing is written: the temporary file keeps the list of its
// folder, so a save that fails later removes it with os.Remove, as before.
// The right to change the list is asked for only when there is something to
// copy, so a folder or a share that does not give it still lets the save run.
//
// Once the file has the config's access list, this user may no longer be
// allowed to open it again, not even to delete it or to change the list back:
// an entry for OWNER RIGHTS takes away the rights an owner otherwise always
// has. Windows checks access when a handle is opened, so before the copy the
// file is opened once with the rights to change its access list, to read it
// back and, when the folder allows it, to delete it. The copy, the read back
// and a removal go through that handle. The function returned closes it, and
// first deletes the file when remove is true; a refusal here deletes the file
// before it returns.
//
// Call it after keepOwner, as on Linux: the access list is written to a file
// that already has the config's owner.
func keepAttributes(tmpName, target string) (func(remove bool), error) {
	want, err := accessRules(target)
	if err != nil {
		return nil, fmt.Errorf("read the access rules of the config: %w", err)
	}
	have, err := accessRules(tmpName)
	if err != nil {
		return nil, fmt.Errorf("read the access rules of the temporary file: %w", err)
	}
	if have.String() == want.String() {
		return func(bool) {}, nil // The folder gave the new file the same rules.
	}
	tmp, err := openTemporaryFile(tmpName)
	if err != nil {
		return nil, fmt.Errorf("the config is unchanged, because the save could not open the new file to give it the access rules of the config: %w", err)
	}
	finish := func(remove bool) {
		if remove {
			_ = deleteThroughHandle(tmp) // Best effort; the cleanup also tries os.Remove.
		}
		_ = windows.CloseHandle(tmp) // Only the access list was written through it.
	}
	if err := setConfigAccessRules(tmp, want); err != nil {
		finish(true)
		return nil, fmt.Errorf("the config is unchanged, because the save could not give the new file the access rules of the config: %w", err)
	}
	got, err := handleAccessRules(tmp)
	if err != nil {
		finish(true)
		return nil, fmt.Errorf("read the access rules of the temporary file: %w", err)
	}
	if got.String() != want.String() {
		finish(true)
		return nil, fmt.Errorf("the config is unchanged, because the new file did not get the access rules of the config: it has %s, the config has %s", got, want)
	}
	return finish, nil
}

// accessRules reads the access list of the file and its control bits. Its
// String method gives them in SDDL, for example "D:PAI(A;;FA;;;SY)(D;ID;FW;;;BG)",
// which holds everything keepAttributes compares.
func accessRules(path string) (*windows.SECURITY_DESCRIPTOR, error) {
	return windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
}

func handleAccessRules(handle windows.Handle) (*windows.SECURITY_DESCRIPTOR, error) {
	return windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
}

// openTemporaryFile opens the temporary file to read and write its access
// list, and to delete it when its folder's list allows that. A folder that
// does not leaves a temporary file behind on main too, so the file is then
// opened without the right to delete it.
func openTemporaryFile(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, err
	}
	open := func(access uint32) (windows.Handle, error) {
		// Shared for deleting too, so that the rename can still move the file.
		return windows.CreateFile(name, access,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	}
	handle, err := open(windows.READ_CONTROL | windows.WRITE_DAC | windows.DELETE)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		handle, err = open(windows.READ_CONTROL | windows.WRITE_DAC)
	}
	return handle, err
}

// deleteThroughHandle deletes the file when the handle, opened with DELETE,
// is closed. The access list the file has by then does not matter.
func deleteThroughHandle(handle windows.Handle) error {
	info := struct{ DeleteFile bool }{DeleteFile: true} // FILE_DISPOSITION_INFO
	return windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
}

// setConfigAccessRules gives the temporary file the access list of the config.
// It is a variable so that a test can make the copy fail.
var setConfigAccessRules = keepConfigAccessRules

// makeRemovable does nothing on Windows: a temporary file whose access list
// may stop its removal is deleted through the handle keepAttributes opened
// before the copy (see keepAttributes).
func makeRemovable(string) {}

// keepConfigAccessRules writes the access list of sd to the file as it is.
// SetKernelObjectSecurity applies no inheritance, unlike SetNamedSecurityInfo,
// which drops the inherited entries it is given and computes them again from
// the folder. A config moved in from another folder keeps the entries it
// inherited there, so only an exact copy keeps what writing in place kept.
func keepConfigAccessRules(handle windows.Handle, sd *windows.SECURITY_DESCRIPTOR) error {
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	if control&windows.SE_DACL_AUTO_INHERITED != 0 {
		// The auto-inherited bit is not copied from the descriptor: it is set
		// when the request asks for it.
		if sd, err = sd.ToAbsolute(); err != nil {
			return err
		}
		if err := sd.SetControl(windows.SE_DACL_AUTO_INHERIT_REQ, windows.SE_DACL_AUTO_INHERIT_REQ); err != nil {
			return err
		}
	}
	return windows.SetKernelObjectSecurity(handle, windows.DACL_SECURITY_INFORMATION, sd)
}
