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
	"math/rand/v2"
	"slices"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/version-fox/vfox/internal/shared/logger"
)

// LockFileName is the file `vfox lock` writes next to .vfox.toml.
const LockFileName = "vfox.lock"

// lockFileVersion is the format of the lock file, its first key. A change that
// an older vfox would misread needs a new number, which that vfox refuses.
const lockFileVersion = 1

// maxLockFileSize is the largest lock file that is read or written. An entry
// with one download takes about 300 bytes.
const maxLockFileSize = 256 << 10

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
	Platforms []LockedPlatform `toml:"platform"`
}

// LockedPlatform holds the sources of the version on one platform. It has none
// when vfox does not know what the version was installed from.
type LockedPlatform struct {
	OS      string         `toml:"os"`               // as GOOS
	Arch    string         `toml:"arch"`             // as GOARCH
	Plugin  string         `toml:"plugin,omitempty"` // "<name>@<version>", what gave the sources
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
// written, and one that cannot be read is an error and stays as it is. Calls for
// the same file take turns, so none of them loses what another one added.
// Something else can still write the file meanwhile, such as an editor or a
// `git pull`, and then update is called again.
func UpdateLockFile(file string, update func(old *LockFile) []LockedSDK) error {
	unlock, err := waitForLockFile(file)
	if err != nil {
		return err
	}
	defer unlock()
	for {
		before, err := readLockFile(file)
		if err != nil {
			return fmt.Errorf("cannot read %s: %w", file, err)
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
		if len(data) > maxLockFileSize {
			return fmt.Errorf("failed to write %s: it would be larger than %d bytes", file, maxLockFileSize)
		}
		err = writeFileAtomicIf(file, data, false, func() error {
			now, err := readLockFile(file)
			if err == nil && !bytes.Equal(now, before) {
				err = errLockFileChanged
			}
			return err
		})
		if errors.Is(err, errLockFileChanged) {
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to write %s: %w", file, err)
		}
		return nil
	}
}

var (
	errLockFileChanged = errors.New("the file changed")
	errLockFileHeld    = errors.New("another process holds the file")
)

// lockFileWait bounds how long a call waits for its turn. A turn is one small
// write, so only a process that hangs makes a call wait this long. Tests shorten it.
var lockFileWait = 30 * time.Second

// waitForLockFile waits until no other call works on file, and keeps the others
// waiting until unlock is called or the process ends.
//
// Some file systems have no locks, NFS among them for a directory, and some
// directories cannot be opened. The call goes on without a turn there. The
// comparison right before the file is replaced then remains, as for editors.
func waitForLockFile(file string) (unlock func(), err error) {
	// Projects that link to the same file wait for each other.
	target, _, err := resolveSaveTarget(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", file, err)
	}
	deadline := time.Now().Add(lockFileWait)
	for {
		unlock, err := tryLockFile(target)
		if err == nil {
			return unlock, nil
		}
		if !errors.Is(err, errLockFileHeld) {
			logger.Debugf("Going on without a lock for %s: %v\n", file, err)
			return func() {}, nil
		}
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf("another vfox has been working on %s for %s: try again when it is done", file, lockFileWait)
		}
		time.Sleep(5*time.Millisecond + rand.N(10*time.Millisecond))
	}
}

// readLockFile returns nil when there is no file.
func readLockFile(file string) ([]byte, error) {
	data, err := readRegularFile(file, maxLockFileSize)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

// parseLockFile refuses a file that it does not understand rather than skip
// parts of it, because what it skips would be lost when the file is written.
func parseLockFile(data []byte) (*LockFile, error) {
	// The file comes with the project, as .vfox.toml does.
	if len(data) > maxLockFileSize {
		return nil, fmt.Errorf("it is larger than %d bytes", maxLockFileSize)
	}
	if err := checkTomlDepth(data); err != nil {
		return nil, err
	}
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
	meta, err := toml.Decode(string(data), lock)
	if err != nil {
		return nil, err
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return nil, fmt.Errorf("this vfox does not know its key %s", unknown[0])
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
