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

package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
)

var Prune = &cli.Command{
	Name:      "prune",
	Usage:     "List the installed versions that nothing vfox knows of selects",
	ArgsUsage: "[<sdk>...]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  "dry-run",
			Usage: "Show which versions would be removed and why, and remove nothing",
		},
	},
	Action:   pruneCmd,
	Category: CategorySDK,
}

func pruneCmd(ctx context.Context, cmd *cli.Command) error {
	if !cmd.Bool("dry-run") {
		return cli.Exit("vfox prune cannot remove versions yet, that comes next. `vfox prune --dry-run` shows which ones it would remove.", 1)
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	sdks, err := sdksToPrune(manager, cmd.Args().Slice(), cmd.ErrWriter)
	if err != nil {
		return err
	}
	// The installed versions are listed before the selections are read, so that a
	// version another shell installs and selects meanwhile is not taken for one
	// that nothing selects.
	installed := make([][]*sdk.Installation, len(sdks))
	for i, s := range sdks {
		installed[i] = installations(s)
	}
	selections, err := loadSelections(manager)
	if err != nil {
		return err
	}
	var candidates []pruneCandidate
	for i, s := range sdks {
		candidates = append(candidates, pruneCandidates(manager, s, installed[i], selections)...)
	}
	return renderPrune(cmd.Writer, candidates, selections)
}

// sdksToPrune returns the SDKs called names, or all of them without a name. Of
// all SDKs, one whose plugin cannot be loaded is skipped with a warning.
func sdksToPrune(manager *internal.Manager, names []string, warnings io.Writer) ([]sdk.Sdk, error) {
	var sdks []sdk.Sdk
	if len(names) > 0 {
		seen := make(map[string]bool, len(names))
		for _, name := range names {
			name = strings.ToLower(name)
			if seen[name] {
				continue
			}
			seen[name] = true
			s, err := manager.LookupSdk(name)
			if err != nil {
				return nil, fmt.Errorf("%s not supported, error: %w", name, err)
			}
			sdks = append(sdks, s)
		}
		return sdks, nil
	}

	plugins := manager.RuntimeEnvContext.PathMeta.Shared.Plugins
	entries, err := os.ReadDir(plugins)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read plugins directory error: %w", err)
	}
	for _, entry := range entries {
		// DirEntry.IsDir() is false for a symlink or junction to a plugin directory.
		if info, err := os.Stat(filepath.Join(plugins, entry.Name())); err != nil || !info.IsDir() {
			continue
		}
		s, err := manager.LookupSdk(entry.Name())
		if err != nil {
			_, _ = fmt.Fprintf(warnings, "Skipping %s, its plugin cannot be loaded: %v\n", entry.Name(), err)
			continue
		}
		sdks = append(sdks, s)
	}
	return sdks, nil
}

// installations describes the installed versions of an SDK, newest first. An
// installation that is still in progress is not among them.
func installations(s sdk.Sdk) []*sdk.Installation {
	var result []*sdk.Installation
	for _, version := range s.InstalledList() {
		if inst, err := s.Installation(version); err == nil {
			result = append(result, inst)
		}
	}
	return result
}

// selections is what vfox knows of that selects versions: the version files of
// the scopes and of the known projects.
type selections struct {
	files    []*pathmeta.VfoxToml
	shells   int // session directories
	projects int // known projects
	gone     int // known projects that no longer select anything
}

// loadSelections reads every version file vfox knows of. One that is there but
// cannot be read is an error: the versions it selects would be taken for unused.
func loadSelections(manager *internal.Manager) (*selections, error) {
	runtimeEnvContext := manager.RuntimeEnvContext
	paths := runtimeEnvContext.PathMeta
	result := &selections{}

	global, err := runtimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		return nil, fmt.Errorf("cannot tell which versions the global scope selects: %w", err)
	}
	result.files = append(result.files, global)

	sessions, err := sessionDirs(paths)
	if err != nil {
		return nil, fmt.Errorf("cannot tell which versions the open shells select: %w", err)
	}
	for _, dir := range sessions {
		session, err := pathmeta.LoadConfig(dir)
		if err != nil {
			return nil, fmt.Errorf("cannot tell which versions the shell of %s selects: %w", dir, err)
		}
		result.files = append(result.files, session)
		result.shells++
	}

	current, err := loadProject(manager, runtimeEnvContext.CurrentWorkingDir)
	if err != nil {
		return nil, fmt.Errorf("cannot tell which versions the current directory selects: %w", err)
	}
	result.files = append(result.files, current)

	projects, err := pathmeta.LoadProjects(paths.User.Projects)
	if err != nil {
		return nil, fmt.Errorf("cannot tell which projects vfox knows of: %w", err)
	}
	for _, dir := range projects {
		project, err := loadKnownProject(manager, dir)
		if err != nil {
			return nil, fmt.Errorf("cannot tell which versions the project %s selects (if it is not needed any more, remove its line from %s): %w", dir, paths.User.Projects, err)
		}
		if project.IsEmpty() {
			result.gone++
			continue
		}
		result.files = append(result.files, project)
		result.projects++
	}
	return result, nil
}

// sessionDirs returns the session directory of this shell and those of the
// other shells, which hold the versions selected with `vfox use -s`. The daily
// sweep (Manager.CleanTmp) removes those of finished shells.
func sessionDirs(paths *pathmeta.PathMeta) ([]string, error) {
	current := filepath.Clean(paths.Working.SessionSdkDir)
	dirs := []string{current}
	entries, err := os.ReadDir(paths.User.Temp)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		// vfox-* are the directories plugins are downloaded and unpacked in.
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), "vfox-") {
			continue
		}
		if dir := filepath.Join(paths.User.Temp, entry.Name()); dir != current {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// loadProject reads the version files of a project the way `vfox env` does in
// its directory, legacy ones included. Unlike env, it does not pass over a
// legacy file that the plugin cannot parse, because it may select a version.
func loadProject(manager *internal.Manager, dir string) (*pathmeta.VfoxToml, error) {
	project, err := pathmeta.LoadConfig(dir)
	if err != nil {
		return nil, err
	}
	var legacyErr error
	addLegacyVersions(manager, project, dir, "", func(sdkName string, err error) {
		if _, ok := project.GetToolVersion(sdkName); ok {
			return // the legacy file does not count for a tool that .vfox.toml sets
		}
		var failure *sdk.LegacyFileError
		if errors.As(err, &failure) {
			err = fmt.Errorf("the %s plugin could not parse %s: %s", sdkName, failure.Path, failure.Reason())
		}
		legacyErr = errors.Join(legacyErr, err)
	})
	if legacyErr != nil {
		return nil, legacyErr
	}
	return project, nil
}

// loadKnownProject is loadProject for a directory that may be gone, which gives
// an empty result, or out of reach, which is an error.
func loadKnownProject(manager *internal.Manager, dir string) (*pathmeta.VfoxToml, error) {
	// The loader takes a file it may not look at for one that does not exist.
	// Looking for one of them tells whether the directory can be entered.
	_, err := os.Stat(filepath.Join(dir, pathmeta.ConfigFileNames[0]))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		if info, statErr := os.Stat(dir); statErr == nil && !info.IsDir() {
			return pathmeta.NewVfoxToml(), nil // a file has taken its place
		}
		return nil, err
	}
	return loadProject(manager, dir)
}

// pruneCandidate is an installed version that nothing vfox knows of selects.
type pruneCandidate struct {
	sdk         string
	version     sdk.Version
	size        int64
	installedAt time.Time
}

// pruneCandidates returns the installed versions of an SDK that `vfox prune`
// may offer. It never offers what the user made on purpose or what vfox cannot
// vouch for, selected or not: a linked version, a copy made with `vfox install
// --as`, and a version without a receipt, which an older vfox installed.
func pruneCandidates(manager *internal.Manager, s sdk.Sdk, installed []*sdk.Installation, selections *selections) []pruneCandidate {
	name := strings.ToLower(s.Metadata().Name)
	selected := make(map[sdk.Version]bool)
	for _, file := range selections.files {
		if version, ok := file.GetToolVersion(name); ok {
			selected[selectedVersion(s, installed, sdk.Version(version))] = true
		}
	}
	for _, version := range manager.AliasesFor(name) {
		selected[selectedVersion(s, installed, sdk.Version(version))] = true
	}

	var candidates []pruneCandidate
	for _, inst := range installed {
		if inst.Receipt == nil || inst.Origin == sdk.OriginLinked || inst.Receipt.IsCopy() || selected[inst.Version] {
			continue
		}
		candidates = append(candidates, pruneCandidate{
			sdk:         name,
			version:     inst.Version,
			size:        dirSize(inst.PackagePath),
			installedAt: inst.Receipt.InstalledAt,
		})
	}
	return candidates
}

// selectedVersion returns the installed version that requested, from a version
// file or an alias, stands for, or "" when there is none. `vfox env` only finds
// a version under its exact name, but a file can also hold a partial version or
// a name that only the plugin knows, such as 20 or lts: then the version `vfox
// use` picks for it, or else the one `vfox install` put there for it, is kept.
// The PreUse hook of the plugin is not run, since it may print or write.
func selectedVersion(s sdk.Sdk, installed []*sdk.Installation, requested sdk.Version) sdk.Version {
	if requested == "" || requested == sdk.SystemVersion {
		return ""
	}
	if version := s.MatchInstalledVersion(requested); s.CheckRuntimeExist(version) {
		return version
	}
	for _, inst := range installed {
		if inst.Receipt != nil && !inst.Receipt.IsCopy() && inst.Receipt.Requested == string(requested) {
			return inst.Version
		}
	}
	return ""
}

// dirSize adds up the files under dir, without following links. It is only
// shown, so what cannot be read is left out.
func dirSize(dir string) int64 {
	var size int64
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		if info, err := entry.Info(); err == nil {
			size += info.Size()
		}
		return nil
	})
	return size
}

// formatSize writes a size in bytes for a person to read, such as 12 MB.
func formatSize(bytes int64) string {
	if bytes < 1000 {
		return fmt.Sprintf("%d B", bytes)
	}
	size, unit := float64(bytes)/1000, "kB"
	for _, next := range []string{"MB", "GB", "TB"} {
		if size < 1000 {
			break
		}
		size, unit = size/1000, next
	}
	if size < 10 {
		return fmt.Sprintf("%.1f %s", size, unit)
	}
	return fmt.Sprintf("%.0f %s", size, unit)
}

// renderPrune writes the candidates and what was checked to find them. The list
// of projects is a lower bound, so it says that nothing vfox knows of selects a
// version and never that the version is unused.
func renderPrune(w io.Writer, candidates []pruneCandidate, selections *selections) error {
	checked := fmt.Sprintf("global, %s, the current directory, %s", plural(selections.shells, "shell"), plural(selections.projects, "known project"))
	var out strings.Builder
	if len(candidates) == 0 {
		fmt.Fprintf(&out, "Nothing to prune. Checked %s.\n", checked)
	} else {
		var total int64
		table := tabwriter.NewWriter(&out, 0, 0, 2, ' ', 0)
		for _, c := range candidates {
			total += c.size
			_, _ = fmt.Fprintf(table, "%s\t%s\t%s\tinstalled %s\tnot selected by %s\n",
				c.sdk, c.version, formatSize(c.size), c.installedAt.Local().Format(time.DateOnly), checked)
		}
		if err := table.Flush(); err != nil {
			return err
		}
		fmt.Fprintf(&out, "Would remove %s (%s). Nothing was removed.\n", plural(len(candidates), "version"), formatSize(total))
		out.WriteString("Not selected by anything vfox knows of does not mean unused: vfox knows a project once `vfox use -p` or `vfox install --all` ran in it, and does not know what other users of a shared VFOX_HOME select.\n")
	}
	if selections.gone > 0 {
		fmt.Fprintf(&out, "Skipped %s whose version file is gone or empty.\n", plural(selections.gone, "known project"))
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// recordProject adds the project in the current directory, if a version file
// there names a tool, to the known projects, whose versions `vfox prune` keeps.
// The list informs prune only, so failing to write it does not fail the command.
func recordProject(manager *internal.Manager) {
	runtimeEnvContext := manager.RuntimeEnvContext
	project, err := runtimeEnvContext.LoadVfoxTomlByScope(env.Project)
	if err != nil || project.IsEmpty() {
		return
	}
	if err := pathmeta.RecordProject(runtimeEnvContext.PathMeta.User.Projects, runtimeEnvContext.CurrentWorkingDir); err != nil {
		pterm.Printf("%s\n", pterm.LightYellow(fmt.Sprintf("Could not record this project for `vfox prune`: %v", err)))
	}
}
