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
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// ownership is the owner and group of a file.
type ownership struct {
	uid, gid int
}

func ownershipOf(info fs.FileInfo) (ownership, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return ownership{}, false
	}
	return ownership{uid: int(stat.Uid), gid: int(stat.Gid)}, true
}

// linkCount returns the number of names (hard links) the file has.
func linkCount(_ string, info fs.FileInfo) (uint64, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 1, nil
	}
	return uint64(stat.Nlink), nil
}

// keepOwner gives the temporary file the owner and group of the config it
// replaces, which writing the config in place kept, and refuses when the
// system does not allow it: only root can give a file to another user, and a
// user can give a file only to a group they belong to.
func keepOwner(tmpName, _ string, info fs.FileInfo) error {
	want, ok := ownershipOf(info)
	if !ok {
		return nil
	}
	tmpInfo, err := os.Stat(tmpName)
	if err != nil {
		return err
	}
	got, _ := ownershipOf(tmpInfo)
	if got == want {
		return nil
	}
	if chownConfigFile(tmpName, want.uid, want.gid) == nil {
		// A chown that succeeds does not prove the change: some file systems,
		// such as a Windows drive under WSL, accept it and keep the owner and
		// group the file had. Read them back.
		if tmpInfo, err = os.Stat(tmpName); err != nil {
			return err
		}
		got, _ = ownershipOf(tmpInfo)
	}
	// After a refused chown, got is still what the file was created with, as
	// chown sets both or neither. checkOwnership says which cannot be kept.
	return checkOwnership(want, got)
}

// chownConfigFile gives the temporary file the config's owner and group.
// Tests replace it to make a chown succeed without changing the file.
var chownConfigFile = os.Chown

// checkOwnership refuses a new file whose owner or group is not the config's,
// and says how to save the config while keeping them.
func checkOwnership(want, got ownership) error {
	if got.uid != want.uid {
		owner := userName(want.uid)
		if want.uid == 0 {
			return fmt.Errorf("the file is owned by %s, and this user cannot give the new file to another owner: run vfox as root", owner)
		}
		return fmt.Errorf("the file is owned by %s, and this user cannot give the new file to another owner: run vfox as %s or as root", owner, owner)
	}
	if got.gid != want.gid {
		group := groupName(want.gid)
		return fmt.Errorf("the file belongs to group %s, and this user cannot give the new file that group: run vfox as a member of %s or as root", group, group)
	}
	return nil
}

func userName(uid int) string {
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		return fmt.Sprintf("%s (uid %d)", u.Username, uid)
	}
	return fmt.Sprintf("uid %d", uid)
}

func groupName(gid int) string {
	if g, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil {
		return fmt.Sprintf("%s (gid %d)", g.Name, gid)
	}
	return fmt.Sprintf("gid %d", gid)
}
