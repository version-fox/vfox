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
	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/shared"
)

// PreInstallPackageItem represents the package information returned by PreInstall hook
type PreInstallPackageItem struct {
	Name          string            `json:"name"`
	Version       string            `json:"version"`
	Path          string            `json:"url"`     // optional, remote URL or local file path
	Headers       map[string]string `json:"headers"` // optional, request headers for downloading
	Note          string            `json:"note"`    // optional, additional note
	*CheckSumItem                   // optional, checksum information
}

func (p *PreInstallPackageItem) Label() string {
	return p.Name + "@" + p.Version
}

// Checksum returns the checksum for this package, or NoneChecksum if no checksum is provided
func (p *PreInstallPackageItem) Checksum() *shared.Checksum {
	if p.CheckSumItem == nil {
		return shared.NoneChecksum
	}
	return p.CheckSumItem.Checksum()
}

// Checksums returns every checksum given for this package.
func (p *PreInstallPackageItem) Checksums() []*shared.Checksum {
	if p.CheckSumItem == nil {
		return nil
	}
	return p.CheckSumItem.Checksums()
}

type CheckSumItem struct {
	Sha256 string `json:"sha256"`
	Sha512 string `json:"sha512"`
	Sha1   string `json:"sha1"`
	Md5    string `json:"md5"`
}

// Checksum returns the first checksum that is given, in the order of Checksums, or
// NoneChecksum if there is none.
func (c *CheckSumItem) Checksum() *shared.Checksum {
	if checksums := c.Checksums(); len(checksums) > 0 {
		return checksums[0]
	}
	return shared.NoneChecksum
}

// Checksums returns every checksum that is given. The receipt records the first
// one, so the order is part of what it stores.
func (c *CheckSumItem) Checksums() []*shared.Checksum {
	var checksums []*shared.Checksum
	for _, checksum := range []shared.Checksum{
		{Type: "sha256", Value: c.Sha256},
		{Type: "md5", Value: c.Md5},
		{Type: "sha1", Value: c.Sha1},
		{Type: "sha512", Value: c.Sha512},
	} {
		if checksum.Value != "" {
			checksums = append(checksums, &checksum)
		}
	}
	return checksums
}

type AvailableHookCtx struct {
	Args []string `json:"args"`
}

type AvailableHookResultItem struct {
	Version    string `json:"version"`
	Note       string `json:"note"`
	PreRelease bool   `json:"prerelease"`

	Addition []*PreInstallPackageItem `json:"addition"`
}

type PreInstallHookCtx struct {
	Version string `json:"version"`
	// InstalledSdks holds the installed versions, keyed by version as in PreUse,
	// so that a plugin can return one of them for a version it knows by another
	// name. Copies made with `vfox install --as` are left out, and for a reinstall,
	// --as or Sdk.ResolveRequest it is empty, so that the version is resolved as it
	// was typed.
	InstalledSdks map[string]*InstalledPackageItem `json:"installedSdks"`
	// Options holds the attributes of the .vfox.toml entry that the version comes
	// from, and for a reinstall those in the receipt. It is empty for a version that
	// was typed and for Sdk.ResolveRequest.
	Options map[string]string `json:"options"`
	// InstallPathFor predicts the main runtime path for a resolved version.
	InstallPathFor func(version string) (string, error) `json:"-"`
}

type PreInstallHookResult struct {
	*PreInstallPackageItem
	Addition []*PreInstallPackageItem `json:"addition"`
}

type PreUseHookCtx struct {
	Cwd             string                           `json:"cwd"`
	Scope           string                           `json:"scope"`
	Version         string                           `json:"version"`
	PreviousVersion string                           `json:"previousVersion"`
	InstalledSdks   map[string]*InstalledPackageItem `json:"installedSdks"`
	// Options holds the attributes of the entry that `use` writes the version to,
	// which keeps them. It is empty when nothing is written.
	Options map[string]string `json:"options"`
}

type PreUseHookResult struct {
	Version string `json:"version"`
}

type PostInstallHookCtx struct {
	RootPath string                           `json:"rootPath"`
	SdkInfo  map[string]*InstalledPackageItem `json:"sdkInfo"`
	Options  map[string]string                `json:"options"` // as in PreInstallHookCtx
}

// Rollback stages. A plugin uses them to tell a PostInstall that failed from an
// install that failed afterwards, while the payload is still on disk.
const (
	RollbackStagePostInstall = "post_install"
	RollbackStageFinalize    = "finalize"
)

// RollbackInstallHookCtx is what the optional RollbackInstall hook receives.
// The paths are the ones PostInstall was given, still present: the hook runs
// once, before the failed payload is deleted.
type RollbackInstallHookCtx struct {
	RootPath string                           `json:"rootPath"`
	SdkInfo  map[string]*InstalledPackageItem `json:"sdkInfo"`
	Options  map[string]string                `json:"options"` // as in PostInstallHookCtx
	// Version is the resolved target, the name the installation is stored under.
	Version string `json:"version"`
	// Stage is RollbackStagePostInstall when PostInstall failed, and
	// RollbackStageFinalize when the install failed after that hook returned.
	Stage string `json:"stage"`
	// Error is the install failure, without a rollback error of this hook.
	Error string `json:"error"`
}

// PostMigrateHookCtx describes a version after its install directory moved.
type PostMigrateHookCtx struct {
	RootPath    string                           `json:"rootPath"`
	OldRootPath string                           `json:"oldRootPath"`
	SdkInfo     map[string]*InstalledPackageItem `json:"sdkInfo"`
}

// InstalledPackageItem represents the installed SDK base information to export to the plugins.
type InstalledPackageItem struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Name    string `json:"name"`
	Note    string `json:"note"` // optional, additional note from PreInstall
	// InstallPath is the directory the version is really installed in, never the
	// scope link. It is only set for EnvKeys.
	// A pointer so the Lua codec leaves the key out when it is not set.
	InstallPath *string `json:"installPath"`
}

type EnvKeysHookCtx struct {
	Main    *InstalledPackageItem            `json:"main"`
	Path    string                           `json:"path"` // TODO Will be deprecated in future versions
	SdkInfo map[string]*InstalledPackageItem `json:"sdkInfo"`
	Options map[string]string                `json:"options"` // the attributes of the entry that selects the version
}

type EnvKeysHookResultItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type ParseLegacyFileHookCtx struct {
	Filepath             string          `json:"filepath"`
	Filename             string          `json:"filename"`
	GetInstalledVersions func() []string `json:"getInstalledVersions"`
	// Support three strategies:
	// 1. latest_installed: use the latest installed version
	// 2. latest_available: use the latest available version
	// 3. specified: use the specified version in the legacy file
	// default: specified
	Strategy string `json:"strategy"`
}

type ParseLegacyFileResult struct {
	Version string `json:"version"`
}

type PreUninstallHookCtx struct {
	Main    *InstalledPackageItem            `json:"main"`
	SdkInfo map[string]*InstalledPackageItem `json:"sdkInfo"`
	// SkipInstallerCleanup asks the hook to leave out the cleanup of the SDK's
	// Windows installer. It is set only if Metadata.CanSkipInstallerCleanup is.
	SkipInstallerCleanup bool `json:"skipInstallerCleanup"`
}

// FingerprintHookCtx is the context of the optional Fingerprint hook.
type FingerprintHookCtx struct {
	Path    string                           `json:"path"` // main runtime directory
	Version string                           `json:"version"`
	SdkInfo map[string]*InstalledPackageItem `json:"sdkInfo"`
}

// FingerprintHookResult carries the facts that identify an installation, such
// as the commit an SDK checkout is at. vfox records them when the SDK is
// installed and compares them again later to notice an SDK that was modified
// in place.
type FingerprintHookResult struct {
	Facts map[string]string `json:"facts"`
}

// DetectHookCtx is the context of the optional Detect hook.
type DetectHookCtx struct{}

// DetectHookResultItem is an SDK found on this machine that vfox did not install.
type DetectHookResultItem struct {
	Version string `json:"version"` // name to link the SDK under
	Path    string `json:"path"`    // SDK root directory
	Note    string `json:"note"`    // optional, additional note
}

// PathsHookCtx is the context of the optional Paths hook.
type PathsHookCtx struct {
	Path    string                           `json:"path"` // main runtime directory
	Version string                           `json:"version"`
	SdkInfo map[string]*InstalledPackageItem `json:"sdkInfo"`
}

// PathsHookResult names directories of an installed version that build tools
// use, such as "include" and "lib". Each value is a directory.
type PathsHookResult struct {
	Paths map[string]string `json:"paths"`
}

// ShadowHint is a plugin-declared explanation for a command of the SDK being
// shadowed by an executable somewhere else in PATH. Match is a case-insensitive
// substring of the shadowing executable's path.
type ShadowHint struct {
	Match   string `json:"match"`
	Message string `json:"message"`
	URL     string `json:"url"`
}

// RuntimeInfo represents the runtime information of the current exec environment.
type RuntimeInfo struct {
	OsType        string `json:"osType"`
	ArchType      string `json:"archType"`
	Version       string `json:"version"`
	PluginDirPath string `json:"pluginDirPath"`
	// GitHubBaseURL and GitHubAPIBaseURL follow github.baseUrl, so a plugin
	// that builds its own GitHub requests can use the user's mirror.
	GitHubBaseURL    string `json:"githubBaseUrl"`
	GitHubAPIBaseURL string `json:"githubApiBaseUrl"`
}

// newRuntimeInfo returns the RUNTIME of a plugin. A nil github gives the
// defaults, https://github.com and https://api.github.com.
func newRuntimeInfo(osType, archType, version, pluginDirPath string, github *config.GitHub) RuntimeInfo {
	return RuntimeInfo{
		OsType: osType, ArchType: archType, Version: version, PluginDirPath: pluginDirPath,
		GitHubBaseURL: github.WebBase(), GitHubAPIBaseURL: github.APIBase(),
	}
}
