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
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/util"
)

// previousPath is where a reinstall puts the directory of version until the new
// installation is finished. It is outside the names of versions, so nothing lists
// or matches it.
func (b *impl) previousPath(version Version) string {
	return filepath.Join(b.InstallPath, ".v-"+string(version)+".previous")
}

func (b *impl) hasPrevious(version Version) bool {
	_, err := os.Lstat(b.previousPath(version))
	return err == nil
}

// setAside moves the directory of version to previousPath, and reports whether there
// was one. The caller holds the lock of the version, and calls it before it writes the
// installation marker: a previous directory whose version has no directory is then
// always the one to go back to (see restorePrevious).
func (b *impl) setAside(version Version) (bool, error) {
	err := os.Rename(b.packagePath(version), b.previousPath(version))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// restorePrevious ends what a reinstall of version left when it was interrupted. If the
// new installation was not finished, it is removed and the previous one is put back;
// otherwise the previous one is deleted. The caller holds the lock of the version.
//
// The marker goes before the directory is renamed back. If this is interrupted in
// between, the version has no directory and no marker, which the next call restores; the
// other way round, the restored installation would look like an incomplete one.
func (b *impl) restorePrevious(version Version) error {
	if !b.hasPrevious(version) {
		return nil
	}
	label := b.Label(version)
	_, err := os.Lstat(b.packagePath(version))
	if err == nil && !b.hasPendingInstall(version) {
		b.discardPrevious(version)
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("look at %s: %w", b.packagePath(version), err)
	}
	if err = util.RemoveTree(b.packagePath(version)); err == nil {
		err = os.Remove(b.installMarkerPath(version))
		if err == nil || os.IsNotExist(err) {
			err = os.Rename(b.previousPath(version), b.packagePath(version))
		}
	}
	if err != nil {
		return fmt.Errorf("the previous installation of %s could not be put back, it is in %s (`vfox install %s` tries again): %w", label, b.previousPath(version), label, err)
	}
	// It is in the directory again. One left behind is not read while that is there.
	if err := b.dropKeptReceipt(version); err != nil {
		pterm.Warning.Printf("%s: %v\n", label, err)
	}
	pterm.Printf("Kept the previous installation of %s.\n", label)
	return nil
}

// discardPrevious deletes the previous directory of version, whose new installation is
// finished. That one works whether or not this does, so a failure is only a warning.
// The files are moved to where an uninstall leaves the ones it cannot delete, so the
// next uninstall of the version deletes what is left of them.
func (b *impl) discardPrevious(version Version) {
	path := b.freeLeftoverPath(version)
	err := os.Rename(b.previousPath(version), path)
	if err != nil {
		path = b.previousPath(version)
	} else {
		err = deletePackage(path)
	}
	if err != nil {
		pterm.Warning.Printf("The files of the previous installation of %s could not be deleted, they are in %s: %v\n", b.Label(version), path, err)
	}
}

// recoverReinstall is restorePrevious for a caller without the lock of the version. It
// does nothing while another vfox holds that lock, because the reinstall is running then.
func (b *impl) recoverReinstall(version Version) (err error) {
	if !b.hasPrevious(version) {
		return nil
	}
	// As in an installation, the lock of the root comes first, so that this does not
	// race with a migration that moves the root.
	rootLock, err := b.claimRootLock()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rootLock.Close()) }()
	lock, err := acquireInstallLock(b.versionLockPath(version), exclusiveLock, b.envContext.PathMeta.Shared.DirAuth())
	if IsInstallLockHeld(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	return b.restorePrevious(version)
}

// RestorePreviousForMigration restores an interrupted reinstall before a migration
// snapshot or repair hook. Identity is checked under the normal install locks.
func (b *impl) RestorePreviousForMigration(version Version, expected os.FileInfo) (err error) {
	if err := CheckPathElement("version", string(version)); err != nil {
		return err
	}
	if expected == nil {
		return fmt.Errorf("missing previous installation identity")
	}
	rootLock, err := b.claimRootLockForWrite()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rootLock.Close()) }()
	lock, err := AcquireInstallLock(b.versionLockPath(version), b.envContext.PathMeta.Shared.DirAuth())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	previous, err := os.Lstat(b.previousPath(version))
	if err != nil {
		return err
	}
	if !os.SameFile(expected, previous) || !previous.IsDir() || env.IsDirSymlink(b.previousPath(version)) {
		return fmt.Errorf("previous installation changed after migration")
	}
	if _, err := os.Lstat(b.packagePath(version)); err == nil && !b.hasPendingInstall(version) {
		return fmt.Errorf("installation changed after migration")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	return b.restorePrevious(version)
}
