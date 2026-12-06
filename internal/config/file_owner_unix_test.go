//go:build !windows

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
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Saving replaces config.yaml with a new file, which gets the owner and group
// of the user who saves it. Writing it in place kept them.
func TestSaveKeepsTheGroupOfTheFile(t *testing.T) {
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	_, gid := ownerOf(t, path)
	group, ok := otherGroup(t, gid)
	if !ok {
		t.Skip("the test user belongs to no group other than the one config.yaml has")
	}
	if err := os.Chown(path, -1, group); err != nil {
		t.Fatal(err)
	}

	setKey(t, path, "path.mode", "baseline")

	if _, got := ownerOf(t, path); got != group {
		t.Errorf("group = %d, want %d", got, group)
	}
}

// Some file systems, such as a Windows drive under WSL, report a chown as done
// and keep the file's owner and group. The save must still refuse.
func TestSaveRefusesWhenChownDoesNotChangeTheFile(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)
	_, gid := ownerOf(t, path)
	group, ok := otherGroup(t, gid)
	if !ok {
		t.Skip("the test user belongs to no group other than the one config.yaml has")
	}
	if err := os.Chown(path, -1, group); err != nil {
		t.Fatal(err)
	}
	chownConfigFile = func(string, int, int) error { return nil }
	t.Cleanup(func() { chownConfigFile = os.Chown })

	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Set("path.mode", "baseline"); err != nil {
		t.Fatal(err)
	}
	err = file.Save()
	if err == nil || !strings.Contains(err.Error(), "the file belongs to group") {
		t.Fatalf("Save = %v, want a refusal that names the group", err)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the file was changed: %q", got)
	}
	if _, got := ownerOf(t, path); got != group {
		t.Errorf("group = %d, want %d", got, group)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

func TestSaveKeepsTheOwnerOfTheFile(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("only root can give a file to another user")
	}
	path := writeConfigFile(t, "path:\n  mode: legacy\n")
	const owner, group = 1, 1 // daemon on Linux and macOS; any other user will do.
	if err := os.Chown(path, owner, group); err != nil {
		t.Fatal(err)
	}

	setKey(t, path, "path.mode", "baseline")

	if uid, gid := ownerOf(t, path); uid != owner || gid != group {
		t.Errorf("owner = %d:%d, want %d:%d", uid, gid, owner, group)
	}
}

// checkOwnership decides whether a save may replace the config. These cases
// need a file owned by another account or a group the user is not in, so they
// use made-up IDs instead of real files.
func TestCheckOwnershipRefusesAnotherOwnerOrGroup(t *testing.T) {
	config := ownership{uid: 4242, gid: 4343}
	if err := checkOwnership(config, config); err != nil {
		t.Errorf("same owner and group: %v", err)
	}
	for _, tc := range []struct {
		name        string
		config, got ownership
		want        string
	}{
		{"another owner", config, ownership{uid: 1000, gid: 4343}, "the file is owned by uid 4242, and this user cannot give the new file to another owner: run vfox as uid 4242 or as root"},
		{"another group", config, ownership{uid: 4242, gid: 1000}, "the file belongs to group gid 4343, and this user cannot give the new file that group: run vfox as a member of gid 4343 or as root"},
		{"another owner and group", config, ownership{uid: 1000, gid: 1000}, "the file is owned by uid 4242"},
		{"owned by root", ownership{uid: 0, gid: 4343}, ownership{uid: 1000, gid: 4343}, "this user cannot give the new file to another owner: run vfox as root"},
	} {
		err := checkOwnership(tc.config, tc.got)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want it to say %q", tc.name, err, tc.want)
		}
	}
}

// ownerOf returns the user and group IDs of the file at path.
func ownerOf(t *testing.T, path string) (uid, gid int) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	return int(stat.Uid), int(stat.Gid)
}

// otherGroup returns a group other than gid that the test user can give a
// file to: one they belong to, or any group for root.
func otherGroup(t *testing.T, gid int) (int, bool) {
	t.Helper()
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		groups = append(groups, 1)
	}
	for _, group := range groups {
		if group != gid {
			return group, true
		}
	}
	return 0, false
}
