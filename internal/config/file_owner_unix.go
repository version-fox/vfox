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
	"io/fs"
	"os"
	"syscall"
)

// copyOwner gives the temporary file the owner and group of the config it
// replaces, which writing the config in place kept. Only root can give a file
// to another user, and a user can give a file only to a group they belong to,
// so this is best effort: when the owner is refused, the group is tried alone,
// and when that is refused too, the file keeps the owner and group of the user
// who saves it.
func copyOwner(name string, info fs.FileInfo) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	if os.Chown(name, int(stat.Uid), int(stat.Gid)) == nil {
		return
	}
	_ = os.Chown(name, -1, int(stat.Gid)) // Best effort, as described above.
}
