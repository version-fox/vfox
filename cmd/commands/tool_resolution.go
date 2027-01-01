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

package commands

import (
	"fmt"
	"os"
	"strings"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/logger"
)

// loadToolChain loads the version files of the scopes, lowest priority first,
// and lets the legacy version files of the project (.nvmrc and the like) set
// the tools that .vfox.toml does not. It is how the versions of a shell are
// worked out, so `vfox env`, `vfox activate`, `vfox doctor`, `vfox current`,
// `vfox list`, `vfox cd`, `vfox exec`, `vfox use`, `vfox install --use` and the
// path commands all use it.
func loadToolChain(manager *internal.Manager, scopes ...env.UseScope) (env.VfoxTomlChain, error) {
	return loadToolChainForSDK(manager, "", scopes...)
}

// loadToolChainForSDK limits legacy file discovery to the requested SDK.
// An empty name selects all SDKs, as for the shell environment.
func loadToolChainForSDK(manager *internal.Manager, name string, scopes ...env.UseScope) (env.VfoxTomlChain, error) {
	return loadToolChainWithLegacyErrors(manager, name, nil, scopes...)
}

func loadToolChainWithLegacyErrors(manager *internal.Manager, name string, onError func(sdkName string, err error), scopes ...env.UseScope) (env.VfoxTomlChain, error) {
	chain, err := manager.RuntimeEnvContext.LoadVfoxTomlChainByScopes(scopes...)
	if err != nil {
		return chain, err
	}
	addLegacyVersionsToChain(manager, chain, name, onError)
	return chain, nil
}

// readToolChainForSDK is loadToolChainForSDK for a command that only reads: it does
// not make a .vfox.toml from a .tool-versions.
func readToolChainForSDK(manager *internal.Manager, name string, scopes ...env.UseScope) (env.VfoxTomlChain, error) {
	chain, err := manager.RuntimeEnvContext.ReadVfoxTomlChainByScopes(scopes...)
	if err != nil {
		return chain, err
	}
	addLegacyVersionsToChain(manager, chain, name, nil)
	return chain, nil
}

func addLegacyVersionsToChain(manager *internal.Manager, chain env.VfoxTomlChain, name string, onError func(sdkName string, err error)) {
	if projectToml, ok := chain.GetTomlByScope(env.Project); ok && projectToml != nil {
		addLegacyVersions(manager, projectToml, manager.RuntimeEnvContext.CurrentWorkingDir, name, onError)
	}
}

// addLegacyVersions gives the legacy version files in dir a chance to set the tools
// that projectToml, the .vfox.toml of dir, does not. This allows backward compatibility
// with older projects using legacy files; new projects should use .vfox.toml directly.
// An empty name selects all SDKs. onError, if not nil, hears about each file that is
// there but gave no version.
func addLegacyVersions(manager *internal.Manager, projectToml *pathmeta.VfoxToml, dir, name string, onError func(sdkName string, err error)) {
	_ = manager.ParseLegacyFileForSDKWithErrors(dir, name, func(sdkname, version, file string) {
		// Set only if not already set in vfox.toml
		if _, ok := projectToml.GetToolVersion(sdkname); !ok {
			projectToml.SetTool(sdkname, version)
			if config, ok := projectToml.GetToolConfig(sdkname); ok {
				config.LegacyFile = file
			}
		}
	}, onError)
}

// versionFromLegacyFile reports whether the version the chain holds for name can
// only have come from a project legacy version file (.nvmrc and the like): the
// project .vfox.toml does not name the tool, and the legacy file does, with that
// version. A version named in .vfox.toml is the project's own request and is not
// attributed to a legacy file, even when the two agree.
func versionFromLegacyFile(manager *internal.Manager, name, version string) bool {
	// Read the project scope again: loadToolChain writes the legacy versions into
	// the project table it returns, so that chain cannot tell us whether the
	// project file named the tool itself.
	projectChain, err := manager.RuntimeEnvContext.LoadVfoxTomlChainByScopes(env.Project)
	if err != nil {
		return false
	}
	if projectToml, ok := projectChain.GetTomlByScope(env.Project); ok && projectToml != nil {
		if _, ok := projectToml.GetToolVersion(name); ok {
			return false
		}
	}
	fromLegacyFile := false
	_ = manager.ParseLegacyFileForSDK(manager.RuntimeEnvContext.CurrentWorkingDir, name, func(sdkName, sdkVersion, _ string) {
		// SDK names are not case-sensitive, as in the version files above.
		if strings.EqualFold(sdkName, name) && sdkVersion == version {
			fromLegacyFile = true
		}
	})
	return fromLegacyFile
}

// versionInEffect tells `vfox doctor` which version of an SDK the shell uses:
// the one `vfox env` exports, which is the first configured version, highest
// priority first, that is installed (see resolveInstalledToolConfig). The
// version files are read the way env reads them. Sdk.Current is not the same:
// it stops at the highest-priority version and finds none when that one is not
// installed. The options are those of the entry that selects the version. It
// returns nil when the version files cannot be read, and the caller then goes by
// Current.
func versionInEffect(manager *internal.Manager) internal.VersionInEffect {
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Cannot tell which versions are in effect: %v\n", err)
		return nil
	}
	return func(s sdk.Sdk) (sdk.Version, map[string]string) {
		if toolConfig, _, version, ok := resolveInstalledToolConfig(chain, s, s.Metadata().Name); ok {
			return version, sdk.ToolOptions(toolConfig.Attr)
		}
		return "", nil
	}
}

// versionRequired tells `vfox doctor` which version of an SDK the version files
// ask for first, and in which scope: what `vfox current` reports (see
// currentVersionOf). It returns nil when the version files cannot be read.
func versionRequired(manager *internal.Manager, onLegacyError func(sdkName string, err error)) internal.VersionRequired {
	chain, err := loadToolChainWithLegacyErrors(manager, "", onLegacyError, env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Cannot tell which versions are required: %v\n", err)
		return nil
	}
	return func(s sdk.Sdk) (sdk.Version, string) {
		current := currentVersionOf(chain, s)
		if current.Required == nil {
			return "", ""
		}
		return sdk.Version(*current.Required), *current.Scope
	}
}

// currentVersionForSDK is what `vfox current <name>` reports for s. As there,
// version files that cannot be read configure nothing.
func currentVersionForSDK(manager *internal.Manager, name string, s sdk.Sdk) currentVersion {
	chain, err := loadToolChainForSDK(manager, name, env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Cannot read the version files: %v\n", err)
		chain = env.NewVfoxTomlChain()
	}
	return currentVersionOf(chain, s)
}

// cdVersion is the version whose directory `vfox cd <name>` opens: the current
// one, or "" when there is none. When only a legacy version file names a version
// that is not installed, it is the one `vfox env` falls back to, as for exec. env
// falls back to none for system, which has no directory to open: cd then opens the
// version the .vfox.toml files select.
func cdVersion(manager *internal.Manager, name string, s sdk.Sdk) sdk.Version {
	current := currentVersionForSDK(manager, name, s)
	if current.Installed {
		return sdk.Version(*current.Required)
	}
	fallback := s.Current()
	if current.Active != nil {
		fallback = sdk.Version(*current.Active)
	}
	if strings.TrimSpace(string(fallback)) == "" || current.Required == nil ||
		!versionFromLegacyFile(manager, s.Metadata().Name, *current.Required) {
		return ""
	}
	fmt.Fprintf(os.Stderr, "SDK %s@%s from a legacy version file is not installed, using %s instead\n",
		name, *current.Required, fallback)
	return fallback
}

// pathCommandVersion is the version include-path and lib-path use when none is
// named: the one `vfox exec` selected for this process, whose commands are the
// ones on PATH then, or else installedVersionInEffect.
func pathCommandVersion(manager *internal.Manager, s sdk.Sdk) (sdk.Version, error) {
	if selection, ok := env.ExecSelections()[strings.ToLower(s.Metadata().Name)]; ok {
		if sdk.Version(selection.Version) == sdk.SystemVersion {
			return "", nil
		}
		return sdk.Version(selection.Version), nil
	}
	return installedVersionInEffect(manager, s)
}

func systemVersionError(verb, name string) error {
	return fmt.Errorf("cannot %s %s@%s: %q is reserved and leaves the SDK to PATH; select it with 'vfox use %s@%s'",
		verb, name, sdk.SystemVersion, sdk.SystemVersion, name, sdk.SystemVersion)
}

// installedVersionInEffect is the version of an SDK that a shell in this
// directory uses, as `vfox env` puts it on PATH: the first configured version,
// highest priority first, that is installed. It is "" when there is none, and an
// error when the version files cannot be read. Sdk.Current is not used, because
// it stops at the highest-priority version and finds none when that one is not
// installed.
func installedVersionInEffect(manager *internal.Manager, s sdk.Sdk) (sdk.Version, error) {
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		return "", err
	}
	_, _, version, _ := resolveInstalledToolConfig(chain, s, s.Metadata().Name)
	return version, nil
}

// dependencyInEffect is the version of the SDK called name, which a plugin
// declares in PLUGIN.depends, that a shell in this directory uses (see
// installedVersionInEffect), or sdk.SystemVersion when it is left to PATH. It is
// "" when there is none, also because the plugin is not added or the version
// files cannot be read: what a plugin declares never fails a command. options are
// those of the entry that selects the version.
func dependencyInEffect(manager *internal.Manager, name string) (version sdk.Version, options map[string]string) {
	chain, err := loadToolChainForSDK(manager, name, env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Cannot read the version files: %v\n", err)
		return "", nil
	}
	source, err := manager.LookupSdk(name)
	if err != nil {
		logger.Debugf("Cannot load the dependency %s: %v\n", name, err)
	} else if toolConfig, _, version, ok := resolveInstalledToolConfig(chain, source, source.Metadata().Name); ok {
		return version, sdk.ToolOptions(toolConfig.Attr)
	}
	// No installed version comes before system, or it would have been found.
	if internal.SelectsSystem(chain, name) {
		return sdk.SystemVersion, nil
	}
	return "", nil
}

func resolveInstalledToolConfig(chain env.VfoxTomlChain, sdkObj sdk.Sdk, sdkName string) (*pathmeta.ToolConfig, env.UseScope, sdk.Version, bool) {
	toolConfig, ok := effectiveToolConfig(chain, sdkObj, sdkName)
	if !ok {
		return nil, env.Global, "", false
	}
	version := sdk.Version(toolConfig.Config.Version)
	if version == sdk.SystemVersion {
		// The SDK is left to PATH: no lower scope applies.
		logger.Debugf("SDK %s is system in %s scope, leaving it to PATH", sdkName, toolConfig.Scope.String())
		return nil, env.Global, "", false
	}
	return toolConfig.Config, toolConfig.Scope, version, true
}

// effectiveToolConfig returns the configuration that decides what the shell runs
// for an SDK: the first one, highest priority first, that selects system or an
// installed version. A blank version configures nothing, even if a version with
// that name is installed.
func effectiveToolConfig(chain env.VfoxTomlChain, sdkObj sdk.Sdk, sdkName string) (env.ScopedToolConfig, bool) {
	for _, toolConfig := range chain.GetToolConfigsByPriority(sdkName) {
		if strings.TrimSpace(toolConfig.Config.Version) == "" {
			continue
		}
		version := sdk.Version(toolConfig.Config.Version)
		if version == sdk.SystemVersion || sdkObj.CheckRuntimeExist(version) {
			return toolConfig, true
		}
		logger.Debugf("SDK %s@%s from %s scope not installed, trying lower-priority config",
			sdkName, version, toolConfig.Scope.String())
	}

	logger.Debugf("No installed configured version found for SDK %s", sdkName)
	return env.ScopedToolConfig{}, false
}

// namesInstalledAs returns the names to look up in the receipts for a version typed on
// the command line. An alias stands for its version and nothing else. With a leading
// "v" there are two: `install --all` records the version as the file has it, and
// `install <sdk>@<version>` without the "v".
func namesInstalledAs(manager *internal.Manager, sdkName string, s sdk.Removable, typed sdk.Version) []sdk.Version {
	resolved := manager.ResolveVersionName(sdkName, s, typed)
	_, aliased := manager.AliasesFor(sdkName)[string(typed)]
	if aliased || resolved == typed || resolved != sdk.StripVersionPrefix(s, typed) {
		return []sdk.Version{resolved}
	}
	return []sdk.Version{typed, resolved}
}

// installedVersionFor returns the installed version that a version typed on the command
// line stands for, for the commands that only read it. When nothing is installed under
// the name but a version was installed as it, that is the version `vfox use` selects.
// Otherwise the name comes back as Manager.ResolveVersionName gives it. The error says
// why vfox cannot tell; a version that is not installed is no error. The PreUse hook
// can print, so the caller redirects stdout.
func installedVersionFor(manager *internal.Manager, sdkName string, s sdk.Sdk, typed sdk.Version) (sdk.Version, error) {
	version := manager.ResolveVersionName(sdkName, s, typed)
	if s.CheckRuntimeExist(version) {
		return version, nil
	}
	matches, unknown := s.InstalledAs(namesInstalledAs(manager, sdkName, s, typed)...)
	if len(matches) == 0 {
		if unknown != nil {
			return version, fmt.Errorf("%s@%s is not installed; %w", sdkName, version, unknown)
		}
		return version, nil
	}
	selected, err := s.ResolveInstalledVersion(version)
	if err != nil {
		return version, fmt.Errorf("failed to resolve %s@%s: %w", sdkName, version, err)
	}
	if s.CheckRuntimeExist(selected) {
		return selected, nil
	}
	if unknown != nil {
		fmt.Fprintf(os.Stderr, "Using %s@%s, although %v\n", sdkName, matches[0], unknown)
	}
	return matches[0], nil
}
