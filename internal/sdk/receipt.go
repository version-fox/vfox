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

package sdk

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/version-fox/vfox/internal/plugin"
)

const (
	receiptFilename = ".vfox-receipt.json"
	receiptSchema   = 1
)

// Origin says who owns the files of an installed version.
type Origin string

const (
	// OriginInstalled: vfox downloaded and unpacked the version and may delete it.
	OriginInstalled Origin = "installed"
	// OriginLinked: the version lives elsewhere and belongs to someone else.
	// vfox only keeps a link to it and never modifies or deletes the target.
	OriginLinked Origin = "linked"
)

// ReceiptPlugin identifies the plugin that handled the installation.
type ReceiptPlugin struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// ReceiptSource is a package the installation was made from.
type ReceiptSource struct {
	Name     string `json:"name"`
	Version  string `json:"version,omitempty"`
	URL      string `json:"url,omitempty"`      // without credentials or query
	Checksum string `json:"checksum,omitempty"` // "<type>:<value>"
}

// Receipt is what vfox remembers about an installed version. It is written
// when the version is installed or linked and kept inside the version
// directory, so it disappears with it. A version installed before receipts
// existed has none; every check that needs one then stays silent.
type Receipt struct {
	Schema      int               `json:"schema"`
	SDK         string            `json:"sdk"`
	Version     string            `json:"version"`
	Requested   string            `json:"requested,omitempty"` // what the user asked for, e.g. "21" or "stable"
	Resolved    string            `json:"resolved,omitempty"`  // a copy made under another name: the version the request resolved to
	Origin      Origin            `json:"origin"`
	Target      string            `json:"target,omitempty"` // linked: the directory the version points to
	InstalledAt time.Time         `json:"installedAt"`
	Vfox        string            `json:"vfox,omitempty"`
	Plugin      ReceiptPlugin     `json:"plugin"`
	Sources     []ReceiptSource   `json:"sources,omitempty"`
	Options     map[string]string `json:"options,omitzero"` // ctx.options of the install hooks; nil if not recorded
	Facts       map[string]string `json:"facts,omitempty"`  // from the Fingerprint hook
}

// IsCopy reports whether the receipt is that of a copy made under another name:
// only a copy records the version its request resolved to. A nil receipt is not.
func (r *Receipt) IsCopy() bool {
	return r != nil && r.Resolved != "" && r.Requested != ""
}

func receiptPath(packagePath string) string {
	return filepath.Join(packagePath, receiptFilename)
}

// readReceipt returns (nil, nil) for a version that has no receipt.
func readReceipt(packagePath string) (*Receipt, error) {
	return readReceiptFile(receiptPath(packagePath))
}

func readReceiptFile(path string) (*Receipt, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var receipt Receipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &receipt, nil
}

// writeReceipt writes a complete temporary receipt before replacing the old one,
// so a reader sees either a complete receipt or no receipt, never a partial one.
func writeReceipt(packagePath string, receipt *Receipt) error {
	data, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(packagePath, ".vfox-receipt-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}
	defer cleanup()
	closeWithError := func(err error) error {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Chmod(0644); err != nil {
		return closeWithError(err)
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		return closeWithError(err)
	}
	if err := tmp.Sync(); err != nil {
		return closeWithError(err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, receiptPath(packagePath)); err != nil {
		return err
	}
	return syncReceiptDirectory(packagePath)
}

func syncReceiptDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := dir.Sync()
	closeErr := dir.Close()
	return errors.Join(syncErr, closeErr)
}

// keptReceiptPath is where a reinstall keeps the receipt of a version, beside its
// directory, until the new installation has one.
func (b *impl) keptReceiptPath(version Version) string {
	return filepath.Join(b.InstallPath, ".v-"+string(version)+".receipt")
}

func (b *impl) keepReceipt(version Version, receipt *Receipt) error {
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return writeFileReplacing(b.keptReceiptPath(version), data, 0644)
}

func checkReplaceTarget(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("cannot replace %s: it is a directory", path)
	}
	return nil
}

func writeFileReplacing(path string, data []byte, mode fs.FileMode) error {
	return writeFileReplacingWith(path, data, mode, createTempFileWithMode)
}

func writeFileReplacingWith(path string, data []byte, mode fs.FileMode, createTemp func(string, string, fs.FileMode) (*os.File, error)) error {
	if err := checkReplaceTarget(path); err != nil {
		return err
	}
	tmp, err := createTemp(filepath.Dir(path), "."+filepath.Base(path)+"-", mode)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func createTempFileWithMode(dir, prefix string, mode fs.FileMode) (*os.File, error) {
	for range 100 {
		var suffix [12]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, prefix+hex.EncodeToString(suffix[:]))
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return file, err
	}
	return nil, fmt.Errorf("create temporary file in %s: %w", dir, fs.ErrExist)
}

// dropKeptReceipt removes what keepReceipt kept, which no longer describes version
// once something else is installed or linked under the name.
func (b *impl) dropKeptReceipt(version Version) error {
	if err := os.Remove(b.keptReceiptPath(version)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove kept receipt: %w", err)
	}
	return nil
}

// keptReceiptLeft reports whether the receipt that a reinstall kept is all there is of
// version, because the reinstall failed or is only starting.
func (b *impl) keptReceiptLeft(version Version) bool {
	_, err := os.Lstat(b.keptReceiptPath(version))
	return err == nil && !b.HasVersion(version)
}

// deleteKeptReceipt deletes what keptReceiptLeft reports. An installation holds the lock
// of its version as long as it can need the receipt.
func (b *impl) deleteKeptReceipt(version Version) error {
	lock, err := acquireInstallLock(b.versionLockPath(version), exclusiveLock, b.envContext.PathMeta.Shared.DirAuth())
	if err != nil {
		return fmt.Errorf("cannot delete the receipt kept of %s: %w", b.Label(version), err)
	}
	return errors.Join(b.deleteKeptReceiptLocked(version), lock.Close())
}

// deleteKeptReceiptLocked is deleteKeptReceipt for a caller that holds the lock.
func (b *impl) deleteKeptReceiptLocked(version Version) error {
	if !b.keptReceiptLeft(version) {
		return nil
	}
	if err := b.dropKeptReceipt(version); err != nil {
		return filesLeftError(b.Label(version), b.keptReceiptPath(version), err)
	}
	return nil
}

// recordedReceipt returns the receipt of version, or else the one that a reinstall
// which did not finish kept. It is nil when there is neither.
func (b *impl) recordedReceipt(version Version) (*Receipt, error) {
	if receipt, err := readReceipt(b.packagePath(version)); err == nil && receipt != nil {
		return receipt, nil
	}
	return readReceiptFile(b.keptReceiptPath(version))
}

// sanitizeSourceURL drops what must not be stored: credentials, tokens in the
// query, and the fragment vfox uses as a file name hint. Local paths and
// anything that does not parse as a URL with a host are kept as they are.
func sanitizeSourceURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func receiptSource(item *plugin.PreInstallPackageItem) ReceiptSource {
	source := ReceiptSource{Name: item.Name, Version: item.Version, URL: sanitizeSourceURL(item.Path)}
	if checksum := item.Checksum(); checksum != nil && checksum.Value != "" {
		source.Checksum = checksum.Type + ":" + checksum.Value
	}
	return source
}
