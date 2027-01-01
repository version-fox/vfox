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
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// checkOwnerSID decides whether a save may replace the config. A file owned
// by another account needs a second account to create, so this uses two
// well-known SIDs instead.
func TestCheckOwnerSIDRefusesAnotherOwner(t *testing.T) {
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOwnerSID(system, system); err != nil {
		t.Errorf("same owner: %v", err)
	}
	err = checkOwnerSID(system, admins)
	if err == nil || !strings.Contains(err.Error(), "the file is owned by") || !strings.Contains(err.Error(), "run vfox as") {
		t.Errorf("another owner: %v, want a refusal that names the owner", err)
	}
}

// sddl gives the access list of the file and its control bits in SDDL: "P" when
// inheritance is turned off, "ID" on each inherited entry.
func sddl(t *testing.T, path string) string {
	t.Helper()
	sd, err := accessRules(path)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

func guestsSID(t *testing.T) *windows.SID {
	t.Helper()
	sid, err := windows.CreateWellKnownSid(windows.WinBuiltinGuestsSid)
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

// addEntry adds an entry for sid to the access list of path, the way the
// Security tab of a file's properties does. protect turns inheritance off.
func addEntry(t *testing.T, path string, mode windows.ACCESS_MODE, sid *windows.SID, inheritance uint32, protect bool) {
	t.Helper()
	sd, err := accessRules(path)
	if err != nil {
		t.Fatal(err)
	}
	current, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_WRITE,
		AccessMode:        mode,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}}, current)
	if err != nil {
		t.Fatal(err)
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION)
	if protect {
		info |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

// saveAndCompare saves a change to the config and checks that the content
// changed and that the owner and the access list, entry for entry with their
// inherited flags, are what they were.
func saveAndCompare(t *testing.T, path string) {
	t.Helper()
	before, owner := sddl(t, path), mustOwnerSID(t, path)
	setKey(t, path, "path.mode", "baseline")
	if got := readConfigFile(t, path); !strings.Contains(got, "baseline") {
		t.Fatalf("the change was not saved: %q", got)
	}
	if after := sddl(t, path); after != before {
		t.Errorf("access list after the save:\n  %s\nwant the one before:\n  %s", after, before)
	}
	if got := mustOwnerSID(t, path); !got.Equals(owner) {
		t.Errorf("owner = %s, want %s", got, owner)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

func mustOwnerSID(t *testing.T, path string) *windows.SID {
	t.Helper()
	sid, err := ownerSID(path)
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

// An explicit deny entry on the config stays, and so do the entries it
// inherits from its folder, still marked as inherited.
func TestSaveKeepsTheAccessListOfTheFile(t *testing.T) {
	dir := t.TempDir()
	addEntry(t, dir, windows.GRANT_ACCESS, guestsSID(t), windows.OBJECT_INHERIT_ACE, false)
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("path:\n  mode: legacy\n"), 0644); err != nil {
		t.Fatal(err)
	}
	addEntry(t, path, windows.DENY_ACCESS, guestsSID(t), windows.NO_INHERITANCE, false)
	before := sddl(t, path)
	if !strings.Contains(before, "(D;;") || !strings.Contains(before, ";ID;") {
		t.Fatalf("set-up: want an explicit deny entry and an inherited entry, got %s", before)
	}
	saveAndCompare(t, path)
}

// A config moved in from another folder keeps the entries it inherited there.
// Its new folder would give a new file other ones, so this needs a copy that
// does not compute the inherited entries again.
func TestSaveKeepsTheAccessListOfAFileMovedFromAnotherFolder(t *testing.T) {
	from := t.TempDir()
	addEntry(t, from, windows.GRANT_ACCESS, guestsSID(t), windows.OBJECT_INHERIT_ACE, false)
	moved := filepath.Join(from, "config.yaml")
	if err := os.WriteFile(moved, []byte("path:\n  mode: legacy\n"), 0644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.Rename(moved, path); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(filepath.Dir(path), "fresh")
	if err := os.WriteFile(fresh, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if sddl(t, fresh) == sddl(t, path) {
		t.Fatalf("set-up: the moved config has the access list a new file there gets: %s", sddl(t, path))
	}
	if err := os.Remove(fresh); err != nil {
		t.Fatal(err)
	}
	saveAndCompare(t, path)
}

// A config with inheritance turned off still has it turned off after a save.
func TestSaveKeepsInheritanceTurnedOff(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	addEntry(t, path, windows.DENY_ACCESS, guestsSID(t), windows.NO_INHERITANCE, true)
	if before := sddl(t, path); !strings.HasPrefix(before, "D:P") {
		t.Fatalf("set-up: want inheritance turned off, got %s", before)
	}
	saveAndCompare(t, path)
}

// refuseAccessCopy checks that the save was refused with want and that the
// config keeps its content and its access list, with no temporary file left.
func refuseAccessCopy(t *testing.T, copy func(windows.Handle, *windows.SECURITY_DESCRIPTOR) error, want string) {
	t.Helper()
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	addEntry(t, path, windows.DENY_ACCESS, guestsSID(t), windows.NO_INHERITANCE, false)
	before := sddl(t, path)
	setConfigAccessRules = copy
	t.Cleanup(func() { setConfigAccessRules = keepConfigAccessRules })

	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Set("path.mode", "baseline"); err != nil {
		t.Fatal(err)
	}
	err = file.Save()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Save = %v, want a refusal containing %q", err, want)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the file was changed: %q", got)
	}
	if after := sddl(t, path); after != before {
		t.Errorf("access list = %s, want %s", after, before)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

// The copy fails. The refusal comes from the save, not from the rights of the
// account that runs the test, which on the Windows CI is an administrator.
func TestSaveRefusesWhenTheAccessListCannotBeCopied(t *testing.T) {
	refuseAccessCopy(t, func(windows.Handle, *windows.SECURITY_DESCRIPTOR) error {
		return errors.New("copy refused by the test")
	}, "could not give the new file the access rules of the config")
}

// The copy reports success but the new file does not get the access list.
func TestSaveRefusesWhenTheAccessListDoesNotChange(t *testing.T) {
	refuseAccessCopy(t, func(windows.Handle, *windows.SECURITY_DESCRIPTOR) error {
		return nil
	}, "the new file did not get the access rules of the config")
}

func currentUserSID(t *testing.T) *windows.SID {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid, err := user.User.Sid.Copy()
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

func ownerRightsSID(t *testing.T) *windows.SID {
	t.Helper()
	sid, err := windows.CreateWellKnownSid(windows.WinCreatorOwnerRightsSid)
	if err != nil {
		t.Fatal(err)
	}
	return sid
}

// grant is an entry that gives sid rights, for setEntries.
func grant(sid *windows.SID, rights windows.ACCESS_MASK, inheritance uint32) windows.EXPLICIT_ACCESS {
	return windows.EXPLICIT_ACCESS{
		AccessPermissions: rights,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       inheritance,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_UNKNOWN,
			TrusteeValue: windows.TrusteeValueFromSID(sid),
		},
	}
}

// setEntries gives path an access list with these entries only, and
// inheritance turned off.
func setEntries(t *testing.T, path string, entries ...windows.EXPLICIT_ACCESS) {
	t.Helper()
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, info, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

// fileInRestrictedFolder writes a file into a new folder in which this user
// has Modify: they may create files there and delete the files that inherit
// it, but Modify has no right to delete a file whose own list does not allow
// it. The file gets these entries only. When the test ends the folder gets
// Full control, which lets t.TempDir delete the file whatever its own list.
func fileInRestrictedFolder(t *testing.T, name, content string, entries ...windows.EXPLICIT_ACCESS) string {
	t.Helper()
	const modify = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.FILE_GENERIC_EXECUTE | windows.DELETE
	me := currentUserSID(t)
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	setEntries(t, dir, grant(me, modify, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT))
	setEntries(t, path, entries...)
	t.Cleanup(func() {
		setEntries(t, dir, grant(me, windows.GENERIC_ALL, windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT))
	})
	return path
}

// configThatCannotBeDeleted writes a config whose own list lets this user read
// and write it, not delete it, into a folder as fileInRestrictedFolder makes
// it. With ownerRights, the list also has a read and write entry for OWNER
// RIGHTS, which takes away the rights the owner otherwise always has, such as
// changing the list. No entry gives Administrators anything, so this holds for
// the administrator that runs the Windows CI too.
//
// The set-up checks this on a file with the same list in another such folder:
// it cannot be deleted, and with ownerRights it cannot be opened to change its
// list. A new file in the folder can be deleted. The test is skipped for an
// account that may delete the file anyway.
func configThatCannotBeDeleted(t *testing.T, content string, ownerRights bool) string {
	t.Helper()
	const readWrite = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE
	entries := []windows.EXPLICIT_ACCESS{grant(currentUserSID(t), readWrite, windows.NO_INHERITANCE)}
	if ownerRights {
		entries = append(entries, grant(ownerRightsSID(t), readWrite, windows.NO_INHERITANCE))
	}

	locked := fileInRestrictedFolder(t, "locked", "", entries...)
	if err := os.Remove(locked); err == nil {
		// An administrator whose backup and restore privileges are enabled,
		// as in a Git Bash started by one, may delete any file: the case
		// cannot happen for this account.
		t.Skip("this account may delete a file that neither the file's nor the folder's list lets it delete")
	}
	if ownerRights {
		name, err := windows.UTF16PtrFromString(locked)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(name, windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			_ = windows.CloseHandle(handle)
			t.Fatal("set-up: the owner could still open a file with the OWNER RIGHTS entry to change its list")
		}
	}
	fresh := filepath.Join(filepath.Dir(locked), "fresh")
	if err := os.WriteFile(fresh, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fresh); err != nil {
		t.Fatalf("set-up: a new file in the folder could not be deleted: %v", err)
	}

	return fileInRestrictedFolder(t, "config.yaml", content, entries...)
}

// saveFails saves a change to the config and checks that it was refused with
// an error containing want, and that the config keeps its content and its
// access list, with no temporary file left.
func saveFails(t *testing.T, path, want string) error {
	t.Helper()
	content, before := readConfigFile(t, path), sddl(t, path)
	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Set("path.mode", "baseline"); err != nil {
		t.Fatal(err)
	}
	err = file.Save()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Save = %v, want a refusal containing %q", err, want)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the file was changed: %q", got)
	}
	if after := sddl(t, path); after != before {
		t.Errorf("access list = %s, want %s", after, before)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
	return err
}

// The rename fails, as it does on main, because the config may not be
// deleted. The temporary file has the config's list by then, which does not
// let this user delete it either, so it is deleted through the handle that
// was opened before the copy.
func TestAFailedRenameRemovesTheTemporaryFileWithTheConfigsAccessList(t *testing.T) {
	path := configThatCannotBeDeleted(t, "path:\n  mode: legacy\n", false)
	if err := saveFails(t, path, ""); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Save = %v, want the rename refused for lack of permission", err)
	}
}

// The same with an OWNER RIGHTS entry on the config: once the temporary file
// has the config's list, this user cannot open it again even to change the
// list back.
func TestAFailedRenameRemovesTheTemporaryFileWithAnOwnerRightsEntry(t *testing.T) {
	path := configThatCannotBeDeleted(t, "path:\n  mode: legacy\n", true)
	if !strings.Contains(sddl(t, path), ";;;OW)") {
		t.Fatalf("set-up: want an OWNER RIGHTS entry, got %s", sddl(t, path))
	}
	if err := saveFails(t, path, ""); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("Save = %v, want the rename refused for lack of permission", err)
	}
}

// The access list was copied, and then the save is refused: the temporary
// file is deleted before the refusal returns.
func TestARefusalAfterTheCopyRemovesTheTemporaryFile(t *testing.T) {
	path := configThatCannotBeDeleted(t, "path:\n  mode: legacy\n", true)
	setConfigAccessRules = func(handle windows.Handle, sd *windows.SECURITY_DESCRIPTOR) error {
		if err := keepConfigAccessRules(handle, sd); err != nil {
			return err
		}
		return errors.New("refused by the test after the copy")
	}
	t.Cleanup(func() { setConfigAccessRules = keepConfigAccessRules })
	_ = saveFails(t, path, "could not give the new file the access rules of the config")
}

// A config created in a folder whose inheritable entries give the user Modify,
// and OWNER RIGHTS Modify too, which is a way to keep owners from changing
// permissions there. Nothing gives this user the right to change a list, but
// the save needs none: the temporary file gets the same list as the config,
// so there is nothing to copy, and the save goes through as on main.
func TestSaveNeedsNoRightToChangeTheListWhenThereIsNothingToCopy(t *testing.T) {
	const modify = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.FILE_GENERIC_EXECUTE | windows.DELETE
	const inherit = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	me := currentUserSID(t)
	dir := t.TempDir()
	// The OWNER RIGHTS entry is for the files only, so that the test can
	// still give the folder Full control when it ends.
	setEntries(t, dir, grant(me, modify, inherit), grant(ownerRightsSID(t), modify, windows.OBJECT_INHERIT_ACE|windows.INHERIT_ONLY_ACE))
	t.Cleanup(func() { setEntries(t, dir, grant(me, windows.GENERIC_ALL, inherit)) })
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("path:\n  mode: legacy\n"), 0644); err != nil {
		t.Fatal(err)
	}

	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err == nil {
		_ = windows.CloseHandle(handle)
		t.Skip("this account may change the list of a file in the folder: the case cannot happen for it")
	}
	if !strings.Contains(sddl(t, path), ";;;OW)") {
		t.Fatalf("set-up: want an inherited OWNER RIGHTS entry, got %s", sddl(t, path))
	}

	saveAndCompare(t, path)
}

// Another vfox process reads the config while this one saves it. Windows
// refuses to replace a file that is open without FILE_SHARE_DELETE, so the save
// has to wait for the reader.
func TestSaveWaitsForAReaderOfTheConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("path:\n  mode: legacy\n"), 0644); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".moved"); err == nil {
		_ = reader.Close()
		t.Fatal("set-up: the open config could be renamed")
	}
	released := make(chan struct{})
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = reader.Close()
		close(released)
	}()
	setKey(t, path, "gitignore.enable", "false")
	<-released
}
