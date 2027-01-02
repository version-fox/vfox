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

package internal

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

// renameEntry moves one path. Tests replace it to simulate a cross-device rename.
var renameEntry = os.Rename

// removeAll deletes a tree. Tests replace it to fail cleanup after a copy.
var removeAll = os.RemoveAll

// createDirSymlink creates a directory symlink or junction. Tests replace it
// to fail while a scope link is being retargeted.
var createDirSymlink = env.CreateDirSymlink

// replacePayloadSymlink replaces a symlink inside the moved payload. Tests
// replace it to simulate a failure while rewriting payload symlinks.
var replacePayloadSymlink = replaceSymlink

// afterMigrateRootLock runs while a migration holds the lock of the
// installation root, before the root is listed. Tests replace it to claim an
// entry in the root at that point.
var afterMigrateRootLock func()

// saveConfigFile writes the updated user config. Tests replace it to simulate
// a save failure after moves and link retargeting succeed.
var saveConfigFile = (*config.File).Save

// migrateNotifyContext returns a context cancelled on SIGINT and SIGTERM so a
// migration can undo partial copies before exiting. Tests replace it to
// trigger interruption deterministically.
var migrateNotifyContext = func() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// chmodEntry sets the mode of a path. Tests replace it to inspect ordering.
var chmodEntry = os.Chmod

// linkEntry creates a hard link. Tests replace it to simulate filesystems that
// refuse hard links with EPERM or ENOTSUP.
var linkEntry = os.Link

// listXattrsEntry lists extended attribute names on path. Tests replace it to
// exercise POSIX ACLs, capabilities, and unsupported-xattr paths.
var listXattrsEntry = platformListXattrs

// getXattrEntry reads one extended attribute from path. Tests replace it.
var getXattrEntry = platformGetXattr

// setXattrEntry writes one extended attribute on path. Tests replace it.
var setXattrEntry = platformSetXattr

// readACLEntry reads the platform ACL (outside xattrs, e.g. macOS) of path.
var readACLEntry = platformReadACL

// writeACLEntry writes (or when acl is nil, removes) the platform ACL of path.
var writeACLEntry = platformWriteACL

// sameFilesystem reports whether two existing paths live on the same device.
// Tests replace it to simulate cross-filesystem pre-flight checks.
var sameFilesystem = platformSameFilesystem

// runningAsRoot reports whether the current process runs as root. Tests replace
// it to verify EPERM handling for trusted.*/security.* xattrs.
var runningAsRoot = func() bool {
	return runtime.GOOS != "windows" && os.Geteuid() == 0
}

// sdkRootMigratingName is written in the destination directory while a
// migration is in progress so a later run recognizes and clears leftovers from
// a killed migration instead of failing with "already exists".
const sdkRootMigratingName = ".vfox-migrating"

// sdkRootMigratingToName is written in the source root before the first entry
// moves so a later migration to a different destination refuses and names the
// destination to rerun with instead of stranding already-moved entries.
const sdkRootMigratingToName = sdk.SdkRootMigratingToName

const (
	posixACLAccessXattr  = "system.posix_acl_access"
	posixACLDefaultXattr = "system.posix_acl_default"
	fileCapabilityXattr  = "security.capability"
)

// preserveModeBits are the permission and special mode bits copied onto
// directories and files during cross-device migration.
const preserveModeBits = fs.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky

func copyMode(mode fs.FileMode) fs.FileMode {
	return mode & preserveModeBits
}

type migratingMarker struct {
	Source      string   `json:"source"`
	CreatedDest bool     `json:"createdDest,omitempty"`
	Renamed     []string `json:"renamed,omitempty"`
	Copied      []string `json:"copied,omitempty"`
}

type migratingToMarker struct {
	Dest         string `json:"dest"`
	ResolvedDest string `json:"resolvedDest,omitempty"`
	CreatedDest  bool   `json:"createdDest,omitempty"`
}

type xattrPair struct {
	name string
	data []byte
}

type entryTimes struct {
	atime time.Time
	mtime time.Time
}

type copyState struct {
	sourceTimes map[string]entryTimes
	hardLinks   map[fileID]string
}

func (s *copyState) timesFor(src string, info fs.FileInfo) entryTimes {
	if s != nil && s.sourceTimes != nil {
		if t, ok := s.sourceTimes[filepath.Clean(src)]; ok {
			return t
		}
	}
	return entryTimesOf(info)
}

type destRootFinalAttrs struct {
	mode      fs.FileMode
	accessACL *xattrPair
	postChmod []xattrPair
	acl       []byte
	pending   bool
}

// movedEntry records a top-level entry placed in dest and whether it was copied
// (leaving its source intact until config.yaml is saved) or renamed.
type movedEntry struct {
	name   string
	copied bool
}

// linkChange is a directory symlink retargeted during a migration, remembered
// so it can be pointed back at its old target when a later step fails.
type linkChange struct {
	path   string
	target string
}

// payloadLinkChange is an absolute symlink or junction inside the moved payload
// rewritten from the old root to the new root, remembered for rollback.
type payloadLinkChange struct {
	relPath   string
	oldTarget string
	isDirLink bool
}

// MigrateSdkPath moves every vfox-managed entry of the current install root to
// dest and records dest as storage.sdkPath in the user config. Plugins,
// config.yaml, and the sdks link directory stay where they are. A nested
// cache/<sdk> tree left by the v1.0.2–v1.0.7 layout moves when every entry in
// it looks like a vfox SDK directory. Absolute symlinks inside the moved
// payload that point into the old root, as well as global, invoking-project,
// and session directory links pointing into the old root, are retargeted to
// dest. Links in other projects are not touched. The root is locked
// exclusively from before it is listed until the config is committed, so a
// claim made in it before the lock is taken is moved too, and the old root is
// left with a marker naming dest, which an install, an uninstall or a link
// that still resolves the old root reads to refuse. On failure before the
// config is saved, rewritten links and moved entries are put back, directories
// this call created are removed, and the config is left unchanged. A committed move is followed by the
// optional PostMigrate hook of each moved installation, outside the locks.
func (m *Manager) MigrateSdkPath(dest string) error {
	var outcome *migrationOutcome
	err := m.migrateSdkPath(dest, &outcome, m.migrationFingerprints(dest))
	// migrateSdkPath has returned, including the deferred release of every
	// migration lock. Hooks can now invoke other vfox commands safely.
	if outcome != nil {
		m.postMigrate(outcome)
	}
	return err
}

func (m *Manager) migrateSdkPath(dest string, outcome **migrationOutcome, fingerprints map[string]*sdk.MigrationFingerprint) error {
	meta := m.RuntimeEnvContext.PathMeta
	source, err := absolutePath(meta.Shared.Installs)
	if err != nil {
		return err
	}
	// Not absolutePath: the user typed dest and expects the directory that the
	// system opens, also when a ".." comes after a symlink.
	target, err := env.AbsPhysical(dest)
	if err != nil {
		return fmt.Errorf("cannot migrate to %s: %w", dest, err)
	}
	dest = target
	if external, err := usesExternalVfoxHomeRoot(meta); err != nil {
		return err
	} else if external {
		return fmt.Errorf("refusing to migrate %s: VFOX_HOME (%s) is not your user home (%s) and %s does not set storage.sdkPath; "+
			"vfox migrate only updates %s, so move the install root manually and update storage.sdkPath in %s",
			source, meta.Shared.Root, meta.User.Home, meta.User.Config, meta.User.Config, meta.Shared.Config)
	}

	// The user config is checked before the root lock is taken, so a config
	// that cannot be saved refuses the migration before anything is created,
	// including the lock file of the root.
	if err := prepareUserConfig(meta.User.Config, dest); err != nil {
		return err
	}

	// Record the source root's metadata before acquiring the root lock, which
	// creates source when it does not exist yet. A newly created destination
	// root inherits this owner, group, mode, and any extended attributes.
	var sourceInfo fs.FileInfo
	if info, err := os.Stat(source); err == nil {
		sourceInfo = info
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	// The lock of the installation root is taken next, before anything is
	// listed or moved, and held for the whole move and the config commit. An
	// installation or an uninstallation takes the same lock shared to claim or
	// remove anything in the root, so one that starts after this point is
	// refused instead of writing under the old root, and a second migration of
	// the root cannot start either. The entries are listed under the lock, so
	// an SDK directory claimed in the root before the lock is taken is
	// included and moved, not left behind with its lock untaken.
	rootLock, err := sdk.AcquireInstallLock(filepath.Join(source, sdk.SdkRootLockName), 0755)
	if err != nil {
		if sdk.IsInstallLockHeld(err) {
			return fmt.Errorf("cannot migrate while the installation root %s is locked, another installation, uninstall or migration may be running: %w", source, err)
		}
		return fmt.Errorf("cannot acquire the lock of the installation root %s: %w", source, err)
	}
	// Nothing is written to the lock file; closing only releases the advisory lock.
	defer func() { _ = rootLock.Close() }()

	// Runs while the migration holds the lock of the root, before the root is
	// listed. Tests replace it to claim an entry in the root at this point.
	if afterMigrateRootLock != nil {
		afterMigrateRootLock()
	}

	// A root that a migration moved away from is not moved again: the marker
	// it left behind names the root that replaced it.
	if newRoot, err := sdk.MigratedSdkRoot(source); err != nil {
		return err
	} else if newRoot != "" {
		return fmt.Errorf("cannot migrate %s: it was moved to %s by an earlier `vfox migrate`", source, newRoot)
	}

	// Run every validation check before creating dest or modifying anything on disk.
	destExists := false
	if info, err := os.Stat(dest); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dest)
		}
		destExists = true
	} else if !os.IsNotExist(err) {
		return err
	}

	resolvedSource, _, err := resolvePath(source)
	if err != nil {
		return err
	}
	resolvedDest, destAncestor, err := resolvePath(dest)
	if err != nil {
		return err
	}
	if sameFile(resolvedSource, resolvedDest) {
		return fmt.Errorf("%s is already the install root", dest)
	}
	if pathInside(resolvedSource, resolvedDest) {
		return fmt.Errorf("%s is inside the install root %s", dest, source)
	}
	if pathInside(resolvedDest, resolvedSource) {
		return fmt.Errorf("install root %s is inside %s", source, dest)
	}
	if err := checkDestinationNotLinkDir(meta, dest, resolvedDest); err != nil {
		return err
	}

	srcMarker, hasSrcMarker, err := readMigratingToMarker(source)
	if err != nil {
		return err
	}
	if hasSrcMarker && !sameMigratingDest(srcMarker, resolvedDest) {
		markerPath := filepath.Join(source, sdkRootMigratingToName)
		return fmt.Errorf("cannot migrate %s to %s: an interrupted migration to %s left %s behind; rerun `vfox migrate %s` to resume, or if %s is gone and %s is still complete, remove %s to abandon the migration", source, dest, srcMarker.Dest, sdkRootMigratingToName, srcMarker.Dest, srcMarker.Dest, source, markerPath)
	}

	sourceTimes := map[string]entryTimes{}
	names, sdkDirs, err := managedInstallRootEntries(source, sourceTimes)
	if err != nil {
		return err
	}
	var staleCopied []string
	var prevRenamed []string
	staleCopiedSet := map[string]bool{}
	prevRenamedSet := map[string]bool{}
	var markerSource string
	destCreatedByMigration := !destExists
	if destExists {
		marker, found, err := readMigratingMarker(dest)
		if err != nil {
			return err
		}
		if found {
			if !sameResolvedPath(marker.Source, resolvedSource) {
				return fmt.Errorf("cannot migrate to %s: an interrupted migration from %s left %s behind", dest, marker.Source, sdkRootMigratingName)
			}
			markerSource = marker.Source
			destCreatedByMigration = marker.CreatedDest
			var conflicts []string
			for _, entry := range marker.Renamed {
				if !validMarkerEntry(entry) || prevRenamedSet[entry] {
					continue
				}
				if _, err := os.Lstat(filepath.Join(dest, entry)); err == nil {
					if _, srcErr := os.Lstat(filepath.Join(source, entry)); srcErr == nil {
						conflicts = append(conflicts, entry)
					} else if !errors.Is(srcErr, fs.ErrNotExist) {
						return srcErr
					} else {
						prevRenamed = append(prevRenamed, entry)
						prevRenamedSet[entry] = true
					}
				} else if !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			if len(conflicts) > 0 {
				sort.Strings(conflicts)
				return formatConflictError(dest, source, conflicts)
			}
			for _, entry := range marker.Copied {
				if !validMarkerEntry(entry) || prevRenamedSet[entry] || staleCopiedSet[entry] {
					continue
				}
				// Partial copies in dest are removed even when the source entry
				// is gone (for example, after the user removed the plugin).
				staleCopied = append(staleCopied, entry)
				staleCopiedSet[entry] = true
			}
		}
		if !destCreatedByMigration && hasSrcMarker && srcMarker.CreatedDest {
			destCreatedByMigration = true
		}
		for _, name := range names {
			if staleCopiedSet[name] {
				continue
			}
			target := filepath.Join(dest, name)
			if _, err := os.Lstat(target); err == nil {
				return fmt.Errorf("%s already exists", target)
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if err := validateMigrateDir(dest, dest); err != nil {
			return err
		}
	} else if destAncestor != "" {
		if err := validateMigrateDir(dest, destAncestor); err != nil {
			return err
		}
	}

	probeDir := dest
	if !destExists {
		probeDir = destAncestor
	}
	if err := checkDestACLSupport(source, resolvedSource, names, destCreatedByMigration && sourceInfo != nil, dest, probeDir, sourceTimes); err != nil {
		return err
	}

	locks, err := acquireMigrateInstallLocks(sdkDirs)
	if err != nil {
		return err
	}
	defer func() { closeInstallLocks(locks) }()
	// Reject a snapshot if another command replaced the source installation
	// between the unlocked fingerprint and acquiring the migration locks.
	for rel, snapshot := range fingerprints {
		if !snapshot.Matches(filepath.Join(source, rel)) {
			delete(fingerprints, rel)
		}
	}

	// Windows refuses to rename or delete a directory while any open handle
	// exists inside it, including our own lock handle. After verifying no lock
	// is held, release ours right before moving; any concurrent installer's
	// open handle will still block the directory move on Windows. The root
	// lock above stays held: it is a file in the root itself, not inside any
	// of the entries that move.
	if runtime.GOOS == "windows" {
		closeInstallLocks(locks)
		locks = nil
	}

	// Trap SIGINT and SIGTERM so an interruption before config.yaml is saved
	// runs undoMigration (deleting partial copies in dest and restoring any
	// renamed entries or links) instead of abandoning leftovers.
	ctx, stopSignals := migrateNotifyContext()
	defer stopSignals()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("migration interrupted: %w", err)
	}

	var (
		createdDirs   []string
		destFinalAttr destRootFinalAttrs
	)
	if !destExists {
		createdDirs, err = missingDirsToCreate(dest)
		if err != nil {
			return err
		}
		if parent := filepath.Dir(dest); parent != dest {
			if err := os.MkdirAll(parent, pathmeta.ReadWriteAuth); err != nil {
				removeCreatedDirs(createdDirs)
				return err
			}
		}
		destPerm := fs.FileMode(pathmeta.ReadWriteAuth)
		if sourceInfo != nil && runtime.GOOS != "windows" {
			destPerm = 0700
		}
		if err := os.Mkdir(dest, destPerm); err != nil {
			removeCreatedDirs(createdDirs)
			return err
		}
		if err := validateMigrateDir(dest, dest); err != nil {
			removeCreatedDirs(createdDirs)
			return err
		}
	}
	if destCreatedByMigration && sourceInfo != nil {
		finalAttr, err := initDestRootAttrs(source, dest, sourceInfo)
		if err != nil {
			removeCreatedDirs(createdDirs)
			return err
		}
		destFinalAttr = finalAttr
	}

	if err := removeMigratingTempFiles(source); err != nil {
		removeCreatedDirs(createdDirs)
		return err
	}
	if err := removeMigratingTempFiles(dest); err != nil {
		removeCreatedDirs(createdDirs)
		return err
	}

	if len(staleCopied) > 0 {
		sort.Strings(staleCopied)
		for _, name := range staleCopied {
			target := filepath.Join(dest, name)
			if _, err := os.Lstat(target); err == nil {
				if err := removeEntryTree(target); err != nil {
					return fmt.Errorf("remove leftover %s from interrupted migration: %w", target, err)
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}

	// Record in the old root which destination this migration targets before
	// moving any entry, so a killed run followed by `vfox migrate <other>`
	// refuses and names dest instead of stranding already-moved entries.
	if err := writeMigratingToMarker(source, migratingToMarker{
		Dest:         dest,
		ResolvedDest: resolvedDest,
		CreatedDest:  destCreatedByMigration,
	}); err != nil {
		removeCreatedDirs(createdDirs)
		return err
	}

	// Record in-progress state in dest before copying or moving anything so a
	// rerun after an uncatchable termination (such as SIGKILL) tells partial
	// copies apart from complete renamed entries.
	sort.Strings(prevRenamed)
	markerState := migratingMarker{
		Source:      resolvedSource,
		CreatedDest: destCreatedByMigration,
		Renamed:     append([]string(nil), prevRenamed...),
	}
	if err := writeMigratingMarker(dest, markerState); err != nil {
		if len(prevRenamed) == 0 && !hasSrcMarker {
			_ = os.Remove(filepath.Join(source, sdkRootMigratingToName)) // Best-effort cleanup before returning error.
		}
		removeCreatedDirs(createdDirs)
		return err
	}

	state := &copyState{
		sourceTimes: sourceTimes,
		hardLinks:   map[fileID]string{},
	}
	var moved []movedEntry
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return undoMigration(nil, nil, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, fmt.Errorf("migration interrupted: %w", err))
		}
		// Record name in Renamed before attempting renameEntry so a SIGKILL
		// right after the rename still marks dest/name as a complete rename.
		markerState.Renamed = append(markerState.Renamed, name)
		if err := writeMigratingMarker(dest, markerState); err != nil {
			return undoMigration(nil, nil, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, err)
		}
		beforeCopy := func() error {
			// Rename failed across devices so src is untouched and dst does not
			// exist yet. Record name in Copied before starting copyEntry so a
			// SIGKILL during or after copying marks dst as a removable partial copy.
			markerState.Renamed = markerState.Renamed[:len(markerState.Renamed)-1]
			markerState.Copied = append(markerState.Copied, name)
			return writeMigratingMarker(dest, markerState)
		}
		copied, err := moveEntry(ctx, filepath.Join(source, name), filepath.Join(dest, name), beforeCopy, state)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				err = fmt.Errorf("migration interrupted: %w", err)
			}
			return undoMigration(nil, nil, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, err)
		}
		moved = append(moved, movedEntry{name: name, copied: copied})
	}

	oldRoots := uniquePaths(source, resolvedSource, markerSource)
	lookupSourceTimes := func(rel string) (entryTimes, bool) {
		t, ok := sourceTimes[filepath.Clean(filepath.Join(source, rel))]
		return t, ok
	}
	var payloadChanges []payloadLinkChange
	for _, name := range prevRenamed {
		if err := ctx.Err(); err != nil {
			return undoMigration(nil, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, fmt.Errorf("migration interrupted: %w", err))
		}
		got, err := rewritePayloadLinks(ctx, dest, name, oldRoots, dest, nil)
		payloadChanges = append(payloadChanges, got...)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				err = fmt.Errorf("migration interrupted: %w", err)
			}
			return undoMigration(nil, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, err)
		}
	}
	for _, entry := range moved {
		if err := ctx.Err(); err != nil {
			return undoMigration(nil, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, fmt.Errorf("migration interrupted: %w", err))
		}
		got, err := rewritePayloadLinks(ctx, dest, entry.name, oldRoots, dest, lookupSourceTimes)
		if !entry.copied {
			payloadChanges = append(payloadChanges, got...)
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				err = fmt.Errorf("migration interrupted: %w", err)
			}
			return undoMigration(nil, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, err)
		}
	}

	if err := ctx.Err(); err != nil {
		return undoMigration(nil, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, fmt.Errorf("migration interrupted: %w", err))
	}
	changes, err := retargetInstallLinks(meta, oldRoots, dest)
	if err != nil {
		return undoMigration(changes, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, err)
	}

	if err := ctx.Err(); err != nil {
		return undoMigration(changes, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, fmt.Errorf("migration interrupted: %w", err))
	}
	// Snapshot only directories and versions this migration moved while the
	// destination still carries its in-progress marker. Restoring the scan's
	// directory access times preserves the migration's metadata guarantees.
	candidateOutcome := collectMigratedVersions(source, dest, append(append([]string(nil), names...), prevRenamed...), true)
	candidateOutcome.fingerprints = fingerprints
	if err := ctx.Err(); err != nil {
		return undoMigration(changes, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, fmt.Errorf("migration interrupted: %w", err))
	}
	if err := commitSdkPath(meta.User.Config, dest); err != nil {
		return undoMigration(changes, payloadChanges, moved, prevRenamed, destCreatedByMigration, resolvedSource, source, dest, resolvedDest, createdDirs, err)
	}
	*outcome = candidateOutcome

	// The config is committed now. Remove the in-progress markers in dest and
	// source before applying final root permissions and cleaning up the old root.
	if err := os.Remove(filepath.Join(dest, sdkRootMigratingName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		pterm.Warning.Printf("Failed to remove the migration marker of %s: %v\n", dest, err)
	}
	if err := os.Remove(filepath.Join(source, sdkRootMigratingToName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		pterm.Warning.Printf("Failed to remove the migration marker of %s: %v\n", source, err)
	}
	// The destination is the root the config names now, however many times the
	// roots have swapped places: a marker it still carries from a migration
	// that once moved it away would refuse every install into it, so it goes.
	if err := os.Remove(filepath.Join(dest, sdk.SdkRootMigratedName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		pterm.Warning.Printf("Failed to remove the stale marker of %s: %v\n", dest, err)
	}
	if destFinalAttr.pending {
		if err := finishDestRootAttrs(dest, destFinalAttr); err != nil {
			pterm.Warning.Printf("Failed to apply final permissions to %s: %v\n", dest, err)
		}
	}

	// The old root keeps a marker naming the root that replaced it, so an
	// installation, an uninstallation or a link that still resolves the old
	// root refuses instead of writing under it. The config is committed now,
	// so a root whose marker cannot be written is reported, like the registry,
	// without undoing the move. The marker is written while the root lock is
	// still held, so a reader never sees a partial path; one a failed write
	// may have left half-written goes, because it would refuse installs
	// naming a root that is not the new one.
	marker := filepath.Join(source, sdk.SdkRootMigratedName)
	if err := os.WriteFile(marker, []byte(dest+"\n"), 0666); err != nil {
		_ = os.Remove(marker)
		pterm.Warning.Printf("Failed to leave the marker that names %s in %s: %v\n", dest, source, err)
	}

	// Remove copied source SDK directories only after every SDK is copied and
	// config.yaml is saved, so an earlier interruption leaves the old root
	// complete and still storage.sdkPath.
	var removeErrs []error
	for _, entry := range moved {
		if !entry.copied {
			continue
		}
		src := filepath.Join(source, entry.name)
		dst := filepath.Join(dest, entry.name)
		if err := removeEntryTree(src); err != nil {
			// dst is a complete copy and config.yaml already points to dest.
			removeErrs = append(removeErrs, fmt.Errorf("copied %s to %s but could not remove the source: %w", src, dst, err))
		}
	}

	// The files, links, and config are the source of truth. A registry that
	// cannot be updated is reported and does not undo the move, matching apply.
	if err := env.RewriteInstallRootInRegistry(source, dest); err != nil {
		pterm.Warning.Printf("Failed to rewrite the install root in the registry: %v\n", err)
	}
	return errors.Join(removeErrs...)
}

// prepareUserConfig checks before any move runs that the user config can be
// loaded, accepts storage.sdkPath, can be opened for writing when it exists
// (matching writeFileAtomic), and lives in a writable directory.
func prepareUserConfig(configPath, dest string) error {
	file, err := config.LoadFile(configPath)
	if err != nil {
		return err
	}
	if err := file.Set("storage.sdkPath", dest); err != nil {
		return err
	}
	dir := filepath.Dir(configPath)
	if resolved, err := filepath.EvalSymlinks(configPath); err == nil {
		dir = filepath.Dir(resolved)
		// Match writeFileAtomic: a read-only config.yaml fails on Save even
		// when its directory is writable, so refuse it before any move runs.
		f, err := os.OpenFile(resolved, os.O_WRONLY, 0)
		if err != nil {
			return fmt.Errorf("cannot write user config %s: %w", configPath, err)
		}
		// Opened only to check write access; nothing was written.
		_ = f.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("cannot write user config %s: %w", configPath, err)
	}
	probe, err := os.CreateTemp(dir, ".vfox-config-check-*")
	if err != nil {
		return fmt.Errorf("cannot write user config %s: %w", configPath, err)
	}
	probeName := probe.Name()
	closeErr := probe.Close()
	// Best effort: the file only probes that the directory is writable.
	_ = os.Remove(probeName)
	if closeErr != nil {
		return fmt.Errorf("cannot write user config %s: %w", configPath, closeErr)
	}
	return nil
}

// checkDestinationNotLinkDir refuses destinations that are, are inside, or
// contain any directory vfox uses to store SDK links. ProjectSdkDir is always
// <cwd>/.vfox/sdks even when the current directory is not a vfox project, so
// the contains check applies to it only when that directory exists.
func checkDestinationNotLinkDir(meta *pathmeta.PathMeta, dest, resolvedDest string) error {
	linkDirs := []struct {
		path                 string
		label                string
		containsOnlyIfExists bool
	}{
		{meta.Working.GlobalSdkDir, "global links directory", false},
		{meta.User.Temp, "session temp directory", false},
		{meta.Working.SessionSdkDir, "session links directory", false},
		{meta.Working.ProjectSdkDir, "project links directory", true},
	}
	for _, entry := range linkDirs {
		if entry.path == "" {
			continue
		}
		abs, err := absolutePath(entry.path)
		if err != nil {
			return err
		}
		resolvedDir, _, err := resolvePath(abs)
		if err != nil {
			return err
		}
		if sameFile(resolvedDest, resolvedDir) {
			return fmt.Errorf("%s is the %s %s", dest, entry.label, entry.path)
		}
		if pathInside(resolvedDir, resolvedDest) {
			return fmt.Errorf("%s is inside the %s %s", dest, entry.label, entry.path)
		}
		if pathInside(resolvedDest, resolvedDir) {
			if entry.containsOnlyIfExists {
				exists, err := pathExists(abs)
				if err != nil {
					return err
				}
				if !exists {
					continue
				}
			}
			return fmt.Errorf("%s contains the %s %s", dest, entry.label, entry.path)
		}
	}
	return nil
}

func pathExists(path string) (bool, error) {
	if _, err := os.Lstat(path); err == nil {
		return true, nil
	} else if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else {
		// If a parent component is a non-directory (ENOTDIR), path does not exist.
		if info, perr := os.Stat(filepath.Dir(path)); perr == nil && !info.IsDir() {
			return false, nil
		}
		return false, err
	}
}

func sameResolvedPath(a, b string) bool {
	if sameFile(a, b) {
		return true
	}
	ra, _, errA := resolvePath(a)
	rb, _, errB := resolvePath(b)
	if errA == nil && errB == nil {
		return sameFile(ra, rb)
	}
	return false
}

func sameMigratingDest(marker migratingToMarker, resolvedDest string) bool {
	if sameResolvedPath(marker.Dest, resolvedDest) {
		return true
	}
	if marker.ResolvedDest != "" && sameResolvedPath(marker.ResolvedDest, resolvedDest) {
		return true
	}
	return false
}

func readMigratingMarker(dest string) (migratingMarker, bool, error) {
	path := filepath.Join(dest, sdkRootMigratingName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return migratingMarker{}, false, nil
		}
		return migratingMarker{}, false, err
	}
	var marker migratingMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return migratingMarker{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	return marker, true, nil
}

func readMigratingToMarker(source string) (migratingToMarker, bool, error) {
	path := filepath.Join(source, sdkRootMigratingToName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return migratingToMarker{}, false, nil
		}
		return migratingToMarker{}, false, err
	}
	var marker migratingToMarker
	if err := json.Unmarshal(data, &marker); err != nil {
		return migratingToMarker{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	if strings.TrimSpace(marker.Dest) == "" {
		return migratingToMarker{}, false, fmt.Errorf("read %s: missing destination", path)
	}
	return marker, true, nil
}

// checkSdkNotMovedByInterruptedMigration refuses removing an SDK whose
// installations were already moved out of installsRoot into the destination
// recorded by .vfox-migrating-to, so `vfox remove` does not claim success while
// leaving installed versions behind in that destination.
func checkSdkNotMovedByInterruptedMigration(installsRoot string, meta *sdk.Metadata) error {
	dest, err := sdk.MigratingToSdkRoot(installsRoot)
	if err != nil {
		return err
	}
	if dest == "" {
		return nil
	}
	dirName := strings.ToLower(meta.Name)
	for _, oldPath := range uniquePaths(
		meta.SdkInstalledPath,
		filepath.Join(installsRoot, dirName),
		filepath.Join(installsRoot, "cache", dirName),
	) {
		exists, err := pathExists(oldPath)
		if err != nil {
			return err
		}
		if exists {
			return nil
		}
	}
	for _, newPath := range []string{
		filepath.Join(dest, dirName),
		filepath.Join(dest, "cache", dirName),
	} {
		exists, err := pathExists(newPath)
		if err != nil {
			return err
		}
		if exists {
			return fmt.Errorf("installations for %s were already moved to %s by an interrupted migration; finish the migration with `vfox migrate %s` first", meta.Name, dest, dest)
		}
	}
	return nil
}

func validMarkerEntry(entry string) bool {
	return entry != "" && entry != "." && entry != ".." && filepath.Base(entry) == entry && !strings.ContainsAny(entry, `/\`)
}

func writeMigratingMarker(dest string, marker migratingMarker) error {
	return writeJSONMarkerAtomic(dest, sdkRootMigratingName, ".vfox-migrating-", marker)
}

func writeMigratingToMarker(source string, marker migratingToMarker) error {
	return writeJSONMarkerAtomic(source, sdkRootMigratingToName, ".vfox-migrating-to-", marker)
}

func createTempMarkerFile(dir, prefix string, perm fs.FileMode) (*os.File, error) {
	var randBuf [8]byte
	for i := 0; i < 100; i++ {
		if _, err := rand.Read(randBuf[:]); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, prefix+hex.EncodeToString(randBuf[:]))
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return f, nil
	}
	return nil, fmt.Errorf("create temporary marker in %s: could not allocate file name", dir)
}

func writeJSONMarkerAtomic(dir, targetName, tempPrefix string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// Create with 0666 less the umask (matching .vfox-migrated and .root.lock)
	// rather than os.CreateTemp's 0600, so other users sharing the root can
	// read the marker.
	tmp, err := createTempMarkerFile(dir, tempPrefix, 0666)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) } // Best-effort cleanup of temp marker.
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // Preserve write error.
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close() // Preserve sync error.
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, targetName)); err != nil {
		cleanup()
		return err
	}
	return nil
}

// isMigratingTempFile reports whether name is a temporary file left behind by
// an interrupted atomic write of .vfox-migrating or .vfox-migrating-to.
func isMigratingTempFile(name string) bool {
	if name == sdkRootMigratingName || name == sdkRootMigratingToName {
		return false
	}
	return strings.HasPrefix(name, sdkRootMigratingName+"-")
}

// removeMigratingTempFiles deletes leftover temporary marker files in dir.
func removeMigratingTempFiles(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !isMigratingTempFile(name) || !entry.Type().IsRegular() {
			continue
		}
		full := filepath.Join(dir, name)
		if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove leftover temporary migration marker %s: %w", full, err)
		}
	}
	return nil
}

// usesExternalVfoxHomeRoot reports whether VFOX_HOME points to a directory
// other than this user's own vfox home and this user's config.yaml does not
// declare storage.sdkPath. Because migrate only updates meta.User.Config,
// moving that install root would leave meta.Shared.Config out of sync.
func usesExternalVfoxHomeRoot(meta *pathmeta.PathMeta) (bool, error) {
	if meta.Shared.Root == "" {
		return false, nil
	}
	sharedAbs, err := absolutePath(meta.Shared.Root)
	if err != nil {
		return false, err
	}
	userAbs, err := absolutePath(meta.User.Home)
	if err != nil {
		return false, err
	}
	sharedResolved, _, err := resolvePath(sharedAbs)
	if err != nil {
		return false, err
	}
	userResolved, _, err := resolvePath(userAbs)
	if err != nil {
		return false, err
	}
	if sameFile(sharedResolved, userResolved) {
		return false, nil
	}
	if !util.FileExists(meta.User.Config) {
		return true, nil
	}
	c, err := config.NewConfigWithPath(meta.User.Config)
	if err != nil {
		return false, err
	}
	return c.Storage == nil || c.Storage.SdkPath == "", nil
}

func absolutePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

// resolvePath resolves symlinks in path or, when path does not exist yet, in
// its nearest existing ancestor, returning the resolved path and that ancestor.
func resolvePath(path string) (resolved string, existingAncestor string, err error) {
	cur := filepath.Clean(path)
	var tail []string
	for {
		if r, evalErr := env.EvalDirLinks(cur); evalErr == nil {
			r = filepath.Clean(r)
			if len(tail) == 0 {
				return r, r, nil
			}
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, r)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Join(parts...), r, nil
		} else if !errors.Is(evalErr, fs.ErrNotExist) {
			return "", "", evalErr
		}
		if info, lerr := os.Lstat(cur); lerr == nil {
			if info.Mode()&os.ModeSymlink != 0 || env.IsDirSymlink(cur) {
				return "", "", fmt.Errorf("%s is a broken symlink", cur)
			}
			return "", "", fmt.Errorf("%s cannot be resolved", cur)
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			return "", "", lerr
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(path), "", nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func sameFile(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if a == b {
		return true
	}
	if volumeFoldsCase(a) && strings.EqualFold(a, b) {
		return true
	}
	ai, err1 := os.Stat(a)
	bi, err2 := os.Stat(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// pathInside reports whether child is strictly inside parent. A case-insensitive
// volume, such as the default macOS disk, treats CACHE/new as inside cache;
// filepath.Rel alone does not, and MkdirAll would create the destination there.
func pathInside(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)
	if relInside(parent, child) {
		return true
	}
	if !volumeFoldsCase(parent) {
		return false
	}
	return relInside(strings.ToLower(parent), strings.ToLower(child))
}

func relInside(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || rel == "." {
		return false
	}
	return filepath.IsLocal(rel)
}

// volumeFoldsCase reports whether path's volume compares file names without
// regard to case. Windows always does. Darwin usually does; a case-sensitive
// volume does not, which a stat of a flipped name tells apart.
func volumeFoldsCase(path string) bool {
	switch runtime.GOOS {
	case "windows":
		return true
	case "darwin":
		return darwinFoldsCase(filepath.Clean(path))
	default:
		return false
	}
}

func darwinFoldsCase(path string) bool {
	for {
		base := filepath.Base(path)
		flipped := flipASCIICase(base)
		if flipped != base {
			info, err := os.Lstat(path)
			if err == nil {
				alt, errAlt := os.Lstat(filepath.Join(filepath.Dir(path), flipped))
				if errAlt == nil {
					return os.SameFile(info, alt)
				}
				if os.IsNotExist(errAlt) {
					return false
				}
			}
		}
		next := filepath.Dir(path)
		if next == path {
			return true
		}
		path = next
	}
}

func flipASCIICase(s string) string {
	b := []byte(s)
	for i, c := range b {
		switch {
		case 'a' <= c && c <= 'z':
			b[i] = c - 'a' + 'A'
			return string(b)
		case 'A' <= c && c <= 'Z':
			b[i] = c - 'A' + 'a'
			return string(b)
		}
	}
	return s
}

func formatConflictError(dest, source string, conflicts []string) error {
	versions, dirs := describeConflictEntries(source, conflicts)
	base := fmt.Sprintf("cannot migrate to %s: entries already moved by an interrupted migration exist in both %s and %s: %s",
		dest, source, dest, strings.Join(conflicts, ", "))
	if len(versions) > 0 {
		cmds := make([]string, 0, len(versions))
		for _, v := range versions {
			cmds = append(cmds, fmt.Sprintf("`vfox uninstall %s`", v))
		}
		return fmt.Errorf("%s; remove the conflicting entries in %s (for example, run %s, or remove %s) and rerun `vfox migrate %s`",
			base, source, strings.Join(cmds, ", "), strings.Join(dirs, ", "), dest)
	}
	return fmt.Errorf("%s; remove %s and rerun `vfox migrate %s`", base, strings.Join(dirs, ", "), dest)
}

func describeConflictEntries(source string, conflicts []string) (versions []string, dirs []string) {
	collectVersions := func(sdkName, sdkDir string) {
		entries, err := os.ReadDir(sdkDir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() && strings.HasPrefix(name, "v-") && len(name) > len("v-") {
				versions = append(versions, sdkName+"@"+strings.TrimPrefix(name, "v-"))
			}
		}
	}
	for _, entry := range conflicts {
		srcPath := filepath.Join(source, entry)
		dirs = append(dirs, srcPath)
		if entry == "cache" {
			if subEntries, err := os.ReadDir(srcPath); err == nil {
				for _, sub := range subEntries {
					if sub.IsDir() {
						collectVersions(sub.Name(), filepath.Join(srcPath, sub.Name()))
					}
				}
			}
			continue
		}
		collectVersions(entry, srcPath)
	}
	sort.Strings(versions)
	return versions, dirs
}

// managedInstallRootEntries lists the vfox-managed top-level entries in source
// and the SDK directories inside them (including the v1.0.2–v1.0.7 legacy
// cache/<sdk> layout). A missing root has nothing to move; the caller still
// records dest so later installs use it. If source contains any entry that does
// not look like a vfox SDK install, it returns an error listing every unknown
// entry and ignores nothing silently.
func managedInstallRootEntries(source string, sourceTimes map[string]entryTimes) (names []string, sdkDirs []string, err error) {
	entries, err := os.ReadDir(source)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	var unknown []string
	for _, entry := range entries {
		name := entry.Name()
		if name == sdk.SdkRootLockName || name == sdkRootMigratingName || name == sdkRootMigratingToName || (isMigratingTempFile(name) && entry.Type().IsRegular()) {
			// The root lock and any migration markers or temp marker files are vfox's own.
			continue
		}
		full := filepath.Join(source, name)
		managed, err := isManagedSdkDir(full, sourceTimes)
		if err != nil {
			return nil, nil, err
		}
		if managed {
			names = append(names, name)
			sdkDirs = append(sdkDirs, full)
			continue
		}
		if name == "cache" {
			nestedDirs, nestedUnknown, isLegacy, err := inspectLegacyCacheDir(full, sourceTimes)
			if err != nil {
				return nil, nil, err
			}
			if isLegacy {
				names = append(names, name)
				sdkDirs = append(sdkDirs, nestedDirs...)
				continue
			}
			if len(nestedUnknown) > 0 {
				unknown = append(unknown, nestedUnknown...)
				continue
			}
		}
		unknown = append(unknown, name)
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, nil, fmt.Errorf("refusing to migrate %s: found entries not managed by vfox: %s", source, strings.Join(unknown, ", "))
	}
	sort.Strings(names)
	sort.Strings(sdkDirs)
	return names, sdkDirs, nil
}

// isManagedSdkDir reports whether dir is a real directory that looks like a
// vfox SDK directory: it holds at least one v-* version directory, vfox install
// lock file, install/copy marker, or receipt.
func isManagedSdkDir(dir string, sourceTimes map[string]entryTimes) (bool, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || env.IsDirSymlink(dir) {
		return false, nil
	}
	recordEntryTimes(sourceTimes, dir, info)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() && strings.HasPrefix(name, "v-") && len(name) > len("v-") {
			return true, nil
		}
		if isVfoxSdkMetaFile(name) {
			return true, nil
		}
	}
	return false, nil
}

func isVfoxSdkMetaFile(name string) bool {
	if name == ".install.lock" || name == ".vfox-receipt.json" {
		return true
	}
	if !strings.HasPrefix(name, ".v-") {
		return false
	}
	for _, suffix := range []string{".lock", ".installing", ".copy", ".receipt", ".previous"} {
		if strings.HasSuffix(name, suffix) && len(name) > len(".v-")+len(suffix) {
			return true
		}
	}
	return false
}

// inspectLegacyCacheDir checks whether dir is a non-empty v1.0.2–v1.0.7
// cache/<sdk> directory whose children are all vfox-managed SDK directories.
func inspectLegacyCacheDir(dir string, sourceTimes map[string]entryTimes) (sdkDirs []string, unknown []string, ok bool, err error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || env.IsDirSymlink(dir) {
		return nil, nil, false, nil
	}
	recordEntryTimes(sourceTimes, dir, info)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, false, err
	}
	if len(entries) == 0 {
		return nil, nil, false, nil
	}
	for _, entry := range entries {
		childName := entry.Name()
		childPath := filepath.Join(dir, childName)
		managed, err := isManagedSdkDir(childPath, sourceTimes)
		if err != nil {
			return nil, nil, false, err
		}
		if managed {
			sdkDirs = append(sdkDirs, childPath)
		} else {
			unknown = append(unknown, filepath.Join("cache", childName))
		}
	}
	if len(unknown) > 0 {
		return nil, unknown, false, nil
	}
	return sdkDirs, nil, true, nil
}

// acquireMigrateInstallLocks takes a non-blocking exclusive lock on every
// existing install lock (.install.lock and .v-*.lock) in sdkDirs. If any lock
// cannot be taken, already-acquired locks are released before returning.
func acquireMigrateInstallLocks(sdkDirs []string) ([]*os.File, error) {
	var lockPaths []string
	for _, dir := range sdkDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !isInstallLockFile(name) {
				continue
			}
			full := filepath.Join(dir, name)
			info, err := os.Lstat(full)
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			lockPaths = append(lockPaths, full)
		}
	}
	sort.Strings(lockPaths)

	locks := make([]*os.File, 0, len(lockPaths))
	for _, lockPath := range lockPaths {
		file, err := sdk.AcquireInstallLock(lockPath, 0755)
		if err != nil {
			closeInstallLocks(locks)
			if sdk.IsInstallLockHeld(err) {
				return nil, fmt.Errorf("cannot migrate while an installation is in progress (%s is locked): %w", lockPath, err)
			}
			return nil, fmt.Errorf("cannot acquire install lock %s: %w", lockPath, err)
		}
		locks = append(locks, file)
	}
	return locks, nil
}

func isInstallLockFile(name string) bool {
	if name == ".install.lock" {
		return true
	}
	return strings.HasPrefix(name, ".v-") && strings.HasSuffix(name, ".lock") && len(name) > len(".v-.lock")
}

func closeInstallLocks(locks []*os.File) {
	for i := len(locks) - 1; i >= 0; i-- {
		// Nothing is written to lock files; closing only releases the advisory lock.
		_ = locks[i].Close()
	}
}

// missingDirsToCreate returns the directories os.MkdirAll(dest, ...) will
// create, deepest first, by walking up from dest to its first existing
// ancestor.
func missingDirsToCreate(dest string) ([]string, error) {
	cur := filepath.Clean(dest)
	var dirs []string
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			return dirs, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		dirs = append(dirs, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			return dirs, nil
		}
		cur = parent
	}
}

// removeCreatedDirs removes only the directories this migration created,
// deepest first, with os.Remove so any directory that already existed or still
// holds content is left untouched.
func removeCreatedDirs(dirs []string) {
	for _, dir := range dirs {
		// Best-effort cleanup: leave non-empty or already-missing directories alone.
		_ = os.Remove(dir)
	}
}

func undoMigration(changes []linkChange, payloadChanges []payloadLinkChange, moved []movedEntry, prevRenamed []string, destCreatedByMigration bool, resolvedSource, source, dest, resolvedDest string, createdDirs []string, cause error) error {
	var errs []error
	if err := restorePayloadLinks(dest, payloadChanges); err != nil {
		errs = append(errs, err)
	}
	unrestoredRenamed, err := rollbackMoves(moved, source, dest)
	if err != nil {
		errs = append(errs, err)
	}
	if err := restoreLinks(changes); err != nil {
		errs = append(errs, err)
	}
	keepRenamed := append([]string(nil), prevRenamed...)
	keepRenamed = append(keepRenamed, unrestoredRenamed...)
	sort.Strings(keepRenamed)
	if len(keepRenamed) > 0 {
		if err := writeMigratingMarker(dest, migratingMarker{Source: resolvedSource, CreatedDest: destCreatedByMigration, Renamed: keepRenamed}); err != nil {
			errs = append(errs, fmt.Errorf("restore migration marker: %w", err))
		}
		if err := writeMigratingToMarker(source, migratingToMarker{Dest: dest, ResolvedDest: resolvedDest, CreatedDest: destCreatedByMigration}); err != nil {
			errs = append(errs, fmt.Errorf("restore source migration marker: %w", err))
		}
	} else {
		if err := os.Remove(filepath.Join(dest, sdkRootMigratingName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove migration marker: %w", err))
		}
		if err := os.Remove(filepath.Join(source, sdkRootMigratingToName)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("remove source migration marker: %w", err))
		}
	}
	removeCreatedDirs(createdDirs)
	if len(keepRenamed) == 0 && destCreatedByMigration {
		// Best-effort cleanup of a destination directory created by an earlier
		// interrupted run (when createdDirs is empty on this rerun): os.Remove
		// only succeeds if dest is empty, so a later run recreates dest and
		// applies the old root's mode and ACL.
		_ = os.Remove(dest)
	}
	if len(errs) == 0 {
		return cause
	}
	return errors.Join(append([]error{cause}, errs...)...)
}

func rollbackMoves(moved []movedEntry, source, dest string) ([]string, error) {
	var (
		errs       []error
		unrestored []string
	)
	for i := len(moved) - 1; i >= 0; i-- {
		entry := moved[i]
		dst := filepath.Join(dest, entry.name)
		if entry.copied {
			// Cross-device copies left the source untouched, so only the copy in dest goes.
			if err := removeEntryTree(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
			continue
		}
		if err := renameEntry(dst, filepath.Join(source, entry.name)); err != nil {
			unrestored = append(unrestored, entry.name)
			errs = append(errs, err)
		}
	}
	return unrestored, errors.Join(errs...)
}

func restoreLinks(changes []linkChange) error {
	var errs []error
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		if err := createDirSymlink(change.target, change.path); err != nil {
			errs = append(errs, fmt.Errorf("restore %s -> %s: %w", change.path, change.target, err))
		}
	}
	return errors.Join(errs...)
}

func restorePayloadLinks(dest string, changes []payloadLinkChange) error {
	var errs []error
	for i := len(changes) - 1; i >= 0; i-- {
		change := changes[i]
		link := filepath.Join(dest, change.relPath)
		err := withWritableDir(filepath.Dir(link), func() error {
			if change.isDirLink {
				return createDirSymlink(change.oldTarget, link)
			}
			return replacePayloadSymlink(change.oldTarget, link)
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("restore %s -> %s: %w", link, change.oldTarget, err))
		}
	}
	return errors.Join(errs...)
}

// moveEntry renames src to dst. A cross-device rename is copied instead, and a
// symlink or junction is recreated with the same target: a version added with
// vfox link must stay a link to that external path, not become a copy of it.
// When copied across devices, moveEntry returns copied=true and leaves src
// intact so the caller removes sources only after every entry is copied and
// config.yaml is saved.
func moveEntry(ctx context.Context, src, dst string, beforeCopy func() error, state *copyState) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	err := renameEntry(src, dst)
	if err == nil {
		return false, nil
	}
	if !isCrossDeviceRenameError(err) {
		return false, err
	}
	if beforeCopy != nil {
		if err := beforeCopy(); err != nil {
			return false, err
		}
	}
	if err := copyEntry(ctx, src, dst, state); err != nil {
		if rmErr := removeEntryTree(dst); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			return false, fmt.Errorf("copy %s to %s: %w; partial copy remains at %s: %w", src, dst, err, dst, rmErr)
		}
		return false, err
	}
	return true, nil
}

// removeEntryTree removes path with removeAll. When removal fails on Unix with
// a permission error because subdirectories lack owner write access (such as
// 0555 directories), it grants owner write access to those subdirectories and
// retries once.
func removeEntryTree(path string) error {
	err := removeAll(path)
	if err == nil || runtime.GOOS == "windows" || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	if !makeReadOnlyDirsWritable(path) {
		return err
	}
	return removeAll(path)
}

func makeReadOnlyDirsWritable(root string) bool {
	changed := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		isLink := d.Type()&os.ModeSymlink != 0
		if acl, aerr := readACLEntry(p, isLink); aerr == nil && acl != nil {
			if writeACLEntry(p, nil, isLink) == nil {
				changed = true
			}
		}
		if isLink || !d.IsDir() {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		perm := info.Mode().Perm()
		if perm&0700 != 0700 {
			if os.Chmod(p, perm|0700) == nil {
				changed = true
			}
		}
		return nil
	})
	return changed
}

// isCrossDeviceRenameError matches the failures util treats as a cross-device rename.
func isCrossDeviceRenameError(err error) bool {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		err = linkErr.Err
	}
	if errors.Is(err, syscall.EXDEV) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cross-device link") ||
		strings.Contains(msg, "different disk drive") ||
		strings.Contains(msg, "not same device")
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func copyFile(ctx context.Context, src, dst string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = srcFile.Close() }() // Read-only file.
	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	// Only for error paths: the success path closes dstFile and checks the error.
	defer func() { _ = dstFile.Close() }()
	if _, err := io.Copy(dstFile, ctxReader{ctx: ctx, r: srcFile}); err != nil {
		return err
	}
	if err := dstFile.Sync(); err != nil {
		return err
	}
	return dstFile.Close()
}

// preserveOwner applies the source entry's owner and group before mode bits
// are set so chown does not clear setuid/setgid when ownership is preserved.
// If owner cannot be preserved, setuid is dropped and chgrp is attempted;
// setgid is dropped only when group cannot be preserved either.
func preserveOwner(dst string, info fs.FileInfo, mode fs.FileMode) fs.FileMode {
	if uid, gid, ok := ownerOf(info); ok {
		if err := chownEntry(dst, uid, gid); err != nil {
			mode &^= os.ModeSetuid
			// Best effort: preserve the group when possible (as mv does across
			// file systems); drop setgid only when the group could not be kept.
			if err := chownEntry(dst, -1, gid); err != nil {
				mode &^= os.ModeSetgid
			}
		}
	}
	return mode
}

func initDestRootAttrs(source, dest string, sourceInfo fs.FileInfo) (destRootFinalAttrs, error) {
	xattrs, err := readXattrs(source, false)
	if err != nil {
		return destRootFinalAttrs{}, err
	}
	srcACL, err := readACLEntry(source, false)
	if err != nil {
		return destRootFinalAttrs{}, fmt.Errorf("read ACL of %s: %w", source, err)
	}
	mode := preserveOwner(dest, sourceInfo, copyMode(sourceInfo.Mode()))
	if runtime.GOOS == "windows" {
		if err := applyModeAndXattrs(dest, mode, xattrs, false); err != nil {
			return destRootFinalAttrs{}, err
		}
		return destRootFinalAttrs{}, nil
	}
	// Defer POSIX ACLs (including default ACLs), capabilities, macOS ACLs, and
	// group/other or read-only mode bits until finishDestRootAttrs runs after
	// every entry is copied and markers are removed: entries copied into dest
	// must not inherit the old root's own default/inheritable ACLs, dest must
	// stay writable by its owner during the migration, and no group or other
	// access is granted before final ACLs are in place (or if the run is
	// killed). Any ACL that dest's parent granted is kept intact.
	ordinary, accessACL, postChmod := splitXattrs(xattrs)
	workingMode := (mode &^ 0077) | 0700
	if len(ordinary) > 0 {
		if err := writeXattrs(dest, ordinary, false, workingMode); err != nil {
			return destRootFinalAttrs{}, err
		}
	}
	if err := chmodEntry(dest, workingMode); err != nil {
		return destRootFinalAttrs{}, err
	}
	return destRootFinalAttrs{
		mode:      mode,
		accessACL: accessACL,
		postChmod: postChmod,
		acl:       srcACL,
		pending:   workingMode != mode || accessACL != nil || len(postChmod) > 0 || srcACL != nil,
	}, nil
}

func finishDestRootAttrs(dest string, final destRootFinalAttrs) error {
	if final.accessACL != nil {
		workingMode := (final.mode &^ 0077) | 0700
		if err := writeXattrs(dest, []xattrPair{*final.accessACL}, false, workingMode); err != nil {
			return err
		}
	}
	if err := chmodEntry(dest, final.mode); err != nil {
		return err
	}
	if len(final.postChmod) > 0 {
		if err := writeXattrs(dest, final.postChmod, false, final.mode); err != nil {
			return err
		}
	}
	if final.acl != nil {
		if err := writeACLEntry(dest, final.acl, false); err != nil {
			return fmt.Errorf("set ACL on %s: %w", dest, err)
		}
	}
	return nil
}

func checkDestACLSupport(source, resolvedSource string, names []string, includeSourceRoot bool, dest, probeDir string, sourceTimes map[string]entryTimes) error {
	if probeDir == "" || sameFilesystem(resolvedSource, probeDir) {
		return nil
	}
	accessSample, defaultSample, err := findSourcePOSIXACLs(source, names, includeSourceRoot, sourceTimes)
	if err != nil {
		return err
	}
	if accessSample != nil {
		if err := probeDestPOSIXACL(dest, probeDir, posixACLAccessXattr, accessSample, false); err != nil {
			return err
		}
	}
	if defaultSample != nil {
		if err := probeDestPOSIXACL(dest, probeDir, posixACLDefaultXattr, defaultSample, true); err != nil {
			return err
		}
	}
	return nil
}

func findSourcePOSIXACLs(source string, names []string, includeSourceRoot bool, sourceTimes map[string]entryTimes) (accessSample, defaultSample []byte, err error) {
	inspect := func(path string) error {
		xnames, err := listXattrsEntry(path, false)
		if err != nil {
			return err
		}
		for _, xname := range xnames {
			switch xname {
			case posixACLAccessXattr:
				if accessSample != nil {
					continue
				}
				data, found, err := getXattrEntry(path, xname, false)
				if err != nil {
					return fmt.Errorf("read extended attribute %s of %s: %w", xname, path, err)
				}
				if found {
					accessSample = data
				}
			case posixACLDefaultXattr:
				if defaultSample != nil {
					continue
				}
				data, found, err := getXattrEntry(path, xname, false)
				if err != nil {
					return fmt.Errorf("read extended attribute %s of %s: %w", xname, path, err)
				}
				if found {
					defaultSample = data
				}
			}
		}
		return nil
	}
	if includeSourceRoot {
		if err := inspect(source); err != nil {
			return nil, nil, err
		}
		if accessSample != nil && defaultSample != nil {
			return accessSample, defaultSample, nil
		}
	}
	for _, name := range names {
		root := filepath.Join(source, name)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				if info, ierr := d.Info(); ierr == nil {
					recordEntryTimes(sourceTimes, path, info)
				}
				return nil
			}
			// On Windows, a junction does not have ModeSymlink set; skip without descending.
			if d.IsDir() && env.IsDirSymlink(path) {
				return filepath.SkipDir
			}
			// Record directory times before WalkDir calls ReadDir(path), which
			// updates directory atime on relatime/strictatime mounts.
			if d.IsDir() {
				if info, ierr := d.Info(); ierr == nil {
					recordEntryTimes(sourceTimes, path, info)
				}
			}
			if err := inspect(path); err != nil {
				return err
			}
			if accessSample != nil && defaultSample != nil {
				return filepath.SkipAll
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		if accessSample != nil && defaultSample != nil {
			return accessSample, defaultSample, nil
		}
	}
	return accessSample, defaultSample, nil
}

func probeDestPOSIXACL(dest, probeDir, attrName string, sample []byte, isDir bool) error {
	var probePath string
	if isDir {
		dir, err := os.MkdirTemp(probeDir, ".vfox-acl-check-*")
		if err != nil {
			return fmt.Errorf("probe POSIX ACL support in %s: %w", probeDir, err)
		}
		probePath = dir
		defer func() { _ = os.Remove(probePath) }() // Best-effort cleanup of empty probe dir.
	} else {
		f, err := os.CreateTemp(probeDir, ".vfox-acl-check-*")
		if err != nil {
			return fmt.Errorf("probe POSIX ACL support in %s: %w", probeDir, err)
		}
		probePath = f.Name()
		closeErr := f.Close()
		defer func() { _ = os.Remove(probePath) }() // Best-effort cleanup of probe file.
		if closeErr != nil {
			return fmt.Errorf("probe POSIX ACL support in %s: %w", probeDir, closeErr)
		}
	}
	if err := setXattrEntry(probePath, attrName, sample, false); err != nil {
		if isXattrUnsupportedErr(err) {
			return fmt.Errorf("cannot migrate to %s: destination does not support POSIX ACLs (%s): %w", dest, attrName, err)
		}
		return fmt.Errorf("cannot migrate to %s: failed to verify POSIX ACL support (%s): %w", dest, attrName, err)
	}
	return nil
}

func isPOSIXACLXattr(name string) bool {
	return name == posixACLAccessXattr || name == posixACLDefaultXattr
}

func isPrivilegedXattr(name string) bool {
	return strings.HasPrefix(name, "trusted.") || strings.HasPrefix(name, "security.")
}

func xattrOrder(name string) int {
	switch {
	case name == fileCapabilityXattr:
		return 2
	case isPOSIXACLXattr(name):
		return 1
	default:
		return 0
	}
}

func splitXattrs(xattrs []xattrPair) (ordinary []xattrPair, accessACL *xattrPair, postChmod []xattrPair) {
	for _, attr := range xattrs {
		switch attr.name {
		case posixACLAccessXattr:
			cp := attr
			accessACL = &cp
		case posixACLDefaultXattr, fileCapabilityXattr:
			postChmod = append(postChmod, attr)
		default:
			ordinary = append(ordinary, attr)
		}
	}
	return ordinary, accessACL, postChmod
}

func readXattrs(path string, isSymlink bool) ([]xattrPair, error) {
	names, err := listXattrsEntry(path, isSymlink)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, nil
	}
	attrs := make([]xattrPair, 0, len(names))
	for _, name := range names {
		data, found, err := getXattrEntry(path, name, isSymlink)
		if err != nil {
			if isXattrPermErr(err) && isPrivilegedXattr(name) && !runningAsRoot() {
				continue
			}
			return nil, fmt.Errorf("read extended attribute %s of %s: %w", name, path, err)
		}
		if !found {
			continue
		}
		attrs = append(attrs, xattrPair{name: name, data: data})
	}
	return attrs, nil
}

func parsePOSIXACLGroupPerm(data []byte) (uint16, bool) {
	// Linux posix_acl_xattr header: 4-byte little-endian version (2),
	// followed by 8-byte entries {tag uint16, perm uint16, id uint32}.
	const (
		aclHeaderSize = 4
		aclEntrySize  = 8
		aclVersion    = 2
		aclGroupObj   = 0x0004
		aclMask       = 0x0010
	)
	if len(data) < aclHeaderSize || (len(data)-aclHeaderSize)%aclEntrySize != 0 {
		return 0, false
	}
	if binary.LittleEndian.Uint32(data[:aclHeaderSize]) != aclVersion {
		return 0, false
	}
	var (
		hasGroup bool
		group    uint16
		hasMask  bool
		mask     uint16
	)
	for off := aclHeaderSize; off < len(data); off += aclEntrySize {
		tag := binary.LittleEndian.Uint16(data[off : off+2])
		p := binary.LittleEndian.Uint16(data[off+2 : off+4])
		switch tag {
		case aclGroupObj:
			group = p & 0x7
			hasGroup = true
		case aclMask:
			mask = p & 0x7
			hasMask = true
		}
	}
	if !hasGroup {
		return 0, false
	}
	if hasMask {
		group &= mask
	}
	return group, true
}

func narrowModeToPOSIXACLGroup(mode fs.FileMode, aclData []byte) fs.FileMode {
	perm, ok := parsePOSIXACLGroupPerm(aclData)
	if !ok {
		return mode &^ 0070
	}
	groupBits := (mode & 0070) & (fs.FileMode(perm) << 3)
	return (mode &^ 0070) | groupBits
}

func writeXattrs(dst string, xattrs []xattrPair, isSymlink bool, mode fs.FileMode) error {
	if len(xattrs) == 0 {
		return nil
	}
	ordered := append([]xattrPair(nil), xattrs...)
	sort.Slice(ordered, func(i, j int) bool {
		oi, oj := xattrOrder(ordered[i].name), xattrOrder(ordered[j].name)
		if oi != oj {
			return oi < oj
		}
		return ordered[i].name < ordered[j].name
	})
	for _, attr := range ordered {
		err := setXattrEntry(dst, attr.name, attr.data, isSymlink)
		if err == nil {
			continue
		}
		if isPOSIXACLXattr(attr.name) {
			if attr.name == posixACLAccessXattr && !isSymlink {
				narrowed := narrowModeToPOSIXACLGroup(mode, attr.data)
				if narrowed != mode {
					// Best effort: ensure the group never keeps more access
					// than ACL_GROUP_OBJ allowed if the ACL could not be set.
					_ = chmodEntry(dst, narrowed)
				}
			}
			return fmt.Errorf("set POSIX ACL %s on %s: %w", attr.name, dst, err)
		}
		if isXattrUnsupportedErr(err) {
			continue
		}
		if isXattrPermErr(err) && isPrivilegedXattr(attr.name) && !runningAsRoot() {
			continue
		}
		return fmt.Errorf("set extended attribute %s on %s: %w", attr.name, dst, err)
	}
	return nil
}

func applyModeAndXattrs(dst string, mode fs.FileMode, xattrs []xattrPair, isSymlink bool) error {
	if isSymlink {
		return writeXattrs(dst, xattrs, true, 0)
	}
	ordinary, accessACL, postChmod := splitXattrs(xattrs)
	if runtime.GOOS != "windows" && (accessACL != nil || (mode.Perm()&0200 == 0 && len(ordinary) > 0)) {
		// On Linux, setting user.* xattrs requires write permission on the
		// entry, and installing system.posix_acl_access before chmod avoids
		// ever exposing group/other bits wider than the source's ACL granted.
		// Write ordinary xattrs and any access ACL while dst is still
		// owner-only and writable, then chmod to set special and final mode
		// bits before setting default ACLs and capabilities.
		workingMode := (mode &^ 0077) | 0600
		if len(ordinary) > 0 {
			if err := writeXattrs(dst, ordinary, false, workingMode); err != nil {
				return err
			}
		}
		if accessACL != nil {
			if err := writeXattrs(dst, []xattrPair{*accessACL}, false, workingMode); err != nil {
				return err
			}
		}
		if err := chmodEntry(dst, mode); err != nil {
			return err
		}
		if len(postChmod) > 0 {
			return writeXattrs(dst, postChmod, false, mode)
		}
		return nil
	}
	if err := chmodEntry(dst, mode); err != nil {
		return err
	}
	return writeXattrs(dst, xattrs, false, mode)
}

func entryTimesOf(info fs.FileInfo) entryTimes {
	mtime := info.ModTime()
	atime := fileAtime(info)
	if atime.IsZero() {
		atime = mtime
	}
	return entryTimes{atime: atime, mtime: mtime}
}

func recordEntryTimes(times map[string]entryTimes, path string, info fs.FileInfo) {
	if times == nil || info == nil {
		return
	}
	clean := filepath.Clean(path)
	if _, exists := times[clean]; !exists {
		times[clean] = entryTimesOf(info)
	}
}

func preserveEntryTimes(dst string, times entryTimes, isSymlink bool) error {
	if isSymlink {
		return platformSetSymlinkTimes(dst, times.atime, times.mtime)
	}
	return os.Chtimes(dst, times.atime, times.mtime)
}

// copyEntry copies src to dst without following links. Lstat, not Stat: Stat
// would copy the directory a link points at and drop the link. Directories are
// created owner-only (0700) so children can be copied into read-only
// directories without exposing group or other access early, then chowned,
// given their extended attributes and final mode, stamped with their original
// times, and given their platform ACL once their children are done. Regular
// files with multiple hard links are linked to the first copy so hard-link
// groups stay a single inode across devices.
func copyEntry(ctx context.Context, src, dst string, state *copyState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if state == nil {
		state = &copyState{hardLinks: map[fileID]string{}}
	}
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	times := state.timesFor(src, info)
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		xattrs, err := readXattrs(src, true)
		if err != nil {
			return err
		}
		srcACL, err := readACLEntry(src, true)
		if err != nil {
			return fmt.Errorf("read ACL of %s: %w", src, err)
		}
		if err := os.Symlink(target, dst); err != nil {
			return err
		}
		_ = preserveOwner(dst, info, 0)
		if err := writeXattrs(dst, xattrs, true, 0); err != nil {
			return err
		}
		if err := preserveEntryTimes(dst, times, true); err != nil {
			return err
		}
		if srcACL != nil {
			if err := writeACLEntry(dst, srcACL, true); err != nil {
				return fmt.Errorf("set ACL on %s: %w", dst, err)
			}
		}
		return nil
	}
	// A Windows junction has no ModeSymlink. Readlink recognizes it; a real
	// file or directory fails here and is copied below.
	if target, err := env.ReadDirSymlink(src); err == nil {
		return env.CreateDirSymlink(target, dst)
	}
	if info.IsDir() {
		xattrs, err := readXattrs(src, false)
		if err != nil {
			return err
		}
		srcACL, err := readACLEntry(src, false)
		if err != nil {
			return fmt.Errorf("read ACL of %s: %w", src, err)
		}
		mode := copyMode(info.Mode())
		if err := os.Mkdir(dst, 0700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyEntry(ctx, filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name()), state); err != nil {
				return err
			}
		}
		finalMode := preserveOwner(dst, info, mode)
		if runtime.GOOS == "windows" {
			if err := preserveEntryTimes(dst, times, false); err != nil {
				return err
			}
			return chmodEntry(dst, finalMode)
		}
		if err := applyModeAndXattrs(dst, finalMode, xattrs, false); err != nil {
			return err
		}
		if err := preserveEntryTimes(dst, times, false); err != nil {
			return err
		}
		if srcACL != nil {
			if err := writeACLEntry(dst, srcACL, false); err != nil {
				return fmt.Errorf("set ACL on %s: %w", dst, err)
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("cannot copy %s", src)
	}
	id, isMultiLink := hardLinkID(info)
	if isMultiLink {
		if firstDst, seen := state.hardLinks[id]; seen {
			err := linkEntry(firstDst, dst)
			if err == nil {
				return nil
			}
			if !isHardLinkUnsupportedErr(err) {
				return err
			}
		}
	}
	xattrs, err := readXattrs(src, false)
	if err != nil {
		return err
	}
	srcACL, err := readACLEntry(src, false)
	if err != nil {
		return fmt.Errorf("read ACL of %s: %w", src, err)
	}
	if err := copyFile(ctx, src, dst); err != nil {
		return err
	}
	finalMode := preserveOwner(dst, info, copyMode(info.Mode()))
	if runtime.GOOS == "windows" {
		if err := preserveEntryTimes(dst, times, false); err != nil {
			return err
		}
		return chmodEntry(dst, finalMode)
	}
	if err := applyModeAndXattrs(dst, finalMode, xattrs, false); err != nil {
		return err
	}
	if err := preserveEntryTimes(dst, times, false); err != nil {
		return err
	}
	if srcACL != nil {
		if err := writeACLEntry(dst, srcACL, false); err != nil {
			return fmt.Errorf("set ACL on %s: %w", dst, err)
		}
	}
	if isMultiLink {
		state.hardLinks[id] = dst
	}
	return nil
}

// rewritePayloadLinks walks root/rel without following links and rewrites any
// absolute symlink or junction whose target points inside oldRoots to point to
// the matching path under newRoot. Each change is returned for rollback.
func rewritePayloadLinks(ctx context.Context, root, rel string, oldRoots []string, newRoot string, lookupOrigTimes func(rel string) (entryTimes, bool)) ([]payloadLinkChange, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	full := filepath.Join(root, rel)
	info, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	times := entryTimesOf(info)
	if lookupOrigTimes != nil {
		if orig, ok := lookupOrigTimes(rel); ok {
			times = orig
		}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(full)
		if err != nil {
			return nil, err
		}
		newTarget, ok := rewriteAbsLinkTarget(target, oldRoots, newRoot)
		if !ok {
			// Best effort: Readlink updates a symlink's atime on relatime/strictatime mounts.
			_ = preserveEntryTimes(full, times, true)
			return nil, nil
		}
		xattrs, err := readXattrs(full, true)
		if err != nil {
			return nil, err
		}
		acl, _ := readACLEntry(full, true)
		err = withWritableDir(filepath.Dir(full), func() error {
			return replacePayloadSymlink(newTarget, full)
		})
		if err != nil {
			if _, statErr := os.Lstat(full); errors.Is(statErr, fs.ErrNotExist) {
				return []payloadLinkChange{{relPath: rel, oldTarget: target}}, err
			}
			return nil, err
		}
		_ = preserveOwner(full, info, 0)
		// Best effort: preserve symlink xattrs, times, and ACL when rewriting a payload symlink.
		_ = writeXattrs(full, xattrs, true, 0)
		_ = preserveEntryTimes(full, times, true)
		if acl != nil {
			_ = writeACLEntry(full, acl, true)
		}
		return []payloadLinkChange{{relPath: rel, oldTarget: target}}, nil
	}
	// A Windows junction has no ModeSymlink; handle it before descending into IsDir.
	if target, err := env.ReadDirSymlink(full); err == nil {
		newTarget, ok := rewriteAbsLinkTarget(target, oldRoots, newRoot)
		if !ok {
			return nil, nil
		}
		err = withWritableDir(filepath.Dir(full), func() error {
			return createDirSymlink(newTarget, full)
		})
		if err != nil {
			if _, statErr := os.Lstat(full); errors.Is(statErr, fs.ErrNotExist) {
				return []payloadLinkChange{{relPath: rel, oldTarget: target, isDirLink: true}}, err
			}
			return nil, err
		}
		return []payloadLinkChange{{relPath: rel, oldTarget: target, isDirLink: true}}, nil
	}
	if !info.IsDir() {
		return nil, nil
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	var changes []payloadLinkChange
	for _, entry := range entries {
		got, err := rewritePayloadLinks(ctx, root, filepath.Join(rel, entry.Name()), oldRoots, newRoot, lookupOrigTimes)
		changes = append(changes, got...)
		if err != nil {
			return changes, err
		}
	}
	// Best effort: ReadDir and any symlink replacements above update the
	// directory's times; restore what was recorded before descending.
	_ = preserveEntryTimes(full, times, false)
	return changes, nil
}

func replaceSymlink(target, link string) error {
	if runtime.GOOS == "windows" {
		if _, err := os.Lstat(link); err == nil {
			if err := os.Remove(link); err != nil {
				return err
			}
		}
		return os.Symlink(target, link)
	}
	dir := filepath.Dir(link)
	for i := 0; i < 100; i++ {
		tmp := filepath.Join(dir, fmt.Sprintf(".vfox-link-%d-%d", os.Getpid(), i))
		err := os.Symlink(target, tmp)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := os.Rename(tmp, link); err != nil {
			_ = os.Remove(tmp) // Best-effort cleanup of temp symlink.
			return err
		}
		return nil
	}
	return fmt.Errorf("replace symlink %s: could not allocate temporary link name", link)
}

// withWritableDir ensures dir is writable by its owner for the duration of fn
// on Unix, restoring the original permissions afterwards.
func withWritableDir(dir string, fn func() error) error {
	if runtime.GOOS == "windows" {
		return fn()
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	mode := copyMode(info.Mode())
	if mode.Perm()&0200 != 0 {
		return fn()
	}
	if err := os.Chmod(dir, mode|0200); err != nil {
		return err
	}
	fnErr := fn()
	chmodErr := os.Chmod(dir, mode)
	if fnErr != nil {
		return errors.Join(fnErr, chmodErr)
	}
	return chmodErr
}

// retargetInstallLinks points directory symlinks at newRoot when they point
// into oldRoots: one level of the global and invoking-project link directories,
// two levels of the user temp directory (a session directory, then its links),
// and, when `__VFOX_CURTMPPATH` names the current session directory outside
// that temp directory, one level of it too, so that the current session's
// links are retargeted wherever the session keeps them. Links in other
// projects are not scanned or modified.
func retargetInstallLinks(meta *pathmeta.PathMeta, oldRoots []string, newRoot string) ([]linkChange, error) {
	var changes []linkChange
	for _, dir := range []string{meta.Working.GlobalSdkDir, meta.Working.ProjectSdkDir} {
		got, err := retargetLinks(dir, oldRoots, newRoot, 1)
		changes = append(changes, got...)
		if err != nil {
			return changes, err
		}
	}
	got, err := retargetLinks(meta.User.Temp, oldRoots, newRoot, 2)
	changes = append(changes, got...)
	if err != nil {
		return changes, err
	}
	// The current session's links are the message's "session links"; the scan
	// above misses them when the session directory is not under the temp
	// directory of the vfox home, so read that directory itself. Under it the
	// scan already retargeted them, and going in again is skipped.
	if meta.Working.SessionSdkDir != "" && !pathInside(meta.User.Temp, meta.Working.SessionSdkDir) {
		got, err = retargetLinks(meta.Working.SessionSdkDir, oldRoots, newRoot, 1)
		changes = append(changes, got...)
		if err != nil {
			return changes, err
		}
	}
	return changes, nil
}

func retargetLinks(dir string, oldRoots []string, newRoot string, levels int) ([]linkChange, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var changes []linkChange
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if levels > 1 {
			info, lerr := os.Lstat(path)
			if lerr != nil {
				return changes, lerr
			}
			if info.IsDir() && info.Mode()&os.ModeSymlink == 0 && !env.IsDirSymlink(path) {
				nested, err := retargetLinks(path, oldRoots, newRoot, levels-1)
				changes = append(changes, nested...)
				if err != nil {
					return changes, err
				}
			}
			continue
		}
		change, ok, err := retargetOne(path, oldRoots, newRoot)
		if ok {
			changes = append(changes, change)
		}
		if err != nil {
			return changes, err
		}
	}
	return changes, nil
}

func retargetOne(path string, oldRoots []string, newRoot string) (linkChange, bool, error) {
	if !env.IsDirSymlink(path) {
		return linkChange{}, false, nil
	}
	target, err := env.ReadDirSymlink(path)
	if err != nil {
		return linkChange{}, false, err
	}
	abs := cleanLinkTarget(path, target)
	newTarget, ok := rewriteTargetRoot(abs, oldRoots, newRoot)
	if !ok {
		return linkChange{}, false, nil
	}
	if err := createDirSymlink(newTarget, path); err != nil {
		// CreateDirSymlink removes the old link before creating the new one.
		// Remember a link that is gone so undoMigration puts the previous
		// target back and reports it when that restore fails.
		if _, statErr := os.Lstat(path); errors.Is(statErr, fs.ErrNotExist) {
			return linkChange{path: path, target: target}, true, err
		}
		return linkChange{}, false, err
	}
	return linkChange{path: path, target: target}, true, nil
}

func cleanLinkTarget(link, target string) string {
	target = strings.TrimPrefix(target, `\\?\`)
	target = strings.TrimPrefix(target, `\??\`)
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(link), target)
	}
	return filepath.Clean(target)
}

func uniquePaths(paths ...string) []string {
	var out []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// rewriteAbsLinkTarget rewrites target from any root in oldRoots to newRoot
// when target is an absolute path inside (or equal to) that root. Relative
// targets and targets outside oldRoots are left unchanged.
func rewriteAbsLinkTarget(target string, oldRoots []string, newRoot string) (string, bool) {
	raw := strings.TrimPrefix(target, `\\?\`)
	raw = strings.TrimPrefix(raw, `\??\`)
	if !filepath.IsAbs(raw) {
		return "", false
	}
	return rewriteTargetRoot(filepath.Clean(raw), oldRoots, newRoot)
}

func rewriteTargetRoot(absTarget string, oldRoots []string, newRoot string) (string, bool) {
	absTarget = filepath.Clean(absTarget)
	for _, oldRoot := range oldRoots {
		if rewritten, ok := swapPathRoot(absTarget, oldRoot, newRoot); ok {
			return rewritten, true
		}
	}
	return "", false
}

func swapPathRoot(path, oldRoot, newRoot string) (string, bool) {
	oldRoot = filepath.Clean(oldRoot)
	fold := volumeFoldsCase(oldRoot)
	if path == oldRoot || (fold && strings.EqualFold(path, oldRoot)) {
		return newRoot, true
	}
	prefix := oldRoot
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if len(path) > len(prefix) {
		head := path[:len(prefix)]
		if head == prefix || (fold && strings.EqualFold(head, prefix)) {
			return filepath.Join(newRoot, path[len(prefix):]), true
		}
	}
	return "", false
}

func validateMigrateDir(dest, probeDir string) error {
	return formatMigrateValidateError(dest, probeDir, (&config.Storage{SdkPath: probeDir}).Validate())
}

func formatMigrateValidateError(dest, probeDir string, err error) error {
	if err == nil {
		return nil
	}
	reason := unwrapPathError(err)
	if probeDir != dest {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("cannot create %s: %s is not writable (%w)", dest, probeDir, reason)
		}
		return fmt.Errorf("cannot create %s: %w", dest, reason)
	}
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("%s is not writable (%w)", dest, reason)
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return fmt.Errorf("%s: %w", dest, reason)
	}
	return err
}

// commitSdkPath sets storage.sdkPath to dest in the user config at path.
func commitSdkPath(path, dest string) error {
	lock, err := config.LockFile(path)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	file, err := config.LoadFile(path)
	if err != nil {
		return err
	}
	if err := file.Set("storage.sdkPath", dest); err != nil {
		return err
	}
	return saveConfigFile(file)
}
