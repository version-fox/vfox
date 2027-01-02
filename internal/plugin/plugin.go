/*
 *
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
 *
 */

package plugin

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pterm/pterm"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/util"
)

type (
	HookFunc struct {
		Name     string
		Required bool
		Filename string
		// MayBeField marks a name that plugins could use for a field or a module
		// of their own before vfox had the hook. A value that is not a function is
		// left to the plugin, which then has no such hook, instead of failing to
		// load, and the hook's file runs only when the hook is asked for.
		MayBeField bool
	}
	// Metadata represents the metadata of a plugin.
	Metadata struct {
		Name              string   `json:"name"`
		Version           string   `json:"version"`
		Description       string   `json:"description"`
		UpdateUrl         string   `json:"updateUrl"`
		ManifestUrl       string   `json:"manifestUrl"`
		Homepage          string   `json:"homepage"`
		License           string   `json:"license"`
		MinRuntimeVersion string   `json:"minRuntimeVersion"`
		Notes             []string `json:"notes"`
		LegacyFilenames   []string `json:"legacyFilenames"`
		// ShadowHints explain, per shadowing executable, how to get the SDK's
		// commands back in front of PATH. Optional.
		ShadowHints []ShadowHint `json:"shadowHints"`
		// Depends names the plugins whose SDKs this one needs at run time, in
		// lower case. It is read by dependsOf, which skips what is not usable: the
		// decoder would refuse the whole plugin. Optional.
		Depends []string `json:"-"`
		// CanSkipInstallerCleanup says that PreUninstall honors
		// ctx.skipInstallerCleanup. Only the value true counts, and any other one
		// must not fail the plugin, so the decoder does not read it. Optional.
		CanSkipInstallerCleanup bool `json:"-"`
	}

	// Plugin is the interface that all plugins must implement.
	Plugin interface {
		Available(ctx *AvailableHookCtx) ([]*AvailableHookResultItem, error)
		// AvailableEnv returns the environment variables the last Available
		// call read through os.getenv, including reads while the plugin was
		// loading. The result cache keys on them. The slice is a copy.
		AvailableEnv() []string
		PreInstall(ctx *PreInstallHookCtx) (*PreInstallHookResult, error)
		PostInstall(ctx *PostInstallHookCtx) error
		RollbackInstall(ctx *RollbackInstallHookCtx) error
		PostMigrate(ctx *PostMigrateHookCtx) error
		PreUninstall(ctx *PreUninstallHookCtx) error
		PreUse(ctx *PreUseHookCtx) (*PreUseHookResult, error)
		ParseLegacyFile(ctx *ParseLegacyFileHookCtx) (*ParseLegacyFileResult, error)
		EnvKeys(ctx *EnvKeysHookCtx) ([]*EnvKeysHookResultItem, error)
		Fingerprint(ctx *FingerprintHookCtx) (*FingerprintHookResult, error)
		Detect(ctx *DetectHookCtx) ([]*DetectHookResultItem, error)
		Paths(ctx *PathsHookCtx) (*PathsHookResult, error)
		HasFunction(name string) bool
		Close()
	}
)

var (
	// HookFuncMap is a map of built-in hook functions.
	HookFuncMap = map[string]HookFunc{
		"Available":       {Name: "Available", Required: true, Filename: "available"},
		"PreInstall":      {Name: "PreInstall", Required: true, Filename: "pre_install"},
		"EnvKeys":         {Name: "EnvKeys", Required: true, Filename: "env_keys"},
		"PostInstall":     {Name: "PostInstall", Required: false, Filename: "post_install"},
		"RollbackInstall": {Name: "RollbackInstall", Required: false, Filename: "rollback_install"},
		"PostMigrate":     {Name: "PostMigrate", Required: false, Filename: "post_migrate"},
		"PreUse":          {Name: "PreUse", Required: false, Filename: "pre_use"},
		"ParseLegacyFile": {Name: "ParseLegacyFile", Required: false, Filename: "parse_legacy_file"},
		"PreUninstall":    {Name: "PreUninstall", Required: false, Filename: "pre_uninstall"},
		"Fingerprint":     {Name: "Fingerprint", Required: false, Filename: "fingerprint"},
		"Detect":          {Name: "Detect", Required: false, Filename: "detect"},
		"Paths":           {Name: "Paths", Required: false, Filename: "paths", MayBeField: true},
	}

	// OptionalHooks names the hooks of HookFuncMap that a plugin may leave out,
	// in the order they are listed to users.
	OptionalHooks = []string{"PostInstall", "PreUse", "ParseLegacyFile", "PreUninstall", "Fingerprint", "Detect", "Paths", "PostMigrate", "RollbackInstall"}
)

// ShowNotes prints the notes of the plugin.
func (l *Metadata) ShowNotes() {
	// print some notes if there are
	if len(l.Notes) != 0 {
		fmt.Println(pterm.Yellow("Notes:"))
		fmt.Println("======")
		for _, note := range l.Notes {
			fmt.Println("  ", note)
		}
	}
}

func CreatePlugin(tempInstallPath string, runtimeEnvCtx *env.RuntimeEnvContext) (*Wrapper, error) {
	if isLuaPluginDir(tempInstallPath) {
		luaPlugin, err := NewLuaPlugin(tempInstallPath, runtimeEnvCtx)
		if err != nil {
			return nil, err
		}

		if err = luaPlugin.validate(); err != nil {
			luaPlugin.Close()
			return nil, err
		}

		return luaPlugin, nil
	}

	return nil, ErrPluginNotFound
}

// NewLuaPlugin creates a new LuaPlugin instance from the specified directory path.
// The plugin directory must meet one of the following conditions:
// - The directory must contain a metadata.lua file and a hooks directory that includes all must be implemented hook functions.
// - The directory contain a main.lua file that defines the plugin object and all hook functions.
func NewLuaPlugin(pluginDirPath string, ctx *env.RuntimeEnvContext) (*Wrapper, error) {
	plugin, metadata, err := CreateLuaPlugin(pluginDirPath, ctx)
	if err != nil {
		return nil, err
	}
	source := &Wrapper{
		metadata,
		plugin,
		pluginDirPath,
	}
	return source, nil
}

var validNamePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_\-]*$`)

// IsValidName reports whether name is a valid single plugin/alias identifier.
func IsValidName(name string) bool {
	// Start with a letter, followed by any number of letters, digits, underscores, or hyphens.
	return validNamePattern.MatchString(name)
}

// DirPath returns the directory of the plugin called name in pluginsDir.
// Plugins are added under their lower case name, but an older vfox kept the
// spelling it was given, so a directory that differs only in case is found too.
// A link whose target is gone is found like any other.
// When there is neither, it returns the lower case path.
func DirPath(pluginsDir, name string) string {
	path := filepath.Join(pluginsDir, strings.ToLower(name))
	if IsAdded(path) {
		return path
	}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return path
	}
	for _, entry := range entries {
		if !strings.EqualFold(entry.Name(), name) {
			continue
		}
		// DirEntry.IsDir() is false for a symlink or junction.
		dir := filepath.Join(pluginsDir, entry.Name())
		info, err := os.Stat(dir)
		if (err == nil && info.IsDir()) || (err != nil && env.IsDirSymlink(dir)) {
			return dir
		}
	}
	return path
}

// IsAdded reports whether there is a plugin at path, a result of DirPath. A link
// whose target is gone counts: that plugin does not load, but it is added.
func IsAdded(path string) bool {
	return util.FileExists(path) || env.IsDirSymlink(path)
}

// MayReadLegacyFiles reports whether the plugin in pluginDirPath names legacy
// version files, going by the text that defines PLUGIN and without running it.
func MayReadLegacyFiles(pluginDirPath string) bool {
	for _, name := range []string{"main.lua", "metadata.lua"} {
		if content, err := os.ReadFile(filepath.Join(pluginDirPath, name)); err == nil {
			return bytes.Contains(content, []byte("legacyFilenames"))
		}
	}
	return false
}

func isLuaPluginDir(pluginDirPath string) bool {
	metadataPath := filepath.Join(pluginDirPath, "metadata.lua")
	if util.FileExists(metadataPath) {
		return true
	}

	// legacy lua plugin
	hookPath := filepath.Join(pluginDirPath, "main.lua")
	return util.FileExists(hookPath)
}
