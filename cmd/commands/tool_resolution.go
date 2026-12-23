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
// `vfox exec` and the path commands all use it.
func loadToolChain(manager *internal.Manager, scopes ...env.UseScope) (env.VfoxTomlChain, error) {
	return loadToolChainForSDK(manager, "", scopes...)
}

// loadToolChainForSDK limits legacy file discovery to the requested SDK.
// An empty name selects all SDKs, as for the shell environment.
func loadToolChainForSDK(manager *internal.Manager, name string, scopes ...env.UseScope) (env.VfoxTomlChain, error) {
	chain, _, err := loadToolChainReportingFailures(manager, name, scopes...)
	return chain, err
}

// loadToolChainReportingFailures is loadToolChainForSDK that also returns the
// legacy version files that could not be read, for a command that explains a
// missing version. `env` and `activate` print nothing about them.
func loadToolChainReportingFailures(manager *internal.Manager, name string, scopes ...env.UseScope) (env.VfoxTomlChain, []*sdk.LegacyFileError, error) {
	runtimeEnvContext := manager.RuntimeEnvContext
	chain, err := runtimeEnvContext.LoadVfoxTomlChainByScopes(scopes...)
	if err != nil {
		return chain, nil, err
	}

	projectToml, ok := chain.GetTomlByScope(env.Project)
	if !ok || projectToml == nil {
		return chain, nil, nil
	}
	// Give a chance to legacy file to set tool versions if not already set in vfox.toml
	// This allows backward compatibility with older projects using legacy files
	// New projects should use vfox.toml directly
	var failures []*sdk.LegacyFileError
	_ = manager.ParseLegacyFileReportingFailures(runtimeEnvContext.CurrentWorkingDir, name, func(sdkname, version string) {
		// Set only if not already set in vfox.toml
		if _, ok := projectToml.GetToolVersion(sdkname); !ok {
			projectToml.SetTool(sdkname, version)
		}
	}, func(failure *sdk.LegacyFileError) {
		failures = append(failures, failure)
	})
	return chain, failures, nil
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
		if projectVersion, ok := projectToml.GetToolVersion(name); ok && projectVersion != "" {
			return false
		}
	}
	fromLegacyFile := false
	_ = manager.ParseLegacyFile(manager.RuntimeEnvContext.CurrentWorkingDir, func(sdkName, sdkVersion string) {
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
// installed. It returns nil when the version files cannot be read, and the
// caller then goes by Current.
func versionInEffect(manager *internal.Manager) internal.VersionInEffect {
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Cannot tell which versions are in effect: %v\n", err)
		return nil
	}
	return func(s sdk.Sdk) sdk.Version {
		if _, _, version, ok := resolveInstalledToolConfig(chain, s, s.Metadata().Name); ok {
			return version
		}
		return ""
	}
}

// versionRequired tells `vfox doctor` which version of an SDK the version files
// ask for first, and in which scope: what `vfox current` reports (see
// currentVersionOf). It returns nil when the version files cannot be read.
func versionRequired(manager *internal.Manager) internal.VersionRequired {
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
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

// pathCommandVersion is the version include-path and lib-path use when none is
// named: the one `vfox exec` selected for this process, whose commands are the
// ones on PATH then, or else installedVersionInEffect.
func pathCommandVersion(manager *internal.Manager, s sdk.Sdk) (sdk.Version, error) {
	if selection, ok := env.ExecSelections()[strings.ToLower(s.Metadata().Name)]; ok {
		return sdk.Version(selection.Version), nil
	}
	return installedVersionInEffect(manager, s)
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

func resolveInstalledToolConfig(chain env.VfoxTomlChain, sdkObj sdk.Sdk, sdkName string) (*pathmeta.ToolConfig, env.UseScope, sdk.Version, bool) {
	toolConfigs := chain.GetToolConfigsByPriority(sdkName)
	if len(toolConfigs) == 0 {
		return nil, env.Global, "", false
	}

	for _, toolConfig := range toolConfigs {
		version := sdk.Version(toolConfig.Config.Version)
		if version == sdk.SystemVersion {
			// The SDK is left to PATH: no lower scope applies.
			logger.Debugf("SDK %s is system in %s scope, leaving it to PATH", sdkName, toolConfig.Scope.String())
			return nil, env.Global, "", false
		}
		if sdkObj.CheckRuntimeExist(version) {
			return toolConfig.Config, toolConfig.Scope, version, true
		}
		logger.Debugf("SDK %s@%s from %s scope not installed, trying lower-priority config",
			sdkName, version, toolConfig.Scope.String())
	}

	logger.Debugf("No installed configured version found for SDK %s", sdkName)
	return nil, env.Global, "", false
}
