// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pathmeta

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/BurntSushi/toml"
)

// LockFileName is the file `vfox lock` writes next to .vfox.toml.
const LockFileName = "vfox.lock"

// lockFileVersion is the format of the lock file, its first key. A change that
// an older vfox would misread needs a new number, which that vfox refuses.
const lockFileVersion = 1

const lockFileHeader = "# Written by `vfox lock`. Commit it next to .vfox.toml, and do not edit it by hand.\n"

// LockFile is what a project recorded about the versions its .vfox.toml names:
// for each platform that ran `vfox lock`, what they were installed from there.
type LockFile struct {
	Version int         `toml:"version"`
	SDKs    []LockedSDK `toml:"sdk"`
}

// LockedSDK is a tool of .vfox.toml with the version it named.
type LockedSDK struct {
	Name      string           `toml:"name"` // lower case
	Version   string           `toml:"version"`
	Plugin    string           `toml:"plugin,omitempty"` // "<name>@<version>", of the last platform that recorded sources
	Platforms []LockedPlatform `toml:"platform"`
}

// LockedPlatform holds the sources of the version on one platform. It has none
// when vfox does not know what the version was installed from.
type LockedPlatform struct {
	OS      string         `toml:"os"`   // as GOOS
	Arch    string         `toml:"arch"` // as GOARCH
	Sources []LockedSource `toml:"source"`
}

// LockedSource is a package the version was installed from: first that of the
// main runtime, then those of the additions, in the order the plugin gave them.
type LockedSource struct {
	Name     string `toml:"name"`
	URL      string `toml:"url,omitempty"`      // absent for a local path
	Checksum string `toml:"checksum,omitempty"` // "<type>:<value>", absent when the plugin gave none
}

// SDK returns the entry of a tool.
func (l *LockFile) SDK(name string) (LockedSDK, bool) {
	i := slices.IndexFunc(l.SDKs, func(s LockedSDK) bool { return s.Name == name })
	if i < 0 {
		return LockedSDK{}, false
	}
	return l.SDKs[i], true
}

// UpdateLockFile writes the entries that update makes of the ones in file, which
// are empty when there is no file. A file that already holds them is not
// written, and one that cannot be read is an error and stays as it is. update is
// called again when somebody else wrote the file meanwhile, such as a container
// of another platform that shares the directory.
func UpdateLockFile(file string, update func(old *LockFile) []LockedSDK) error {
	for {
		before, err := readLockFile(file)
		if err != nil {
			return err
		}
		old := &LockFile{}
		if before != nil {
			if old, err = parseLockFile(before); err != nil {
				return fmt.Errorf("cannot read %s: %w", file, err)
			}
		}
		data, err := formatLockFile(update(old))
		if err != nil {
			return err
		}
		if bytes.Equal(data, before) {
			return nil
		}
		if now, err := readLockFile(file); err != nil {
			return err
		} else if !bytes.Equal(now, before) {
			continue
		}
		if err := writeFileAtomic(file, data, false); err != nil {
			// Windows does not replace a file that another process has open, such as
			// a third `vfox lock` that reads what a second one wrote just now.
			if now, readErr := readLockFile(file); readErr == nil && !bytes.Equal(now, before) {
				continue
			}
			return fmt.Errorf("failed to write %s: %w", file, err)
		}
		return nil
	}
}

// readLockFile returns nil when there is no file.
func readLockFile(file string) ([]byte, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// parseLockFile refuses a file that it does not understand rather than skip
// parts of it, because what it skips would be lost when the file is written.
func parseLockFile(data []byte) (*LockFile, error) {
	// The version is read on its own first: the rest of a newer file may not
	// fit the types here.
	var header struct {
		Version int `toml:"version"`
	}
	if _, err := toml.Decode(string(data), &header); err != nil {
		return nil, err
	}
	switch {
	case header.Version > lockFileVersion:
		return nil, fmt.Errorf("its version is %d, and this vfox knows version %d only: upgrade vfox", header.Version, lockFileVersion)
	case header.Version != lockFileVersion:
		return nil, fmt.Errorf("it does not say `version = %d`, so it is not a lock file of vfox", lockFileVersion)
	}

	lock := &LockFile{}
	if _, err := toml.Decode(string(data), lock); err != nil {
		return nil, err
	}
	// Merging two branches can leave an entry twice.
	names := make(map[string]bool)
	for _, sdk := range lock.SDKs {
		if sdk.Name == "" || sdk.Version == "" {
			return nil, errors.New("an [[sdk]] has no name or no version")
		}
		if names[sdk.Name] {
			return nil, fmt.Errorf("it has %s twice", sdk.Name)
		}
		names[sdk.Name] = true
		platforms := make(map[string]bool)
		for _, p := range sdk.Platforms {
			if p.OS == "" || p.Arch == "" {
				return nil, fmt.Errorf("an [[sdk.platform]] of %s has no os or no arch", sdk.Name)
			}
			platform := p.OS + "/" + p.Arch
			if platforms[platform] {
				return nil, fmt.Errorf("it has %s twice for %s", platform, sdk.Name)
			}
			platforms[platform] = true
		}
	}
	return lock, nil
}

// formatLockFile gives the same bytes for the same entries in any order. The
// sources of a platform keep their order, which is that of the plugin.
func formatLockFile(sdks []LockedSDK) ([]byte, error) {
	lock := LockFile{Version: lockFileVersion, SDKs: slices.Clone(sdks)}
	slices.SortFunc(lock.SDKs, func(a, b LockedSDK) int { return cmp.Compare(a.Name, b.Name) })
	for i := range lock.SDKs {
		platforms := slices.Clone(lock.SDKs[i].Platforms)
		slices.SortFunc(platforms, func(a, b LockedPlatform) int {
			return cmp.Or(cmp.Compare(a.OS, b.OS), cmp.Compare(a.Arch, b.Arch))
		})
		lock.SDKs[i].Platforms = platforms
	}

	out := bytes.NewBufferString(lockFileHeader)
	encoder := toml.NewEncoder(out)
	encoder.Indent = ""
	if err := encoder.Encode(lock); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
