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
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/version-fox/vfox/internal/shared/filelock"
)

// AcquireInstallLock takes a non-blocking exclusive lock on path.
// Closing the returned file releases the lock.
func AcquireInstallLock(path string, dirMode os.FileMode) (*os.File, error) {
	return acquireInstallLock(path, exclusiveLock, dirMode)
}

// AcquireInstallLockShared takes a non-blocking shared lock on path, which
// another shared holder can take at the same time and only an exclusive one
// keeps out. Closing the returned file releases it.
func AcquireInstallLockShared(path string, dirMode os.FileMode) (*os.File, error) {
	return acquireInstallLock(path, sharedLock, dirMode)
}

// IsInstallLockHeld reports whether an error from AcquireInstallLock means
// another descriptor or handle currently holds the lock.
func IsInstallLockHeld(err error) bool {
	return filelock.IsHeld(err)
}

const (
	// exclusiveLock keeps every other holder out: the lock of a version, of
	// an SDK directory, and of the installation root while it is migrated.
	exclusiveLock = filelock.Exclusive
	// sharedLock keeps out only an exclusive holder. The installation and the
	// uninstallation take the lock of the installation root shared, so they
	// exclude a migration of the root and not each other.
	sharedLock = filelock.Shared
)

// How long non-blocking lock acquisition retries when TryLock reports a lock is
// held, and how often it polls meanwhile. This lets an exclusive claim wait out
// a transient shared probe (such as installationRunning or checkInstallRoot)
// without failing spuriously, while a genuine concurrent install, uninstall,
// link, or migration still fails promptly. Variables so tests can inspect or
// adjust them.
var (
	installLockContentionWait = 100 * time.Millisecond
	installLockContentionPoll = time.Millisecond
)

// tryLockInstallFile tries to lock file in mode without waiting for a real
// concurrent operation, retrying briefly on filelock.IsHeld so a transient
// shared probe cannot cause a spurious failure. Any other error is returned at
// once.
func tryLockInstallFile(file *os.File, mode filelock.Mode) error {
	err := filelock.TryLock(file, mode)
	if err == nil || !filelock.IsHeld(err) || installLockContentionWait <= 0 {
		return err
	}
	deadline := time.Now().Add(installLockContentionWait)
	for attempts := 0; ; attempts++ {
		if attempts < 2 {
			runtime.Gosched()
		} else {
			time.Sleep(installLockContentionPoll)
		}
		err = filelock.TryLock(file, mode)
		if err == nil || !filelock.IsHeld(err) {
			return err
		}
		if !time.Now().Before(deadline) {
			return err
		}
	}
}

// acquireInstallLock serializes attempts across SDK instances and processes.
// The file is kept after Close: unlinking it could let another process lock a
// different inode. Closing the descriptor (including process exit) releases it.
func acquireInstallLock(path string, mode filelock.Mode, dirMode os.FileMode) (*os.File, error) {
	file, err := openInstallLock(path, dirMode)
	if err != nil {
		return nil, err
	}
	if err := tryLockInstallFile(file, mode); err != nil {
		_ = file.Close() // No lock was acquired; preserve the locking error.
		return nil, fmt.Errorf("installation is in progress or cannot be locked: %w", err)
	}
	return file, nil
}

func openInstallLock(path string, dirMode os.FileMode) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return nil, fmt.Errorf("create installation root: %w", err)
	}
	file, err := filelock.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open installation lock: %w", err)
	}
	return file, nil
}

// openExistingInstallLock opens an existing lock file without creating it.
func openExistingInstallLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if filelock.IsReadOnlyOpenError(err) {
		if readOnly, openErr := os.Open(path); openErr == nil {
			return readOnly, nil
		}
	}
	return file, err
}

// errInstallLockStillHeld is returned by waitForInstallLock when the lock is still
// held by another installation after installLockWait.
var errInstallLockStillHeld = errors.New("another installation still holds the lock")

// How long waitForInstallLock waits for another installation, and how often it
// tries the lock meanwhile. Variables so that tests can shorten them.
var (
	installLockWait = 10 * time.Minute
	installLockPoll = 100 * time.Millisecond
)

// waitForInstallLock is acquireInstallLock for a lock that another installation
// holds while it runs: it waits up to installLockWait for that installation, and
// calls waiting once when it starts to wait. Only a lock held by someone else is
// waited for; any other error is returned at once.
func waitForInstallLock(path string, dirMode os.FileMode, waiting func()) (*os.File, error) {
	file, err := openInstallLock(path, dirMode)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(installLockWait)
	for {
		err := filelock.TryLock(file, exclusiveLock)
		if err == nil {
			return file, nil
		}
		if !filelock.IsHeld(err) {
			_ = file.Close() // No lock was acquired; preserve the locking error.
			return nil, fmt.Errorf("lock installation: %w", err)
		}
		if time.Now().After(deadline) {
			_ = file.Close()
			return nil, errInstallLockStillHeld
		}
		if waiting != nil {
			waiting()
			waiting = nil
		}
		time.Sleep(installLockPoll)
	}
}

// sdkInstallLockName is the lock in an SDK's installation root that lets one
// installation of the SDK run at a time. Like the lock of each version, it stays
// in place after the installation.
const sdkInstallLockName = ".install.lock"

// SdkRootLockName is the lock file in the installation root itself (what
// storage.sdkPath says, the directory the SDK directories live in) that an
// installation, an uninstallation and a migration of that root all take. An
// installation holds it only while it claims its version, and an uninstallation
// only while it removes one, and both hold it shared, so they keep each other
// out of nothing: only a migration, which holds it exclusively for its whole
// move and the config commit, refuses them, instead of letting them write
// under a root that is moving.
const SdkRootLockName = ".root.lock"

// SdkRootMigratedName is the marker file a migration leaves in the
// installation root it moved away from. It holds the path of the root that
// replaced it, so an installation, an uninstallation or a link that still
// resolves the old root (one whose process read the config before the
// migration) can refuse naming where the SDKs went, instead of writing under
// the old root.
const SdkRootMigratedName = ".vfox-migrated"

// SdkRootMigratingToName is the marker file a migration writes in the source
// root before moving the first entry and removes when it commits or cleanly
// rolls back. If a migration is killed mid-way, this marker stays behind so
// write operations into the old root refuse and tell the user to resume.
const SdkRootMigratingToName = ".vfox-migrating-to"

// MigratingToSdkRoot returns the destination recorded in installRoot's
// .vfox-migrating-to marker, or "" when no such marker exists.
func MigratingToSdkRoot(installRoot string) (string, error) {
	path := filepath.Join(filepath.Clean(installRoot), SdkRootMigratingToName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("cannot read %s: %w", path, err)
	}
	var marker struct {
		Dest string `json:"dest"`
	}
	if err := json.Unmarshal(data, &marker); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	dest := strings.TrimSpace(marker.Dest)
	if dest == "" {
		return "", fmt.Errorf("read %s: missing destination", path)
	}
	return dest, nil
}

// MigratedSdkRoot returns the installation root that the markers of the
// migrations of installRoot lead to, or "" when installRoot carries no
// marker. A root can be moved more than once (A to B, B to C), so the marker
// a migration leaves in the root it moved away from names the next root, not
// the last one: the chain of markers is followed until a root with no marker
// of its own, the final root the SDKs are in. A migration writes each marker
// while it holds the root lock exclusively, so a caller holding that lock,
// even shared, reads one that is complete. A chain that loops back on itself,
// which no migration writes, is refused rather than followed forever.
func MigratedSdkRoot(installRoot string) (string, error) {
	root := filepath.Clean(installRoot)
	first := root
	seen := map[string]bool{root: true}
	for {
		marker := filepath.Join(root, SdkRootMigratedName)
		data, err := os.ReadFile(marker)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				if root == first {
					// The root itself carries no marker: no migration moved it.
					return "", nil
				}
				// The chain ends at the first root that was not moved on.
				return root, nil
			}
			return "", fmt.Errorf("cannot read %s: %w", marker, err)
		}
		named := strings.TrimSpace(string(data))
		if named == "" {
			return "", fmt.Errorf("%s names no root", marker)
		}
		next := filepath.Clean(named)
		if seen[next] {
			return "", fmt.Errorf("the %s markers form a loop at %s", SdkRootMigratedName, next)
		}
		seen[next] = true
		root = next
	}
}

// postInstallLocksEnv lists the version locks of the installations whose
// PostInstall is running, in this process and in the vfox that started it, as a
// JSON array. An install that would wait for one of them runs inside that
// PostInstall, and the wait could only end when it times out. The list is JSON
// rather than a path list because a lock path can contain the path list separator,
// a ':' in VFOX_HOME on Unix or a ';' on Windows. Each path is stored as bytes,
// which encoding/json writes as base64, because it would replace bytes that are
// not valid UTF-8 in a string, and the path would no longer match.
const postInstallLocksEnv = "__VFOX_POST_INSTALL_LOCKS"

// versionLockPath is the lock held while version is being installed.
func (b *impl) versionLockPath(version Version) string {
	return filepath.Join(b.InstallPath, ".v-"+string(version)+".lock")
}

// versionLockName extracts the version from a ".v-<version>.lock" file name.
func versionLockName(name string) (Version, bool) {
	if !strings.HasPrefix(name, ".v-") || !strings.HasSuffix(name, ".lock") {
		return "", false
	}
	version := strings.TrimSuffix(strings.TrimPrefix(name, ".v-"), ".lock")
	if version == "" {
		return "", false
	}
	return Version(version), true
}

// tryLockVersionForUninstall takes the exclusive version lock without blocking
// so Uninstall does not remove a version that another process is installing or
// reinstalling (for example, --reinstall --locked during its download). If the
// SDK directory is read-only and no lock file exists, it returns (nil, nil) so
// Uninstall still reports the rename error as before.
func (b *impl) tryLockVersionForUninstall(version Version) (*os.File, error) {
	file, err := filelock.Open(b.versionLockPath(version))
	if err != nil {
		if filelock.IsReadOnlyOpenError(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open installation lock: %w", err)
	}
	if err := tryLockInstallFile(file, exclusiveLock); err != nil {
		_ = file.Close() // No lock was acquired; preserve the locking error.
		return nil, fmt.Errorf("installation is in progress or cannot be locked: %w", err)
	}
	return file, nil
}

// rootLockPath is the lock of the installation root itself. The root is what
// storage.sdkPath says, which the legacy cache/<sdk> layout also installs
// under, so it comes from the path metadata rather than from InstallPath.
func (b *impl) rootLockPath() string {
	return filepath.Join(b.envContext.PathMeta.Shared.Installs, SdkRootLockName)
}

// openRootLockForCheck opens an existing root lock file without creating it.
// Tests replace it to simulate EROFS/EACCES on open.
var openRootLockForCheck = os.Open

// ClaimSdkRootLock takes the shared lock of installRoot and refuses when the
// root has been moved elsewhere. Installations, uninstallations, links, and
// plugin removals share the lock, so they keep each other out of nothing; a
// migration holds it exclusively for its whole move and leaves a marker in the
// root it moved away from that names the root that replaced it. A root can be
// moved on again, so the markers form a chain, which is followed to the final
// root. Both are refused here rather than writing under the old root.
func ClaimSdkRootLock(installRoot string, dirMode os.FileMode) (*os.File, error) {
	lock, err := acquireInstallLock(filepath.Join(installRoot, SdkRootLockName), sharedLock, dirMode)
	if err != nil {
		if IsInstallLockHeld(err) {
			return nil, fmt.Errorf("the installation root is locked, a migration of it may be running: %w", err)
		}
		return nil, fmt.Errorf("cannot acquire the lock of the installation root %s: %w", installRoot, err)
	}
	if err := checkMigratedSdkRoot(installRoot); err != nil {
		_ = lock.Close() // Nothing was claimed; preserve the marker error.
		return nil, err
	}
	return lock, nil
}

func checkMigratedSdkRoot(root string) error {
	migrated, err := MigratedSdkRoot(root)
	if err != nil {
		return err
	}
	if migrated != "" {
		// The config can still name the moved root (a migration updates only
		// its own user config, not one of a shared VFOX_HOME), so a run of
		// vfox can resolve the same root again: the refusal says what the
		// config has to name rather than telling the user to run again.
		return fmt.Errorf("the installation root %s that storage.sdkPath points to was moved elsewhere by earlier `vfox migrate` runs; storage.sdkPath has to name the root at the end of the chain, %s", root, migrated)
	}
	return nil
}

func checkMigratingToSdkRoot(root string) error {
	dest, err := MigratingToSdkRoot(root)
	if err != nil {
		return err
	}
	if dest != "" {
		markerPath := filepath.Join(filepath.Clean(root), SdkRootMigratingToName)
		return fmt.Errorf("the installation root %s has an interrupted migration to %s; run `vfox migrate %s` to finish it, or if %s is gone and %s is still complete, remove %s to abandon the migration", root, dest, dest, dest, root, markerPath)
	}
	return nil
}

// claimRootLock takes the shared lock of this SDK's installation root and
// refuses when the root has been moved elsewhere.
func (b *impl) claimRootLock() (*os.File, error) {
	return ClaimSdkRootLock(b.envContext.PathMeta.Shared.Installs, b.envContext.PathMeta.Shared.DirAuth())
}

// claimRootLockForWrite is claimRootLock for operations that add or modify
// entries under the installation root (install, link). In addition to refusing
// a held lock or a completed migration, it refuses a root carrying
// .vfox-migrating-to from an interrupted migration so new entries do not land
// in the half-migrated root and block resuming. Uninstall intentionally uses
// claimRootLock so conflicting versions can still be removed.
func (b *impl) claimRootLockForWrite() (*os.File, error) {
	root := b.envContext.PathMeta.Shared.Installs
	lock, err := ClaimSdkRootLock(root, b.envContext.PathMeta.Shared.DirAuth())
	if err != nil {
		return nil, err
	}
	if err := checkMigratingToSdkRoot(root); err != nil {
		_ = lock.Close() // Nothing was claimed; preserve the marker error.
		return nil, err
	}
	return lock, nil
}

// claimExistingRootLock takes the shared lock of installRoot when its lock
// file already exists, without creating it, and refuses when the lock is held
// exclusively, the root has been moved elsewhere, or an interrupted migration
// left .vfox-migrating-to behind. A missing lock file or a read-only/unwritable
// open error (EROFS/EACCES) returns (nil, nil) after checking for migration
// markers.
func (b *impl) claimExistingRootLock() (*os.File, error) {
	root := b.envContext.PathMeta.Shared.Installs
	file, err := openRootLockForCheck(b.rootLockPath())
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !filelock.IsReadOnlyOpenError(err) {
			return nil, fmt.Errorf("open installation root lock: %w", err)
		}
		if err := checkMigratedSdkRoot(root); err != nil {
			return nil, err
		}
		if err := checkMigratingToSdkRoot(root); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if lockErr := filelock.TryLock(file, sharedLock); lockErr != nil {
		_ = file.Close() // No lock was acquired; preserve the locking error.
		if IsInstallLockHeld(lockErr) {
			return nil, fmt.Errorf("the installation root is locked, a migration of it may be running: %w", lockErr)
		}
		return nil, fmt.Errorf("cannot acquire the lock of the installation root %s: %w", root, lockErr)
	}
	if migratedErr := checkMigratedSdkRoot(root); migratedErr != nil {
		_ = file.Close() // Nothing was claimed; preserve the marker error.
		return nil, migratedErr
	}
	if migratingErr := checkMigratingToSdkRoot(root); migratingErr != nil {
		_ = file.Close() // Nothing was claimed; preserve the marker error.
		return nil, migratingErr
	}
	return file, nil
}

// checkInstallRoot refuses when a migration is holding the root lock or has
// moved the installation root elsewhere. The root is checked before PreInstall
// runs without creating .root.lock, treating a missing lock file or a
// read-only/unwritable open error (EROFS/EACCES) as not held; only a held lock
// reports a possible migration. The claim in the install loop checks it again
// under the root lock before the directory of the SDK is created.
func (b *impl) checkInstallRoot() error {
	file, err := b.claimExistingRootLock()
	if err != nil || file == nil {
		return err
	}
	return file.Close()
}

// withPostInstallLock runs postInstall with lockPath added to postInstallLocksEnv,
// so the commands it starts inherit it, and restores the variable afterwards.
func withPostInstallLock(lockPath string, postInstall func() error) error {
	old, had := os.LookupEnv(postInstallLocksEnv)
	var paths [][]byte
	for _, path := range append(postInstallLocks(), lockPath) {
		paths = append(paths, []byte(path))
	}
	// A list of byte slices always encodes.
	value, _ := json.Marshal(paths)
	if err := os.Setenv(postInstallLocksEnv, string(value)); err != nil {
		return fmt.Errorf("set %s: %w", postInstallLocksEnv, err)
	}
	defer func() {
		if had {
			_ = os.Setenv(postInstallLocksEnv, old)
		} else {
			_ = os.Unsetenv(postInstallLocksEnv)
		}
	}()
	return postInstall()
}

// postInstallLocks returns the locks listed in postInstallLocksEnv. A value that is
// not a JSON array of base64 strings was not set by vfox and lists none.
func postInstallLocks() []string {
	var paths [][]byte
	if err := json.Unmarshal([]byte(os.Getenv(postInstallLocksEnv)), &paths); err != nil {
		return nil
	}
	var locks []string
	for _, path := range paths {
		locks = append(locks, string(path))
	}
	return locks
}

// inPostInstallOf reports whether lockPath belongs to an installation whose
// PostInstall is running this one.
func inPostInstallOf(lockPath string) bool {
	for _, path := range postInstallLocks() {
		if filepath.Clean(path) == lockPath {
			return true
		}
	}
	return false
}
