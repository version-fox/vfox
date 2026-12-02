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
	"fmt"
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

// keepOwner gives the temporary file the owner of the config it replaces and
// refuses when Windows does not allow it. A user can make a file their own,
// and an administrator can also give it to Administrators; any other owner
// needs a privilege. The access list is not copied: the new file takes the one
// its folder gives it.
func keepOwner(tmpName, target string, _ fs.FileInfo) error {
	want, err := ownerSID(target)
	if err != nil {
		return err
	}
	got, err := ownerSID(tmpName)
	if err != nil {
		return err
	}
	if !got.Equals(want) && windows.SetNamedSecurityInfo(tmpName, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, want, nil, nil, nil) == nil {
		if got, err = ownerSID(tmpName); err != nil {
			return err
		}
	}
	return checkOwnerSID(want, got)
}

func ownerSID(path string) (*windows.SID, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return nil, err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return nil, err
	}
	return owner.Copy()
}

// checkOwnerSID refuses a new file whose owner is not the config's, and says
// how to save the config while keeping it.
func checkOwnerSID(want, got *windows.SID) error {
	if got.Equals(want) {
		return nil
	}
	owner := accountName(want)
	return fmt.Errorf("the file is owned by %s, and this user cannot give the new file to another owner: run vfox as %s", owner, owner)
}

func accountName(sid *windows.SID) string {
	account, domain, _, err := sid.LookupAccount("")
	if err != nil {
		return sid.String()
	}
	if domain != "" {
		return domain + `\` + account
	}
	return account
}
