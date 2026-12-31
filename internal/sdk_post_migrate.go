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
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/sdk"
)

type migratedVersion struct {
	version  sdk.Version
	info     os.FileInfo
	previous bool
}

type migratedSDK struct {
	name     string
	relDir   string
	versions []migratedVersion
}

type migrationOutcome struct {
	source, dest string
	sdks         []migratedSDK
	fingerprints map[string]*sdk.MigrationFingerprint
}

func collectMigratedVersions(source, dest string, names []string, reportWarnings bool) *migrationOutcome {
	outcome := &migrationOutcome{source: source, dest: dest}
	// Before the move this is an advisory scan; the locked migration reports
	// source errors. After the move, failed inspection does need a warning.
	warn := func(format string, args ...any) {
		if reportWarnings {
			pterm.Warning.Printf(format, args...)
		}
	}
	times := make(map[string]entryTimes)
	defer func() {
		// Listing the moved directories must not destroy the access times
		// the cross-device copy just preserved. Don't touch timestamps
		// on a directory that has actually changed since our observation.
		for path, original := range times {
			current, err := os.Lstat(path)
			if err == nil && current.ModTime().Equal(original.mtime) &&
				!fileAtime(current).IsZero() && !fileAtime(current).Equal(original.atime) {
				if err := preserveEntryTimes(path, original, false); err != nil {
					warn("Cannot restore access time of %s: %v\n", path, err)
				}
			}
		}
	}()
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		dir := filepath.Join(dest, name)
		managed, err := isManagedSdkDir(dir, times)
		if err != nil {
			warn("Cannot inspect moved entry %s: %v\n", dir, err)
			continue
		}
		if managed {
			outcome.collectSDK(name, warn)
		} else if name == "cache" {
			// The historical nested cache layout moves as one entry.
			dirs, _, ok, err := inspectLegacyCacheDir(dir, times)
			if err != nil {
				warn("Cannot inspect moved cache %s: %v\n", dir, err)
			} else if ok {
				for _, child := range dirs {
					outcome.collectSDK(filepath.Join(name, filepath.Base(child)), warn)
				}
			}
		}
	}
	return outcome
}

func (o *migrationOutcome) collectSDK(relDir string, warn func(string, ...any)) {
	name := filepath.Base(relDir)
	if !plugin.IsValidName(name) {
		return
	}
	dir := filepath.Join(o.dest, relDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		warn("Cannot inspect moved SDK %s: %v\n", name, err)
		return
	}
	item := migratedSDK{name: strings.ToLower(name), relDir: relDir}
	// SameFile(info, info) resolves the lazily loaded Windows file identity
	// now, rather than at repair time after the path may have been replaced.
	for _, entry := range entries {
		// A killed reinstall may have moved its last working version aside.
		// Only restore it if the replacement is still absent or incomplete.
		if v, ok := strings.CutPrefix(entry.Name(), ".v-"); ok {
			if v, ok := strings.CutSuffix(v, ".previous"); ok && sdk.CheckPathElement("version", v) == nil &&
				entry.IsDir() && !env.IsDirSymlink(filepath.Join(dir, entry.Name())) {
				_, currentErr := os.Lstat(filepath.Join(dir, "v-"+v))
				_, markerErr := os.Lstat(filepath.Join(dir, ".v-"+v+".installing"))
				if os.IsNotExist(currentErr) || (currentErr == nil && markerErr == nil) {
					if info, err := entry.Info(); err == nil && os.SameFile(info, info) {
						item.versions = append(item.versions, migratedVersion{version: sdk.Version(v), info: info, previous: true})
					} else {
						warn("Cannot inspect previous installation %s@%s: %v\n", name, v, err)
					}
				}
			}
			continue
		}
		v, ok := strings.CutPrefix(entry.Name(), "v-")
		if !ok || v == "" || !entry.IsDir() || env.IsDirSymlink(filepath.Join(dir, entry.Name())) || sdk.CheckPathElement("version", v) != nil {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, ".v-"+v+".installing")); err == nil {
			continue
		}
		info, err := entry.Info()
		if err == nil && os.SameFile(info, info) {
			item.versions = append(item.versions, migratedVersion{version: sdk.Version(v), info: info})
		} else {
			warn("Cannot inspect moved version %s@%s: %v\n", name, v, err)
		}
	}
	if len(item.versions) != 0 {
		o.sdks = append(o.sdks, item)
	}
}

// migrationFingerprints observes source installations before any migration
// lock is held: Fingerprint, like PostMigrate, can execute other vfox commands.
func (m *Manager) migrationFingerprints(dest string) map[string]*sdk.MigrationFingerprint {
	source, err := absolutePath(m.RuntimeEnvContext.PathMeta.Shared.Installs)
	if err != nil {
		return nil
	}
	dest, err = env.AbsPhysical(dest)
	if err != nil || sameFile(source, dest) || pathInside(source, dest) || pathInside(dest, source) {
		return nil
	}
	if info, err := os.Stat(dest); err == nil && !info.IsDir() {
		return nil
	}
	resolvedDest, _, err := resolvePath(dest)
	if err != nil || checkDestinationNotLinkDir(m.RuntimeEnvContext.PathMeta, dest, resolvedDest) != nil ||
		prepareUserConfig(m.RuntimeEnvContext.PathMeta.User.Config, dest) != nil {
		return nil
	}
	root, err := os.Stat(source)
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return nil
	}
	times := entryTimes{mtime: root.ModTime(), atime: fileAtime(root)}
	if current, err := os.Stat(source); err == nil && os.SameFile(root, current) && current.ModTime().Equal(times.mtime) && !times.atime.IsZero() && !fileAtime(current).Equal(times.atime) {
		_ = preserveEntryTimes(source, times, false) // Best-effort read-only preflight.
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	snapshots := make(map[string]*sdk.MigrationFingerprint)
	for _, item := range collectMigratedVersions(source, source, names, false).sdks {
		path := plugin.DirPath(m.RuntimeEnvContext.PathMeta.Shared.Plugins, item.name)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		instance, err := sdk.NewSdkAt(m.RuntimeEnvContext, path, filepath.Join(source, item.relDir))
		if err != nil {
			continue
		}
		for _, v := range item.versions {
			if v.previous {
				// Recover a killed reinstall while its original launcher paths
				// still work. Native recovery takes its own locks and is
				// independent of whether the later migration succeeds.
				if !slices.Contains(instance.Hooks(), "PostMigrate") || !slices.Contains(instance.Hooks(), "Fingerprint") {
					continue
				}
				if err := instance.RestorePreviousForMigration(v.version, v.info); err != nil {
					continue // The post-move recovery will retry or warn.
				}
			}
			if f := instance.CaptureMigrationFingerprint(v.version); f != nil {
				snapshots[filepath.Join(item.relDir, "v-"+string(v.version))] = f
			}
		}
		instance.Close()
	}
	return snapshots
}

func (m *Manager) postMigrate(o *migrationOutcome) {
	// Build a new context instead of reusing a cached SDK bound to the old
	// install root. Repair hooks run only after commit.
	ctx := *m.RuntimeEnvContext
	meta := *ctx.PathMeta
	meta.Shared.Installs = o.dest
	ctx.PathMeta = &meta
	ctx.UserConfig = ctx.UserConfig.Clone()
	ctx.UserConfig.Storage = &config.Storage{SdkPath: o.dest}
	for _, item := range o.sdks {
		path := plugin.DirPath(meta.Shared.Plugins, item.name)
		source, err := sdk.NewSdkAt(&ctx, path, filepath.Join(o.dest, item.relDir))
		if err != nil {
			pterm.Warning.Printf("Cannot load plugin for moved SDK %s: %v\n", item.name, err)
			continue
		}
		repairMigratedSDK(o, item, source)
		source.Close()
	}
}

func repairMigratedSDK(o *migrationOutcome, item migratedSDK, source sdk.Sdk) {
	if !slices.Contains(source.Hooks(), "PostMigrate") {
		return
	}
	for _, version := range item.versions {
		rel := filepath.Join(item.relDir, "v-"+string(version.version))
		// Other vfox commands are allowed during the hook phase. Refuse to
		// repair a version whose directory was replaced or removed meanwhile.
		if version.previous {
			if err := source.RestorePreviousForMigration(version.version, version.info); err != nil {
				pterm.Warning.Printf("Cannot restore moved previous installation %s@%s: %v; its repair was not run\n", item.name, version.version, err)
				continue
			}
		}
		current, err := os.Lstat(filepath.Join(o.dest, rel))
		if err == nil && !os.SameFile(version.info, current) {
			err = fmt.Errorf("installation changed after migration")
		}
		label := item.name + "@" + string(version.version)
		var refreshErr error
		if err == nil {
			err, refreshErr = source.PostMigrate(version.version, filepath.Join(o.source, rel), o.fingerprints[rel])
		}
		if err != nil {
			pterm.Warning.Printf("%s could not be repaired after the move: %v\n", label, err)
			pterm.Printf("  Fix: vfox install --reinstall %s\n", label)
		} else if refreshErr != nil {
			pterm.Warning.Printf("PostMigrate completed for %s, but its receipt could not be refreshed: %v\n", label, refreshErr)
		}
	}
}
