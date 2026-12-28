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
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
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
	Name     string `toml:"name" json:"name"`
	URL      string `toml:"url,omitempty" json:"url,omitempty"`           // absent for a local path
	Checksum string `toml:"checksum,omitempty" json:"checksum,omitempty"` // "<type>:<value>", absent when the plugin gave none
}

// SDK returns the entry of a tool.
func (l *LockFile) SDK(name string) (LockedSDK, bool) {
	i := slices.IndexFunc(l.SDKs, func(s LockedSDK) bool { return s.Name == name })
	if i < 0 {
		return LockedSDK{}, false
	}
	return l.SDKs[i], true
}

// Platform returns the entry of a platform.
func (s LockedSDK) Platform(os, arch string) (LockedPlatform, bool) {
	i := slices.IndexFunc(s.Platforms, func(p LockedPlatform) bool { return p.OS == os && p.Arch == arch })
	if i < 0 {
		return LockedPlatform{}, false
	}
	return s.Platforms[i], true
}

// ReadLockFile returns the entries of file, which are none when there is no file.
// It creates nothing next to file, so it does not wait for its turn: a call that
// replaces file meanwhile does it in one step, and util.OpenReplacedFile gets
// along with that on Windows.
func ReadLockFile(file string) (*LockFile, error) {
	_, lock, err := loadLockFile(file)
	return lock, err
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
		before, old, err := loadLockFile(file)
		if err != nil {
			return err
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

var errLockFileChanged = errors.New("the file changed")

// lockFileWait bounds how long a call waits for its turn. A turn is one small
// write, so only a run that hangs or was killed makes a call wait this long.
// Tests shorten it.
var lockFileWait = 30 * time.Second

// lockFileDeniedWait bounds how long a call takes a refusal to create the held
// file for the turn of another one. Windows refuses it while the last one is
// being deleted, with the same error as in a directory that allows no new file.
var lockFileDeniedWait = func() time.Duration {
	if runtime.GOOS == "windows" {
		return time.Second
	}
	return 0
}()

// waitForLockFile waits until no other call works on file, and keeps the others
// waiting until unlock is called.
//
// A call has its turn while a file that it created is next to file. That works
// the same for every build of vfox: Windows, WSL and containers can share the
// directory, and do not see the locks of each other. Nothing but vfox takes that
// file for a lock. It stays when vfox is killed during its turn, and no other
// call can know that, so the error names it.
//
// A directory that allows no new file, such as a read-only checkout, needs no
// turn: file cannot be replaced there either.
func waitForLockFile(file string) (unlock func(), err error) {
	// Projects that link to the same file wait for each other.
	target, _, err := resolveSaveTarget(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", file, err)
	}
	held := filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".held")
	start := time.Now()
	for {
		created, err := os.OpenFile(held, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
		if err == nil {
			_ = created.Close() // Nothing was written to it.
			return func() { removeHeldFile(held) }, nil
		}
		waited := time.Since(start)
		if !errors.Is(err, fs.ErrExist) && (!errors.Is(err, fs.ErrPermission) || waited >= lockFileDeniedWait) {
			logger.Debugf("Going on without %s: %v\n", held, err)
			return func() {}, nil
		}
		if waited >= lockFileWait {
			return nil, fmt.Errorf("another vfox has been working on %s for %s, or was killed while it did: if none is running, delete %s", file, lockFileWait, held)
		}
		time.Sleep(5*time.Millisecond + rand.N(10*time.Millisecond))
	}
}

// removeHeldFile tries again for a while, because Windows does not delete a file
// that a virus scanner or an indexer has just opened.
func removeHeldFile(held string) {
	for range 100 {
		err := os.Remove(held)
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return
		}
		logger.Debugf("Failed to remove %s: %v\n", held, err)
		time.Sleep(10 * time.Millisecond)
	}
}

// loadLockFile returns the bytes of file, nil when there is none, and its entries.
func loadLockFile(file string) ([]byte, *LockFile, error) {
	data, err := readLockFile(file)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot read %s: %w", file, err)
	}
	if data == nil {
		return nil, &LockFile{}, nil
	}
	lock, err := parseLockFile(data)
	if err != nil {
		// The TOML decoder quotes keys, but leaves U+0080 to U+009F in them.
		return nil, nil, fmt.Errorf("cannot read %s: %s", file, util.WithoutControls(err.Error()))
	}
	return data, lock, nil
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
// parts of it, because what it skips would be lost when the file is written. The
// errors quote what the file says, which anyone can have written.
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
		return nil, fmt.Errorf("this vfox does not know its key %q", strings.Join(unknown[0], "."))
	}
	// Merging two branches can leave an entry twice.
	names := make(map[string]bool)
	for _, sdk := range lock.SDKs {
		if sdk.Name == "" || sdk.Version == "" {
			return nil, errors.New("an [[sdk]] has no name or no version")
		}
		if names[sdk.Name] {
			return nil, fmt.Errorf("it has %q twice", sdk.Name)
		}
		names[sdk.Name] = true
		platforms := make(map[string]bool)
		for _, p := range sdk.Platforms {
			if p.OS == "" || p.Arch == "" {
				return nil, fmt.Errorf("an [[sdk.platform]] of %q has no os or no arch", sdk.Name)
			}
			platform := p.OS + "/" + p.Arch
			if platforms[platform] {
				return nil, fmt.Errorf("it has %q twice for %q", platform, sdk.Name)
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
