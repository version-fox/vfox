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
	version sdk.Version
	info    os.FileInfo
}

type migratedSDK struct {
	name     string
	relDir   string
	versions []migratedVersion
}

type migrationOutcome struct {
	source, dest string
	sdks         []migratedSDK
}

func collectMigratedVersions(source, dest string, names []string) *migrationOutcome {
	outcome := &migrationOutcome{source: source, dest: dest}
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
					pterm.Warning.Printf("Cannot restore access time of %s: %v\n", path, err)
				}
			}
		}
	}()
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		dir := filepath.Join(dest, name)
		managed, err := isManagedSdkDir(dir, times)
		if err != nil {
			pterm.Warning.Printf("Cannot inspect moved entry %s: %v\n", dir, err)
			continue
		}
		if managed {
			outcome.collectSDK(name)
		} else if name == "cache" {
			// The historical nested cache layout moves as one entry.
			dirs, _, ok, err := inspectLegacyCacheDir(dir, times)
			if err != nil {
				pterm.Warning.Printf("Cannot inspect moved cache %s: %v\n", dir, err)
			} else if ok {
				for _, child := range dirs {
					outcome.collectSDK(filepath.Join(name, filepath.Base(child)))
				}
			}
		}
	}
	return outcome
}

func (o *migrationOutcome) collectSDK(relDir string) {
	name := filepath.Base(relDir)
	if !plugin.IsValidName(name) {
		return
	}
	dir := filepath.Join(o.dest, relDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		pterm.Warning.Printf("Cannot inspect moved SDK %s: %v\n", name, err)
		return
	}
	item := migratedSDK{name: strings.ToLower(name), relDir: relDir}
	for _, entry := range entries {
		v, ok := strings.CutPrefix(entry.Name(), "v-")
		if !ok || v == "" || !entry.IsDir() || env.IsDirSymlink(filepath.Join(dir, entry.Name())) || sdk.CheckPathElement("version", v) != nil {
			continue
		}
		info, err := entry.Info()
		if err == nil {
			item.versions = append(item.versions, migratedVersion{sdk.Version(v), info})
		} else {
			pterm.Warning.Printf("Cannot inspect moved version %s@%s: %v\n", name, v, err)
		}
	}
	if len(item.versions) != 0 {
		o.sdks = append(o.sdks, item)
	}
}

func (m *Manager) postMigrate(o *migrationOutcome) {
	// Build a new context instead of reusing a cached SDK bound to the old
	// install root. Plugin loading, just like the hooks, occurs after commit.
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
		current, err := os.Lstat(filepath.Join(o.dest, rel))
		if err == nil && !os.SameFile(version.info, current) {
			err = fmt.Errorf("installation changed after migration")
		}
		label := item.name + "@" + string(version.version)
		var refreshErr error
		if err == nil {
			err, refreshErr = source.PostMigrate(version.version, filepath.Join(o.source, rel))
		}
		if err != nil {
			pterm.Warning.Printf("%s could not be repaired after the move: %v\n", label, err)
			pterm.Printf("  Fix: vfox install --reinstall %s\n", label)
		} else if refreshErr != nil {
			pterm.Warning.Printf("PostMigrate completed for %s, but its receipt could not be refreshed: %v\n", label, refreshErr)
		}
	}
}
