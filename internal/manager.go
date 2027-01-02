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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	stdpath "path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pterm/pterm"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/filelock"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/printer"
	"github.com/version-fox/vfox/internal/shared/util"
)

const (
	cleanupFlagFilename = ".cleanup"
)

var (
	ErrManifestNotFound = errors.New("manifest not found")
)

type NotFoundError struct {
	Msg string
}

func (n NotFoundError) Error() string {
	return n.Msg
}

type Arg struct {
	Name    string
	Version string
}

type Manager struct {
	RuntimeEnvContext *env.RuntimeEnvContext // runtime environment context
	RedactFindings    func(string) string    // see sdk.DiagnoseOptions.Redact; nil changes nothing
	openSdks          map[string]sdk.Sdk
	mu                sync.RWMutex // protects openSdks map
	workingDirErr     error
}

func (m *Manager) cachedSdk(normalizedName string) (sdk.Sdk, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.openSdks[normalizedName]
	return s, ok
}

// LookupSdk lookup sdk by name
// Loads SDK plugins and generates env keys based on the tool versions in the chain
func (m *Manager) LookupSdk(name string) (sdk.Sdk, error) {
	logger.Debugf("Looking up SDK: %s\n", name)

	// Normalize the name for cache lookup
	normalizedName := strings.ToLower(name)
	if !plugin.IsValidName(normalizedName) {
		logger.Debugf("Invalid SDK name: %q\n", name)
		return nil, fmt.Errorf("invalid plugin name %q: name must start with a letter and contain only letters, digits, underscores, or hyphens", name)
	}

	if s, ok := m.cachedSdk(normalizedName); ok {
		logger.Debugf("SDK %s found in cache\n", name)
		return s, nil
	}

	// Query plugin directly from shared root
	pluginPath := plugin.DirPath(m.RuntimeEnvContext.PathMeta.Shared.Plugins, normalizedName)
	logger.Debugf("Checking plugin path: %s\n", pluginPath)

	if !plugin.IsAdded(pluginPath) {
		logger.Debugf("SDK %s not found at: %s\n", name, pluginPath)
		return nil, NotFoundError{Msg: fmt.Sprintf("%s not installed", name)}
	}

	logger.Debugf("Loading SDK %s from: %s\n", name, pluginPath)
	s, err := sdk.NewSdk(m.RuntimeEnvContext, pluginPath)
	if err != nil {
		logger.Debugf("Failed to load SDK %s: %v\n", name, err)
		return nil, err
	}

	// Add to cache with write lock
	m.mu.Lock()
	m.openSdks[normalizedName] = s
	m.mu.Unlock()

	logger.Debugf("SDK %s loaded and cached successfully\n", name)
	return s, nil
}

// ResolveVersion returns version, or the version the project config selects
// when version is empty. A project config that cannot be read is returned as
// an error rather than treated as having no version.
func (m *Manager) ResolveVersion(sdkName string, version sdk.Version) (sdk.Version, error) {
	resolved, _, err := m.ResolveVersionAndOptions(sdkName, version)
	return resolved, err
}

// ResolveVersionAndOptions is ResolveVersion that also returns the options of the
// project entry when the version comes from it. A version that is given has none.
func (m *Manager) ResolveVersionAndOptions(sdkName string, version sdk.Version) (sdk.Version, map[string]string, error) {
	if version == "" {
		// when version is empty, try to get version from workspace config
		workspaceConfig, err := m.RuntimeEnvContext.LoadVfoxTomlByScope(env.Project)
		if err != nil {
			return "", nil, fmt.Errorf("failed to load workspace config: %w", err)
		}

		logger.Debugf("workspace config: %+v\n", workspaceConfig.GetAllTools())
		if config, ok := workspaceConfig.Tools.Get(sdkName); ok {
			return sdk.Version(config.Version), sdk.ToolOptions(config.Attr), nil
		}
	}
	return version, nil, nil
}

// VersionWithOptions returns the version that `vfox install --all` installs for
// sdkName, if its entry has options, and "" otherwise. `vfox install <sdk>@<version>`
// passes none, so it is not the command to suggest for that version.
func (m *Manager) VersionWithOptions(sdkName string) sdk.Version {
	chain, err := m.RuntimeEnvContext.LoadVfoxTomlChainByScopes(env.Global, env.Session, env.Project)
	if err != nil {
		return ""
	}
	requested, ok := chain.GetRequestedTool(sdkName)
	if !ok || len(sdk.ToolOptions(requested.Config.Attr)) == 0 {
		return ""
	}
	return sdk.Version(requested.Config.Version)
}

func (m *Manager) LookupSdkWithInstall(name string, autoConfirm bool) (sdk.Sdk, error) {
	return m.lookupSdkWithInstall(name, autoConfirm, false, "Use the -y flag to automatically install plugins in non-interactive environments")
}

// LookupSdkForSearch preserves the interactive install prompt. In a
// non-interactive shell, search can only suggest adding the plugin separately.
func (m *Manager) LookupSdkForSearch(name string) (sdk.Sdk, error) {
	return m.lookupSdkWithInstall(name, false, false, "Run 'vfox add <plugin-name>' first")
}

// LookupSdkForSearchNonInteractive is LookupSdkForSearch without the interactive
// install prompt, for machine-readable output such as `vfox search --json`.
func (m *Manager) LookupSdkForSearchNonInteractive(name string) (sdk.Sdk, error) {
	return m.lookupSdkWithInstall(name, false, true, "Run 'vfox add <plugin-name>' first")
}

func (m *Manager) lookupSdkWithInstall(name string, autoConfirm, nonInteractive bool, nonInteractiveHint string) (sdk.Sdk, error) {
	logger.Debugf("Looking up SDK with auto-install option: %s (autoConfirm=%v)\n", name, autoConfirm)

	source, err := m.LookupSdk(name)
	if err != nil {
		if errors.As(err, &NotFoundError{}) {
			logger.Debugf("SDK %s not found, attempting auto-install\n", name)

			if autoConfirm {
				fmt.Printf("[%s] not added yet, automatically proceeding with installation.\n", pterm.LightBlue(name))
			} else if nonInteractive || util.IsNonInteractiveTerminal() {
				return nil, cli.Exit(fmt.Sprintf("Plugin %s is not installed. %s", name, nonInteractiveHint), 1)
			} else {
				fmt.Printf("[%s] not added yet, confirm that you want to use [%s]? \n", pterm.LightBlue(name), pterm.LightRed(name))
				result, _ := printer.Confirm(pterm.DefaultInteractiveConfirm.
					WithTextStyle(&pterm.ThemeDefault.DefaultText).
					WithConfirmStyle(&pterm.ThemeDefault.DefaultText).
					WithRejectStyle(&pterm.ThemeDefault.DefaultText).
					WithDefaultText("Please confirm"), "")
				if !result {
					return nil, cli.Exit(fmt.Sprintf("Plugin %s is not installed. Installation cancelled by user", name), 1)
				}
			}
			// TODO: need to optimize
			logger.Debugf("Fetching plugin manifest for: %s\n", name)
			manifest, err := m.fetchPluginManifest(m.GetRegistryAddress(strings.ToLower(name) + ".json"))
			if err != nil {
				if errors.Is(err, ErrManifestNotFound) {
					return nil, fmt.Errorf("[%s] not found in remote registry, please check the name", pterm.LightRed(name))
				}
				return nil, err
			}
			logger.Debugf("Adding plugin: %s (downloadUrl=%s)\n", manifest.Name, util.RedactSourceURL(manifest.DownloadUrl))
			if _, err = m.add(manifest.Name, "", "", manifest, false); err != nil {
				return nil, err
			}
			return m.LookupSdk(manifest.Name)
		}
		return nil, fmt.Errorf("%s not supported, error: %w", name, err)
	} else {
		logger.Debugf("SDK %s already installed\n", name)
		return source, nil
	}
}

// LookupRemovable is LookupSdk for what works without the plugin's hooks: a
// plugin that is installed but does not load is found too.
func (m *Manager) LookupRemovable(name string) (sdk.Removable, error) {
	source, _, err := m.lookupRemovable(name)
	return source, err
}

// lookupRemovable also returns why the plugin does not load, nil if it does.
func (m *Manager) lookupRemovable(name string) (source sdk.Removable, loadErr, err error) {
	source, err = m.LookupSdk(name)
	if err == nil {
		return source, nil, nil
	}
	if !plugin.IsValidName(name) || errors.As(err, &NotFoundError{}) {
		return nil, nil, err
	}
	logger.Debugf("Plugin %s does not load: %v\n", name, err)
	pluginPath := plugin.DirPath(m.RuntimeEnvContext.PathMeta.Shared.Plugins, name)
	return sdk.NewUnloadedSdk(m.RuntimeEnvContext, pluginPath), err, nil
}

func (m *Manager) LoadAllSdk() ([]sdk.Sdk, error) {
	return m.loadAllSdk(false, nil)
}

// LoadAllSdkForCurrent reuses plugins opened during legacy file discovery.
// Keep the fresh instances used by other callers, such as doctor.
func (m *Manager) LoadAllSdkForCurrent() ([]sdk.Sdk, error) {
	return m.loadAllSdk(true, nil)
}

// loadAllSdk leaves out an SDK whose plugin does not load, and hands it to
// onLoadError unless that is nil.
func (m *Manager) loadAllSdk(reuseOpen bool, onLoadError func(name, path string, err error)) ([]sdk.Sdk, error) {
	dir := m.RuntimeEnvContext.PathMeta.Shared.Plugins
	logger.Debugf("Loading all SDKs from: %s\n", dir)

	if !util.FileExists(dir) {
		logger.Debugf("Plugins directory does not exist: %s\n", dir)
		return []sdk.Sdk{}, nil // Return empty if shared root does not exist
	}

	files, err := os.ReadDir(dir)
	if err != nil {
		logger.Debugf("Failed to read plugins directory: %v\n", err)
		return nil, fmt.Errorf("read plugins directory error: %w", err)
	}

	sdkSlice := make([]sdk.Sdk, 0)

	for _, f := range files {
		sdkName := f.Name()
		normalizedName := strings.ToLower(sdkName)
		path := filepath.Join(dir, sdkName)

		if isPluginDir(path) {
			if reuseOpen {
				// Distinct directories can have the same lower-case name.
				if existing, _ := m.cachedSdk(normalizedName); existing != nil && existing.Metadata().PluginInstalledPath == path {
					sdkSlice = append(sdkSlice, existing)
					continue
				}
			}
			logger.Debugf("Loading SDK: %s from %s\n", sdkName, path)
			s, err := sdk.NewSdk(m.RuntimeEnvContext, path)
			if err == nil {
				sdkSlice = append(sdkSlice, s)

				// Add to cache with write lock
				m.mu.Lock()
				m.openSdks[normalizedName] = s
				m.mu.Unlock()

				logger.Debugf("SDK %s loaded successfully\n", sdkName)
			} else {
				logger.Debugf("Failed to load SDK %s: %v\n", sdkName, err)
				if onLoadError != nil {
					onLoadError(normalizedName, path, err)
				}
			}
		} else if strings.HasSuffix(sdkName, ".lua") {
			// Compatible with old format
			logger.Warnf("Found old plugin format: %s", path)
		}
	}

	sort.Slice(sdkSlice, func(i, j int) bool {
		return sdkSlice[j].Metadata().Name > sdkSlice[i].Metadata().Name
	})

	logger.Debugf("Loaded %d SDKs\n", len(sdkSlice))
	return sdkSlice, nil
}

// isPluginDir reports whether path is a directory or a link to one, also when the
// target of the link is gone. DirEntry.IsDir() is false for a symlink or junction.
func isPluginDir(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return env.IsDirSymlink(path)
	}
	return info.IsDir()
}

// PluginNames returns the names of the added plugins, sorted. It reads the plugin
// directory only, so it names a plugin that does not load too.
func (m *Manager) PluginNames() []string {
	dir := m.RuntimeEnvContext.PathMeta.Shared.Plugins
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if !plugin.IsValidName(entry.Name()) {
			continue
		}
		if isPluginDir(filepath.Join(dir, entry.Name())) {
			names = append(names, strings.ToLower(entry.Name()))
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

func (m *Manager) Close() {
	// Use write lock to ensure no other operations are in progress
	// while we're closing SDK handlers
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, handler := range m.openSdks {
		handler.Close()
	}
}

func (m *Manager) Remove(pluginName string) (err error) {
	logger.Debugf("Removing plugin: %s\n", pluginName)

	// TODO: check write permission
	source, loadErr, err := m.lookupRemovable(pluginName)
	if err != nil {
		logger.Debugf("Plugin %s not found: %v\n", pluginName, err)
		return err
	}

	// Claim the installation root (shared lock + migrated-root check, as
	// Uninstall does) before clearing config or deleting the plugin or SDK
	// directory, so a removal cannot race with or write under a migrating root.
	installsRoot := m.RuntimeEnvContext.PathMeta.Shared.Installs
	rootLock, err := sdk.ClaimSdkRootLock(installsRoot, m.RuntimeEnvContext.PathMeta.Shared.DirAuth())
	if err != nil {
		return fmt.Errorf("cannot remove %s: %w", pluginName, err)
	}
	defer func() { err = errors.Join(err, rootLock.Close()) }()

	sdkMetadata := source.Metadata()
	if err := checkSdkNotMovedByInterruptedMigration(installsRoot, sdkMetadata); err != nil {
		return fmt.Errorf("cannot remove %s: %w", pluginName, err)
	}

	preparedUnuse, err := source.PrepareUnuse(env.Global)
	if err != nil {
		logger.Debugf("Failed to prepare unuse for plugin %s: %v\n", pluginName, err)
		return err
	}

	m.mu.Lock()
	delete(m.openSdks, strings.ToLower(pluginName))
	m.mu.Unlock()
	source.Close()

	// Clear the global config entry before deleting anything so a config save failure loses neither plugin nor SDK.
	if err = preparedUnuse.ClearConfig(); err != nil {
		logger.Debugf("Failed to unuse plugin %s: %v\n", pluginName, err)
		return err
	}

	linked := env.IsDirSymlink(sdkMetadata.PluginInstalledPath)
	pterm.Printf("Removing %s plugin...\n", sdkMetadata.PluginInstalledPath)
	logger.Debugf("Removing plugin directory: %s\n", sdkMetadata.PluginInstalledPath)
	err = os.RemoveAll(sdkMetadata.PluginInstalledPath)
	if err != nil {
		logger.Debugf("Failed to remove plugin directory: %v\n", err)
		if restoreErr := preparedUnuse.RestoreConfig(); restoreErr != nil {
			return fmt.Errorf("remove failed, err: %w (failed to restore global config; the global version was cleared: %v)", err, restoreErr)
		}
		return fmt.Errorf("remove failed, err: %w", err)
	}
	preparedUnuse.CleanLinks()
	pterm.Printf("Unset %s successfully.\n", pterm.LightGreen(sdkMetadata.Name))

	pterm.Printf("Removing %s sdk...\n", sdkMetadata.SdkInstalledPath)
	logger.Debugf("Removing SDK directory: %s\n", sdkMetadata.SdkInstalledPath)
	if err = util.RemoveTree(sdkMetadata.SdkInstalledPath); err != nil {
		logger.Debugf("Failed to remove SDK directory: %v\n", err)
		return err
	}
	// clear legacy filenames
	if loadErr != nil || linked || len(sdkMetadata.PluginMetadata.LegacyFilenames) > 0 {
		logger.Debugf("Clearing legacy filenames for: %s\n", sdkMetadata.Name)
		err = m.editLegacyFileRecord(func(lfr *pathmeta.FileRecord) {
			deleteLegacyRecord(lfr, sdkMetadata.Name)
			// A plugin an older vfox kept beside this one in another case still
			// reads its legacy files.
			if util.FileExists(plugin.DirPath(m.RuntimeEnvContext.PathMeta.Shared.Plugins, sdkMetadata.Name)) {
				lfr.Record[sdkMetadata.Name] = "true"
			}
		})
		if err != nil {
			return fmt.Errorf("remove legacy filenames failed: %w", err)
		}
	}
	pterm.Printf("Remove %s plugin successfully! \n", pterm.LightGreen(pluginName))
	logger.Debugf("Plugin %s removed successfully\n", pluginName)
	return nil
}

func (m *Manager) Update(pluginName string) error {
	logger.Debugf("Updating plugin: %s\n", pluginName)

	source, loadErr, err := m.lookupRemovable(pluginName)
	if err != nil {
		logger.Debugf("Plugin %s not found: %v\n", pluginName, err)
		return fmt.Errorf("%s plugin not installed", pluginName)
	}
	sdkMetadata := source.Metadata()
	// Updating would replace the link with a copy of the release.
	if path := sdkMetadata.PluginInstalledPath; env.IsDirSymlink(path) {
		if loadErr != nil {
			return fmt.Errorf("%s plugin does not load, %s: %w", pluginName, pluginRepair(sdkMetadata.Name, path), loadErr)
		}
		return fmt.Errorf("%s plugin not updated, its directory %s is a link, update the plugin it leads to", pluginName, path)
	}
	pterm.Printf("Checking plugin manifest...\n")
	pluginMetadata := sdkMetadata.PluginMetadata
	downloadUrl, manifest, err := m.findUpdate(pluginName, pluginMetadata)
	if err != nil {
		return err
	}
	if downloadUrl == "" && manifest == nil {
		if loadErr != nil {
			return fmt.Errorf("%s plugin does not load and is not in the registry, %s: %w", pluginName, pluginRepair(sdkMetadata.Name, sdkMetadata.PluginInstalledPath), loadErr)
		}
		return fmt.Errorf("%s plugin not support update", pluginName)
	}
	// The version of a plugin that does not load is unknown.
	if manifest != nil && loadErr == nil && util.CompareVersion(manifest.Version, pluginMetadata.Version) <= 0 {
		pterm.Printf("%s is already the latest version\n", pterm.LightBlue(pluginName))
		return nil
	}
	logger.Debugf("Installing plugin update from: %s\n", util.RedactSourceURL(downloadUrl))
	tempPlugin, err := m.installPluginToTemp(downloadUrl, manifest)
	if err != nil {
		logger.Debugf("Failed to install plugin to temp: %v\n", err)
		return err
	}
	defer func() {
		_ = os.RemoveAll(tempPlugin.InstalledPath)
		tempPlugin.Close()
	}()
	if loadErr == nil && util.CompareVersion(tempPlugin.Version, pluginMetadata.Version) <= 0 {
		pterm.Printf("%s is already the latest version\n", pterm.Blue(pluginName))
		return nil
	}
	success := false
	finish, err := backupPluginDir(sdkMetadata.PluginInstalledPath)
	if err != nil {
		return err
	}
	defer func() { finish(success) }()
	logger.Debugf("Moving updated plugin from %s to %s\n", tempPlugin.InstalledPath, sdkMetadata.PluginInstalledPath)
	if err = util.MovePath(tempPlugin.InstalledPath, sdkMetadata.PluginInstalledPath); err != nil {
		return fmt.Errorf("update %s plugin failed, err: %w", pluginName, err)
	}
	m.matchPluginsDirMode(sdkMetadata.PluginInstalledPath)

	// update legacy filenames
	if len(tempPlugin.LegacyFilenames) != len(pluginMetadata.LegacyFilenames) {
		logger.Debugf("Update legacy filenames for %s plugin, from: %+v to: %+v \n", pluginName, pluginMetadata.LegacyFilenames, tempPlugin.LegacyFilenames)
		err = m.editLegacyFileRecord(func(lfr *pathmeta.FileRecord) {
			deleteLegacyRecord(lfr, sdkMetadata.Name)
			lfr.Record[sdkMetadata.Name] = "true"
		})
		if err != nil {
			return fmt.Errorf("update legacy filenames failed: %w", err)
		}
	}
	success = true

	tempPlugin.ShowNotes()

	pterm.Printf("Update %s plugin successfully! version: %s \n", pterm.Green(pluginName), pterm.Blue(tempPlugin.Version))
	logger.Debugf("Plugin %s updated to version %s\n", pluginName, tempPlugin.Version)

	// It's probably an old format plugin, just a reminder.
	if tempPlugin.UpdateUrl != "" && tempPlugin.ManifestUrl != "" {
		pterm.Printf("%s\n", pterm.LightYellow("This plugin maybe an old format plugin, please update this plugin again!"))
	}

	return nil
}

// findUpdate finds where a plugin is updated from, in this order: updateUrl >
// registry > manifestUrl. An updateUrl comes without a manifest, so only the
// other two tell a version and a sha256. Without an error, an empty downloadUrl
// and a nil manifest mean that the plugin has none of the three.
func (m *Manager) findUpdate(pluginName string, metadata *plugin.Metadata) (downloadUrl string, manifest *RegistryPluginManifest, err error) {
	if metadata.UpdateUrl != "" {
		return metadata.UpdateUrl, nil, nil
	}
	address := m.GetRegistryAddress(metadata.Name + ".json")
	logger.Debugf("Fetching plugin %s from %s...\n", pluginName, util.RedactSourceURL(address))
	manifest, err = m.fetchPluginManifest(address)
	if errors.Is(err, ErrManifestNotFound) {
		if metadata.ManifestUrl == "" {
			return "", nil, nil
		}
		// A plugin installed from outside the registry is updated from the
		// manifest its manifestUrl points to.
		logger.Debugf("Fetching plugin %s from %s...\n", pluginName, util.RedactSourceURL(metadata.ManifestUrl))
		manifest, err = m.fetchPluginManifest(metadata.ManifestUrl)
	}
	if err != nil {
		return "", nil, err
	}
	return manifest.DownloadUrl, manifest, nil
}

// UpdateCheck is what CheckUpdate found out about an added plugin.
type UpdateCheck struct {
	Name    string
	Version string // the added version, "" if the plugin does not load
	Linked  bool   // the plugin directory is a link, nothing was looked up
	// Latest is the version of the manifest that Update would use. It is "" for
	// a linked plugin, and when there is no manifest that tells a version.
	Latest       string
	HasUpdateUrl bool // Update would download the plugin from its updateUrl
}

// Newer reports whether Update would replace the plugin with Latest. The version
// of a plugin that does not load is unknown, so any version replaces it.
func (c UpdateCheck) Newer() bool {
	return c.Latest != "" && (c.Version == "" || util.CompareVersion(c.Latest, c.Version) > 0)
}

// CheckUpdate looks up the version Update would update a plugin to. It downloads
// no plugin and changes nothing. With an error from the lookup, the result still
// names the plugin and its added version.
func (m *Manager) CheckUpdate(pluginName string) (UpdateCheck, error) {
	source, _, err := m.lookupRemovable(pluginName)
	if err != nil {
		logger.Debugf("Plugin %s not found: %v\n", pluginName, err)
		return UpdateCheck{Name: pluginName}, fmt.Errorf("%s plugin not installed", pluginName)
	}
	metadata := source.Metadata()
	check := UpdateCheck{
		Name:         metadata.Name,
		Version:      metadata.PluginMetadata.Version,
		Linked:       env.IsDirSymlink(metadata.PluginInstalledPath),
		HasUpdateUrl: metadata.PluginMetadata.UpdateUrl != "",
	}
	if check.Linked {
		return check, nil
	}
	_, manifest, err := m.findUpdate(pluginName, metadata.PluginMetadata)
	if err != nil {
		return check, err
	}
	if manifest != nil {
		if manifest.Version == "" {
			return check, errors.New("the manifest has no version")
		}
		check.Latest = manifest.Version
	}
	return check, nil
}

// pluginBackupSuffix ends the name of the directory backupPluginDir moves a plugin to.
const pluginBackupSuffix = "-bak"

// backupPluginDir moves the directory of an installed plugin aside for the one
// that replaces it. finish ends the replacement: it deletes the old directory,
// or puts it back if the replacement failed.
func backupPluginDir(installedPath string) (finish func(success bool), err error) {
	backupPath := installedPath + pluginBackupSuffix
	logger.Debugf("Backup %s plugin to %s \n", installedPath, backupPath)
	if err := os.Rename(installedPath, backupPath); err != nil {
		if util.FileExists(backupPath) {
			return nil, fmt.Errorf("backup %s plugin failed, %s is in the way, delete it if an earlier replacement left it there: %w", installedPath, backupPath, err)
		}
		return nil, fmt.Errorf("backup %s plugin failed, err: %w", installedPath, err)
	}
	return func(success bool) {
		if success {
			logger.Debugf("Removing backup: %s\n", backupPath)
			if err := util.RemoveTree(backupPath); err != nil {
				pterm.Warning.Printf("Failed to delete the old plugin, delete %s by hand: %v\n", backupPath, err)
			}
			return
		}
		logger.Debugf("Restoring from backup: %s\n", backupPath)
		err := util.RemoveTree(installedPath)
		if err == nil {
			err = os.Rename(backupPath, installedPath)
		}
		if err != nil {
			pterm.Warning.Printf("Failed to put the old plugin back, move %s to %s by hand: %v\n", backupPath, installedPath, err)
		}
	}, nil
}

// PluginManifest returns the registry manifest of a plugin that is not added
// yet: where adding it would download the plugin from and what it requires. It
// does not add the plugin or run its code.
func (m *Manager) PluginManifest(name string) (*RegistryPluginManifest, error) {
	return m.fetchPluginManifest(m.GetRegistryAddress(strings.ToLower(name) + ".json"))
}

// fetchPluginManifest fetch plugin from registry by manifest url
func (m *Manager) fetchPluginManifest(url string) (*RegistryPluginManifest, error) {
	logger.Debugf("Fetching plugin manifest from: %s\n", util.RedactSourceURL(url))

	client, err := m.RuntimeEnvContext.HttpClient()
	if err != nil {
		return nil, fmt.Errorf("fetch manifest error: %w", err)
	}
	resp, err := client.Get(url)
	if err != nil {
		err = util.RedactError(err)
		logger.Debugf("Failed to fetch manifest: %v\n", err)
		return nil, fmt.Errorf("fetch manifest error: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		logger.Debugf("Manifest not found (404): %s\n", util.RedactSourceURL(url))
		return nil, ErrManifestNotFound
	}
	if resp.StatusCode != http.StatusOK {
		logger.Debugf("Unexpected status code %d when fetching manifest\n", resp.StatusCode)
		return nil, fmt.Errorf("fetch manifest error, status code: %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		logger.Debugf("Failed to read manifest body: %v\n", err)
		return nil, fmt.Errorf("fetch manifest error: %w", err)
	}
	var plugin RegistryPluginManifest
	if err = json.Unmarshal(body, &plugin); err != nil {
		logger.Debugf("Failed to parse manifest JSON: %v\n", err)
		return nil, fmt.Errorf("parse plugin error: %w", err)
	}
	logger.Debugf("Manifest found, name: %s, version: %s,  downloadUrl: %s \n", plugin.Name, plugin.Version, util.RedactSourceURL(plugin.DownloadUrl))

	// Check if the plugin is compatible with the current runtime
	if plugin.MinRuntimeVersion != "" && util.CompareVersion(plugin.MinRuntimeVersion, RuntimeVersion) > 0 {
		logger.Debugf("Plugin requires vfox >= %s, current version: %s\n", plugin.MinRuntimeVersion, RuntimeVersion)
		return nil, fmt.Errorf("check failed: this plugin is not compatible with current vfox (>= %s), please upgrade vfox version to latest", pterm.LightRed(plugin.MinRuntimeVersion))
	}
	plugin.DownloadUrl = m.RuntimeEnvContext.UserConfig.GitHub.DownloadURL(plugin.DownloadUrl)
	return &plugin, nil
}

// pluginSourceExt returns the .lua or .zip extension from an HTTP(S) URL's
// parsed path when present (so query parameters like ?raw=true do not break
// installs), and otherwise falls back to filepath.Ext to preserve existing
// query-encoded filename handling.
func pluginSourceExt(source string) string {
	if strings.HasPrefix(source, "https://") || strings.HasPrefix(source, "http://") {
		if u, err := url.Parse(source); err == nil {
			normalized := strings.ReplaceAll(u.Path, "\\", "/")
			if ext := stdpath.Ext(normalized); ext == ".lua" || ext == ".zip" {
				return ext
			}
		}
	}
	return filepath.Ext(source)
}

// pluginFileName derives the local file name of a downloaded plugin from the
// path of its URL, so a query is never printed or written to disk. The last
// element of the URL path is used only when it ends with the resolved source
// extension and contains no characters unsafe for filenames; otherwise the name
// falls back to "plugin" plus a safe extension.
func pluginFileName(downloadUrl string) string {
	ext := pluginSourceExt(downloadUrl)
	if u, err := url.Parse(downloadUrl); err == nil {
		normalized := strings.ReplaceAll(u.Path, "\\", "/")
		if name := stdpath.Base(normalized); isSafePluginFileName(name) && strings.HasSuffix(name, ext) {
			return name
		}
	}
	if !isSafePluginFileName("plugin" + ext) {
		return "plugin"
	}
	return "plugin" + ext
}

func isSafePluginFileName(name string) bool {
	if name == "" || name == "." || name == ".." || name == "/" || filepath.VolumeName(name) != "" {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"|?*`, r) {
			return false
		}
	}
	base, _, _ := strings.Cut(name, ".")
	return !isWindowsReservedDeviceName(base)
}

func isWindowsReservedDeviceName(base string) bool {
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL",
		"COM0", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"COM\u00b9", "COM\u00b2", "COM\u00b3",
		"LPT0", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"LPT\u00b9", "LPT\u00b2", "LPT\u00b3":
		return true
	default:
		return false
	}
}

// downloadPlugin downloads a plugin archive from downloadUrl into a private
// vfox-dl-* subdirectory under User.Temp.
func (m *Manager) downloadPlugin(downloadUrl string) (string, error) {
	logger.Debugf("Downloading plugin from: %s\n", util.RedactSourceURL(downloadUrl))

	req, err := http.NewRequest("GET", downloadUrl, nil)
	if err != nil {
		err = util.RedactError(err)
		logger.Debugf("Failed to create HTTP request: %v\n", err)
		return "", err
	}
	client, err := m.RuntimeEnvContext.HttpClient()
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			var netErr net.Error
			if errors.As(urlErr.Err, &netErr) && netErr.Timeout() {
				logger.Debugf("Request timeout when downloading plugin\n")
				return "", errors.New("request timeout")
			}
		}
		err = util.RedactError(err)
		logger.Debugf("Failed to download plugin: %v\n", err)
		return "", err
	}

	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		logger.Debugf("Plugin not found (404): %s\n", util.RedactSourceURL(downloadUrl))
		return "", fmt.Errorf("plugin not found at %s", util.RedactSourceURL(downloadUrl))
	}

	if err = util.UnexpectedStatusError(resp, downloadUrl); err != nil {
		logger.Debugf("Unexpected HTTP status when downloading plugin: %v\n", err)
		return "", err
	}

	fileName := pluginFileName(downloadUrl)
	tempRoot := m.RuntimeEnvContext.PathMeta.User.Temp
	if tempRoot == "" {
		tempRoot = os.TempDir()
	}
	if err := os.MkdirAll(tempRoot, pathmeta.ReadWriteAuth); err != nil {
		return "", err
	}
	dlDir, err := os.MkdirTemp(tempRoot, "vfox-dl-")
	if err != nil {
		return "", err
	}
	keepFile := false
	defer func() {
		if !keepFile {
			// Best-effort cleanup of the partial download dir; any leftover
			// vfox-dl-* entry stays under User.Temp until CleanTmp sweeps
			// directories older than 24 hours.
			_ = os.RemoveAll(dlDir)
		}
	}()
	path := filepath.Join(dlDir, fileName)
	logger.Debugf("Saving plugin to: %s\n", path)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		logger.Debugf("Failed to create file: %v\n", err)
		return "", err
	}
	fmt.Printf("Downloading %s... \n", fileName)
	_, err = io.Copy(f, resp.Body)
	closeErr := f.Close()
	if err != nil {
		logger.Debugf("Failed to write plugin file: %v\n", err)
		return "", err
	}
	if closeErr != nil {
		logger.Debugf("Failed to close plugin file: %v\n", closeErr)
		return "", closeErr
	}
	keepFile = true
	logger.Debugf("Plugin downloaded successfully: %s\n", path)
	return path, nil
}

// NormalizePluginName returns the installed plugin name for an add argument,
// stripping any legacy "<category>/" prefix.
func NormalizePluginName(name string) string {
	if strings.Contains(name, "/") {
		return strings.Split(name, "/")[1]
	}
	return name
}

// dirNotReadableError reports a directory the user running vfox can write to
// but cannot list. It is kept apart from a plain permission error so the
// caller can report a read failure instead of a write failure.
type dirNotReadableError struct {
	err error
}

func (e *dirNotReadableError) Error() string { return e.err.Error() }
func (e *dirNotReadableError) Unwrap() error { return e.err }

// ensureManageableDir verifies that vfox can install into dir and manage what it
// installs there. Listing matters as much as writing: `vfox remove` calls
// os.RemoveAll on the plugin directory, and the standard library opens the
// plugin home read-only before unlinking an entry, while `vfox list` reads the
// home directly. A home the user running vfox cannot read would therefore
// strand every plugin installed in it, so Add refuses the install before
// anything is downloaded or moved into place.
func ensureManageableDir(dir string, mode os.FileMode) error {
	if err := os.MkdirAll(dir, mode); err != nil {
		return err
	}
	if err := ensureReadableDir(dir); err != nil {
		return err
	}
	probe, err := os.CreateTemp(dir, ".vfox-write-check-*")
	if err != nil {
		return err
	}
	probePath := probe.Name()
	if err := probe.Close(); err != nil {
		if removeErr := os.Remove(probePath); removeErr != nil && !os.IsNotExist(removeErr) {
			logger.Debugf("remove plugin directory probe %s failed: %v\n", probePath, removeErr)
		}
		return err
	}
	if err := os.Remove(probePath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ensureReadableDir opens dir and reads one entry, exercising the same
// permission the listing and removal paths need. An empty directory is fine.
func ensureReadableDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return &dirNotReadableError{err: err}
	}
	defer func() {
		// The permission check already happened; a close failure on a
		// read-only directory handle carries no useful signal.
		_ = f.Close()
	}()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return &dirNotReadableError{err: err}
	}
	return nil
}

func unwrapPathError(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func preparePluginDirError(pluginsDir string, err error) error {
	reason := unwrapPathError(err)
	verb := "failed"
	var notReadable *dirNotReadableError
	switch {
	case errors.As(err, &notReadable):
		// Only a permission error means the directory is unreadable; any
		// other failure from Open or Readdirnames keeps the generic wording.
		if errors.Is(err, fs.ErrPermission) {
			verb = "is not readable"
		}
	case errors.Is(err, fs.ErrPermission):
		verb = "is not writable"
	}
	if vfoxHome := env.GetVfoxHome(); vfoxHome != "" {
		return fmt.Errorf("prepare plugin directory %s (%s=%s) %s: %w", pluginsDir, env.HomeFromEnv, vfoxHome, verb, reason)
	}
	return fmt.Errorf("prepare plugin directory %s %s: %w", pluginsDir, verb, reason)
}

// matchPluginsDirMode gives an installed plugin directory the plugin home's
// permission bits. The staging directory comes from os.MkdirTemp, whose mode
// is 0700: moved into place as is, it locks out every other user sharing the
// VFOX_HOME. Applied after the move, because a cross-filesystem move copies
// the tree through os.MkdirAll, whose mode the umask masks back down.
func (m *Manager) matchPluginsDirMode(path string) {
	pluginsDir := m.RuntimeEnvContext.PathMeta.Shared.Plugins
	if info, err := os.Stat(pluginsDir); err == nil {
		if chmodErr := os.Chmod(path, info.Mode().Perm()); chmodErr != nil {
			logger.Debugf("Failed to set directory permissions %v on %s: %v\n", info.Mode().Perm(), path, chmodErr)
		}
		// A moved-in plugin keeps its creator group (rename does not inherit
		// the setgid parent group); inherit the plugin/ group best-effort so
		// other group members can update or remove it. Runs whether or not
		// the chmod above succeeded.
		_ = util.InheritGroupAll(path, pluginsDir)
	}
}

// Add a plugin to plugin home directory and return the name it was installed under.
// 1. If the plugin is an official plugin, fetch the plugin manifest from the registry.
// 2. If the plugin is a custom plugin, install the plugin from the specified URL.
// 3. Validate the plugin and install it to the plugin home directory.
// examples:
//
//	vfox add nodejs
//	vfox add --alias node nodejs
//	vfox add --source /path/to/plugin.zip
//	vfox add --source /path/to/plugin.zip --alias node [nodejs]
//
// A plugin that is installed but does not load is replaced: its installed
// versions stay, which Remove would delete.
func (m *Manager) Add(pluginName, url, alias string) (string, error) {
	return m.add(pluginName, url, alias, nil, false)
}

// AddOrReplace is Add, except that it also replaces a plugin that loads, with a
// plugin of any version. The installed versions, the selections and the aliases
// stay, and the old plugin does too if the new one cannot be added.
func (m *Manager) AddOrReplace(pluginName, url, alias string) (string, error) {
	return m.add(pluginName, url, alias, nil, true)
}

// add is Add for callers that may have fetched the registry manifest already.
// A nil manifest is fetched when url is empty. replaceLoaded allows it to
// replace a plugin that loads.
func (m *Manager) add(pluginName, url, alias string, manifest *RegistryPluginManifest, replaceLoaded bool) (string, error) {
	logger.Debugf("Adding plugin: name=%s, url=%s, alias=%s\n", pluginName, util.RedactSourceURL(url), alias)

	// Without a source the name picks the plugin in the registry; an empty one
	// would ask the registry for "/.json".
	if pluginName == "" && url == "" {
		return "", fmt.Errorf("invalid arguments: a plugin name or --source is required")
	}

	// For compatibility with older versions of plugin names <category>/<plugin-name>
	if normalized := NormalizePluginName(pluginName); normalized != pluginName {
		if normalized == "" {
			return "", fmt.Errorf("invalid plugin name %q: name must start with a letter and contain only letters, digits, underscores, or hyphens", pluginName)
		}
		pluginName = normalized
		logger.Debugf("Normalized plugin name to: %s\n", pluginName)
	}
	// The registry and the plugin home use lower case names.
	pluginName = strings.ToLower(pluginName)
	pluginPath := url
	pname := pluginName
	if len(alias) > 0 {
		if !plugin.IsValidName(alias) {
			return "", fmt.Errorf("invalid plugin alias %q: name must start with a letter and contain only letters, digits, underscores, or hyphens", alias)
		}
		pname = alias
		logger.Debugf("Using alias: %s\n", alias)
	} else if pname != "" && !plugin.IsValidName(pname) {
		return "", fmt.Errorf("invalid plugin name %q: name must start with a letter and contain only letters, digits, underscores, or hyphens", pname)
	}
	var installPath string
	pluginsDir := m.RuntimeEnvContext.PathMeta.Shared.Plugins
	// When the target plugin name is known up front, check existence and plugin/
	// writability before downloading. Unnamed sources download into User.Temp first
	// so existing-plugin errors take precedence over read-only plugin/ probes.
	dirChecked := false
	replace := false
	var loaded sdk.Sdk // the plugin to replace, nil if it does not load
	if pname != "" {
		pname = strings.ToLower(pname)
		installPath = plugin.DirPath(pluginsDir, pname)
		if plugin.IsAdded(installPath) {
			logger.Debugf("Plugin %s already exists at: %s\n", pname, installPath)
			var err error
			if loaded, err = m.checkReplaceable(pname, installPath, replaceLoaded); err != nil {
				return "", err
			}
			replace = true
		}
		if err := ensureManageableDir(pluginsDir, m.RuntimeEnvContext.PathMeta.Shared.DirAuth()); err != nil {
			return "", preparePluginDirError(pluginsDir, err)
		}
		dirChecked = true
	}
	// official plugin
	if len(url) == 0 {
		if manifest == nil {
			fmt.Printf("Fetching %s manifest... \n", pterm.Green(pluginName))
			logger.Debugf("Fetching official plugin manifest for: %s\n", pluginName)
			var err error
			manifest, err = m.fetchPluginManifest(m.GetRegistryAddress(pluginName + ".json"))
			if err != nil {
				return "", err
			}
		}
		pluginPath = manifest.DownloadUrl
		logger.Debugf("Official plugin download URL: %s\n", util.RedactSourceURL(pluginPath))
	}
	logger.Debugf("Installing plugin to temp from: %s\n", util.RedactSourceURL(pluginPath))
	tempPlugin, err := m.installPluginToTemp(pluginPath, manifest)
	if err != nil {
		logger.Debugf("Failed to install plugin to temp: %v\n", err)
		return "", err
	}
	defer func() {
		_ = os.RemoveAll(tempPlugin.InstalledPath)
		tempPlugin.Close()
	}()
	// check plugin exist again as the plugin may be from custom source without plugin name and alias.
	if pname == "" {
		pname = strings.ToLower(tempPlugin.Name)
		installPath = plugin.DirPath(pluginsDir, pname)
		logger.Debugf("No plugin name provided, use %s as plugin name, installPath: %s\n", pname, installPath)
		if plugin.IsAdded(installPath) {
			var err error
			if loaded, err = m.checkReplaceable(pname, installPath, replaceLoaded); err != nil {
				return "", err
			}
			replace = true
		}
	}
	if !dirChecked {
		if err := ensureManageableDir(pluginsDir, m.RuntimeEnvContext.PathMeta.Shared.DirAuth()); err != nil {
			return "", preparePluginDirError(pluginsDir, err)
		}
	}
	success := false
	if replace {
		if loaded == nil {
			pterm.Printf("The installed %s plugin does not load, replacing it. The installed versions are kept.\n", pterm.LightGreen(pname))
		} else {
			pterm.Printf("Replacing %s plugin %s with %s. Installed versions are kept.\n", pterm.LightGreen(pname), loaded.Metadata().PluginMetadata.Version, tempPlugin.Version)
		}
		finish, err := backupPluginDir(installPath)
		if err != nil {
			return "", err
		}
		defer func() { finish(success) }()
	}
	logger.Debugf("Moving plugin from %s to %s\n", tempPlugin.InstalledPath, installPath)
	if err = util.MovePath(tempPlugin.InstalledPath, installPath); err != nil {
		logger.Debugf("Failed to move plugin: %v\n", err)
		return "", fmt.Errorf("install plugin error: %w", err)
	}
	m.matchPluginsDirMode(installPath)

	// set legacy filenames
	if replace || len(tempPlugin.LegacyFilenames) > 0 {
		logger.Debugf("Add legacy filenames for %s plugin, %+v \n", pname, tempPlugin.LegacyFilenames)
		err = m.editLegacyFileRecord(func(lfr *pathmeta.FileRecord) {
			if replace {
				deleteLegacyRecord(lfr, pname)
			}
			if len(tempPlugin.LegacyFilenames) > 0 {
				lfr.Record[pname] = "true"
			}
		})
		if err != nil {
			return "", fmt.Errorf("add legacy filenames failed: %w", err)
		}
	}
	success = true
	if loaded != nil {
		// The next lookup loads the plugin that is there now.
		m.mu.Lock()
		delete(m.openSdks, pname)
		m.mu.Unlock()
		loaded.Close()
	}

	pterm.Println("Plugin info:")
	pterm.Println("Name    ", "->", pterm.LightBlue(tempPlugin.Name))
	pterm.Println("Version ", "->", pterm.LightBlue(tempPlugin.Version))
	pterm.Println("Homepage", "->", pterm.LightBlue(tempPlugin.Homepage))
	pterm.Println("Desc    ", "->", pterm.LightBlue(tempPlugin.Description))

	tempPlugin.ShowNotes()

	pterm.Printf("Add %s plugin successfully! \n", pterm.LightGreen(pname))
	logger.Debugf("Plugin %s added successfully\n", pname)
	return pname, nil
}

// AddLink adds the plugin in dir by linking to it, so that vfox reads it in place.
// The plugin is called name, or PLUGIN.name if name is empty.
func (m *Manager) AddLink(dir, name string) (err error) {
	if name != "" && !plugin.IsValidName(name) {
		return fmt.Errorf("invalid plugin name %q: name must start with a letter and contain only letters, digits, underscores, or hyphens", name)
	}
	// Not filepath.Abs: in a directory reached through a symlink, it takes a ".."
	// to another directory than the one the system opens.
	target, err := env.AbsDirPathText(dir)
	if err != nil {
		return fmt.Errorf("cannot link %s: %w", dir, err)
	}
	source, err := m.loadCompatiblePlugin(target)
	if err != nil {
		return fmt.Errorf("cannot link %s: %w", target, err)
	}
	defer source.Close()

	if name == "" {
		name = source.Name
	}
	name = strings.ToLower(name)
	pluginsDir := m.RuntimeEnvContext.PathMeta.Shared.Plugins
	link := plugin.DirPath(pluginsDir, name)
	errAdded := fmt.Errorf("plugin named %s already exists, remove it first with `vfox remove %s`, which also removes its installed SDKs", name, name)
	if plugin.IsAdded(link) {
		return errAdded
	}
	if err := ensureManageableDir(pluginsDir, m.RuntimeEnvContext.PathMeta.Shared.DirAuth()); err != nil {
		return preparePluginDirError(pluginsDir, err)
	}
	if err := env.NewDirSymlink(target, link); err != nil {
		// Another vfox added a plugin of that name meanwhile.
		if errors.Is(err, fs.ErrExist) {
			return errAdded
		}
		return fmt.Errorf("cannot link %s: %w", target, err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, env.RemoveDirSymlink(link))
		}
	}()
	linked, err := m.loadCompatiblePlugin(link)
	if err != nil {
		return fmt.Errorf("cannot link %s: the plugin does not load through a link to this location, which on Windows cannot be on a network drive or share: %w", target, err)
	}
	linked.Close()

	// Recorded without legacy filenames too: an edit can declare them later.
	err = m.editLegacyFileRecord(func(lfr *pathmeta.FileRecord) {
		deleteLegacyRecord(lfr, name)
		lfr.Record[name] = "true"
	})
	if err != nil {
		return fmt.Errorf("add legacy filenames failed: %w", err)
	}
	pterm.Printf("Linked %s plugin to %s\n", pterm.LightGreen(name), target)
	return nil
}

// checkReplaceable returns nil if Add may replace the plugin installed as name
// at installPath: when it does not load, or when it does and replaceLoaded is
// set. It returns the plugin if it loads, and nil otherwise.
func (m *Manager) checkReplaceable(name, installPath string, replaceLoaded bool) (loaded sdk.Sdk, err error) {
	_, loadErr, err := m.lookupRemovable(name)
	if err != nil {
		return nil, err
	}
	isLink := env.IsDirSymlink(installPath)
	if loadErr != nil {
		if !m.isAddedPlugin(name, installPath) {
			return nil, fmt.Errorf("plugin named %s already exists", name)
		}
		// Replacing would put a copy in the place of the link.
		if isLink {
			return nil, fmt.Errorf("plugin named %s already exists, %s: %w", name, pluginRepair(name, installPath), loadErr)
		}
		return nil, nil
	}
	if replaceLoaded {
		if isLink {
			return nil, fmt.Errorf("plugin named %s already exists and is not replaced, %s is a link", name, installPath)
		}
		return m.LookupSdk(name)
	}
	if isLink {
		return nil, fmt.Errorf("plugin named %s already exists", name)
	}
	return nil, fmt.Errorf("plugin named %s already exists, use --replace to replace it and keep its installed versions", name)
}

// pluginRepair says how to repair the plugin called name in the directory path
// when it does not load. Add refuses to replace a link, see checkReplaceable.
func pluginRepair(name, path string) string {
	if env.IsDirSymlink(path) {
		if target, err := env.ReadDirSymlink(path); err == nil && !util.FileExists(path) {
			return fmt.Sprintf("put back the directory %s that the link %s leads to", target, path)
		}
		return fmt.Sprintf("correct the plugin that the link %s leads to", path)
	}
	return fmt.Sprintf("correct the plugin in %s, or add it again with `vfox add --source <url-or-path> %s`", path, name)
}

// installPluginToTemp install plugin from path that can be a local or remote file to temp dir.
// NOTE:
//
//	1.only support .lua or .zip file type plugin.
//	2.install plugin to temp dir first, then validate the plugin, if success, return *LuaPlugin
//	3.manifest is the one path was read from, or nil. When it records a sha256, the file is checked before it is unpacked.
func (m *Manager) installPluginToTemp(path string, manifest *RegistryPluginManifest) (*plugin.Wrapper, error) {
	logger.Debugf("Installing plugin to temp from: %s\n", util.RedactSourceURL(path))

	ext := pluginSourceExt(path)
	if ext != ".lua" && ext != ".zip" {
		// Print the extension of the redacted path: a source URL can carry
		// credentials or a query token that the message must not echo.
		shown := pluginSourceExt(util.RedactSourceURL(path))
		logger.Debugf("Unsupported plugin type: %s\n", shown)
		return nil, fmt.Errorf("unsupported %s type wrapper to install, only support .lua or .zip", shown)
	}
	localPath := path
	// remote file, download it first to local file.
	if strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://") {
		logger.Debugf("Plugin from: %s \n", util.RedactSourceURL(path))
		pluginPath, err := m.downloadPlugin(path)
		if err != nil {
			return nil, fmt.Errorf("download wrapper error: %w", err)
		}
		localPath = pluginPath
		defer func() {
			// Best-effort cleanup of the vfox-dl-* staging dir; if removal
			// fails, the archive stays in User.Temp until CleanTmp sweeps
			// entries older than 24 hours.
			_ = os.RemoveAll(filepath.Dir(localPath))
		}()
	}
	if manifest != nil && manifest.Sha256 != "" {
		if err := verifyPluginChecksum(localPath, manifest); err != nil {
			logger.Debugf("Failed to verify plugin: %v\n", err)
			return nil, err
		}
	}
	success := false
	tempInstallPath, err := os.MkdirTemp(m.RuntimeEnvContext.PathMeta.User.Temp, "vfox-")
	if err != nil {
		logger.Debugf("Failed to create temp directory: %v\n", err)
		return nil, fmt.Errorf("install wrapper error: %w", err)
	}
	logger.Debugf("Created temp install path: %s\n", tempInstallPath)
	defer func() {
		if !success {
			_ = os.RemoveAll(tempInstallPath)
		}
	}()
	// make a directory to store the wrapper and copy the wrapper file to main.lua
	if ext == ".lua" {
		logger.Debugf("Copying wrapper %s to %s \n", localPath, tempInstallPath)
		if err = util.CopyFile(localPath, filepath.Join(tempInstallPath, "main.lua")); err != nil {
			logger.Debugf("Failed to copy lua plugin: %v\n", err)
			return nil, fmt.Errorf("install wrapper error: %w", err)
		}
	} else {
		logger.Debugf("Unpacking wrapper %s to %s \n", localPath, tempInstallPath)
		// Without KeepModTimes: the env cache notices an updated plugin by its file times.
		if err = util.NewDecompressor(localPath).Decompress(tempInstallPath); err != nil {
			logger.Debugf("Failed to decompress plugin: %v\n", err)
			return nil, fmt.Errorf("install wrapper error: %w", err)
		}
	}

	// validate the wrapper
	fmt.Printf("Validating %s ...\n", localPath)
	logger.Debugf("Validating plugin at: %s\n", tempInstallPath)

	wrapper, err := m.loadCompatiblePlugin(tempInstallPath)
	if err != nil {
		return nil, err
	}

	success = true
	logger.Debugf("Plugin installed to temp successfully: %s\n", wrapper.Name)

	return wrapper, nil
}

// loadCompatiblePlugin loads and validates the plugin in dir and checks that this
// vfox is new enough for it.
func (m *Manager) loadCompatiblePlugin(dir string) (*plugin.Wrapper, error) {
	wrapper, err := plugin.CreatePlugin(dir, m.RuntimeEnvContext)
	if err != nil {
		logger.Debugf("Plugin validation failed: %v\n", err)
		return nil, fmt.Errorf("validate wrapper failed: %w", err)
	}
	// Check if the wrapper is compatible with the current runtime
	if wrapper.MinRuntimeVersion != "" && util.CompareVersion(wrapper.MinRuntimeVersion, RuntimeVersion) > 0 {
		logger.Debugf("Plugin requires vfox >= %s, current version: %s\n", wrapper.MinRuntimeVersion, RuntimeVersion)
		wrapper.Close()
		return nil, fmt.Errorf("check failed: this wrapper is not compatible with current vfox (>= %s), please upgrade vfox version to latest", pterm.LightRed(wrapper.MinRuntimeVersion))
	}
	return wrapper, nil
}

// verifyPluginChecksum reports an error unless the file at path has the sha256
// that the manifest records.
func verifyPluginChecksum(path string, manifest *RegistryPluginManifest) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("verify %s plugin error: %w", manifest.Name, err)
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	// A digest is often published in upper case, see shared.Checksum.
	if strings.EqualFold(actual, manifest.Sha256) {
		return nil
	}
	return fmt.Errorf("checksum mismatch for %s plugin: the manifest records sha256 %s, the downloaded file has %s", manifest.Name, manifest.Sha256, actual)
}

func (m *Manager) Available() (RegistryIndex, error) {
	client, err := m.RuntimeEnvContext.HttpClient()
	if err != nil {
		return nil, fmt.Errorf("get plugin index error: %w", err)
	}
	resp, err := client.Get(m.GetRegistryAddress("index.json"))
	if err != nil {
		return nil, fmt.Errorf("get plugin index error: %w", util.RedactError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get plugin index error, status code: %d", resp.StatusCode)
	}
	if str, err := io.ReadAll(resp.Body); err != nil {
		return nil, fmt.Errorf("read plugin index error: %w", err)
	} else {
		var index RegistryIndex
		err = json.Unmarshal(str, &index)
		if err != nil {
			return nil, fmt.Errorf("parse plugin index error: %w", err)
		}
		return index, nil
	}
}

func (m *Manager) CleanTmp() {
	// once per day
	cleanFlagPath := filepath.Join(m.RuntimeEnvContext.PathMeta.User.Temp, cleanupFlagFilename)
	if str, err := os.ReadFile(cleanFlagPath); err == nil {
		if i, err := strconv.ParseInt(string(str), 10, 64); err == nil && !util.IsBeforeToday(i) {
			return
		}
	}
	_ = os.WriteFile(cleanFlagPath, []byte(strconv.FormatInt(util.GetBeginOfToday(), 10)), os.ModePerm)

	procExists := make(map[string]struct{})

	if procList, err := process.Pids(); err == nil {
		for _, v := range procList {
			procExists[fmt.Sprintf("%d", v)] = struct{}{}
		}
	} else {
		return
	}

	dir, err := os.ReadDir(m.RuntimeEnvContext.PathMeta.User.Temp)
	if err == nil {
		const dlTmpPrefix = "vfox-dl-"
		cutoff := time.Now().Add(-24 * time.Hour)
		for _, file := range dir {
			if !file.IsDir() {
				continue
			}
			if strings.HasPrefix(file.Name(), dlTmpPrefix) {
				if info, infoErr := file.Info(); infoErr == nil && info.ModTime().Before(cutoff) {
					// Best-effort sweep of stale download staging dirs; entries locked
					// by another process stay under User.Temp for the next daily CleanTmp pass.
					_ = os.RemoveAll(filepath.Join(m.RuntimeEnvContext.PathMeta.User.Temp, file.Name()))
				}
				continue
			}
			dateStr, pid, ok := strings.Cut(file.Name(), "-")
			if !ok {
				continue
			}
			if _, ok = procExists[pid]; ok {
				continue
			}

			// Parse date string (format: YYYYMMDD) to check if it's before today
			// The new format is like "20260113-123"
			if len(dateStr) == 8 {
				// Parse YYYYMMDD format
				year, _ := strconv.ParseInt(dateStr[0:4], 10, 64)
				month, _ := strconv.ParseInt(dateStr[4:6], 10, 64)
				day, _ := strconv.ParseInt(dateStr[6:8], 10, 64)

				// Create a time object from the parsed date
				dirDate := time.Date(int(year), time.Month(month), int(day), 0, 0, 0, 0, time.Local)

				// Get today's date at midnight
				now := time.Now()
				today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)

				// If directory date is before today, remove it
				if dirDate.Before(today) {
					_ = os.RemoveAll(filepath.Join(m.RuntimeEnvContext.PathMeta.User.Temp, file.Name()))
				}
			} else {
				// Old format: try to parse as Unix timestamp
				i, err := strconv.ParseInt(dateStr, 10, 64)
				if err != nil {
					continue
				}
				if util.IsBeforeToday(i) {
					_ = os.RemoveAll(filepath.Join(m.RuntimeEnvContext.PathMeta.User.Temp, file.Name()))
				}
			}
		}
	}
}

func (m *Manager) GetRegistryAddress(uri string) string {
	userConfig := m.RuntimeEnvContext.UserConfig
	if userConfig.Registry.Address != "" {
		return userConfig.Registry.Address + "/" + uri
	}
	return pluginRegistryAddress + "/" + uri
}

// deleteLegacyRecord removes the plugin called name from the record whatever
// its case, as an older vfox recorded it under the spelling it was added with.
func deleteLegacyRecord(lfr *pathmeta.FileRecord, name string) {
	for key := range lfr.Record {
		if strings.EqualFold(key, name) {
			delete(lfr.Record, key)
		}
	}
}

func (m *Manager) editLegacyFileRecord(edit func(*pathmeta.FileRecord)) error {
	file := filepath.Join(m.RuntimeEnvContext.PathMeta.User.Home, ".legacy_filenames")
	lock, err := filelock.Acquire(file + ".lock")
	if err != nil {
		return fmt.Errorf("failed to lock .legacy_filenames file %s: %w", file, err)
	}
	defer func() { _ = lock.Close() }()

	lfr, err := m.loadLegacyFileRecord()
	if err != nil {
		return err
	}
	edit(lfr)
	return lfr.Save()
}

// loadLegacyFileRecord load legacy file record which store the sdk-name
func (m *Manager) loadLegacyFileRecord() (*pathmeta.FileRecord, error) {
	file := filepath.Join(m.RuntimeEnvContext.PathMeta.User.Home, ".legacy_filenames")
	logger.Debugf("Loading legacy file record %s \n", file)
	mapFile, err := pathmeta.NewFileRecord(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read .legacy_filenames file %s: %w", file, err)
	}
	return mapFile, nil
}

// ParseLegacyFile reports legacy versions for all registered SDKs, each with the file it is from.
func (m *Manager) ParseLegacyFile(dirPath string, output func(sdkname, version, file string)) error {
	return m.ParseLegacyFileForSDK(dirPath, "", output)
}

// ParseLegacyFileForSDK reports legacy versions for name, or all SDKs if name is empty.
func (m *Manager) ParseLegacyFileForSDK(dirPath, name string, output func(sdkname, version, file string)) error {
	return m.ParseLegacyFileForSDKWithErrors(dirPath, name, output, nil)
}

// ParseLegacyFileForSDKWithErrors also reports failures to an optional observer.
// A failure for one SDK does not stop discovery for the others.
func (m *Manager) ParseLegacyFileForSDKWithErrors(dirPath, name string, output func(sdkname, version, file string), onError func(sdkname string, err error)) error {
	// If the legacy version file is enabled, the legacy file will be parsed.
	if !m.RuntimeEnvContext.UserConfig.LegacyVersionFile.Enable {
		logger.Debugf("Legacy version file is disabled \n")
		return nil
	}
	legacyFileRecord, err := m.loadLegacyFileRecord()
	if err != nil {
		return err
	}
	logger.Debugf("Legacy file record: %+v \n", legacyFileRecord)

	// Use the same lookup key as LookupSdk, including for older mixed-case records.
	normalizedName := strings.ToLower(name)
	for sdkName := range m.legacyFileSdks(legacyFileRecord) {
		// LookupSdk initializes the plugin even if there is no legacy file.
		if normalizedName != "" && sdkName != normalizedName {
			continue
		}
		if s, err := m.LookupSdk(sdkName); err == nil {
			//The .tool-version in the current directory has the highest priority,
			//checking to see if the version information in the legacy file exists in the former,
			// and updating to the former record (Don’t fall into the file!) if it doesn't.
			if version, file, err := s.ParseLegacyFile(dirPath); err == nil && version != "" {
				logger.Debugf("Found %s@%s \n", s.Metadata().Name, version)
				output(s.Metadata().Name, string(version), file)
			} else if err != nil && onError != nil {
				onError(s.Metadata().Name, err)
			}
		}
	}
	return nil
}

// legacyFileSdks returns the lower-case names of the SDKs to ask about legacy files.
// The record is per user: with a shared VFOX_HOME it misses what other users added.
func (m *Manager) legacyFileSdks(record *pathmeta.FileRecord) map[string]struct{} {
	names := make(map[string]struct{}, len(record.Record))
	for name := range record.Record {
		names[strings.ToLower(name)] = struct{}{}
	}
	meta := m.RuntimeEnvContext.PathMeta
	if sameFile(meta.Shared.Root, meta.User.Home) {
		return names
	}
	entries, err := os.ReadDir(meta.Shared.Plugins)
	if err != nil {
		logger.Debugf("Failed to read plugins directory: %v\n", err)
		return names
	}
	for _, entry := range entries {
		// The old copy of a plugin that is being replaced is not an SDK to ask, and
		// a plugin without legacy files need not run in every `vfox env`.
		if strings.HasSuffix(entry.Name(), pluginBackupSuffix) ||
			!plugin.MayReadLegacyFiles(filepath.Join(meta.Shared.Plugins, entry.Name())) {
			continue
		}
		names[strings.ToLower(entry.Name())] = struct{}{}
	}
	return names
}

// NewSdkManager create a new SdkManager
func NewSdkManager() (*Manager, error) {
	return newSdkManager(false)
}

// NewReadOnlySdkManager is NewSdkManager for shell completion: it reads the same
// files and creates neither the directories of vfox nor the user's config.
func NewReadOnlySdkManager() (*Manager, error) {
	return newSdkManager(true)
}

func newSdkManager(readOnly bool) (*Manager, error) {
	newPathMeta, loadConfig := pathmeta.NewPathMeta, config.LoadConfigWithFallback
	if readOnly {
		newPathMeta, loadConfig = pathmeta.ReadPathMeta, config.ReadConfigWithFallback
	}
	vfoxHomeDir := env.GetVfoxHome()
	userHomeDir, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("get user home dir error: %w", err)
	}
	currentDir, wdErr := getWorkingDirectory()
	meta := newPathMeta(userHomeDir, vfoxHomeDir, currentDir, env.GetPid())

	// Load config with hierarchy: SharedRoot (VFOX_HOME) > User Home
	// Shared config has higher priority and overrides user config
	sharedConfigPath := filepath.Join(meta.Shared.Root, "config.yaml")
	userConfigPath := filepath.Join(meta.User.Home, "config.yaml")

	c, err := loadConfig(sharedConfigPath, userConfigPath)
	if err != nil {
		return nil, fmt.Errorf("load config failed: %w", err)
	}

	// Apply storage.sdkPath from config to PathMeta
	if c.Storage != nil && c.Storage.SdkPath != "" {
		if readOnly {
			meta.Shared.Installs = filepath.Clean(c.Storage.SdkPath)
		} else if err := meta.ApplyStoragePath(c.Storage.SdkPath); err != nil {
			return nil, fmt.Errorf("failed to apply storage path: %w", err)
		}
	}

	return &Manager{
		RuntimeEnvContext: &env.RuntimeEnvContext{
			UserConfig:        c,
			CurrentWorkingDir: currentDir,
			PathMeta:          meta,
			RuntimeVersion:    RuntimeVersion,
		},
		openSdks:      make(map[string]sdk.Sdk),
		workingDirErr: wdErr,
		// mu is intentionally zero-initialized (Go's zero-value mutex is ready to use)
	}, nil
}

// Getwd resolves the working directory; tests override it to simulate lookup failures.
var Getwd = os.Getwd

func getWorkingDirectory() (string, error) {
	wd, err := Getwd()
	if err != nil {
		logger.Debugf("get current working directory failed: %v\n", err)
		return "", err
	}
	return wd, nil
}
