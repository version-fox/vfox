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

package pathmeta

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
)

// ConfigFileNames defines the config file names and their priority
var ConfigFileNames = []string{
	".vfox.toml", // priority 1
	"vfox.toml",  // priority 2
}

// ConfigFileError reports a version file (.vfox.toml, vfox.toml or
// .tool-versions) that exists but could not be loaded.
type ConfigFileError struct {
	Filename string
	Path     string
	Err      error
}

func (e *ConfigFileError) Error() string {
	return fmt.Sprintf("failed to load %s: %v", e.Filename, e.Err)
}

func (e *ConfigFileError) Unwrap() error { return e.Err }

// LoadConfig loads the config file from the specified directory
// Priority: .vfox.toml > vfox.toml > .tool-versions
// If .tool-versions is read, it will be automatically saved as .vfox.toml (without deleting the original file)
// That needs no lock: it only creates the file, and never replaces one that another process saved meanwhile.
// .tool-versions is only a source: the returned config always saves to a TOML file,
// even when nothing was migrated or .vfox.toml could not be written.
// pathmeta is not aware of scope, the caller should set it
func LoadConfig(dir string) (*VfoxToml, error) {
	config, err := loadConfigInternal(dir)
	if err != nil {
		return nil, err
	}

	// If .tool-versions was read, automatically migrate to .vfox.toml (silent)
	if isToolVersionsFile(config.Path) {
		err := migrateToVfoxToml(config, dir)
		if errors.Is(err, fs.ErrExist) {
			// Another process created the .vfox.toml since loadConfigInternal
			// looked for it, and may have changed the selections in it.
			if config, err = loadConfigInternal(dir); err != nil {
				return nil, err
			}
		} else if err != nil {
			logger.Debugf("Failed to migrate .tool-versions to .vfox.toml: %v", err)
			// Migration failure doesn't block the flow, return in-memory config
		}
		// Point the config at the TOML file even when there was nothing to
		// migrate or the migration failed, so a later Save cannot write TOML
		// back into .tool-versions.
		config.Path = DetermineConfigPath(dir)
	}

	return config, nil
}

// ConfigHasTool checks the same files as LoadConfig, but never migrates
// .tool-versions just to report a selection.
func ConfigHasTool(dir, name string) (bool, error) {
	config, err := loadConfigInternal(dir)
	if err != nil {
		return false, err
	}
	_, ok := config.GetToolConfig(name)
	return ok, nil
}

// loadConfigInternal internal loading logic
func loadConfigInternal(dir string) (*VfoxToml, error) {
	// 1. Try to load TOML config
	for _, filename := range ConfigFileNames {
		tomlPath := filepath.Join(dir, filename)
		if util.FileExists(tomlPath) {
			config, err := LoadVfoxToml(tomlPath)
			if err != nil {
				return nil, &ConfigFileError{Filename: filename, Path: tomlPath, Err: err}
			}

			// Path is already set by LoadVfoxToml
			// Scope is not tracked by pathmeta

			// If .tool-versions also exists, log a warning
			toolVersionsPath := filepath.Join(dir, ".tool-versions")
			if util.FileExists(toolVersionsPath) {
				logger.Debugf("Both %s and .tool-versions exist, using %s (you can delete .tool-versions)",
					filename, filename)
			}

			return config, nil
		}
	}

	// 2. TOML doesn't exist, try to read .tool-versions
	toolVersionsPath := filepath.Join(dir, ".tool-versions")
	if util.FileExists(toolVersionsPath) {
		config, err := loadFromToolVersions(toolVersionsPath)
		if err != nil {
			return nil, &ConfigFileError{Filename: ".tool-versions", Path: toolVersionsPath, Err: err}
		}

		config.Path = toolVersionsPath
		// Scope is not tracked by pathmeta

		return config, nil
	}

	// 3. Neither exists, return empty config with default path
	config := NewVfoxToml()
	config.Path = DetermineConfigPath(dir) // Set path so Save() knows where to save

	return config, nil
}

// loadFromToolVersions loads and converts .tool-versions to VfoxToml
func loadFromToolVersions(path string) (*VfoxToml, error) {
	fileRecord, err := NewFileRecord(path)
	if err != nil {
		return nil, err
	}

	config := NewVfoxToml()
	config.ReadFrom = path
	// Each line keeps its own entry, as in a .vfox.toml; see Tools.
	for name, version := range fileRecord.Record {
		config.Tools[name] = &ToolConfig{Version: version, Attr: make(Attr)}
	}
	// The .vfox.toml made from it lists the tools in the same order.
	config.order = fileRecord.order
	// Remember the tools .tool-versions selected: removing the last of them
	// must write an empty .vfox.toml, which takes precedence over this file.
	config.fromToolVersions = true
	config.saved = config.Tools.clone()

	return config, nil
}

// isToolVersionsFile checks if the file is .tool-versions
func isToolVersionsFile(path string) bool {
	return filepath.Base(path) == ".tool-versions"
}

// migrateToVfoxToml migrates the config to .vfox.toml
// After reading .tool-versions, it's automatically saved as .vfox.toml (without deleting the original file)
// A .vfox.toml that exists by now stays as it is, and the error is fs.ErrExist.
func migrateToVfoxToml(config *VfoxToml, dir string) error {
	if !isToolVersionsFile(config.Path) || config.IsEmpty() {
		return nil
	}

	// Prefer .vfox.toml
	tomlPath := filepath.Join(dir, ".vfox.toml")

	// Save as .vfox.toml
	if err := config.write(tomlPath, true); err != nil {
		return err
	}

	// Don't delete .tool-versions, let users decide

	return nil
}

// HasConfig reports whether dir has a file that LoadConfig reads.
func HasConfig(dir string) bool {
	return slices.ContainsFunc(append([]string{".tool-versions"}, ConfigFileNames...), func(name string) bool {
		return util.FileExists(filepath.Join(dir, name))
	})
}

// DetermineConfigPath determines the default path for the config file
// Used for path inference when saving new configs
func DetermineConfigPath(dir string) string {
	// Prefer .vfox.toml
	dotVfoxToml := filepath.Join(dir, ".vfox.toml")
	if util.FileExists(dotVfoxToml) {
		return dotVfoxToml
	}

	// If vfox.toml exists, use it
	vfoxToml := filepath.Join(dir, "vfox.toml")
	if util.FileExists(vfoxToml) {
		return vfoxToml
	}

	// Default to .vfox.toml
	return dotVfoxToml
}
