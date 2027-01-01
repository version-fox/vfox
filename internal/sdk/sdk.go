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

package sdk

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/shared"
	"github.com/version-fox/vfox/internal/shared/cache"
	"github.com/version-fox/vfox/internal/shared/filelock"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
	"github.com/version-fox/vfox/internal/shell"
)

const (
	packageInstalledPrefix = "v-"   // Prefix of path for installed SDK packages
	additionRuntimePrefix  = "add-" // Prefix of path for additional runtime packages
)

// InstallOptions controls optional behavior for InstallResolvedWithOptions.
type InstallOptions struct {
	Reinstall   bool
	NoClipboard bool
	// Name keeps the installation under this name, as InstallAs does.
	Name Version
	// ToolOptions is what PreInstall and PostInstall receive as ctx.options. A
	// reinstall repeats the options in the receipt instead, if it has them.
	ToolOptions map[string]string
	// Locked, when non-nil, enforces the version and source checksums recorded
	// in vfox.lock before anything is unpacked or PostInstall runs.
	Locked *LockedInstall
}

// UninstallOptions changes how UninstallWithOptions removes a version.
type UninstallOptions struct {
	// SkipInstallerCleanup asks the plugin to leave out the cleanup of the SDK's
	// Windows installer. See checkSkipInstallerCleanup for what it is allowed for.
	SkipInstallerCleanup bool
	// Warnings receives the warning about what that can leave behind.
	// Defaults to os.Stderr when nil.
	Warnings io.Writer
}

// Sdk interface defines the methods for managing software development kits (SDKs).
type Sdk interface {
	Install(version Version) error                                                    // Install a specific runtime of the SDK
	Reinstall(version Version) error                                                  // Replace an installed runtime with a fresh copy
	InstallResolved(version Version, reinstall bool) (Version, error)                 // Install and report the version that ended up on disk
	InstallResolvedWithOptions(version Version, opts InstallOptions) (Version, error) // InstallResolved with explicit behavior options
	InstallAs(version Version, name Version) (Version, error)                         // Install version as a second copy kept under name
	ResolveRequest(request Version) (Version, error)                                  // The version PreInstall resolves a request to, without installing it
	Uninstall(version Version, fallbacks ...Version) error                            // Uninstall a runtime; the first usable fallback takes over as global
	Available(args []string) ([]*AvailableRuntimePackage, error)                      // List available runtime of the SDK
	EnvKeys(pkg *RuntimePackage, options map[string]string) (*env.Envs, error)        // Get environment variables for a specific runtime of the SDK, with options as ctx.options
	Use(version Version, scope env.UseScope) error                                    // Use a specific runtime in a given scope
	Unuse(scopes ...env.UseScope) error                                               // Unuse the current runtime in a given scope
	PrepareUnuse(scopes ...env.UseScope) (*PreparedUnuse, error)                      // Prepare config/link cleanup phases for removing scopes
	GetRuntimePackage(version Version) (*RuntimePackage, error)                       // Get the runtime package for a specific version
	CheckRuntimeExist(version Version) bool                                           // Check if a specific runtime version is installed
	ResolveInstalledVersion(version Version) (Version, error)                         // The installed version a typed one stands for, as `vfox use` selects it
	MatchInstalledVersion(version Version) Version                                    // The same without the PreUse hook of the plugin
	InstalledList() []Version

	// UseWithConfig is Use with link configuration. When version is not installed, the newest
	// version that was installed as one of installedAs is used (see InstalledAs).
	UseWithConfig(version Version, scope env.UseScope, unlink bool, installedAs ...Version) error
	// UseWithoutShell is the same without the new shell where there is no hook.
	UseWithoutShell(version Version, scope env.UseScope, unlink bool, installedAs ...Version) error
	// UninstallWithOptions is Uninstall with explicit behavior options.
	UninstallWithOptions(version Version, opts UninstallOptions, fallbacks ...Version) error

	// HasVersion reports whether anything is on disk under the version's name, whole or not: an
	// installation, a link whose target is gone, an interrupted installation. CheckRuntimeExist is
	// the stricter question, whether the version can be used.
	HasVersion(version Version) bool
	// HasLeftovers reports whether files of a version that is not installed any more, or global
	// links into it, are left, because an uninstall could not remove them, or the receipt that a
	// reinstall which failed kept. Uninstall removes them.
	HasLeftovers(version Version) (bool, error)
	// UnfinishedUninstalls returns the versions of which an uninstall left files or global links.
	UnfinishedUninstalls() ([]Version, error)
	// HasVersionDirs reports whether the directory of the SDK holds a version, usable or not, or an
	// interrupted installation of one, or local files or a receipt kept from a failed one.
	HasVersionDirs() bool
	// Dependents returns the other installed versions that are linked into the directory of version,
	// so that they stop working when it is uninstalled.
	Dependents(version Version) []Version

	// InstalledAs returns the installed versions that were installed as one of names, such as stable,
	// newest first. Copies made with InstallAs are left out, and there are none when something is on
	// disk under one of names. The error says which other versions may have been, because they cannot
	// be read or are not complete, and comes with the versions that were found.
	InstalledAs(names ...Version) ([]Version, error)

	// Installation describes an installed version: who owns it and what vfox recorded about it.
	Installation(version Version) (*Installation, error)
	// PostMigrate lets the plugin repair its files after the install root has moved.
	// A receipt refresh error is separate from a failed repair.
	PostMigrate(version Version, oldRootPath string, snapshot *MigrationFingerprint) (repairErr, refreshErr error)
	CaptureMigrationFingerprint(version Version) *MigrationFingerprint
	RestorePreviousForMigration(version Version, expected os.FileInfo) error
	// ReportedPath returns the directory the plugin's Paths hook reports under name for an installed
	// version, such as "include" or "lib", or "" when it reports none.
	ReportedPath(version Version, name string) (string, error)
	// Link registers an existing SDK directory as a version, without copying or downloading anything.
	Link(version Version, target string, opts LinkOptions) error
	// CheckLinkTarget returns the error Link would return for target, without linking anything.
	CheckLinkTarget(version Version, target string) error
	// Adopt writes a receipt for a version that has none. It reports whether it wrote one.
	Adopt(version Version) (bool, error)
	// Diagnose checks installed versions and reports what looks wrong.
	Diagnose(opts DiagnoseOptions) []Finding
	// Detect lists SDKs on this machine that the plugin knows how to find and vfox did not install.
	// The second result explains, one line each, what the plugin reported and vfox cannot use.
	Detect() ([]DetectedRuntime, []string, error)
	ParseLegacyFile(path string) (Version, string, error) // Parse legacy version file to get the runtime version and the file it is from
	Current() Version
	Metadata() *Metadata // Get the metadata of the SDK
	// Hooks returns the optional hooks the plugin implements, in the order of plugin.OptionalHooks.
	Hooks() []string

	// CreateSymlinksForScope creates symlinks for a specific version in the given scope
	CreateSymlinksForScope(version Version, scope env.UseScope) error
	// EnvKeysForScope returns environment variables for a version in the given scope
	// It creates symlinks if needed and returns env vars with paths pointing to symlinks
	EnvKeysForScope(version Version, scope env.UseScope, options map[string]string) (*env.Envs, error)
	// AdditionLinkNames returns the names of the links CreateSymlinksForScope makes
	// for the additions of a version, besides the link of its main runtime, sorted
	AdditionLinkNames(version Version) ([]string, error)

	Close()
}

// Removable is the part of an Sdk that calls no plugin hook, so it is there for
// a plugin that does not load too.
type Removable interface {
	Uninstall(version Version, fallbacks ...Version) error
	UninstallWithOptions(version Version, opts UninstallOptions, fallbacks ...Version) error
	Unuse(scopes ...env.UseScope) error
	PrepareUnuse(scopes ...env.UseScope) (*PreparedUnuse, error)
	CheckRuntimeExist(version Version) bool
	InstalledList() []Version
	HasVersion(version Version) bool
	HasLeftovers(version Version) (bool, error)
	UnfinishedUninstalls() ([]Version, error)
	HasVersionDirs() bool
	InstalledAs(names ...Version) ([]Version, error)
	Installation(version Version) (*Installation, error)
	Metadata() *Metadata
	Close()
}

// impl represents a software development kit managed by the SDK manager.
type impl struct {
	// TODO: check this name what is it
	Name        string                 // Name of the SDK
	envContext  *env.RuntimeEnvContext // Environment context
	plugin      *plugin.Wrapper        // Plugin wrapper
	InstallPath string                 // Installation path of the SDK
}

// loaded reports whether the plugin loaded, see NewUnloadedSdk.
func (b *impl) loaded() bool {
	return b.plugin != nil && b.plugin.Plugin != nil
}

func (b *impl) Metadata() *Metadata {
	return &Metadata{
		Name:                b.Name,
		PluginMetadata:      b.plugin.Metadata,
		SdkInstalledPath:    b.InstallPath,
		PluginInstalledPath: b.plugin.InstalledPath,
	}
}

// Hooks returns the optional hooks the plugin implements. The result is empty,
// not nil, when it has none.
func (b *impl) Hooks() []string {
	hooks := []string{}
	for _, name := range plugin.OptionalHooks {
		if b.plugin.HasFunction(name) {
			hooks = append(hooks, name)
		}
	}
	return hooks
}

func (b *impl) invokeAvailable(args []string) ([]*AvailableRuntimePackage, error) {
	ctx := &plugin.AvailableHookCtx{
		Args: args,
	}
	available, err := b.plugin.Available(ctx)
	if b.plugin.IsNoResultProvided(err) {
		return nil, fmt.Errorf("plugin [Available] method error: no available version provided")
	}
	if err != nil {
		return nil, plugin.HookError("plugin [Available] method error: ", err)
	}
	return convertAvailableHookResultItem2AvailableRuntimePackage(b.Name, available), nil
}

func (b *impl) Available(args []string) ([]*AvailableRuntimePackage, error) {
	p := b.plugin
	envCtx := b.envContext
	cachePath := availableCachePath(p.InstalledPath)
	cacheDuration := envCtx.UserConfig.Cache.AvailableHookDuration
	logger.Debugf("Available hook cache duration: %v\n", cacheDuration)
	// Cache is disabled. A call with arguments is not cached either: they are
	// for the plugin, such as --no-cache, so the plugin runs every time. The
	// directory of a linked plugin is its author's checkout: nothing is written
	// there, and an edit of the hook applies at once.
	if cacheDuration == 0 || len(args) > 0 || env.IsDirSymlink(p.InstalledPath) {
		return b.invokeAvailable(args)
	}

	argsKey := availableArgsKey(args)

	fileCache, err := cache.NewFileCache(cachePath)
	if err != nil {
		// A truncated file is what Close used to leave behind when the process
		// died between create and encode. Skip the bad bytes and replace the
		// file when this result is stored. Never call through a nil cache.
		logger.Debugf("Available hook cache unreadable (%v); it will be replaced\n", err)
		fileCache = cache.EmptyFileCache(cachePath)
	}
	if hookResult, ok := cachedAvailable(fileCache, argsKey); ok {
		logger.Debugf("Available hook cache hit\n")
		return hookResult, nil
	}
	result, err := b.invokeAvailable(args)
	if err != nil || len(result) == 0 {
		return result, err
	}
	fullKey := argsKey + availableEnvSuffix(availableEnvNames(b.plugin.Plugin))
	if value, err := cache.NewValue(result); err == nil {
		logger.Debugf("Available hook cache set: %s\n", availableKeyForLog(fullKey))
		fileCache.Set(fullKey, value, cache.ExpireTime(cacheDuration))
		fileCache.DeleteWhere(func(key string) bool {
			return !isCurrentAvailableKey(key)
		})
		fileCache.KeepNewest(maxAvailableEnvVariants, func(key string) bool {
			return key == argsKey || strings.HasPrefix(key, argsKey+"\x00")
		})
		_ = fileCache.Close()
	}

	return result, nil
}

func availableCachePath(pluginDir string) string {
	return filepath.Join(pluginDir, ".available.cache")
}

// CachedAvailableVersions returns the versions Available would answer from its cache, in
// the order of the plugin, for shell completion: it neither loads the plugin nor writes the
// cache, and returns nothing when Available would call the hook. It leaves out a version
// whose name a shell could read as something else than a word.
func CachedAvailableVersions(runtimeEnvContext *env.RuntimeEnvContext, sdkName string) []Version {
	if runtimeEnvContext.UserConfig.Cache.AvailableHookDuration == 0 {
		return nil
	}
	pluginDir := plugin.DirPath(runtimeEnvContext.PathMeta.Shared.Plugins, sdkName)
	if env.IsDirSymlink(pluginDir) {
		return nil // a linked plugin, whose cache Available does not read either
	}
	fileCache, err := cache.NewFileCache(availableCachePath(pluginDir))
	if err != nil {
		return nil
	}
	available, _ := cachedAvailable(fileCache, availableArgsKey(nil))
	var versions []Version
	for _, runtime := range available {
		if runtime.AvailableRuntime != nil && versionNamePattern.MatchString(string(runtime.Version)) {
			versions = append(versions, runtime.Version)
		}
	}
	return versions
}

// maxAvailableEnvVariants bounds how many environment-specific results one
// argument list keeps. A value that changes every shell would otherwise grow
// the cache without limit.
const maxAvailableEnvVariants = 8

// httpProxyEnvNames are read by net/http inside the Lua http module, not by
// os.getenv, so the tracer never sees them. They still choose the route.
var httpProxyEnvNames = []string{
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY",
	"http_proxy", "https_proxy", "no_proxy",
}

// availableArgsKey is versioned so entries written before the key rules
// changed are not reused. v4 keeps a digest of each variable's value in the
// key, and each entry carries the variable names it was built from, so the
// per-argument-list dependency record of v3 is gone.
func availableArgsKey(args []string) string {
	cacheKey := strings.Join(args, "##")
	if cacheKey == "" {
		cacheKey = "empty"
	}
	return "v4:" + cacheKey
}

func isCurrentAvailableKey(key string) bool {
	return strings.HasPrefix(key, "v4:")
}

// cachedAvailable returns the first stored result for argsKey whose
// environment matches the current one. An entry is checked against the
// variable names in its own key, so entries built from different sets of
// variables live side by side and do not hide each other. Skip entries that
// cannot be decoded or were written with an empty result by an older vfox.
func cachedAvailable(fileCache *cache.FileCache, argsKey string) ([]*AvailableRuntimePackage, bool) {
	keys := fileCache.Keys()
	sort.Strings(keys)
	for _, key := range keys {
		names, ok := availableKeyEnvNames(argsKey, key)
		if !ok || key != argsKey+availableEnvSuffix(names) {
			continue
		}
		value, ok := fileCache.Get(key)
		if !ok {
			continue
		}
		var hookResult []*AvailableRuntimePackage
		if err := value.Unmarshal(&hookResult); err != nil || len(hookResult) == 0 {
			continue
		}
		return hookResult, true
	}
	return nil, false
}

// availableKeyEnvNames recovers the variable names an entry was built from.
// The boolean is false when key does not belong to argsKey.
func availableKeyEnvNames(argsKey, key string) ([]string, bool) {
	if key == argsKey {
		return nil, true
	}
	rest, ok := strings.CutPrefix(key, argsKey+"\x00")
	if !ok {
		return nil, false
	}
	parts := strings.Split(rest, "\x00")
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		// A present variable is "NAME=<digest>", an absent one is "NAME". The
		// digest has a fixed length, so a name that contains '=' is still read
		// whole.
		if i := len(part) - availableDigestLen - 1; i > 0 && part[i] == '=' {
			part = part[:i]
		}
		names = append(names, part)
	}
	return names, true
}

// availableKeyForLog is the key with its NUL separators made visible.
func availableKeyForLog(key string) string {
	return strings.ReplaceAll(key, "\x00", "|")
}

func availableEnvNames(p plugin.Plugin) []string {
	seen := make(map[string]struct{})
	var names []string
	add := func(name string) {
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for _, name := range p.AvailableEnv() {
		add(name)
	}
	for _, name := range httpProxyEnvNames {
		add(name)
	}
	return names
}

// availableDigestLen is the length of the hex digest in a key.
const availableDigestLen = sha256.Size * 2

// availableEnvSuffix encodes each variable so an unset name and an empty
// value cannot share a key. An absent variable is "\x00NAME" with no '='.
// A present one, including empty, is "\x00NAME=<digest>", where the digest is
// the SHA-256 of "NAME=value". The value itself is never part of the key,
// because the key is written to the cache file and a variable can hold a
// token or a proxy password.
func availableEnvSuffix(names []string) string {
	if len(names) == 0 {
		return ""
	}
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	var b strings.Builder
	for _, name := range sorted {
		b.WriteByte(0)
		b.WriteString(name)
		value, ok := os.LookupEnv(name)
		if !ok {
			continue
		}
		sum := sha256.Sum256([]byte(name + "=" + value))
		b.WriteByte('=')
		b.WriteString(hex.EncodeToString(sum[:]))
	}
	return b.String()
}

// Install installs a specific version of the SDK.
// For main runtime, it will be installed to {InstallPath}/v-{main_version}/{main_name}-{main_version}
// For additional runtimes, it will be installed to {InstallPath}/v-{main_version}/add-{addition_name}-{addition_version}
func (b *impl) Install(version Version) error {
	_, err := b.InstallResolved(version, false)
	return err
}

// Reinstall replaces an installed version with a fresh copy, for example after
// the SDK modified itself in place. The version must be given exactly as it is
// installed, and a linked version cannot be reinstalled because vfox does not
// own its files. If the new installation fails, the old one is put back.
func (b *impl) Reinstall(version Version) error {
	_, err := b.InstallResolved(version, true)
	return err
}

// InstallResolved installs version, or with reinstall replaces it, and returns the
// version that is on disk afterwards. That is the version PreInstall resolved the
// request to, which can differ from the one asked for (`lts` becoming `2.0.0`); if
// the version as given is already installed it is returned as is and PreInstall is
// not called. The version is only meaningful when err is nil. Install and Reinstall
// wrap this for callers that do not need it.
func (b *impl) InstallResolved(version Version, reinstall bool) (Version, error) {
	return b.install(version, "", InstallOptions{Reinstall: reinstall})
}

// InstallResolvedWithOptions installs version according to opts and returns the
// resolved version on disk.
func (b *impl) InstallResolvedWithOptions(version Version, opts InstallOptions) (Version, error) {
	return b.install(version, opts.Name, opts)
}

// InstallAs installs version as a second copy of it, kept under name, which is what
// `vfox install --as` does. The copy is used, listed and uninstalled by that name, and
// the installation under the version it resolves to is left alone, so both can be on
// disk at once. PreInstall is asked for version, as usual. Nothing installed or linked
// may have name yet, and name cannot be the version the request resolves to. A copy is
// selected by its name only: no typed version reaches it, by prefix or through what a
// plugin is given in PreUse and ParseLegacyFile.
func (b *impl) InstallAs(version Version, name Version) (Version, error) {
	if name == "" {
		return "", fmt.Errorf("a copy of %s needs a name", version)
	}
	return b.install(version, name, InstallOptions{})
}

// ResolveRequest returns the version the plugin resolves request to now, such as the
// newest 1.x for 1, without installing it. It makes the PreInstall call of install and
// fails as that call does, but takes no lock and writes nothing. As for a reinstall and
// InstallAs, the plugin is given no installed versions, so the request is resolved as it
// was typed and not to an installation under another name. What is installed is not
// looked at either: the hook is also called for a version that is installed. The request
// is passed on as it is, so for a copy give the version it was made from, not its name.
func (b *impl) ResolveRequest(request Version) (Version, error) {
	info, err := b.callPreInstall(request, "", b.Label(request), map[string]*plugin.InstalledPackageItem{}, nil)
	if err != nil {
		return "", err
	}
	return Version(info.Version), nil
}

// UnresolvedRequestError is returned by an installation whose PreInstall hook failed or
// gave no version for the request, so nothing was downloaded or changed.
type UnresolvedRequestError struct {
	Err error
}

func (e *UnresolvedRequestError) Error() string { return e.Err.Error() }

func (e *UnresolvedRequestError) Unwrap() error { return e.Err }

// callPreInstall asks the plugin to resolve version and checks the versions and names it
// returns. The name is that of the copy install is making, or empty; label is what the
// debug log calls the request. It writes nothing, but the plugin can do anything, so call
// it without a lock.
func (b *impl) callPreInstall(version, name Version, label string, installedSdks map[string]*plugin.InstalledPackageItem, options map[string]string) (*plugin.PreInstallHookResult, error) {
	ctx := &plugin.PreInstallHookCtx{
		Version:       string(version),
		InstalledSdks: installedSdks,
		Options:       options,
		// A copy has a fixed destination. Otherwise the path depends on the
		// version PreInstall will return, not the request it received.
		InstallPathFor: func(resolved string) (string, error) {
			if name == "" {
				if err := checkResolvedVersion(resolved); err != nil {
					return "", err
				}
			}
			return b.mainRuntimePath(cmp.Or(name, Version(resolved))), nil
		},
	}
	logger.Debugf("Calling PreInstall hook for %s\n", label)
	info, err := b.plugin.PreInstall(ctx)
	if b.plugin.IsNoResultProvided(err) {
		return nil, &UnresolvedRequestError{Err: errors.New("no installable runtime provided")}
	}
	if err != nil {
		logger.Debugf("PreInstall hook failed for %s: %v\n", label, err)
		return nil, &UnresolvedRequestError{Err: plugin.HookError("plugin [PreInstall] method error: ", err)}
	}
	if info == nil || info.PreInstallPackageItem == nil {
		return nil, &UnresolvedRequestError{Err: errors.New("no information about the current version")}
	}
	info.Name = b.plugin.Name
	if err := checkPreInstallPaths(info); err != nil {
		err = fmt.Errorf("plugin [PreInstall] method error: %w", err)
		if info.Version == "" {
			err = &UnresolvedRequestError{Err: err}
		}
		return nil, err
	}
	return info, nil
}

// install is InstallResolved and InstallAs. Without a name the installation is kept
// under the version PreInstall resolves the request to; with one, under name, and the
// version it resolves to is recorded in the receipt.
func (b *impl) install(version, name Version, opts InstallOptions) (installed Version, installErr error) {
	reinstall := opts.Reinstall
	if opts.Locked != nil && name != "" {
		return "", errors.New("--locked cannot be combined with --as")
	}
	// PreInstall does not know the name of a copy, so a copy is reinstalled from the
	// version it was asked for, and the reinstall has to resolve to the version it has.
	exact := version
	// A request such as lts/* is for PreInstall to resolve and names no directory of
	// the SDK, so nothing is looked up under it: as a path it could reach outside of
	// the SDK. What PreInstall resolves it to is checked before anything is written.
	plain := CheckPathElement("version", string(version)) == nil
	// A reinstall that was interrupted left the previous installation beside the
	// directory of the version. It counts as installed, so it is put back first.
	if name == "" && plain {
		if err := b.recoverReinstall(version); err != nil {
			return "", fmt.Errorf("cannot install %s: %w", b.Label(version), err)
		}
	}
	var receipt *Receipt // of the version to reinstall
	if reinstall && name == "" && plain {
		var err error
		if receipt, err = b.recordedReceipt(version); err != nil {
			return "", fmt.Errorf("cannot reinstall %s: %w", b.Label(version), err)
		}
		if opts.Locked != nil && (receipt.IsCopy() || b.isCopy(version)) {
			return "", fmt.Errorf("cannot reinstall %s with --locked: it is a copy made with `vfox install --as`", b.Label(version))
		}
		if receipt != nil && receipt.Options != nil {
			opts.ToolOptions = receipt.Options
		}
		if receipt.IsCopy() {
			version, name, exact = Version(receipt.Requested), version, Version(receipt.Resolved)
		} else if b.isCopy(version) {
			// Marked as a copy, but the receipt that says what it is a copy of
			// cannot be read, so it cannot be reinstalled as one or as a version.
			_, err := readReceipt(b.packagePath(version))
			if err == nil {
				err = errors.New("its receipt does not say what it is a copy of")
			}
			return "", fmt.Errorf("cannot reinstall %s, a copy made with `vfox install --as`: %w; fix the permissions of %s or remove it", b.Label(version), err, b.packagePath(version))
		}
	}
	named := name != ""
	label := b.Label(version)
	if named {
		label = b.Label(name)
	}
	logger.Debugf("Installing SDK: %s (reinstall: %v)\n", label, reinstall)

	if named {
		if err := ValidCopyName(string(name)); err != nil {
			return "", err
		}
		if !reinstall && b.nameTaken(name) {
			return "", b.nameTakenError(name)
		}
	} else if reinstall && plain {
		if target, linked := b.linkedTarget(version); linked {
			return "", fmt.Errorf("%s is linked to %s and was not installed by vfox; `vfox uninstall %s` removes the link", label, target, label)
		}
	} else if plain && b.CheckRuntimeExist(version) && !b.installationRunning(version) {
		if opts.Locked != nil {
			if err := b.verifyInstalledAgainstLock(label, version, opts.Locked); err != nil {
				return "", err
			}
		}
		fmt.Printf("%s is already installed\n", label)
		logger.Debugf("SDK %s already exists\n", label)
		return version, nil
	}

	// The installation writes only under the installation root it resolved, so
	// a root that a migration is moving or has moved away from is refused
	// before anything is created, naming the root the SDKs are in now. Checked
	// after the already-installed shortcut so installing an already-installed
	// version on a root the user cannot write succeeds as on main. The claim
	// in the loop below checks it again before the directory of the SDK is
	// created, so a migration that finishes while this one runs is caught too.
	if err := b.checkInstallRoot(); err != nil {
		return "", fmt.Errorf("cannot install %s: %w", label, err)
	}

	// An installation of this very version that is running is reported at once, as
	// before the SDK had a lock, rather than waited for.
	typed := version
	if named {
		typed = name
	}
	if (named || plain) && (b.hasPendingInstall(typed) || b.installationRunning(typed)) {
		lock, err := acquireInstallLock(b.versionLockPath(typed), exclusiveLock)
		if err != nil {
			return "", fmt.Errorf("cannot install %s: %w", label, err)
		}
		if err := lock.Close(); err != nil {
			return "", fmt.Errorf("close installation lock: %w", err)
		}
	}

	// PreInstall runs without a lock, so plugin code can take as long as it needs
	// and can install other versions of the SDK, as on main. The SDK lock is taken
	// after it, only to decide on the name the request resolved to and claim it, that
	// is, until its installation marker is written. If the list the plugin was given
	// changed meanwhile, another installation installed or claimed a version, which the
	// plugin may have mapped the request to, so it is asked again with the new list.
	// The lock is released before the download and PostInstall, so other versions of
	// the SDK, including one that a PostInstall installs, install side by side.
	var (
		sdkLock     *os.File
		rootLock    *os.File
		installInfo *plugin.PreInstallHookResult
		mainSdk     *plugin.PreInstallPackageItem
		sdkVersion  Version
		key         Version
		lock        *os.File
		keyExists   bool
	)
	releaseSDKLock := func() error {
		if sdkLock == nil {
			return nil
		}
		err := sdkLock.Close()
		sdkLock = nil
		if err != nil {
			return fmt.Errorf("close installation lock: %w", err)
		}
		return nil
	}
	// releaseRootLock is releaseSDKLock for the lock of the installation root,
	// which an iteration of the loop below holds from before it opens the lock
	// of the SDK until its version lock is taken.
	releaseRootLock := func() error {
		if rootLock == nil {
			return nil
		}
		err := rootLock.Close()
		rootLock = nil
		if err != nil {
			return fmt.Errorf("close installation root lock: %w", err)
		}
		return nil
	}
	defer func() {
		if err := releaseSDKLock(); err != nil {
			installErr = errors.Join(installErr, err)
		}
		if err := releaseRootLock(); err != nil {
			installErr = errors.Join(installErr, err)
		}
	}()
	// Only a plain install is given the installed versions. A reinstall replaces the
	// version as it was typed, --as makes a second copy on purpose, and --locked
	// resolves the exact locked version, so for all three the plugin resolves the
	// version as it would without the list.
	listed := !reinstall && !named && opts.Locked == nil
	var locked *lockedPlan
	requestLabel := label
	for {
		label = requestLabel
		installedSdks := map[string]*plugin.InstalledPackageItem{}
		var installing map[Version]bool
		if listed {
			installedSdks, installing = b.preInstallList()
		}
		var err error
		installInfo, err = b.callPreInstall(version, name, label, installedSdks, opts.ToolOptions)
		if err != nil {
			return "", err
		}
		mainSdk = installInfo.PreInstallPackageItem

		sdkVersion = Version(mainSdk.Version)
		// The installation is kept under its name, or under the version it resolved to.
		key = cmp.Or(name, sdkVersion)
		// A second check is required because the plug-in may change the version number,
		// for example, latest is resolved to a specific version number.
		label = b.Label(key)
		logger.Debugf("Resolved version: %s\n", sdkVersion)
		if opts.Locked != nil {
			locked, err = validateLockedPreInstall(b.Label(opts.Locked.Version), installInfo, opts.Locked)
			if err != nil {
				return "", err
			}
		}
		if reinstall && sdkVersion != exact {
			if named {
				return "", fmt.Errorf("%s is a copy of %s, which now resolves to %s, not the %s it was installed as; uninstall it and install it again with --as to get %s", label, version, sdkVersion, exact, sdkVersion)
			}
			return "", fmt.Errorf("%s resolves to %s; give the exact installed version to reinstall it", b.Label(version), label)
		}
		if named && sdkVersion == name {
			return "", fmt.Errorf("%s resolves to %s, so a copy of it cannot be named %s: name the copy differently", b.Label(version), sdkVersion, name)
		}

		// The list given to PreInstall leaves copies out, but a plugin can return any
		// name. A copy is selected only by its own name, so it cannot stand for the
		// version asked for.
		if !named && (b.isCopy(sdkVersion) || b.copyBeingMade(sdkVersion)) {
			return "", fmt.Errorf("plugin [PreInstall] method error: %s was resolved to %s, but %s is a copy made with `vfox install --as` and is selected only by its own name", b.Label(version), label, label)
		}

		// When PreInstall resolves a plain install to a version that is already
		// installed (and not being installed), check the install root without
		// creating .root.lock so read-only shared roots filled by older versions
		// succeed as on main; a held lock or migrated marker still refuses.
		alreadyInstalled := listed && !installing[key] && b.CheckRuntimeExist(key)
		if alreadyInstalled {
			rootLock, err = b.claimExistingRootLock()
		} else {
			// The lock of the installation root is taken before the lock of the
			// SDK, because opening the latter creates the directory of the SDK
			// under the root: a migration that finished while PreInstall ran left
			// its marker, which the claim reads, so the root is refused before
			// the SDK directory and its lock are created under one that was moved
			// away from, and a migration that is still running, holding the root
			// lock exclusively for its whole move, refuses this install instead.
			// The root lock is held until the version lock is taken below, so a
			// migration cannot start and move the root in between either.
			rootLock, err = b.claimRootLockForWrite()
		}
		if err != nil {
			return "", fmt.Errorf("cannot install %s: %w", label, err)
		}
		sdkLock, err = waitForInstallLock(filepath.Join(b.InstallPath, sdkInstallLockName), func() {
			pterm.Printf("Waiting for another installation of %s to finish...\n", b.Name)
		})
		if errors.Is(err, errInstallLockStillHeld) {
			return "", fmt.Errorf("cannot install %s: another installation of %s is still running after %s; try again when it is done", label, b.Name, installLockWait)
		}
		if err != nil {
			if alreadyInstalled && !IsInstallLockHeld(err) && b.CheckRuntimeExist(key) {
				fmt.Printf("%s is already installed\n", label)
				logger.Debugf("SDK %s already exists after version resolution\n", label)
				return key, nil
			}
			return "", fmt.Errorf("cannot install %s: %w", label, err)
		}
		if listed {
			// A version that went from installed to being reinstalled keeps its
			// key, so the versions being installed are compared as well.
			if now, nowInstalling := b.preInstallList(); !sameVersions(installedSdks, now) || !sameInstalling(installing, nowInstalling) {
				logger.Debugf("Installed versions changed during PreInstall of %s; asking again\n", requestLabel)
				if err := releaseSDKLock(); err != nil {
					return "", err
				}
				if err := releaseRootLock(); err != nil {
					return "", err
				}
				continue
			}
			if afterInstallListRecheck != nil {
				afterInstallListRecheck()
			}
		}
		// Recheck after taking the SDK lock in case a copy was claimed meanwhile.
		if !named && (b.isCopy(sdkVersion) || b.copyBeingMade(sdkVersion)) {
			return "", fmt.Errorf("plugin [PreInstall] method error: %s was resolved to %s, but %s is a copy made with `vfox install --as` and is selected only by its own name", b.Label(version), label, label)
		}
		if err := b.inspectError(key); err != nil {
			return "", fmt.Errorf("cannot tell whether %s is installed: %w; fix the permissions of %s or remove it", label, err, b.packagePath(key))
		}
		// A request mapped to a version that another installation is still
		// installing waits for that installation without the SDK lock, so the
		// installation it waits for never waits on it, and is decided again after.
		if installing[key] && key != typed {
			if err := releaseSDKLock(); err != nil {
				return "", err
			}
			if err := releaseRootLock(); err != nil {
				return "", err
			}
			if err := b.waitForInstallation(requestLabel, key); err != nil {
				return "", err
			}
			continue
		}
		// If we skipped creating .root.lock because key was already installed,
		// but key disappeared before we took its version lock (for example,
		// uninstalled concurrently), loop to claim .root.lock before installing.
		if rootLock == nil && alreadyInstalled && !b.CheckRuntimeExist(key) {
			if err := releaseSDKLock(); err != nil {
				return "", err
			}
			continue
		}
		hadRootLock := rootLock != nil
		lock, err = acquireInstallLock(b.versionLockPath(key), exclusiveLock)
		// The version lock is what the installation holds from the claim on,
		// so the root lock can go: a migration that starts now finds the
		// version lock, as one that starts later during the download does.
		rootErr := releaseRootLock()
		if err != nil {
			if alreadyInstalled && !IsInstallLockHeld(err) && rootErr == nil && b.CheckRuntimeExist(key) {
				fmt.Printf("%s is already installed\n", label)
				logger.Debugf("SDK %s already exists after version resolution\n", label)
				return key, nil
			}
			return "", errors.Join(fmt.Errorf("cannot install %s: %w", label, err), rootErr)
		}
		if rootErr != nil {
			return "", rootErr
		}
		// The version PreInstall resolved to, or a reinstall that was interrupted
		// since the start of this one, was not looked at yet.
		if err := b.restorePrevious(key); err != nil {
			return "", errors.Join(fmt.Errorf("cannot install %s: %w", label, err), lock.Close())
		}
		keyExists = !named && !reinstall && b.CheckRuntimeExist(key)
		// Uninstall takes no SDK lock, only the version and root locks, so a
		// version PreInstall was told is installed can be gone by now. The
		// plugin may have answered with no more than its name, so it is asked
		// again rather than installing that answer. Also re-loop if we did not
		// hold .root.lock and the version disappeared meanwhile.
		if _, given := installedSdks[string(key)]; (listed && given && !keyExists) || (!hadRootLock && !keyExists) {
			logger.Debugf("%s was uninstalled during the install of %s; asking again\n", label, requestLabel)
			if err := lock.Close(); err != nil {
				return "", fmt.Errorf("close installation lock: %w", err)
			}
			if err := releaseSDKLock(); err != nil {
				return "", err
			}
			continue
		}
		break
	}
	defer func() {
		if err := lock.Close(); err != nil {
			installErr = errors.Join(installErr, fmt.Errorf("close installation lock: %w", err))
		}
	}()
	newDirPath := b.packagePath(key)
	// The directory is removed below, so it has to be one of the SDK's own.
	if !isDirectChild(b.InstallPath, newDirPath) {
		return "", fmt.Errorf("cannot install %s: %s is not a directory of %s", label, newDirPath, b.InstallPath)
	}
	// Rechecked while holding the lock, before cleaning an interrupted attempt; a
	// plain install did so in the loop above.
	if named {
		if !reinstall && b.nameTaken(key) {
			return "", b.nameTakenError(key)
		}
	} else if keyExists {
		if opts.Locked != nil {
			if err := b.verifyInstalledAgainstLock(label, key, opts.Locked); err != nil {
				return "", err
			}
		}
		fmt.Printf("%s is already installed\n", label)
		logger.Debugf("SDK %s already exists after version resolution\n", label)
		return key, nil
	}
	if err := b.checkRequiredChecksums(label, installInfo, newDirPath, locked); err != nil {
		return "", err
	}
	// On --reinstall --locked with an already complete installation, keep the old
	// directory, its receipt, and its visible state untouched until every locked
	// source has been downloaded and verified. Do NOT move it aside or write
	// .installing before replacement: if the process is killed abruptly
	// (SIGINT/SIGKILL), the OS releases the exclusive version lock
	// (.v-<key>.lock) immediately and the intact installation remains visible and
	// preserved. Meanwhile, other commands (uninstall, concurrent install, link,
	// migrate) observe the held version lock. For all other installs, move any
	// existing version aside (for --reinstall) and write .installing under the SDK
	// lock before releasing it and before any download.
	preserveExisting := reinstall && opts.Locked != nil && b.CheckRuntimeExist(key)

	// The receipt of the version is kept beside it until there is a new one: a
	// reinstall that fails without a previous installation to go back to can then be
	// repeated. Any other installation replaces what a kept receipt describes.
	if !preserveExisting {
		if receipt != nil {
			if err := b.keepReceipt(key, receipt); err != nil {
				return "", fmt.Errorf("cannot reinstall %s: %w", label, err)
			}
		} else if err := b.dropKeptReceipt(key); err != nil {
			return "", fmt.Errorf("cannot install %s: %w", label, err)
		}
	}
	success := false
	logger.Debugf("Installing to path: %s\n", newDirPath)
	// The old directory is only moved aside, so that it can be put back if the new
	// installation fails. What an interrupted installation left is not worth that.
	setAside := false
	if !preserveExisting && reinstall && !b.hasPendingInstall(key) {
		var err error
		if setAside, err = b.setAside(key); err != nil {
			return "", errors.Join(fmt.Errorf("cannot reinstall %s, it was left as it is: its directory could not be moved aside: %w", label, err), b.dropKeptReceipt(key))
		}
	}
	// Keep the marker outside the payload so failed cleanup cannot erase it
	// before removing files still held open by a child process on Windows.
	markerPath := b.installMarkerPath(key)
	markerWritten := false
	writeMarker := func() error {
		if err := os.WriteFile(markerPath, nil, 0600); err != nil {
			return fmt.Errorf("mark installation in progress: %w", err)
		}
		markerWritten = true
		return nil
	}
	if !preserveExisting {
		if err := writeMarker(); err != nil {
			return "", errors.Join(err, b.restorePrevious(key))
		}
	}
	// Ordinary errors clean up immediately. Process termination leaves the
	// marker behind (once replacement has begun) and releases the OS lock; the
	// next attempt can retry.
	var moves localMoves
	defer func() {
		if !success {
			if preserveExisting {
				if markerWritten {
					if err := os.Remove(markerPath); err != nil && !os.IsNotExist(err) {
						installErr = errors.Join(installErr, fmt.Errorf("remove installation marker: %w", err))
					}
				}
				return
			}
			if err := moves.undo(newDirPath); err != nil {
				kept, keepErr := b.keepLocalFiles(key)
				if keepErr != nil {
					installErr = errors.Join(installErr, fmt.Errorf("%s holds local files that could not be moved back; move them out first, the next install of %s deletes them:\n%w", newDirPath, label, errors.Join(err, keepErr)))
					return
				}
				installErr = errors.Join(installErr, fmt.Errorf("local files that could not be moved back were kept in %s:\n%w", kept, err))
			}
			if setAside {
				installErr = errors.Join(installErr, b.restorePrevious(key))
				return
			}
			if err := util.RemoveTree(newDirPath); err != nil {
				installErr = errors.Join(installErr, fmt.Errorf("clean incomplete installation: %w", err))
			} else if err := os.Remove(b.copyMarkerPath(key)); err != nil && !os.IsNotExist(err) {
				installErr = errors.Join(installErr, fmt.Errorf("remove copy marker: %w", err))
			} else if err := os.Remove(markerPath); err != nil && !os.IsNotExist(err) {
				installErr = errors.Join(installErr, fmt.Errorf("remove installation marker: %w", err))
			}
		}
	}()
	// A copy is marked beside its directory, where the mark can be read when the
	// directory cannot be entered and while the copy is being installed. Installing
	// a version under the name of a copy that is gone drops a mark it left.
	if named {
		if err := os.WriteFile(b.copyMarkerPath(key), nil, 0644); err != nil {
			return "", fmt.Errorf("mark copy: %w", err)
		}
	} else if !preserveExisting {
		if err := os.Remove(b.copyMarkerPath(key)); err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("remove copy marker: %w", err)
		}
	}
	// The name is claimed (by the version lock and, when not preserving an intact
	// installation, the marker), so other installations of the SDK can go ahead.
	if err := releaseSDKLock(); err != nil {
		return "", err
	}

	mainDownload := *mainSdk
	mainDownload.Name = strings.ToLower(b.Name)
	var staged *stagedLockedSource
	if opts.Locked != nil {
		emitLockedNotices(opts.Locked.NoticeWriter, locked.notices)
		var err error
		staged, err = b.stageLockedSources(&mainDownload, installInfo.Addition, newDirPath, locked)
		if err != nil {
			return "", err
		}
		defer staged.cleanup()
	}

	if preserveExisting {
		if receipt != nil {
			if err := b.keepReceipt(key, receipt); err != nil {
				return "", fmt.Errorf("cannot reinstall %s: %w", label, err)
			}
		} else if err := b.dropKeptReceipt(key); err != nil {
			return "", fmt.Errorf("cannot install %s: %w", label, err)
		}
		if err := os.Remove(b.copyMarkerPath(key)); err != nil && !os.IsNotExist(err) {
			return "", fmt.Errorf("remove copy marker: %w", err)
		}
		if !b.hasPendingInstall(key) {
			var err error
			if setAside, err = b.setAside(key); err != nil {
				return "", errors.Join(fmt.Errorf("cannot reinstall %s, it was left as it is: its directory could not be moved aside: %w", label, err), b.dropKeptReceipt(key))
			}
		}
		preserveExisting = false
		if err := writeMarker(); err != nil {
			return "", err
		}
	}
	if err := util.RemoveTree(newDirPath); err != nil {
		return "", fmt.Errorf("remove interrupted installation: %w", err)
	}

	// The main runtime is where mainRuntimePath looks for it, so it is named after the
	// installation, which for a copy is not the version the plugin resolved to.
	// Progress and download errors name the SDK as installed by the user,
	// but the plugin and its receipt still identify it by PLUGIN.name.
	var (
		path string
		err  error
	)
	if staged != nil && staged.main != "" {
		path, err = b.unpackStagedSdk(&mainDownload, staged.main, b.mainRuntimePath(key))
		staged.main = ""
	} else {
		var mainLocked *shared.Checksum
		if locked != nil {
			mainLocked = locked.main
		}
		path, err = b.preInstallSdk(&mainDownload, b.mainRuntimePath(key), &moves, mainLocked)
	}

	if err != nil {
		return "", err
	}
	mainItem := &plugin.InstalledPackageItem{
		Name:    mainSdk.Name,
		Version: string(key),
		Path:    path,
		Note:    mainSdk.Note,
	}
	var additionItems []*plugin.InstalledPackageItem
	if len(installInfo.Addition) > 0 {
		pterm.Printf("There are %d additional files that need to be downloaded...\n", len(installInfo.Addition))
		for i, oSdk := range installInfo.Addition {
			dest := filepath.Join(newDirPath, additionDirName(oSdk.Name, oSdk.Version))
			if staged != nil && staged.additions[i] != "" {
				path, err = b.unpackStagedSdk(oSdk, staged.additions[i], dest)
				staged.additions[i] = ""
			} else {
				path, err = b.preInstallSdk(oSdk, dest, &moves, locked.additionChecksum(i))
			}
			if err != nil {
				return "", err
			}
			additionItems = append(additionItems, &plugin.InstalledPackageItem{
				Name:    additionRuntimePrefix + oSdk.Name,
				Version: oSdk.Version,
				Path:    path,
				Note:    oSdk.Note,
			})
		}
	}
	installedPackage := hookSdkInfo(mainItem, additionItems)
	postCtx := &plugin.PostInstallHookCtx{
		RootPath: newDirPath,
		SdkInfo:  installedPackage,
		Options:  opts.ToolOptions,
	}
	if b.plugin.HasFunction("PostInstall") {
		logger.Debugf("Running post-installation steps...\n")
		err = withPostInstallLock(b.versionLockPath(key), func() error {
			return b.plugin.PostInstall(postCtx)
		})
		if err != nil {
			return "", plugin.HookError("plugin [PostInstall] method error: ", err)
		}
	}
	// The receipt goes in before the marker comes off, so a finished
	// installation always has one.
	b.recordInstall(version, key, installInfo, installedPackage, opts.ToolOptions, newDirPath, locked)
	if err := os.Remove(markerPath); err != nil {
		return "", fmt.Errorf("finish installation: %w", err)
	}
	success = true
	if setAside {
		b.discardPrevious(key)
	}
	pterm.Printf("Install %s success! \n", pterm.LightGreen(label))
	logger.Debugf("SDK %s installed successfully\n", label)
	useCommand := fmt.Sprintf("vfox use %s", label)
	pterm.Printf("Please use `%s` to use it.\n", pterm.LightBlue(useCommand))

	// Copy command to clipboard in interactive TTY mode unless suppressed (e.g. non-interactive exec).
	if !opts.NoClipboard && util.IsTTY() {
		if err := util.CopyToClipboard(useCommand); err == nil {
			pterm.Printf("%s\n", pterm.LightYellow("Copied to clipboard, you can paste it now."))
		}
		// Silently ignore clipboard errors (not supported, utility not found, etc.)
	}

	return key, nil
}

// copyReceipt returns the receipt of a copy made by InstallAs, and nil for anything
// else: only a copy records the version its request resolved to.
func (b *impl) copyReceipt(name Version) *Receipt {
	receipt, err := readReceipt(b.packagePath(name))
	if err != nil {
		logger.Debugf("Ignoring unreadable receipt of %s: %v\n", b.Label(name), err)
		return nil
	}
	if !receipt.IsCopy() {
		return nil
	}
	return receipt
}

// isCopy reports whether an installed version is a copy made with InstallAs.
// Its mark beside the directory is read first, so that a copy whose directory
// cannot be entered is still known as one.
func (b *impl) isCopy(version Version) bool {
	// What an interrupted or running `install --as` left is not a copy yet: a
	// plain install of the name replaces it, or waits for it, as on main.
	if b.hasPendingInstall(version) {
		return false
	}
	if _, err := os.Lstat(b.copyMarkerPath(version)); err == nil {
		if _, err := os.Lstat(b.packagePath(version)); err == nil {
			return true
		}
	}
	return b.copyReceipt(version) != nil
}

// preInstallList is what a plain install gives PreInstall: the installed versions
// without the copies, those whose directory cannot be entered (a request resolved to
// one is refused), and the versions another installation is installing now, which
// it returns too (a request mapped to one waits for it).
func (b *impl) preInstallList() (map[string]*plugin.InstalledPackageItem, map[Version]bool) {
	installedSdks := b.matchableInstalledItems()
	for _, version := range b.uninspectableVersions() {
		installedSdks[string(version)] = b.installedItem(version)
	}
	installing := b.installingVersions()
	for version := range installing {
		installedSdks[string(version)] = b.installedItem(version)
	}
	return installedSdks, installing
}

// sameVersions reports whether two lists from preInstallList name the same versions.
func sameVersions(a, b map[string]*plugin.InstalledPackageItem) bool {
	if len(a) != len(b) {
		return false
	}
	for version := range a {
		if _, ok := b[version]; !ok {
			return false
		}
	}
	return true
}

// sameInstalling reports whether two sets of versions being installed, from
// preInstallList, are the same.
func sameInstalling(a, b map[Version]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for version := range a {
		if !b[version] {
			return false
		}
	}
	return true
}

// copyBeingMade reports whether another vfox is making a copy under version with
// `install --as` now. isCopy does not count it yet, and installingVersions leaves it
// out, so a plain install resolved to its name is refused as it is once the copy is
// made, rather than failing on the lock of the copy.
func (b *impl) copyBeingMade(version Version) bool {
	if _, err := os.Lstat(b.copyMarkerPath(version)); err != nil {
		return false
	}
	return b.hasPendingInstall(version) && b.installationRunning(version)
}

// copyMarkerPath is the mark InstallAs leaves beside the directory of a copy.
func (b *impl) copyMarkerPath(version Version) string {
	return filepath.Join(b.InstallPath, ".v-"+string(version)+".copy")
}

// installingVersions returns the versions that another installation is installing
// now: those with an .installing marker, a .previous directory, or an existing
// version directory whose exclusive version lock is held. Orphaned
// .v-<version>.lock files of uninstalled versions are never probed. Copies are
// left out, as installed ones are. With the SDK lock held it sees every name
// claimed so far, because a name is claimed under that lock.
func (b *impl) installingVersions() map[Version]bool {
	entries, err := os.ReadDir(b.InstallPath)
	if err != nil {
		return nil
	}
	candidates := make(map[Version]bool)
	locks := make(map[Version]bool)
	for _, entry := range entries {
		name := entry.Name()
		if version, ok := versionLockName(name); ok {
			locks[version] = true
			continue
		}
		if strings.HasPrefix(name, ".v-") && strings.HasSuffix(name, ".installing") {
			if version := Version(strings.TrimSuffix(strings.TrimPrefix(name, ".v-"), ".installing")); version != "" {
				candidates[version] = true
			}
			continue
		}
		if strings.HasPrefix(name, ".v-") && strings.HasSuffix(name, ".previous") {
			if version := Version(strings.TrimSuffix(strings.TrimPrefix(name, ".v-"), ".previous")); version != "" {
				candidates[version] = true
			}
			continue
		}
		if strings.HasPrefix(name, packageInstalledPrefix) {
			if version := Version(strings.TrimPrefix(name, packageInstalledPrefix)); version != "" {
				candidates[version] = true
			}
		}
	}
	installing := make(map[Version]bool)
	for version := range candidates {
		if !locks[version] {
			continue
		}
		if _, err := os.Lstat(b.copyMarkerPath(version)); err == nil {
			continue
		}
		if b.installationRunning(version) {
			installing[version] = true
		}
	}
	return installing
}

// installationRunning reports whether another operation holds the exclusive
// lock of version. Probing with a shared lock lets concurrent probes succeed
// without blocking each other, while still observing any exclusive lock held
// by an active install, reinstall, link, or uninstall.
func (b *impl) installationRunning(version Version) bool {
	file, err := openExistingInstallLock(b.versionLockPath(version))
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }() // Closing releases the lock if it was taken here.
	err = filelock.TryLock(file, sharedLock)
	return err != nil && filelock.IsHeld(err)
}

// afterInstallListRecheck, when set by a test, runs right after an install has found
// the list it gave PreInstall unchanged, with the SDK lock held.
var afterInstallListRecheck func()

// waitForInstallation waits, up to installLockWait, for the installation of version
// that another vfox is running. requested names the install that waits.
func (b *impl) waitForInstallation(requested string, version Version) error {
	label := b.Label(version)
	path := b.versionLockPath(version)
	if inPostInstallOf(path) {
		return fmt.Errorf("cannot install %s: it resolves to %s, and this install runs in the PostInstall of %s, so it would wait for itself", requested, label, label)
	}
	lock, err := waitForInstallLock(path, func() {
		pterm.Printf("Waiting for the installation of %s to finish...\n", label)
	})
	if errors.Is(err, errInstallLockStillHeld) {
		return fmt.Errorf("cannot install %s: it resolves to %s, and %s is still being installed after %s; try again when it is done", requested, label, label, installLockWait)
	}
	if err != nil {
		return fmt.Errorf("cannot install %s: %w", requested, err)
	}
	if err := lock.Close(); err != nil {
		return fmt.Errorf("close installation lock: %w", err)
	}
	return nil
}

// matchableVersions is InstalledList without the copies: the installed versions a
// typed version can stand for. A copy is selected only by its own name.
func (b *impl) matchableVersions() []Version {
	var versions []Version
	for _, version := range b.InstalledList() {
		if !b.isCopy(version) {
			versions = append(versions, version)
		}
	}
	return versions
}

// nameTaken reports whether a version is installed or linked under name, a link
// whose target has gone included. What an interrupted installation left behind does
// not count: installing under the name replaces it.
func (b *impl) nameTaken(name Version) bool {
	return b.CheckRuntimeExist(name) || b.brokenLink(name)
}

// nameTakenError says what holds name and how to free it.
func (b *impl) nameTakenError(name Version) error {
	label := b.Label(name)
	if target, linked := b.linkedTarget(name); linked {
		return fmt.Errorf("%s is already linked to %s; choose another name for the copy, or `vfox uninstall %s` removes the link", label, target, label)
	}
	return fmt.Errorf("%s is already installed; choose another name for the copy, or `vfox uninstall %s` removes it first", label, label)
}

// recordInstall leaves the receipt of a finished installation in its version
// directory. A receipt only informs later checks, so failing to write one is
// logged and never fails the installation.
func (b *impl) recordInstall(requested, version Version, info *plugin.PreInstallHookResult, installed map[string]*plugin.InstalledPackageItem, options map[string]string, packagePath string, locked *lockedPlan) {
	receipt := b.newReceipt(version, OriginInstalled)
	receipt.Requested = string(requested)
	// A copy kept under a name records the version the request resolved to.
	if resolved := Version(info.Version); resolved != version {
		receipt.Resolved = string(resolved)
	}
	var mainLocked *shared.Checksum
	if locked != nil {
		mainLocked = locked.main
	}
	receipt.Sources = append(receipt.Sources, applyLockedReceiptChecksum(receiptSource(info.PreInstallPackageItem), mainLocked))
	for i, addition := range info.Addition {
		receipt.Sources = append(receipt.Sources, applyLockedReceiptChecksum(receiptSource(addition), locked.additionChecksum(i)))
	}
	// Recorded even when there are none, which a receipt of an older vfox cannot say.
	receipt.Options = map[string]string{}
	maps.Copy(receipt.Options, options)
	mainPath := ""
	if main := installed[b.sdkName()]; main != nil {
		mainPath = main.Path
	}
	facts, err := b.fingerprint(version, installed, mainPath)
	if err != nil {
		logger.Debugf("No facts recorded for %s: %v\n", b.Label(version), err)
	}
	receipt.Facts = facts
	if err := writeReceipt(packagePath, receipt); err != nil {
		logger.Debugf("Failed to write the receipt of %s: %v\n", b.Label(version), err)
		return
	}
	if err := b.dropKeptReceipt(version); err != nil {
		logger.Debugf("%s: %v\n", b.Label(version), err)
	}
}

// requireChecksum reports whether installations must refuse sources that come
// without a checksum.
func (b *impl) requireChecksum() bool {
	return b.envContext != nil &&
		b.envContext.UserConfig != nil &&
		b.envContext.UserConfig.Security != nil &&
		b.envContext.UserConfig.Security.RequireChecksum
}

// isWithinDir reports whether path is dir or inside it, as written or with the
// links on both followed. Neither has to exist.
func isWithinDir(path, dir string) bool {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	within := func(path, dir string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	return within(absPath, absDir) || within(followLinks(absPath), followLinks(absDir))
}

// followLinks returns path with the links on it followed. Unlike with
// filepath.EvalSymlinks, what the links lead to does not have to exist.
func followLinks(path string) string {
	for links := 0; links < 255; links++ {
		link, rest, _ := firstLink(path, nil)
		next, ok := followLink(link, rest)
		if !ok {
			break
		}
		path = next
	}
	return path
}

// checkRequiredChecksums refuses an installation when security.requireChecksum
// is true and any file source (remote URL or local file) in the PreInstall
// result has no checksum. Items without a url and paths to existing
// directories are not covered; an addition inside versionDir does not exist
// until the main package is unpacked and is checked in moveLocalFile instead.
func (b *impl) checkRequiredChecksums(label string, info *plugin.PreInstallHookResult, versionDir string, locked *lockedPlan) error {
	if !b.requireChecksum() {
		return nil
	}
	check := func(item *plugin.PreInstallPackageItem, addition bool, lockedCS *shared.Checksum) error {
		if item == nil || item.Path == "" || len(item.Checksums()) > 0 || lockedCS != nil {
			return nil
		}
		if !strings.HasPrefix(item.Path, "https://") && !strings.HasPrefix(item.Path, "http://") {
			if stat, err := os.Stat(item.Path); err == nil {
				if stat.IsDir() {
					return nil
				}
			} else if addition && isWithinDir(item.Path, versionDir) {
				return nil
			}
		}
		if addition {
			return fmt.Errorf("%s (addition %s) comes without a checksum and security.requireChecksum is true: nothing was downloaded", label, item.Label())
		}
		return fmt.Errorf("%s comes without a checksum and security.requireChecksum is true: nothing was downloaded", label)
	}
	var mainLocked *shared.Checksum
	if locked != nil {
		mainLocked = locked.main
	}
	if err := check(info.PreInstallPackageItem, false, mainLocked); err != nil {
		return err
	}
	for i, add := range info.Addition {
		if err := check(add, true, locked.additionChecksum(i)); err != nil {
			return err
		}
	}
	return nil
}

func reportMismatch(mismatch string) error {
	fmt.Print(mismatch)
	return errors.New("checksum error")
}

// localMoves are the moves of local sources into a version directory, in order, each
// with the entries it took from the source.
type localMoves [][]localMove

type localMove struct {
	util.Move
	info os.FileInfo // of the entry at Dst, right after the move
}

// undo puts the sources back, the last one first, because one may have been taken out
// of another. It never replaces what is at the old path by now. An error means that
// dir, the version directory, still holds the only copy of a source.
func (m localMoves) undo(dir string) error {
	var errs []error
	kept := func(path, source string, err error) {
		if rel, relErr := filepath.Rel(dir, path); relErr == nil {
			path = rel
		}
		errs = append(errs, fmt.Errorf("%s was not moved back to %s: %w", path, source, err))
	}
	for _, moved := range slices.Backward(m) {
		var back []util.Move
		for _, move := range moved {
			current, err := os.Lstat(move.Dst)
			gone := errors.Is(err, fs.ErrNotExist)
			if gone || !os.SameFile(current, move.info) {
				if renamed := findEntry(dir, move.info); renamed != "" {
					kept(renamed, move.Src, errors.New("it was renamed"))
					continue
				}
			}
			if gone {
				continue // PostInstall removed it, so there is nothing to keep.
			}
			if _, err := os.Lstat(move.Src); err == nil {
				kept(move.Dst, move.Src, fs.ErrExist)
			} else if !errors.Is(err, fs.ErrNotExist) {
				kept(move.Dst, move.Src, err)
			} else {
				back = append(back, util.Move{Src: move.Dst, Dst: move.Src})
			}
		}
		if len(back) == 0 {
			continue
		}
		// If this fails, so do the moves.
		_ = os.MkdirAll(filepath.Dir(back[0].Dst), pathmeta.ReadWriteAuth)
		done, err := util.MoveAll(back)
		for _, move := range back[len(done):] {
			kept(move.Src, move.Dst, err)
		}
	}
	return errors.Join(errs...)
}

// findEntry returns the path below dir of the entry that info describes, or "".
func findEntry(dir string, info os.FileInfo) string {
	found := ""
	_ = filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		current, err := os.Lstat(path)
		// A new file can get the ID of a removed one. Then too much is kept, not too little.
		if err != nil || !os.SameFile(current, info) {
			return nil
		}
		found = path
		return filepath.SkipAll
	})
	return found
}

// keptPrefix starts the name of a directory with local files that a failed
// installation could not move back. It is outside the names of versions.
const keptPrefix = "kept-"

// keepLocalFiles moves the directory of version out of the way of the next
// installation and returns where it is.
func (b *impl) keepLocalFiles(version Version) (string, error) {
	dir, err := os.MkdirTemp(b.InstallPath, keptPrefix+string(version)+"-")
	if err != nil {
		return "", err
	}
	path := b.packagePath(version)
	kept := filepath.Join(dir, filepath.Base(path))
	if err := os.Rename(path, kept); err != nil {
		return "", errors.Join(err, os.Remove(dir))
	}
	return kept, nil
}

// moveLocalFile checks the local source and moves it, and adds what it moved to moves.
func (b *impl) moveLocalFile(info *plugin.PreInstallPackageItem, targetPath string, moves *localMoves) error {
	return b.moveLocalFileWithLocked(info, targetPath, moves, nil)
}

func (b *impl) moveLocalFileWithLocked(info *plugin.PreInstallPackageItem, targetPath string, moves *localMoves, locked *shared.Checksum) error {
	pterm.Printf("Moving %s to %s...\n", util.RedactSourceURL(info.Path), targetPath)
	// A source that is not there is reported by the move.
	if source, err := os.Stat(info.Path); err == nil {
		if source.IsDir() {
			if locked != nil {
				return fmt.Errorf("%s: %s locks a checksum, which cannot be verified against a directory", info.Label(), pathmeta.LockFileName)
			}
			if info.CheckSumItem != nil {
				// No digest describes a directory, so the receipt must not record one. It is
				// written from another copy of the main package, which shares the checksums.
				*info.CheckSumItem = plugin.CheckSumItem{}
			}
		} else if b.requireChecksum() && len(info.Checksums()) == 0 && locked == nil {
			return fmt.Errorf("%s comes without a checksum and security.requireChecksum is true", info.Label())
		}
		if !source.IsDir() {
			if err := verifyLockedChecksums(info.Label(), info, locked); err != nil {
				return err
			}
		}
	}
	// A part of a downloaded package is not the user's, so it need not go back unless
	// a local source was moved before it, which it may be a part of.
	source, err := filepath.Abs(info.Path)
	downloaded := len(*moves) == 0 && err == nil && leadsThrough(source, filepath.Dir(targetPath))
	moved, err := util.MoveFilesRecorded(info.Path, targetPath)
	if len(moved) > 0 && !downloaded {
		var taken []localMove
		for _, move := range moved {
			info, _ := os.Lstat(move.Dst)
			os.SameFile(info, info) // Windows reads the file ID only now, by path.
			taken = append(taken, localMove{Move: move, info: info})
		}
		*moves = append(*moves, taken)
	}
	if err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			// A PreInstall source can be a URL with credentials, and the
			// PathError prints its Path, so the copy the user sees is redacted.
			redacted := *pathErr
			redacted.Path = util.RedactSourceURL(pathErr.Path)
			err = &redacted
		}
		return fmt.Errorf("failed to move file, err:%w", err)
	}
	return nil
}

// credentialHeaders are the request headers of a plugin that a GitHub mirror must not see.
var credentialHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie"}

// downloadSource returns the URL and the headers to fetch a package with. An archive on
// github.com comes from the GitHub mirror of the user, if there is one, and the
// credentials that the plugin gave for GitHub are left out. info keeps the URL of the
// plugin, which the receipt records.
func (b *impl) downloadSource(info *plugin.PreInstallPackageItem) (string, map[string]string) {
	source := b.envContext.UserConfig.GitHub.DownloadURL(info.Path)
	if source == info.Path {
		return source, info.Headers
	}
	headers := maps.Clone(info.Headers)
	maps.DeleteFunc(headers, func(key, _ string) bool {
		return slices.Contains(credentialHeaders, http.CanonicalHeaderKey(key))
	})
	return source, headers
}

// downloadAndVerify fetches the archive at u as download does and compares it
// with checks. mismatch describes the first plugin checksum that failed, and
// lockedErr describes a locked checksum mismatch from vfox.lock.
func (b *impl) downloadAndVerify(label string, u *url.URL, headers map[string]string, checks []checksumCheck, fromZero bool) (path string, resumed bool, mismatch string, lockedErr error, err error) {
	path, resumed, err = b.download(label, u, headers, fromZero)
	if err != nil {
		return "", false, "", nil, fmt.Errorf("failed to download %s file, err:%w", label, err)
	}
	// A server can answer 200 with an empty body. An SDK payload is never
	// 0 bytes, and without this check the empty file is installed and the
	// install is reported as a success (#1051).
	if downloaded, err := os.Stat(path); err != nil {
		removeDownload(path)
		return "", false, "", nil, fmt.Errorf("failed to stat downloaded %s file, err:%w", label, err)
	} else if downloaded.Size() == 0 {
		removeDownload(path)
		return "", false, "", nil, fmt.Errorf("downloaded file is empty: %s", util.RedactSourceURL(u.String()))
	}
	for _, check := range checks {
		mismatch, lockedErr = checkFileDigest(label, check, path)
		if mismatch != "" || lockedErr != nil {
			break
		}
	}
	return path, resumed, mismatch, lockedErr, nil
}

// removeDownload removes a downloaded file and the directory it was downloaded to.
func removeDownload(path string) {
	_ = os.Remove(path)
	_ = os.Remove(filepath.Dir(path))
}

func (b *impl) fetchAndVerifyRemoteFile(info *plugin.PreInstallPackageItem, locked *shared.Checksum) (string, error) {
	source, headers := b.downloadSource(info)
	u, err := url.Parse(source)
	label := info.Label()
	if err != nil {
		return "", util.RedactError(err)
	}
	checks := buildChecksumChecks(info, locked)
	filePath, resumed, mismatch, lockedErr, err := b.downloadAndVerify(label, u, headers, checks, false)
	if err == nil && (mismatch != "" || lockedErr != nil) && resumed {
		// The parts may come from two versions of the file.
		removeDownload(filePath)
		_, _ = fmt.Fprintf(os.Stderr, "%s: the resumed download does not match its checksum, downloading all of it again\n", label)
		filePath, _, mismatch, lockedErr, err = b.downloadAndVerify(label, u, headers, checks, true)
	}
	if err != nil {
		return "", err
	}
	if lockedErr != nil {
		removeDownload(filePath)
		return "", lockedErr
	}
	if mismatch != "" {
		removeDownload(filePath)
		return "", reportMismatch(mismatch)
	}
	return filePath, nil
}

func unpackOrMoveRemoteFile(filePath, targetPath string) error {
	defer removeDownload(filePath)
	decompressor := util.NewDecompressor(filePath, util.KeepModTimes)
	if decompressor == nil {
		// If it is not a compressed file, move file to the corresponding sdk directory,
		// and the rest be handled by the PostInstall function.
		if err := util.MoveFiles(filePath, targetPath); err != nil {
			return fmt.Errorf("failed to move file, err:%w", err)
		}
		return nil
	}
	pterm.Printf("Unpacking %s...\n", filePath)
	if err := decompressor.Decompress(targetPath); err != nil {
		return fmt.Errorf("unpack failed, err:%w", err)
	}
	return nil
}

func (b *impl) moveRemoteFile(info *plugin.PreInstallPackageItem, targetPath string) error {
	return b.moveRemoteFileWithLocked(info, targetPath, nil)
}

func (b *impl) moveRemoteFileWithLocked(info *plugin.PreInstallPackageItem, targetPath string, locked *shared.Checksum) error {
	filePath, err := b.fetchAndVerifyRemoteFile(info, locked)
	if err != nil {
		return err
	}
	return unpackOrMoveRemoteFile(filePath, targetPath)
}

func (b *impl) unpackStagedSdk(info *plugin.PreInstallPackageItem, stagedPath, sdkDestPath string) (string, error) {
	pterm.Printf("Preinstalling %s...\n", info.Label())
	if !util.FileExists(sdkDestPath) {
		if err := os.MkdirAll(sdkDestPath, pathmeta.ReadWriteAuth); err != nil {
			removeDownload(stagedPath)
			return "", fmt.Errorf("failed to create directory, err:%w", err)
		}
	}
	if err := unpackOrMoveRemoteFile(stagedPath, sdkDestPath); err != nil {
		return "", err
	}
	return sdkDestPath, nil
}

// CheckPathElement refuses a value that becomes part of a file name but would
// reach another directory: ".", "..", or one with a path separator or a NUL byte.
func CheckPathElement(what, value string) error {
	if value == "." || value == ".." || strings.ContainsAny(value, "/\\\x00") ||
		value != "" && filepath.Base(value) != value {
		return fmt.Errorf("invalid %s %q: it must not be \".\", \"..\" or contain '/' or '\\'", what, value)
	}
	return nil
}

func checkResolvedVersion(version string) error {
	if version == "" {
		return errors.New("no version number provided")
	}
	return CheckPathElement("version", version)
}

// checkPreInstallPaths checks the version PreInstall resolved to and the names and
// versions of its additions, which name directories of the installation.
func checkPreInstallPaths(info *plugin.PreInstallHookResult) error {
	if err := checkResolvedVersion(info.Version); err != nil {
		return err
	}
	for _, add := range info.Addition {
		if add == nil {
			continue
		}
		if err := CheckPathElement("addition name", add.Name); err != nil {
			return err
		}
		if err := CheckPathElement("addition version", add.Version); err != nil {
			return err
		}
	}
	return nil
}

// additionDirName names the directory of an additional runtime inside its version
// directory: add-{name}-{version}, or add-{name} when it has no version. The main
// runtime is named by mainRuntimePath.
func additionDirName(name, version string) string {
	if version == "" {
		return additionRuntimePrefix + name
	}
	return additionRuntimePrefix + name + "-" + version
}

func (b *impl) preInstallSdk(info *plugin.PreInstallPackageItem, sdkDestPath string, moves *localMoves, locked *shared.Checksum) (string, error) {
	pterm.Printf("Preinstalling %s...\n", info.Label())

	path := sdkDestPath
	if !util.FileExists(path) {
		if err := os.MkdirAll(path, pathmeta.ReadWriteAuth); err != nil {
			return "", fmt.Errorf("failed to create directory, err:%w", err)
		}
	}
	if info.Path == "" {
		return path, nil
	}
	if strings.HasPrefix(info.Path, "https://") || strings.HasPrefix(info.Path, "http://") {
		if err := b.moveRemoteFileWithLocked(info, path, locked); err != nil {
			return "", err
		}
		return path, nil
	} else {
		if err := b.moveLocalFileWithLocked(info, path, moves, locked); err != nil {
			return "", err
		}
		return path, nil
	}
}

// Uninstall removes version. If it is the global version, the first of
// fallbacks that can be used takes over, or with no fallbacks the global setting
// is removed. The global switch runs before PreUninstall, so the hook never runs
// for a version the global setting cannot leave.
//
// If the global version is another one that is linked into the directory of
// version, nothing is removed. Other versions linked into it stop working, and a
// warning names each.
//
// The removal takes effect in one step, by renaming the directory of the
// version. If anything fails up to and including that step, the version stays
// installed, and the global entry and links are set back to what they were. If
// that fails too, the error says what the global version is. After the rename,
// the version is gone, and what can still fail is removing the global links into
// it (ErrLinksLeft) and deleting its files (ErrFilesLeft). The next Uninstall of
// the same version does what is left, whether it was installed again or not.
//
// What an interrupted installation of version left is removed the same way, but
// without PreUninstall. A version that is being installed right now is refused.
func (b *impl) Uninstall(version Version, fallbacks ...Version) error {
	return b.UninstallWithOptions(version, UninstallOptions{}, fallbacks...)
}

// UninstallWithOptions is Uninstall with explicit behavior options. Options that
// version does not allow are refused before anything changes.
func (b *impl) UninstallWithOptions(version Version, opts UninstallOptions, fallbacks ...Version) (err error) {
	label := b.Label(version)
	logger.Debugf("Uninstalling SDK: %s\n", label)
	// The version names the directory that is removed, so it must not reach outside
	// of the SDK.
	if err := CheckPathElement("version", string(version)); err != nil {
		return err
	}

	if opts.SkipInstallerCleanup {
		if err := b.checkSkipInstallerCleanup(version); err != nil {
			return fmt.Errorf("installer cleanup of %s cannot be skipped, so nothing was removed: %w", label, err)
		}
	}

	// A reinstall that was interrupted left the previous installation beside the
	// directory of the version. It is put back, so that it is removed like any other.
	if err := b.recoverReinstall(version); err != nil {
		return fmt.Errorf("cannot uninstall %s: %w", label, err)
	}

	// Without the global config there is no telling whether it names the version, or
	// one that is linked into its directory.
	globalEntry, err := b.globalEntry()
	if err != nil {
		return fmt.Errorf("could not read the global version, so nothing was removed: %w", err)
	}

	// The lock of an interrupted installation is claimed before anything is read
	// from it, so that no installation of it starts meanwhile.
	versionLock, err := b.claimInterrupted(version)
	if err != nil {
		return err
	}
	if versionLock != nil {
		defer func() {
			if closeErr := versionLock.Close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close installation lock: %w", closeErr))
			}
		}()
	}
	interrupted := versionLock != nil
	// kept says what a version that could not be removed still is.
	kept := "is still installed"
	if interrupted {
		kept = "is still an interrupted installation"
	}

	installed := b.CheckRuntimeExist(version)
	// A link whose target has gone away no longer counts as installed, but it
	// is still there to be removed.
	if !installed && !interrupted && !b.brokenLink(version) {
		linksLeft, err := b.linksLeft(version, globalEntry)
		if err != nil {
			return fmt.Errorf("could not read the global links: %w", err)
		}
		files := b.leftovers(version)
		receiptLeft := b.keptReceiptLeft(version)
		if linksLeft || len(files) > 0 || receiptLeft {
			// The removal takes the lock of the installation root, so it does
			// not race with a migration that moves the root.
			rootLock, lockErr := b.claimRootLock()
			if lockErr != nil {
				return fmt.Errorf("cannot uninstall %s: %w", label, lockErr)
			}
			if linksLeft {
				err = b.removeLinksTo(version)
			}
			err = errors.Join(err, b.deleteLeftovers(version, files))
			if receiptLeft {
				err = errors.Join(err, b.deleteKeptReceipt(version))
			}
			if err == nil {
				pterm.Printf("Removed what was left of %s.\n", label)
			}
			err = errors.Join(err, rootLock.Close())
			return err
		}
		logger.Debugf("SDK %s not installed\n", label)
		return fmt.Errorf("%s is not installed", pterm.Red(label))
	}
	path := b.packagePath(version)
	logger.Debugf("Uninstalling from path: %s\n", path)

	linkedTo, linked := b.linkedTarget(version)
	if linked {
		if err = b.checkLink(version); err != nil {
			return err
		}
	}
	var sdkPackage *RuntimePackage
	if installed {
		sdkPackage, err = b.GetRuntimePackage(version)
		if err != nil {
			logger.Debugf("Failed to get runtime package for %s: %v\n", label, err)
			return
		}
	}

	// Versions linked into the directory of this one break when it goes. The global
	// version must not.
	dependents := b.Dependents(version)
	checkGlobal := func() error {
		if globalEntry == nil || !slices.Contains(dependents, Version(globalEntry.Version)) {
			return nil
		}
		return fmt.Errorf("the global version %s is linked into the directory of %s, so nothing was removed: switch or unset the global version first (vfox unuse -g %s)", b.Label(Version(globalEntry.Version)), label, strings.ToLower(b.Name))
	}
	if err = checkGlobal(); err != nil {
		return err
	}

	// Claim the version lock before changing the global setting or running
	// PreUninstall so Uninstall cannot remove a version while another process is
	// installing or reinstalling it (for example, --reinstall --locked during
	// download before the .installing marker is written).
	if !interrupted {
		lock, lockErr := b.tryLockVersionForUninstall(version)
		if lockErr != nil {
			return fmt.Errorf("cannot uninstall %s: %w", label, lockErr)
		}
		if lock != nil {
			versionLock = lock
			defer func() {
				if closeErr := lock.Close(); closeErr != nil {
					err = errors.Join(err, fmt.Errorf("close installation lock: %w", closeErr))
				}
			}()
			if installed && b.hasPendingInstall(version) {
				return fmt.Errorf("%s is not installed", pterm.Red(label))
			}
		}
	}

	// If the global scope asks for the version to be uninstalled, it has to stop
	// doing so. A version only a project or session asks for leaves the global
	// setting alone.
	isGlobal := false
	var before globalState
	var takesOver Version
	for !isGlobal && globalEntry != nil && Version(globalEntry.Version) == version {
		before, takesOver, err = b.releaseGlobal(version, fallbacks)
		if err == nil {
			isGlobal = true
			continue
		}
		if !errors.Is(err, errGlobalChanged) {
			return err
		}
		// Another process made its own selection meanwhile. That one stays.
		if globalEntry, err = b.globalEntry(); err != nil {
			return fmt.Errorf("could not read the global version, so nothing was removed: %w", err)
		}
		if err = checkGlobal(); err != nil {
			return err
		}
	}
	// undo puts the global setting back for a version that stays installed.
	undo := func(cause error) error {
		if !isGlobal {
			return cause
		}
		if undoErr := b.restoreGlobal(version, takesOver, before); undoErr != nil {
			now := "there is no global version now"
			if current := b.globalVersion(); current != "" {
				now = "the global version is " + b.Label(current) + " now"
			}
			return errors.Join(cause, fmt.Errorf("%s %s, but %s: it could not be set back, `vfox use -g %s` does it: %w", label, kept, now, label, undoErr))
		}
		return cause
	}

	// vfox does not own the files of a linked version, so the plugin has
	// nothing of its own to clean up in them.
	hookRan := ""
	if installed && !linked && b.loaded() && b.plugin.HasFunction("PreUninstall") {
		logger.Debugf("Calling PreUninstall hook for %s\n", label)
		// Give the plugin a chance before actually uninstalling targeted version.
		preUninstallCtx := &plugin.PreUninstallHookCtx{
			Main:                 convertRuntime2InstalledPackageItem(sdkPackage.Runtime),
			SdkInfo:              sdkInfoOf(sdkPackage),
			SkipInstallerCleanup: opts.SkipInstallerCleanup,
		}
		if opts.SkipInstallerCleanup {
			warnings := opts.Warnings
			if warnings == nil {
				warnings = os.Stderr
			}
			pterm.Warning.WithWriter(warnings).Printf("Skipping the Windows installer cleanup of %s in %s. Registry entries, shortcuts and file associations of its installer may be left behind.\n", label, path)
		}
		err = b.plugin.PreUninstall(preUninstallCtx)
		if err != nil {
			logger.Debugf("PreUninstall hook failed for %s: %v\n", label, err)
			return undo(err)
		}
		hookRan = ", but its PreUninstall hook has already run"
	}

	// The removal takes the lock of the installation root, shared as an
	// installation takes it, so it excludes only a migration of the root and
	// not another removal or claim. It is held from the rename on, so the
	// PreUninstall hook above runs without it.
	rootLock, err := b.claimRootLock()
	if err != nil {
		return undo(fmt.Errorf("cannot uninstall %s: %w", label, err))
	}
	defer func() { err = errors.Join(err, rootLock.Close()) }()

	removing := b.freeLeftoverPath(version)
	logger.Debugf("Moving %s to %s\n", path, removing)
	// On Windows, concurrent readers (such as preInstallList, InstalledList,
	// Dependents, or antivirus scanners) can briefly hold a handle inside the
	// version directory and cause os.Rename to return a transient access-denied
	// or sharing-violation error. RenameDir retries briefly for that case.
	err = util.RenameDir(path, removing)
	// An installation can be interrupted before it creates the directory.
	if err != nil && (!interrupted || !os.IsNotExist(err)) {
		return undo(fmt.Errorf("could not remove %s, it %s%s: %w", label, kept, hookRan, err))
	}
	if installed && !linked && !b.loaded() {
		pterm.Warning.Printf("The plugin of %s does not load, so its PreUninstall hook was skipped.\n", b.Name)
	}

	// The global links that pointed into the version now dangle: those of the
	// version itself, or of additions the global version does not have. The version
	// is gone, so if one cannot be removed there is nothing to go back to: the rest
	// is done all the same, and the next uninstall tries that link again.
	linkErr := b.removeLinksTo(version)
	// The mark of a copy goes with it. One left behind is dropped by the next plain
	// install under the name.
	if err := os.Remove(b.copyMarkerPath(version)); err != nil && !os.IsNotExist(err) {
		linkErr = errors.Join(linkErr, fmt.Errorf("remove copy marker: %w", err))
	}
	// The installation marker goes after the directory, so that a partial
	// installation never looks like a finished one.
	if interrupted {
		if err := os.Remove(b.installMarkerPath(version)); err != nil && !os.IsNotExist(err) {
			linkErr = errors.Join(linkErr, fmt.Errorf("remove installation marker: %w", err))
		}
	}

	// Files that an earlier uninstall of the version left go as well.
	paths := []string{removing}
	for _, left := range b.leftovers(version) {
		if left != removing {
			paths = append(paths, left)
		}
	}
	leftErr := errors.Join(linkErr, b.deleteLeftovers(version, paths))
	// So does a receipt that a reinstall kept.
	if versionLock != nil {
		leftErr = errors.Join(leftErr, b.deleteKeptReceiptLocked(version))
	}
	switch {
	case leftErr != nil:
		pterm.Printf("%s is no longer installed.\n", label)
	case linked:
		pterm.Printf("Unlinked %s successfully! %s was left untouched.\n", label, linkedTo)
	default:
		pterm.Printf("Uninstalled %s successfully!\n", label)
	}
	for _, dependent := range dependents {
		pterm.Warning.Printf("%s no longer works: it is linked into the directory of %s.\n", b.Label(dependent), label)
	}
	if takesOver != "" {
		pterm.Printf("Auto switch to the other version: %s.\n", b.Label(takesOver))
		b.reportFindings(takesOver, ToolOptions(globalEntry.Attr), env.IsHookEnv())
	} else if isGlobal {
		if !b.loaded() && registryEnabled {
			pterm.Warning.Printf("The plugin of %s does not load, so the variables and PATH entries it set in the registry were left there. Remove them by hand in the user environment variables.\n", b.Name)
		}
		b.printUnset()
	}
	return leftErr
}

// installerCleanupEnabled reports whether there are Windows installers to clean up
// after. It is a variable so that tests cover the option on every platform.
var installerCleanupEnabled = runtime.GOOS == "windows"

// checkSkipInstallerCleanup returns why the installer cleanup of version cannot be
// skipped, or nil. It only reads.
func (b *impl) checkSkipInstallerCleanup(version Version) error {
	if !installerCleanupEnabled {
		return errors.New("there is none outside of Windows")
	}
	if !b.loaded() {
		return errors.New("the plugin does not load")
	}
	if !b.plugin.CanSkipInstallerCleanup || !b.plugin.HasFunction("PreUninstall") {
		return errors.New("the plugin does not support it")
	}
	// The list has the names as they are on disk. A lookup by path would also find
	// a version by another spelling, as Windows ignores case and trailing dots.
	if !slices.Contains(b.InstalledList(), version) || !b.CheckRuntimeExist(version) {
		return fmt.Errorf("it needs the exact name of an installed version, as `vfox list %s` shows it", strings.ToLower(b.Name))
	}
	if _, linked := b.linkedTarget(version); linked {
		return errors.New("it is a linked version, which has no cleanup")
	}
	return nil
}

// hasInstallMarker reports whether version has the marker of an installation that
// has not finished. Unlike hasPendingInstall, a marker that cannot be looked up, as
// for a name that no file can have, does not count.
func (b *impl) hasInstallMarker(version Version) bool {
	_, err := os.Lstat(b.installMarkerPath(version))
	return err == nil
}

// claimInterrupted takes the lock of version if an interrupted installation left
// its marker, so that no installation of it starts until the lock is closed. It
// returns nil when there is no such marker, and an error while another vfox is
// installing the version.
func (b *impl) claimInterrupted(version Version) (*os.File, error) {
	if !b.hasInstallMarker(version) {
		return nil, nil
	}
	label := b.Label(version)
	lock, err := b.tryLockVersionForUninstall(version)
	if err != nil {
		return nil, fmt.Errorf("cannot uninstall %s: %w", label, err)
	}
	// Without the lock nothing says that no installation is running.
	if lock == nil {
		return nil, fmt.Errorf("cannot uninstall %s: its installation lock cannot be opened, so nothing was removed", label)
	}
	// The installation may have finished before the lock was taken.
	if !b.hasInstallMarker(version) {
		return nil, lock.Close()
	}
	return lock, nil
}

// globalState is what the global scope holds for the SDK: its config entry, the
// links of the scope and, on Windows, the user's environment in the registry.
type globalState struct {
	entries pathmeta.Tools // every entry the config has for the SDK
	links   map[string]string
	// registry and released are the user's environment in the registry before
	// and right after the release.
	registry env.RegistryState
	released env.RegistryState
}

// globalEntry returns the global entry of the SDK as it is, attributes included,
// or nil if it has none.
func (b *impl) globalEntry() (*pathmeta.ToolConfig, error) {
	vfoxToml, err := b.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		return nil, err
	}
	if entry, ok := vfoxToml.GetToolConfig(b.Name); ok {
		return entry, nil
	}
	return nil, nil
}

// globalEntries returns the global entries of the SDK as the file has them, to
// write back with restoreEntry.
func (b *impl) globalEntries() (pathmeta.Tools, error) {
	vfoxToml, err := b.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		return nil, err
	}
	return vfoxToml.Tools.Entries(b.Name), nil
}

// errGlobalChanged says that the global setting no longer names the version that
// it is about to stop naming.
var errGlobalChanged = errors.New("another process changed the global version")

// lockGlobalOf locks the global config and returns what the global scope holds,
// for a caller that is going to replace version there. The setting was read
// without the lock before, so if it names something else by now, the error is
// errGlobalChanged. The caller calls unlock, unless there is an error.
func (b *impl) lockGlobalOf(version Version) (before globalState, unlock func(), err error) {
	release, err := b.envContext.LockVfoxToml(env.Global)
	if err != nil {
		return globalState{}, nil, err
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	entry, err := b.globalEntry()
	if err != nil {
		return globalState{}, nil, fmt.Errorf("could not read the global version, so nothing was removed: %w", err)
	}
	if entry == nil || Version(entry.Version) != version {
		return globalState{}, nil, errGlobalChanged
	}
	if before.entries, err = b.globalEntries(); err != nil {
		return globalState{}, nil, fmt.Errorf("could not read the global version, so nothing was removed: %w", err)
	}
	if before.links, err = b.linksOfScope(env.Global); err != nil {
		return globalState{}, nil, fmt.Errorf("could not read the global links, so nothing was removed: %w", err)
	}
	if registryEnabled {
		if before.registry, err = env.ReadRegistry(); err != nil {
			return globalState{}, nil, fmt.Errorf("could not read the global registry environment, so nothing was removed: %w", err)
		}
	}
	return before, release, nil
}

// readReleased reads the registry a second time, which tells what the release
// changed, so that a rollback undoes that and nothing that changed in the registry
// meanwhile. The caller still holds the lock of the global config.
func (s *globalState) readReleased() {
	if !registryEnabled {
		return
	}
	released, err := env.ReadRegistry()
	if err != nil {
		pterm.Warning.Printf("Failed to read the global registry environment: %v\n", err)
		return
	}
	s.released = released
}

// releaseGlobal makes the global setting, which names version, stop doing so: the
// first of fallbacks that can be used takes over and is returned, or with no
// fallbacks the setting is removed and "" is returned. It also returns what the
// global scope held before, for restoreGlobal. If it fails, the global setting is
// as it was, or as another process set it (errGlobalChanged).
func (b *impl) releaseGlobal(version Version, fallbacks []Version) (globalState, Version, error) {
	if len(fallbacks) > 0 {
		if !b.loaded() {
			return globalState{}, "", fmt.Errorf("the plugin of %s does not load, so another version cannot take over the global version %s; nothing was removed: unset it first with `vfox unuse -g %s`", b.Name, b.Label(version), strings.ToLower(b.Name))
		}
		return b.switchGlobal(version, fallbacks)
	}
	before, unlock, err := b.lockGlobalOf(version)
	if err != nil {
		return globalState{}, "", err
	}
	defer unlock()
	if err := b.unsetGlobal(version); err != nil {
		return globalState{}, "", err
	}
	before.readReleased()
	return before, "", nil
}

// unsetGlobal removes the global setting, which names version, and its registry
// entries. The caller holds the lock of the global config.
func (b *impl) unsetGlobal(version Version) error {
	vfoxToml, err := b.envContext.LoadVfoxTomlByScope(env.Global)
	var registryEnvs, legacyEnvs *env.Envs
	if err == nil && registryEnabled && b.loaded() {
		options := b.entryOptions(vfoxToml)
		// Best effort: a broken version has no environment to look up, and its
		// registry entries are only stale.
		if registryEnvs, err = b.removalEnvKeys(version, env.Global, options); err != nil {
			logger.Debugf("Failed to get the registry environment of %s: %v\n", b.Label(version), err)
		}
		// The uninstall removes every global link into the version, the ones an
		// older vfox made for an alias too, so their entries go as well, as in
		// use and unuse (see staleLinks).
		if legacyEnvs, err = b.legacyEnvKeys(version, env.Global, options, b.staleLinksInto(version, vfoxToml)); err != nil {
			logger.Debugf("Failed to get the registry environment of the old links of %s: %v\n", b.Label(version), err)
		}
		err = nil
	}
	if err == nil {
		vfoxToml.RemoveTool(b.Name)
		err = vfoxToml.Save()
	}
	if err != nil {
		return fmt.Errorf("the global version could not be unset, so nothing was removed: %w", err)
	}
	// Best effort, as in unuse: the entries are only stale, and the config
	// decides which version is in use.
	if err := env.RemoveEnvsFromRegistry(registryEnvs); err != nil {
		pterm.Warning.Printf("Failed to remove the global registry environment of %s: %v\n", b.Label(version), err)
	}
	if legacyEnvs != nil {
		if err := env.RemoveEnvsFromRegistry(legacyEnvs); err != nil {
			pterm.Warning.Printf("Failed to remove the global registry environment of the old links of %s: %v\n", b.Label(version), err)
		}
	}
	return nil
}

// staleLinksInto is staleLinks for the global links into the directory of
// version, the ones an uninstall of it removes. selected is the global config.
func (b *impl) staleLinksInto(version Version, selected *pathmeta.VfoxToml) []string {
	if !b.aliased() {
		return nil
	}
	targets, err := b.linksOfScope(env.Global)
	if err != nil {
		logger.Debugf("Failed to read the global links: %v\n", err)
		return nil
	}
	return b.staleIn(targets, b.packagePath(version), env.Global, selected)
}

// restoreGlobal undoes releaseGlobal for version, which tookOver had replaced: the
// links and the entry become what they were before. As in apply, the order is
// links, config, registry, and if the links or the config fail, the links go to
// what the config still asks for. In the registry the change the release made is
// undone, whatever links made its entries, and changes made since then stay. So
// does the global version that another process selected since then.
func (b *impl) restoreGlobal(version, tookOver Version, before globalState) error {
	unlock, err := b.envContext.LockVfoxToml(env.Global)
	if err != nil {
		return err
	}
	defer unlock()
	entry, err := b.globalEntry()
	if err != nil {
		return err
	}
	var current Version
	if entry != nil {
		current = Version(entry.Version)
	}
	if current != tookOver {
		return nil
	}
	after, err := b.linksOfScope(env.Global)
	if err != nil {
		return err
	}
	if err = b.restoreLinks(before.links, env.Global); err == nil {
		err = b.restoreEntry(before.entries)
	}
	if err != nil {
		// Without a version that took over, the config asks for none.
		if tookOver == "" {
			return errors.Join(err, b.removeLinksInto(b.packagePath(version), env.Global))
		}
		return errors.Join(err, b.restoreLinks(after, env.Global))
	}
	if registryEnabled {
		// Best effort, as in apply: the registry only mirrors the config for
		// programs that do not start from a shell with the hook.
		if err := undoRegistryRelease(before); err != nil {
			pterm.Warning.Printf("Failed to set the global registry environment back: %v\n", err)
		}
	}
	return nil
}

// undoRegistryRelease takes back what the release changed in the registry,
// between the two readings in before, from the registry as it is now.
func undoRegistryRelease(before globalState) error {
	if before.registry != nil && before.released == nil {
		return errors.New("the registry was not read after the release")
	}
	current, err := env.ReadRegistry()
	if err != nil {
		return err
	}
	return env.WriteRegistry(env.UndoRegistryChange(before.registry, before.released, current))
}

// restoreEntry writes entries back as the global entries of the SDK. The caller
// holds the lock of the global config.
func (b *impl) restoreEntry(entries pathmeta.Tools) error {
	vfoxToml, err := b.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		return err
	}
	vfoxToml.Tools.Restore(b.Name, entries)
	return vfoxToml.Save()
}

// leftoverPath returns the path that the directory of version is moved to before
// its files are deleted. It is outside the names of versions, and n tells it from
// the files that are left of an earlier removal.
func (b *impl) leftoverPath(version Version, n int) string {
	name := ".v-" + string(version) + ".removing"
	if n > 0 {
		name += "." + strconv.Itoa(n)
	}
	return filepath.Join(b.InstallPath, name)
}

func (b *impl) freeLeftoverPath(version Version) string {
	for n := 0; ; n++ {
		path := b.leftoverPath(version, n)
		if _, err := os.Lstat(path); err != nil {
			return path
		}
	}
}

// leftovers returns the directories with the files of version that an uninstall
// could not delete.
func (b *impl) leftovers(version Version) []string {
	entries, err := os.ReadDir(b.InstallPath)
	if err != nil {
		return nil
	}
	first := filepath.Base(b.leftoverPath(version, 0))
	var paths []string
	for _, entry := range entries {
		n, numbered := strings.CutPrefix(entry.Name(), first+".")
		if _, err := strconv.Atoi(n); entry.Name() == first || numbered && err == nil {
			paths = append(paths, filepath.Join(b.InstallPath, entry.Name()))
		}
	}
	return paths
}

// deleteLeftovers deletes paths, the directories that version was moved to. It
// goes on after one that cannot be deleted, and returns the errors of all of them.
func (b *impl) deleteLeftovers(version Version, paths []string) error {
	var errs []error
	for _, path := range paths {
		if err := deletePackage(path); err != nil {
			errs = append(errs, filesLeftError(b.Label(version), path, err))
		}
	}
	return errors.Join(errs...)
}

// linksLeft reports whether an uninstall of version left global links that point
// into it. Such links are reported only when the directory of the version is gone
// and the global config, whose entry is entry, does not name the version. A version
// it does name was not uninstalled: its directory went some other way.
func (b *impl) linksLeft(version Version, entry *pathmeta.ToolConfig) (bool, error) {
	path := b.packagePath(version)
	if _, err := os.Lstat(path); !os.IsNotExist(err) || entry != nil && Version(entry.Version) == version {
		return false, nil
	}
	links, err := b.linksInto(path, env.Global)
	return len(links) > 0, err
}

// removeLinksTo removes the global links that point into the directory of version,
// which is gone.
func (b *impl) removeLinksTo(version Version) error {
	path := b.packagePath(version)
	links, err := b.linksInto(path, env.Global)
	if err == nil && len(links) > 0 {
		// Another process may be pointing one of them at another version.
		var unlock func()
		if unlock, err = b.envContext.LockVfoxToml(env.Global); err == nil {
			err = b.removeLinksInto(path, env.Global)
			unlock()
		}
	}
	if err != nil {
		label := b.Label(version)
		return fmt.Errorf("%w %s: %w (uninstall %s again to remove them)", ErrLinksLeft, label, err, label)
	}
	return nil
}

func filesLeftError(label, path string, err error) error {
	return fmt.Errorf("%w %s: %w (they are in %s, uninstall %s again to delete them)", ErrFilesLeft, label, err, path, label)
}

// deletePackage deletes the directory of a version. The links in it go first, so
// that nothing behind them is deleted.
func deletePackage(path string) error {
	if env.IsDirSymlink(path) {
		return env.RemoveDirSymlink(path)
	}
	entries, err := os.ReadDir(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		link := filepath.Join(path, entry.Name())
		if !env.IsDirSymlink(link) {
			continue
		}
		if err := env.RemoveDirSymlink(link); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove link %s: %w", link, err)
		}
	}
	return util.RemoveTree(path)
}

// switchGlobal makes the first of candidates that can be used the global version,
// in the place of removed, and returns it with what the global scope held before. It
// warns of each one it had to skip. If none can be used, the global version stays as
// it was, and the error names each candidate.
func (b *impl) switchGlobal(removed Version, candidates []Version) (globalState, Version, error) {
	entry, err := b.globalEntry()
	if err != nil {
		return globalState{}, "", err
	}
	var options map[string]string
	if entry != nil {
		options = ToolOptions(entry.Attr)
	}
	var errs []error
	for _, candidate := range candidates {
		v, err := b.resolveInstalled(candidate, env.Global, options)
		if err == nil && v == removed {
			err = errors.New("it resolves to the version that is being removed")
		}
		if err == nil && b.dependsOn(v, removed) {
			err = fmt.Errorf("it is linked into the directory of %s, which is being removed", b.Label(removed))
		}
		var change versionChange
		if err == nil {
			change, err = b.prepareChange(v, env.Global, options)
		}
		var before globalState
		if err == nil {
			// The hooks above ran without the lock.
			var unlock func()
			if before, unlock, err = b.lockGlobalOf(removed); err != nil {
				return globalState{}, "", err
			}
			if _, err = b.applyLocked(change, false); err == nil {
				before.readReleased()
			}
			unlock()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.Label(candidate), err))
			continue
		}
		for _, skipped := range errs {
			pterm.Warning.Printf("Could not switch to %v\n", skipped)
		}
		return before, v, nil
	}
	return globalState{}, "", noSwitchError(errs)
}

// Dependents returns the other installed versions that break when the directory of
// version is moved.
func (b *impl) Dependents(version Version) []Version {
	var dependents []Version
	for _, v := range b.InstalledList() {
		if v != version && b.dependsOn(v, version) {
			dependents = append(dependents, v)
		}
	}
	return dependents
}

// dependsOn reports whether the main runtime or an addition of version is reached
// through the directory of other, so that it breaks when that directory is moved.
func (b *impl) dependsOn(version, other Version) bool {
	runtimePackage, err := b.GetRuntimePackage(version)
	if err != nil {
		return false // apply returns the error
	}
	dir := b.packagePath(other)
	for _, r := range append([]*Runtime{runtimePackage.Runtime}, runtimePackage.Additions...) {
		if leadsThrough(r.Path, dir) {
			return true
		}
	}
	return false
}

// leadsThrough reports whether path passes dir, by its own directories or by those
// of the links on it. The end of the links is not enough to tell: a link in dir may
// lead out of it again, and is gone with dir all the same.
func leadsThrough(path, dir string) bool {
	moved, err := os.Lstat(dir)
	if err != nil {
		return false
	}
	for links := 0; links < 255; links++ {
		link, rest, through := firstLink(path, moved)
		if through || link == "" {
			return through
		}
		next, ok := followLink(link, rest)
		if !ok {
			return false
		}
		path = next
	}
	return false
}

// followLink returns the path that rest has below the target of link.
func followLink(link, rest string) (string, bool) {
	target, ok := linkTarget(link)
	if !ok {
		return "", false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(link), target)
	}
	return filepath.Join(target, rest), true
}

// firstLink goes down path until it finds a link, and returns the link and the part
// of path after it, or until it comes to the directory moved, if it is not nil.
func firstLink(path string, moved os.FileInfo) (link, rest string, through bool) {
	root := filepath.VolumeName(path) + string(filepath.Separator)
	names := strings.Split(strings.TrimPrefix(filepath.Clean(path), root), string(filepath.Separator))
	current := root
	for i, name := range names {
		current = filepath.Join(current, name)
		info, err := os.Lstat(current)
		if err != nil {
			return "", "", false
		}
		if os.SameFile(info, moved) {
			return "", "", true
		}
		if env.IsDirSymlink(current) {
			return current, filepath.Join(names[i+1:]...), false
		}
	}
	return "", "", false
}

func noSwitchError(errs []error) error {
	return fmt.Errorf("could not switch the global version to another version, so nothing was removed: %w", errors.Join(errs...))
}

// EnvKeys Only return the really installed path of this SDK
func (b *impl) EnvKeys(runtimePackage *RuntimePackage, options map[string]string) (*env.Envs, error) {
	envKeysCtx := &plugin.EnvKeysHookCtx{
		Main:    convertRuntime2InstalledPackageItem(runtimePackage.Runtime),
		SdkInfo: sdkInfoOf(runtimePackage),
		Path:    runtimePackage.Path,
		Options: options,
	}
	envKeysHookResultItems, err := b.plugin.EnvKeys(envKeysCtx)
	if b.plugin.IsNoResultProvided(err) {
		return nil, fmt.Errorf("no environment variables provided")
	}
	if err != nil {
		return nil, plugin.HookError("plugin [EnvKeys] error: err:", err)
	}

	envKeys := &env.Envs{
		Variables: make(env.Vars),
		Paths:     env.NewPaths(env.EmptyPaths),
	}
	for _, item := range envKeysHookResultItems {
		if item.Key == "PATH" {
			envKeys.Paths.Add(item.Value)
		} else {
			envKeys.Variables[item.Key] = &item.Value
		}
	}
	logger.Debugf("EnvKeysHookResult: %+v \n", envKeys)
	return envKeys, nil
}

// matchableInstalledItems returns the installed versions a typed version can stand
// for, as PreInstall and PreUse are given them, keyed by version. They are built from
// what InstalledList already checked, without listing each version directory, so
// that one installation that cannot be read is neither left out nor able to empty
// the list.
func (b *impl) matchableInstalledItems() map[string]*plugin.InstalledPackageItem {
	versions := b.matchableVersions()
	sdks := make(map[string]*plugin.InstalledPackageItem, len(versions))
	for _, version := range versions {
		sdks[string(version)] = b.installedItem(version)
	}
	return sdks
}

func (b *impl) installedItem(version Version) *plugin.InstalledPackageItem {
	return &plugin.InstalledPackageItem{
		Name:    b.sdkName(),
		Version: string(version),
		Path:    b.packagePath(version),
	}
}

// inspectError returns why vfox cannot tell whether version is installed: its
// directory is there but cannot be entered, as one owned by another user can be.
// CheckRuntimeExist takes such a version as absent. It is nil otherwise.
func (b *impl) inspectError(version Version) error {
	if b.hasPendingInstall(version) {
		return nil
	}
	if _, err := os.Stat(b.mainRuntimePath(version)); errors.Is(err, fs.ErrPermission) {
		return err
	}
	return nil
}

// uninspectableVersions returns the versions whose directory cannot be entered (see
// inspectError), copies left out. InstalledList leaves them out.
func (b *impl) uninspectableVersions() []Version {
	entries, err := os.ReadDir(b.InstallPath)
	if err != nil {
		return nil
	}
	var versions []Version
	for _, d := range entries {
		if d.IsDir() && strings.HasPrefix(d.Name(), "v-") {
			if version := Version(strings.TrimPrefix(d.Name(), "v-")); b.inspectError(version) != nil && !b.isCopy(version) {
				versions = append(versions, version)
			}
		}
	}
	return versions
}

func (b *impl) preUse(version Version, scope env.UseScope, options map[string]string) (Version, error) {
	hasPreUse := b.plugin.HasFunction("PreUse")
	var installedSdks map[string]*plugin.InstalledPackageItem
	if hasPreUse {
		// A copy is selected only by its own name.
		installedSdks = b.matchableInstalledItems()
	}
	// Reading the current version also migrates .tool-versions in each scope,
	// even when the plugin has no PreUse hook.
	previous := b.Current()

	var newVersion string
	if hasPreUse {
		preUseCtx := &plugin.PreUseHookCtx{
			Cwd:             b.envContext.PathMeta.Working.Directory,
			PreviousVersion: string(previous),
			Scope:           scope.String(),
			Version:         string(version),
			InstalledSdks:   installedSdks,
			Options:         options,
		}
		preUseResult, err := b.plugin.PreUse(preUseCtx)
		if b.plugin.IsNoResultProvided(err) {
			// No result provided, continue with fuzzy matching
		} else if err != nil {
			return "", plugin.HookError("plugin [preUse] error: err:", err)
		} else {
			newVersion = preUseResult.Version
		}
	}

	// If the plugin does not return a version (or doesn't have PreUse),
	// fuzzy match the version based on the input version.
	if newVersion == "" {
		return b.MatchInstalledVersion(version), nil
	}

	return Version(newVersion), nil
}

// MatchInstalledVersion returns the installed version that version stands for
// without asking the plugin: an exact match, else the newest installed version
// that extends it (4.5.0 for 4.5), leaving out copies made with `install --as`.
// It is what ResolveInstalledVersion falls back to when PreUse gives no answer,
// and it comes back as given when nothing installed matches. It runs no hook,
// so it has no side effects.
func (b *impl) MatchInstalledVersion(version Version) Version {
	if b.CheckRuntimeExist(version) {
		return version
	}
	installedVersions := b.matchableVersions()
	sortNewestFirst(installedVersions)
	for _, v := range installedVersions {
		if util.ExtendsVersion(string(v), string(version)) {
			return v
		}
	}
	return version
}

// ResolveInstalledVersion returns the installed version that version stands for,
// selected the way `vfox use` does: what the plugin's PreUse hook answers, else an
// exact match, else the newest installed version that extends it (4.5.0 for 4.5).
// The version comes back as given when nothing installed matches.
func (b *impl) ResolveInstalledVersion(version Version) (Version, error) {
	return b.preUse(version, env.Session, nil)
}

type VersionNotExistsError struct {
	Label string
}

func (e *VersionNotExistsError) Error() string {
	return fmt.Sprintf("%s is not installed", e.Label)
}

func (b *impl) Use(version Version, scope env.UseScope) error {
	// Default behavior: project scope uses link=true
	return b.UseWithConfig(version, scope, false)
}

// ScopeWithoutHook returns the scope to work on instead of scope in a shell
// without the vfox hook: the global one on Windows, with a warning if that is a
// change. Elsewhere it is an error.
func ScopeWithoutHook(scope env.UseScope) (env.UseScope, error) {
	if runtime.GOOS != "windows" {
		logger.Debugf("Hook environment not available\n")
		return scope, fmt.Errorf("vfox requires hook support. Please ensure vfox is properly initialized with 'vfox activate'")
	}
	if scope != env.Global {
		pterm.Printf("Warning: The current shell lacks hook support. Switching to global scope automatically.\n")
	}
	return env.Global, nil
}

// UseWithConfig uses a version with custom link configuration
// unlink: if true, disables link for project scope (downgrade to session scope)
// installedAs: names to look up in the receipts when version is not installed
func (b *impl) UseWithConfig(version Version, scope env.UseScope, unlink bool, installedAs ...Version) error {
	if err := b.UseWithoutShell(version, scope, unlink, installedAs...); err != nil {
		return err
	}
	// In non-hook environment, spawn a new shell so the user can use the new version immediately
	if !env.IsHookEnv() {
		return OpenShell()
	}
	return nil
}

// UseWithoutShell is UseWithConfig for a caller that uses several SDKs: without
// the hook it opens no shell, which would hold up the next SDK until the user
// leaves it. The caller opens one with OpenShell after the last SDK.
func (b *impl) UseWithoutShell(version Version, scope env.UseScope, unlink bool, installedAs ...Version) error {
	logger.Debugf("Use SDK version: %s, scope: %v, unlink: %v\n", string(version), scope, unlink)

	// Verify hook environment is available
	hookEnv := env.IsHookEnv()
	if !hookEnv {
		var err error
		if scope, err = ScopeWithoutHook(scope); err != nil {
			return err
		}
	}

	if version == SystemVersion {
		return b.useSystem(scope)
	}
	vfoxToml, err := b.envContext.LoadVfoxTomlByScope(scope)
	if err != nil {
		return err
	}
	options := b.entryOptions(vfoxToml)
	resolvedVersion, err := b.resolveInstalled(version, scope, options)
	if notExists := (*VersionNotExistsError)(nil); errors.As(err, &notExists) {
		versions, unknown := b.InstalledAs(installedAs...)
		if len(versions) > 0 {
			resolvedVersion, err = versions[0], nil
			if unknown != nil {
				pterm.Printf("%s\n", pterm.LightYellow(fmt.Sprintf("Using %s, although %v", b.Label(resolvedVersion), unknown)))
			}
		} else if unknown != nil {
			err = fmt.Errorf("%w; %w", err, unknown)
		}
	}
	if err != nil {
		return err
	}
	return b.useInHook(resolvedVersion, scope, options, unlink, hookEnv)
}

// OpenShell opens the shell vfox was started from once more, with the versions
// just selected in effect, and waits for it to exit.
func OpenShell() error {
	return openShell(os.Getppid())
}

// useSystem writes SystemVersion to the config of scope. Nothing is installed
// under that name, so nothing is checked and no link is made; the links of the
// version the scope selected before go, and so do its registry entries for the
// global scope on Windows, as with unuse.
func (b *impl) useSystem(scope env.UseScope) error {
	unlock, err := b.envContext.LockVfoxToml(scope)
	if err != nil {
		return err
	}
	defer unlock()
	prepared, err := b.prepareUnuse(scope)
	if err != nil {
		return err
	}
	vfoxToml, err := b.envContext.LoadVfoxTomlByScope(scope)
	if err != nil {
		return err
	}
	b.setToolVersion(vfoxToml, SystemVersion, false)
	// Save the config before touching the links, as unuse does.
	if err := vfoxToml.Save(); err != nil {
		return fmt.Errorf("failed to save tool versions, err:%w", err)
	}
	prepared.CleanLinks()
	pterm.Printf("Now using %s.\n", pterm.LightGreen(b.Label(SystemVersion)))
	return nil
}

// registryEnabled reports whether global changes also go to the Windows
// registry. It is a variable so that a test can run the registry branches of
// use and unuse on any system.
var registryEnabled = runtime.GOOS == "windows"

// openShell runs a new shell as a child of vfox and waits for it to exit. It is
// a variable so that a test can see whether it is called.
var openShell = shell.Open

// resolveInstalled resolves version through the plugin's PreUse hook and checks
// that the result is installed.
func (b *impl) resolveInstalled(version Version, scope env.UseScope, options map[string]string) (Version, error) {
	logger.Debugf("Resolving version with preUse hook for %s\n", version)
	resolvedVersion, err := b.preUse(version, scope, options)
	if err != nil {
		logger.Debugf("Failed to resolve version: %v\n", err)
		return "", err
	}
	logger.Debugf("Resolved version: %s\n", resolvedVersion)

	label := b.Label(resolvedVersion)
	if !b.CheckRuntimeExist(resolvedVersion) {
		logger.Debugf("SDK %s not installed\n", label)
		return "", &VersionNotExistsError{Label: label}
	}
	return resolvedVersion, nil
}

func (b *impl) useInHook(version Version, scope env.UseScope, options map[string]string, unlink bool, hookEnv bool) error {
	logger.Debugf("Using SDK in hook: version=%s, scope=%v, unlink=%v\n", version, scope, unlink)

	inRegistry, err := b.apply(version, scope, options, unlink)
	if err != nil {
		return err
	}
	if inRegistry {
		pterm.Println(pterm.LightCyan("Applied global environment variables to Windows registry."))
	}

	pterm.Printf("Now using %s.\n", pterm.LightGreen(b.Label(version)))
	logger.Debugf("Successfully using SDK: %s\n", b.Label(version))

	// Say so when the shell is not going to run what was just selected. A caller
	// that hands off to a new shell does so after this returns, and that blocks.
	b.reportFindings(version, options, hookEnv)

	return nil
}

// apply makes version the one scope asks for: it points the links of the scope
// at it, writes the config and, for the global scope on Windows, updates the
// registry, in that order. If the links or the config fail, the links go back to
// what they were. It reports whether the registry was updated,
// and leaves it to the caller to say what happened.
func (b *impl) apply(version Version, scope env.UseScope, options map[string]string, unlink bool) (inRegistry bool, err error) {
	linkScope := scope
	if scope == env.Project && unlink {
		linkScope = env.Session
	}
	change, err := b.prepareChange(version, linkScope, options)
	if err != nil {
		return false, err
	}
	change.scope = scope
	// From the load of the config to its save, no other process may change it or
	// the links of the scope, or the one that saves last drops the other's change.
	unlock, err := b.envContext.LockVfoxToml(scope)
	if err != nil {
		return false, err
	}
	defer unlock()
	return b.applyLocked(change, unlink)
}

// versionChange is what applyLocked needs to know to make version the one that
// scope asks for.
type versionChange struct {
	version        Version
	scope          env.UseScope
	runtimePackage *RuntimePackage
	envs           *env.Envs
}

// prepareChange is the part of apply that needs no lock. It runs the EnvKeys hook.
func (b *impl) prepareChange(version Version, scope env.UseScope, options map[string]string) (versionChange, error) {
	runtimePackage, err := b.GetRuntimePackage(version)
	if err != nil {
		logger.Debugf("Failed to get runtime package for %s: %v\n", b.Label(version), err)
		return versionChange{}, ErrRuntimeNotFound
	}

	// Gather env keys early so we can update the registry if needed
	envs, err := b.EnvKeysForScope(version, scope, options)
	if err != nil {
		logger.Debugf("Failed to generate env keys for registry update: %v\n", err)
		return versionChange{}, err
	}

	if scope == env.Project {
		if err := b.ensureProjectDir(); err != nil {
			return versionChange{}, err
		}
	}
	return versionChange{version: version, scope: scope, runtimePackage: runtimePackage, envs: envs}, nil
}

// applyLocked is the rest of apply, for a caller that holds the lock of the
// config of the scope.
func (b *impl) applyLocked(change versionChange, unlink bool) (inRegistry bool, err error) {
	version, scope := change.version, change.scope
	// Load config for the specified scope
	logger.Debugf("Loading config for scope: %v\n", scope)
	vfoxToml, err := b.envContext.LoadVfoxTomlByScope(scope)
	if err != nil {
		logger.Debugf("Failed to load config for scope %v: %v\n", scope, err)
		return false, err
	}

	logger.Debugf("Load %v tool versions: %v\n", scope, vfoxToml.GetAllTools())

	previous, hasPrevious := vfoxToml.GetToolVersion(b.Name)
	options := b.entryOptions(vfoxToml)
	projectUnlink := scope == env.Project && unlink
	if projectUnlink {
		scope = env.Session
	}
	links, err := b.linksOfScope(scope)
	if err != nil {
		logger.Debugf("Failed to read the links of scope %v: %v\n", scope, err)
		return false, fmt.Errorf("failed to read symlinks, err:%w", err)
	}

	// Create symlinks for the specified scope
	logger.Debugf("Creating symlinks for scope: %v\n", scope)
	if err := b.createSymlinksForScope(change.runtimePackage, scope); err != nil {
		logger.Debugf("Failed to create symlinks: %v\n", err)
		return false, errors.Join(fmt.Errorf("failed to create symlinks, err:%w", err), b.revertLinks(links, scope))
	}

	// An alias made before links were named after it still has links under the
	// plugin's names, which nothing else would remove (see staleLinks).
	var stale []string
	if !projectUnlink {
		stale, err = b.staleLinks(scope, vfoxToml)
	} else if sessionToml, loadErr := b.envContext.LoadVfoxTomlByScope(scope); loadErr == nil {
		stale, err = b.staleLinks(scope, sessionToml)
	}
	if err != nil {
		return false, errors.Join(fmt.Errorf("failed to read symlinks, err:%w", err), b.revertLinks(links, scope))
	}
	if err := removeAll(stale); err != nil {
		return false, errors.Join(fmt.Errorf("failed to remove old symlinks, err:%w", err), b.revertLinks(links, scope))
	}

	// Determine link flag based on scope and unlink parameter
	if projectUnlink {
		logger.Debugf("Setting unlink flag for project scope\n")
	}
	// Update version record, keeping the attributes the entry already has.
	b.setToolVersion(vfoxToml, version, projectUnlink)
	if err := vfoxToml.Save(); err != nil {
		logger.Debugf("Failed to save tool versions: %v\n", err)
		return false, errors.Join(fmt.Errorf("failed to save tool versions, err:%w", err), b.revertLinks(links, scope))
	}
	if projectUnlink && b.envContext.GetLinkDirPathByScope(env.Project) != b.envContext.GetLinkDirPathByScope(env.Session) {
		_ = b.removeLinksInto(b.InstallPath, env.Project) // Best effort: .vfox.toml already switched to --unlink.
	}

	// On Windows, always update registry for global scope so GUI apps can pick up the PATH
	if registryEnabled && scope == env.Global {
		// Remove old version's registry entries before adding new ones
		if hasPrevious && previous != string(version) {
			oldEnvs, err := b.removalEnvKeys(Version(previous), scope, options)
			if err == nil && oldEnvs != nil {
				logger.Debugf("Removing old version %s registry entries\n", previous)
				_ = env.RemoveEnvsFromRegistry(oldEnvs)
			}
		}
		if len(stale) > 0 && hasPrevious {
			if oldEnvs, err := b.legacyEnvKeys(Version(previous), scope, options, stale); err == nil && oldEnvs != nil {
				logger.Debugf("Removing the registry entries of the old links of %s\n", previous)
				_ = env.RemoveEnvsFromRegistry(oldEnvs)
			}
		}
		if err := env.ApplyEnvsToRegistry(change.envs); err != nil {
			logger.Debugf("Failed to apply registry envs: %v\n", err)
			pterm.Warning.Printf("Failed to apply global registry environment: %v\n", err)
		} else {
			inRegistry = true
		}
	}
	return inRegistry, nil
}

// setToolVersion records version for the SDK in vfoxToml, keeping the attributes
// the entry already has. The unlink flag is vfox's own: it is set when unlink is
// true and removed otherwise, while every other attribute belongs to the user. A
// plain version entry stays plain unless unlink needs a table.
func (b *impl) setToolVersion(vfoxToml *pathmeta.VfoxToml, version Version, unlink bool) {
	attr := make(pathmeta.Attr)
	if config, ok := vfoxToml.GetToolConfig(b.Name); ok {
		for key, value := range config.Attr {
			if key != UnLinkAttrFlag {
				attr[key] = value
			}
		}
	}
	if unlink {
		attr[UnLinkAttrFlag] = BoolYes
	}
	if len(attr) == 0 {
		vfoxToml.SetTool(b.Name, string(version))
		return
	}
	vfoxToml.SetToolWithAttr(b.Name, string(version), attr)
}

// entryOptions returns the options of the SDK's entry in vfoxToml. setToolVersion
// keeps them, so they are also those of the version that replaces it.
func (b *impl) entryOptions(vfoxToml *pathmeta.VfoxToml) map[string]string {
	if config, ok := vfoxToml.GetToolConfig(b.Name); ok {
		return ToolOptions(config.Attr)
	}
	return nil
}

// ensureProjectDir creates the .vfox directory of the project, and adds it to the
// project's .gitignore unless the user switched that off.
func (b *impl) ensureProjectDir() error {
	if !util.FileExists(b.envContext.PathMeta.Working.ProjectSdkDir) {
		logger.Debugf("Creating project SDK directory: %s\n", b.envContext.PathMeta.Working.ProjectSdkDir)
		err := os.MkdirAll(b.envContext.PathMeta.Working.ProjectSdkDir, pathmeta.ReadWriteAuth)
		if err != nil {
			logger.Debugf("Failed to create project SDK directory: %v\n", err)
			return fmt.Errorf("failed to create .vfox directory: %w", err)
		}
	}

	// Add .vfox/ to .gitignore if needed
	if b.envContext.UserConfig.Gitignore.Enable {
		added, err := ensureVfoxInGitignore(b.envContext.PathMeta.Working.Directory)
		if err != nil {
			logger.Debugf("Failed to update .gitignore: %v\n", err)
		}
		if added {
			pterm.Printf("Added '.vfox/' to .gitignore\n")
			logger.Debugf("Added .vfox/ to .gitignore\n")
		}
	}
	return nil
}

// revertLinks undoes what apply did to the links of scope, which were links before.
func (b *impl) revertLinks(links map[string]string, scope env.UseScope) error {
	if err := b.restoreLinks(links, scope); err != nil {
		return fmt.Errorf("could not restore the links: %w", err)
	}
	return nil
}

// linksOfScope returns the links of scope, of all SDKs, and what they point at.
func (b *impl) linksOfScope(scope env.UseScope) (map[string]string, error) {
	linkDir := b.envContext.GetLinkDirPathByScope(scope)
	entries, err := os.ReadDir(linkDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	links := make(map[string]string)
	for _, entry := range entries {
		if target, ok := linkTarget(filepath.Join(linkDir, entry.Name())); ok {
			links[entry.Name()] = target
		}
	}
	return links, nil
}

// restoreLinks makes the links of this SDK in scope what they were when
// linksOfScope returned links. It needs nothing of the versions they point at, so
// a link to a version that is broken comes back too. A link of another SDK is left
// alone, unless it was replaced by one of this SDK. It goes on after a link that
// fails, and returns the errors of all of them.
func (b *impl) restoreLinks(links map[string]string, scope env.UseScope) error {
	current, err := b.linksOfScope(scope)
	if err != nil {
		return err
	}
	names := make(map[string]struct{})
	for name := range links {
		names[name] = struct{}{}
	}
	for name := range current {
		names[name] = struct{}{}
	}
	linkDir := b.envContext.GetLinkDirPathByScope(scope)
	var errs []error
	for name := range names {
		was, had := links[name]
		is, has := current[name]
		if had == has && was == is {
			continue
		}
		mine := name == b.linkName() || had && isInside(b.InstallPath, was) || has && isInside(b.InstallPath, is)
		if !mine {
			continue
		}
		link := filepath.Join(linkDir, name)
		if had {
			err = env.CreateDirSymlink(was, link)
		} else {
			err = env.RemoveDirSymlink(link)
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// isDirectChild reports whether path is an entry of dir, and not dir itself or
// something further down or outside of it.
func isDirectChild(dir, path string) bool {
	path = filepath.Clean(path)
	return filepath.Dir(path) == filepath.Clean(dir) && path != filepath.Clean(dir)
}

// isInside reports whether path is dir or something in it.
func isInside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func (b *impl) InstalledList() []Version {
	return installedVersions(b.InstallPath, b.CheckRuntimeExist)
}

// installedVersions lists the version directories in installPath that installed
// accepts.
func installedVersions(installPath string, installed func(Version) bool) []Version {
	if !util.FileExists(installPath) {
		return make([]Version, 0)
	}
	var versions []Version
	dir, err := os.ReadDir(installPath)
	if err != nil {
		return make([]Version, 0)
	}
	for _, d := range dir {
		if d.IsDir() && strings.HasPrefix(d.Name(), "v-") {
			version := Version(strings.TrimPrefix(d.Name(), "v-"))
			if installed(version) {
				versions = append(versions, version)
			}
		}
	}
	sortNewestFirst(versions)
	return versions
}

// InstalledVersions is InstalledList for shell completion, by the name of the SDK:
// the plugin is not loaded. It leaves out a version whose name a shell could read
// as something else than a word.
func InstalledVersions(runtimeEnvContext *env.RuntimeEnvContext, sdkName string) []Version {
	installPath := sdkInstallPath(runtimeEnvContext, sdkName)
	return installedVersions(installPath, func(version Version) bool {
		if !versionNamePattern.MatchString(string(version)) {
			return false
		}
		b := &impl{Name: sdkName, InstallPath: installPath}
		if b.CheckRuntimeExist(version) {
			return true
		}
		// The main runtime carries the name of the plugin, which is not that of the
		// SDK for a plugin added with --alias.
		entries, err := os.ReadDir(b.packagePath(version))
		if err != nil {
			return false
		}
		return slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
			name, ok := strings.CutSuffix(entry.Name(), "-"+string(version))
			if !ok || !plugin.IsValidName(name) || strings.HasPrefix(name, additionRuntimePrefix) {
				return false
			}
			b.Name = name
			return b.CheckRuntimeExist(version)
		})
	})
}

// IsLinkedVersion reports whether a version that InstalledVersions returns is a link
// to somewhere else. The plugin is not loaded here either.
func IsLinkedVersion(runtimeEnvContext *env.RuntimeEnvContext, sdkName string, version Version) bool {
	b := &impl{Name: sdkName, InstallPath: sdkInstallPath(runtimeEnvContext, sdkName)}
	_, linked := b.linkedTarget(version)
	return linked
}

// sortNewestFirst sorts versions by version number: 10.0.0 comes before 9.0.0.
func sortNewestFirst(versions []Version) {
	sort.Slice(versions, func(i, j int) bool {
		if c := util.CompareInstalled(string(versions[i]), string(versions[j])); c != 0 {
			return c > 0
		}
		return versions[i] > versions[j]
	})
}

// globalVersion returns the version the global config asks for, or "".
func (b *impl) globalVersion() Version {
	global, err := b.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		logger.Debugf("Failed to load the global config: %v", err)
		return ""
	}
	if version, ok := global.GetToolVersion(b.Name); ok {
		return Version(version)
	}
	return ""
}

// Current returns the current version of the SDK.
// Lookup priority is: project > session > global
func (b *impl) Current() Version {
	// Load configs from all scopes with priority: Global < Session < Project
	chain, err := b.envContext.LoadVfoxTomlChainByScopes(env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Failed to load config chain: %v", err)
		return ""
	}

	// Search for current version (with priority)
	if version, _, ok := chain.GetToolVersion(b.Name); ok && b.CheckRuntimeExist(Version(version)) {
		return Version(version)
	}
	return ""
}

// ParseLegacyFile tries to parse legacy version files to get the Runtime version.
// It returns the first valid version found, with the path of its file.
func (b *impl) ParseLegacyFile(path string) (Version, string, error) {
	legacyFilenames := b.plugin.LegacyFilenames
	if len(legacyFilenames) == 0 {
		return "", "", nil
	}
	if !b.plugin.HasFunction("ParseLegacyFile") {
		return "", "", nil
	}
	for _, filename := range legacyFilenames {
		legacyFilePath := filepath.Join(path, filename)
		if !util.FileExists(legacyFilePath) {
			continue
		}
		// The path is handed to the plugin, which opens it. A link to a FIFO or to a
		// device such as /dev/ptmx would make that read hang, or never end for /dev/zero.
		if info, err := os.Stat(legacyFilePath); err == nil && !info.Mode().IsRegular() {
			return "", "", &LegacyFileError{Filename: filename, Path: legacyFilePath, Err: ErrNotRegularFile}
		}
		logger.Debugf("Parsing legacy file %s \n", legacyFilePath)
		ctx := &plugin.ParseLegacyFileHookCtx{
			Filepath: legacyFilePath,
			Filename: filename,
			GetInstalledVersions: func() []string {
				versions := b.matchableVersions()
				logger.Debugf("Invoking GetInstalledVersions result: %+v \n", versions)
				convertVersions := make([]string, 0, len(versions))
				for _, v := range versions {
					convertVersions = append(convertVersions, string(v))
				}
				return convertVersions
			},
			Strategy: b.envContext.UserConfig.LegacyVersionFile.Strategy,
		}

		result, err := b.plugin.ParseLegacyFile(ctx)
		if err != nil {
			logger.Debugf("Parsing legacy file failed:%s , error:%v\n", legacyFilePath, err)
			return "", "", &LegacyFileError{Filename: filename, Path: legacyFilePath, Err: err}
		}
		if result.Version != "" {
			return Version(result.Version), legacyFilePath, nil
		}
	}
	return "", "", nil
}

func (b *impl) Close() {
	if b.loaded() {
		b.plugin.Close()
	}
}

// createSymlinksForScope creates symlinks in the appropriate SDK directory for the scope
func (b *impl) createSymlinksForScope(runtimePackage *RuntimePackage, scope env.UseScope) error {

	// Determine target SDK directory based on scope
	sdkDir := b.envContext.GetLinkDirPathByScope(scope)
	// Create the main runtime's link, named after the SDK (see linkName)
	main := *runtimePackage.Runtime
	main.Name = b.linkName()
	if err := b.createDirSymlinks(&main, sdkDir); err != nil {
		return err
	}
	// Create symlinks for all additions
	for _, addition := range runtimePackage.Additions {
		link := *addition
		link.Name = b.additionLinkName(addition.Name)
		if err := b.createDirSymlinks(&link, sdkDir); err != nil {
			// Log but continue with other additions
			logger.Debugf("Failed to create symlink for addition %s: %v", addition.Name, err)
		}
	}
	return nil
}

// CreateSymlinksForScope creates symlinks for a specific version in the given scope
func (b *impl) CreateSymlinksForScope(version Version, scope env.UseScope) error {
	runtimePackage, err := b.GetRuntimePackage(version)
	if err != nil {
		return err
	}
	return b.createSymlinksForScope(runtimePackage, scope)
}

// EnvKeysForScope returns environment variables for a version in the given scope.
// It returns env vars with paths pointing to symlinks (does NOT create symlinks).
func (b *impl) EnvKeysForScope(version Version, scope env.UseScope, options map[string]string) (*env.Envs, error) {
	// 1. Get the real runtime package
	runtimePackage, err := b.GetRuntimePackage(version)
	if err != nil {
		return nil, err
	}

	// 2. Get the symlink directory for this scope
	linkDir := b.envContext.GetLinkDirPathByScope(scope)
	// 3. Return env keys with paths pointing to symlinks
	symlinkPackage := b.linkedPackage(runtimePackage, linkDir)
	return b.EnvKeys(symlinkPackage, options)
}

// removalEnvKeys is EnvKeysForScope for entries that are about to be removed from
// the registry. An interrupted installation has no environment to export, but the
// entries that were set for the version still have to go.
func (b *impl) removalEnvKeys(version Version, scope env.UseScope, options map[string]string) (*env.Envs, error) {
	runtimePackage, err := b.removalPackage(version)
	if err != nil {
		return nil, err
	}
	linkDir := b.envContext.GetLinkDirPathByScope(scope)
	return b.EnvKeys(b.linkedPackage(runtimePackage, linkDir), options)
}

// removalPackage is GetRuntimePackage that also answers for an interrupted
// installation, from what is on disk or, if it did not get as far as its main
// runtime, from where that would have been.
func (b *impl) removalPackage(version Version) (*RuntimePackage, error) {
	if !b.hasInstallMarker(version) {
		return b.GetRuntimePackage(version)
	}
	if runtimePackage, err := b.readRuntimePackage(version); err == nil {
		return runtimePackage, nil
	}
	return &RuntimePackage{
		Runtime:     &Runtime{Name: b.plugin.Name, Version: version, Path: b.mainRuntimePath(version)},
		PackagePath: b.packagePath(version),
	}, nil
}

// AdditionLinkNames returns the names of the links createSymlinksForScope makes
// in a link directory for the additions of version (see additionLinkName),
// sorted.
func (b *impl) AdditionLinkNames(version Version) ([]string, error) {
	runtimePackage, err := b.GetRuntimePackage(version)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(runtimePackage.Additions))
	for _, addition := range runtimePackage.Additions {
		names = append(names, b.additionLinkName(addition.Name))
	}
	sort.Strings(names)
	return names, nil
}

// linksInto returns the links of scope that point into dir.
func (b *impl) linksInto(dir string, scope env.UseScope) ([]string, error) {
	targets, err := b.linksOfScope(scope)
	if err != nil {
		return nil, err
	}
	linkDir := b.envContext.GetLinkDirPathByScope(scope)
	var links []string
	for name, target := range targets {
		if isInside(dir, target) {
			links = append(links, filepath.Join(linkDir, name))
		}
	}
	sort.Strings(links)
	return links, nil
}

// removeLinksInto removes the links of scope that point into dir. It goes on
// after a link that cannot be removed, and returns the errors of all of them.
func (b *impl) removeLinksInto(dir string, scope env.UseScope) error {
	links, err := b.linksInto(dir, scope)
	if err != nil {
		return err
	}
	var errs []error
	for _, link := range links {
		if err := env.RemoveDirSymlink(link); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// staleLinks returns the links of scope that point into this SDK's install
// directory under a name it no longer uses. A vfox without #873 linked an SDK
// added under an alias as PLUGIN.name, and its additions under their own names;
// those links stay behind after an upgrade, and a later use or unuse of the
// alias would leave them pointing at the old version. A name is left alone while
// the SDK that owns it is selected in scope: a selected SDK owns its own name
// and, if it is the plugin's own SDK, the names of its additions
// (pluginSDKTakes). Only an alias has stale links.
func (b *impl) staleLinks(scope env.UseScope, selected *pathmeta.VfoxToml) ([]string, error) {
	if !b.aliased() {
		return nil, nil
	}
	targets, err := b.linksOfScope(scope)
	if err != nil {
		return nil, err
	}
	return b.staleIn(targets, b.InstallPath, scope, selected), nil
}

// staleIn is staleLinks for the links targets of scope, limited to the ones
// that point into dir.
func (b *impl) staleIn(targets map[string]string, dir string, scope env.UseScope, selected *pathmeta.VfoxToml) []string {
	if !b.aliased() {
		return nil
	}
	taken := b.pluginSDKTakes(selected)
	linkDir := b.envContext.GetLinkDirPathByScope(scope)
	own := b.linkName()
	var stale []string
	for name, target := range targets {
		if name == own || strings.HasPrefix(name, own+".") || !isInside(dir, target) {
			continue
		}
		if taken(name) {
			continue
		}
		if _, owned := selectedTool(selected, name); owned {
			continue
		}
		stale = append(stale, filepath.Join(linkDir, name))
	}
	sort.Strings(stale)
	return stale
}

// selectedTool returns the entry of the SDK called name in selected. .vfox.toml
// lists an SDK under its name in lower case, while an older vfox named the
// links of an alias after PLUGIN.name as the plugin writes it, so a name is
// also looked up in lower case.
func selectedTool(selected *pathmeta.VfoxToml, name string) (*pathmeta.ToolConfig, bool) {
	if selected == nil {
		return nil, false
	}
	if cfg, ok := selected.GetToolConfig(name); ok {
		return cfg, true
	}
	return selected.GetToolConfig(strings.ToLower(name))
}

// pluginSDKTakes reports which link names the plugin's own SDK holds in the
// scope of selected: while it is selected there, the names of the additions of
// its selected version are its links, as PLUGIN.name is. If those cannot be
// read, every name counts as taken, so nothing is removed on a guess.
func (b *impl) pluginSDKTakes(selected *pathmeta.VfoxToml) func(name string) bool {
	none := func(string) bool { return false }
	cfg, ok := selectedTool(selected, b.sdkName())
	if !ok {
		return none
	}
	sibling := &impl{
		Name:        b.sdkName(),
		envContext:  b.envContext,
		plugin:      b.plugin,
		InstallPath: filepath.Join(filepath.Dir(b.InstallPath), strings.ToLower(b.sdkName())),
	}
	pkg, err := sibling.GetRuntimePackage(Version(cfg.Version))
	if err != nil {
		logger.Debugf("Cannot read %s@%s, keeping every old link: %v\n", b.sdkName(), cfg.Version, err)
		return func(string) bool { return true }
	}
	names := map[string]bool{}
	for _, addition := range pkg.Additions {
		names[addition.Name] = true
	}
	return func(name string) bool { return names[name] }
}

// removeAll removes the links at paths. It goes on after one that cannot be
// removed, and returns the errors of all of them.
func removeAll(links []string) error {
	var errs []error
	for _, link := range links {
		if err := env.RemoveDirSymlink(link); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// legacyEnvKeys is the part of EnvKeysForScope, as a vfox without #873
// computed it, that goes through removed, the old links being taken away: the
// PATH entries and variables under one of them. It uses
// RuntimePackage.ReplacePath on purpose, the one place that must not use
// linkedPackage, because those links were named after the plugin and its
// additions. Entries through an old link that stays (an SDK selected in scope
// owns its name) are left in the registry.
func (b *impl) legacyEnvKeys(version Version, scope env.UseScope, options map[string]string, removed []string) (*env.Envs, error) {
	if len(removed) == 0 {
		return nil, nil
	}
	runtimePackage, err := b.removalPackage(version)
	if err != nil {
		return nil, err
	}
	all, err := b.EnvKeys(runtimePackage.ReplacePath(b.envContext.GetLinkDirPathByScope(scope)), options)
	if err != nil || all == nil {
		return nil, err
	}
	return entriesThrough(all, removed), nil
}

// entriesThrough returns the PATH entries and variables of envs that go
// through one of links.
func entriesThrough(envs *env.Envs, links []string) *env.Envs {
	through := func(value string) bool {
		for _, link := range links {
			if value == link || isInside(link, value) {
				return true
			}
		}
		return false
	}
	picked := env.NewEnvs()
	for _, path := range envs.Paths.Slice() {
		if through(path) {
			picked.Paths.Add(path)
		}
	}
	for key, value := range envs.Variables {
		if value != nil && through(*value) {
			picked.Variables[key] = value
		}
	}
	return picked
}

// aliased reports whether the SDK was added under a name other than
// PLUGIN.name (vfox add --alias).
func (b *impl) aliased() bool {
	return b.Name != "" && !strings.EqualFold(b.Name, b.sdkName())
}

// linkName is the name of the main runtime's link in each scope. An SDK added
// under the plugin's own name keeps PLUGIN.name. One added under an alias uses
// the alias in lower case, its name in .vfox.toml, so two SDKs of one plugin
// never share a link (#873). Runtime.Name, and so the ctx.sdkInfo keys the
// hooks see, stays PLUGIN.name.
func (b *impl) linkName() string {
	if !b.aliased() {
		return b.sdkName()
	}
	return strings.ToLower(b.Name)
}

// additionLinkName is the name of the link of the addition called name. An SDK
// added under an alias puts its link name and a dot in front, and no SDK name
// can contain a dot (plugin.IsValidName), so these links never meet the links
// of another SDK.
func (b *impl) additionLinkName(name string) string {
	if !b.aliased() {
		return name
	}
	return b.linkName() + "." + name
}

// linkedPackage is runtimePackage as seen through the links in linkDir (see
// linkName and additionLinkName).
func (b *impl) linkedPackage(runtimePackage *RuntimePackage, linkDir string) *RuntimePackage {
	linked := runtimePackage.ReplacePath(linkDir)
	linked.Path = filepath.Join(linkDir, b.linkName())
	for _, addition := range linked.Additions {
		addition.Path = filepath.Join(linkDir, b.additionLinkName(addition.Name))
	}
	return linked
}

// createDirSymlinks creates symlinks for runtime in the given paths
// Checks if symlink already exists and points to the correct target before creating
func (b *impl) createDirSymlinks(runtime *Runtime, targetDir string) error {
	// Full path to the symlink
	linkPath := filepath.Join(targetDir, runtime.Name)

	// The target text a (re)created link will store: an absolute runtime
	// path as written, a relative one resolved against the cwd through
	// AbsDirTargetFromCwd (physical, so ".." after a symlink in PWD or in
	// the relative storage.sdkPath reaches the directory the kernel does,
	// not filepath.Abs's lexical Clean). Fallback to Abs only when the
	// path cannot be resolved yet (#958).
	storedTarget := runtime.Path
	if !filepath.IsAbs(storedTarget) {
		if resolved, err := env.AbsDirTargetFromCwd(storedTarget); err == nil {
			storedTarget = resolved
		} else if abs, err := filepath.Abs(storedTarget); err == nil {
			storedTarget = abs
		}
	}

	// Check if symlink already exists and points to the correct target.
	// The link text is resolved from the link directory (and evaluated), as
	// the kernel does, while the expected runtime path keeps its own base:
	// a relative one (from a relative storage.sdkPath) is resolved against
	// the process cwd, not re-resolved against the link directory (#958).
	// Physical equality alone must not skip recreation: two version paths
	// that are symlinks to the same physical directory evaluate equal, yet
	// switching versions must move the link text to the new version's
	// path, so the link's absolute text must also equal the expected
	// path's absolute text. Text comparison uses AbsDirPathText on both
	// sides (EvalDirLinks on the parent, final element kept): filepath.Abs
	// alone leaves /var unresolved while a fully resolved expected path
	// uses /private/var, and Abs of a relative storage.sdkPath with ".."
	// from a symlink-suffixed PWD can bind the wrong directory.
	if env.IsDirSymlink(linkPath) {
		currentTarget, err := env.ReadDirSymlink(linkPath)
		if err == nil {
			currentTargetAbs, err1 := env.AbsDirLinkTarget(linkPath, currentTarget)
			expectedTargetAbs, err2 := env.AbsDirTargetFromCwd(runtime.Path)
			currentText := currentTarget
			if !filepath.IsAbs(currentText) {
				currentText = filepath.Dir(linkPath) + string(filepath.Separator) + currentText
			}
			currentTextAbs, err1Text := env.AbsDirPathText(currentText)
			expectedTextAbs, err2Text := env.AbsDirPathText(runtime.Path)

			if err1 == nil && err2 == nil && err1Text == nil && err2Text == nil &&
				currentTargetAbs == expectedTargetAbs && currentTextAbs == expectedTextAbs {
				// Symlink already exists and points to the correct target, skip creation
				logger.Debugf("Symlink already exists and is correct: %s -> %s \n", linkPath, currentTarget)
				return nil
			}
			// Symlink exists but points to wrong target or path resolution failed, need to recreate
			logger.Debugf("Symlink exists but points to wrong target, recreating: %s (current: %s, expected: %s) \n",
				linkPath, currentTarget, runtime.Path)
		}
	}

	// Ensure parent directory exists
	if err := os.MkdirAll(targetDir, pathmeta.ReadWriteAuth); err != nil {
		return fmt.Errorf("failed to create SDK directory %s, err:%w", targetDir, err)
	}

	// Create the symlink (env.CreateDirSymlink will handle removing old symlink if needed).
	return env.CreateDirSymlink(storedTarget, linkPath)
}

func (b *impl) GetRuntimePackage(version Version) (*RuntimePackage, error) {
	// A marker that could not be looked at says nothing about the installation:
	// report the error, not a runtime that is missing.
	if _, err := os.Lstat(b.installMarkerPath(version)); errors.Is(err, fs.ErrPermission) {
		return nil, err
	}
	if b.hasPendingInstall(version) {
		return nil, ErrRuntimeNotFound
	}
	runtimePackage, err := b.readRuntimePackage(version)
	if err != nil {
		return nil, err
	}
	// An installation can have started while the directory was read.
	if b.hasPendingInstall(version) {
		return nil, ErrRuntimeNotFound
	}
	return runtimePackage, nil
}

// readRuntimePackage reads the runtimes in the directory of version, whether or
// not its installation has finished.
func (b *impl) readRuntimePackage(version Version) (*RuntimePackage, error) {
	versionPath := b.packagePath(version)
	items := make(map[string]*Runtime)
	dir, err := os.ReadDir(versionPath)
	if err != nil {
		return nil, err
	}
	recorded := recordedAdditions(versionPath)
	// The first entry that could not be looked at: the main runtime may be it.
	var denied error
	for _, d := range dir {
		// DirEntry.IsDir() is false for a symlink or junction, which is how a
		// linked runtime is stored, so ask the file system about the target.
		fi, err := os.Stat(filepath.Join(versionPath, d.Name()))
		if denied == nil && errors.Is(err, fs.ErrPermission) {
			denied = err
		}
		if err == nil && fi.IsDir() {
			// An additional runtime is not always named after the installation:
			// it has a version of its own, or none.
			if addition, ok := recorded[d.Name()]; ok {
				name := additionRuntimePrefix + addition.Name
				items[name] = &Runtime{
					Name:    name,
					Version: Version(addition.Version),
					Path:    filepath.Join(versionPath, d.Name()),
				}
			} else if strings.HasSuffix(d.Name(), string(version)) {
				name := strings.TrimSuffix(d.Name(), "-"+string(version))
				if name == "" {
					continue
				}
				logger.Debugf("Load SDK package item: name:%s, version: %s \n", name, version)
				items[name] = &Runtime{
					Name:    name,
					Version: version,
					Path:    filepath.Join(versionPath, d.Name()),
				}
			}
		}
	}
	mainName := b.plugin.Name
	if !b.loaded() {
		mainName = b.mainRuntimeName(version)
	}
	main, ok := items[mainName]
	if !ok {
		if denied != nil {
			return nil, denied
		}
		return nil, ErrRuntimeNotFound
	}
	delete(items, mainName)
	if main.Path == "" {
		return nil, ErrRuntimeNotFound
	}
	var additions []*Runtime
	for _, v := range items {
		additions = append(additions, v)
	}
	p2 := &RuntimePackage{
		Runtime:     main,
		Additions:   additions,
		PackagePath: versionPath,
	}
	return p2, nil
}

// recordedAdditions returns the additional runtimes that the receipt of an
// installation lists, by the name of their directory (see additionDirName). A
// version without a readable receipt has none.
func recordedAdditions(packagePath string) map[string]ReceiptSource {
	additions := make(map[string]ReceiptSource)
	receipt, err := readReceipt(packagePath)
	if err != nil {
		logger.Debugf("Ignoring unreadable receipt of %s: %v\n", packagePath, err)
	}
	if receipt == nil || len(receipt.Sources) == 0 {
		return additions
	}
	// The first source is the main runtime (see recordInstall).
	for _, source := range receipt.Sources[1:] {
		additions[additionDirName(source.Name, source.Version)] = source
	}
	return additions
}

func (b *impl) CheckRuntimeExist(version Version) bool {
	if b.hasPendingInstall(version) {
		return false
	}
	// Older installations have no marker. Keep those valid, but do not accept
	// an empty version directory without the SDK's main payload directory.
	// os.Stat follows links, so a linked runtime counts while its target exists.
	info, err := os.Stat(b.mainRuntimePath(version))
	return err == nil && info.IsDir() && !b.hasPendingInstall(version)
}

func (b *impl) HasVersion(version Version) bool {
	if version == "" {
		return false
	}
	for _, path := range []string{b.packagePath(version), b.installMarkerPath(version), b.previousPath(version)} {
		if _, err := os.Lstat(path); err == nil {
			return true
		}
	}
	return false
}

// HasLeftovers reports whether an uninstall of version left files or links of it, or a
// failed reinstall its receipt.
func (b *impl) HasLeftovers(version Version) (bool, error) {
	if version == "" {
		return false, nil
	}
	if len(b.leftovers(version)) > 0 || b.keptReceiptLeft(version) {
		return true, nil
	}
	entry, err := b.globalEntry()
	if err != nil {
		return false, fmt.Errorf("could not read the global version, so nothing was removed: %w", err)
	}
	left, err := b.linksLeft(version, entry)
	if err != nil {
		return false, fmt.Errorf("could not read the global links: %w", err)
	}
	return left, nil
}

// HasVersionDirs reports whether the directory of the SDK holds a version, usable
// or not, an interrupted or running installation of one, or local files kept
// from a failed one.
func (b *impl) HasVersionDirs() bool {
	entries, err := os.ReadDir(b.InstallPath)
	if err != nil {
		return !os.IsNotExist(err)
	}
	// Check version directories, kept files, installing markers, receipts, and
	// previous directories first so HasVersionDirs does not probe any lock files
	// while any version or marker entry exists (os.ReadDir sorts dotfiles before
	// "v-*").
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, packageInstalledPrefix) || strings.HasPrefix(name, keptPrefix) ||
			strings.HasPrefix(name, ".v-") && (strings.HasSuffix(name, ".installing") || strings.HasSuffix(name, ".receipt") || strings.HasSuffix(name, ".previous")) {
			return true
		}
	}
	for _, entry := range entries {
		if version, ok := versionLockName(entry.Name()); ok && b.installationRunning(version) {
			return true
		}
	}
	return false
}

func (b *impl) installMarkerPath(version Version) string {
	return filepath.Join(b.InstallPath, ".v-"+string(version)+".installing")
}

func (b *impl) hasPendingInstall(version Version) bool {
	_, err := os.Lstat(b.installMarkerPath(version))
	return !os.IsNotExist(err)
}

func (b *impl) packagePath(version Version) string {
	return filepath.Join(b.InstallPath, packageInstalledPrefix+string(version))
}

// downloadDirPrefix starts the name of the directory each download is saved in.
const downloadDirPrefix = ".download-"

// staleDownloadAge is how old a download directory must be before the next
// download removes it. A download that is stopped, for example with Ctrl+C,
// never removes its own.
const staleDownloadAge = 24 * time.Hour

// removeStaleDownloads removes the download directories in installPath that
// are older than staleDownloadAge. Newer ones may belong to a download that is
// still running.
func removeStaleDownloads(installPath string) {
	entries, err := os.ReadDir(installPath)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), downloadDirPrefix) {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > staleDownloadAge {
			_ = os.RemoveAll(filepath.Join(installPath, entry.Name()))
		}
	}
}

// Download fetches the archive at u and returns the path of the file, which is
// in a directory of its own. A failure that can pass is retried as
// plugin.http.retries says; label names the package in the line about it.
func (b *impl) Download(label string, u *url.URL, headers map[string]string) (string, error) {
	path, _, err := b.download(label, u, headers, false)
	return path, err
}

// download is Download that also reports whether a transfer that broke off was
// resumed. With fromZero, a retry fetches the whole file.
func (b *impl) download(label string, u *url.URL, headers map[string]string, fromZero bool) (path string, resumed bool, err error) {
	req, err := http.NewRequest("GET", u.String(), nil)
	if err != nil {
		return "", false, util.RedactError(err)
	}
	for key, value := range headers {
		req.Header.Add(key, value)
	}
	// The archive is asked for with the agent of the plugin's own requests,
	// unless PreInstall returned one in its headers.
	if req.Header.Get("User-Agent") == "" && b.plugin != nil && b.plugin.Metadata != nil {
		req.Header.Set("User-Agent", util.UserAgent(b.envContext.RuntimeVersion, b.plugin.Name, b.plugin.Version))
	}
	util.KeepContentEncoding(req)
	client, err := b.envContext.HttpClient()
	if err != nil {
		return "", false, err
	}
	retries, wait := b.envContext.UserConfig.Plugin.HTTP.Retry()
	retry := util.Retry{Retries: retries, Wait: wait, Notify: func(reason string, pause time.Duration, attempt, attempts int) {
		_, _ = fmt.Fprintf(os.Stderr, "%s: %s, trying again in %s (attempt %d of %d)\n", label, reason, pause, attempt, attempts)
	}}
	d := &archiveDownload{client: client, req: req, url: u, installPath: b.InstallPath}
	// A plugin that asks for a range of its own gets the answer to that.
	d.fromZero = fromZero || req.Header.Get("Range") != "" || req.Header.Get("If-Range") != ""
	_, gaveUp := retry.Do(req.Context(), func() (failure *util.TransientFailure) {
		failure, err = d.try()
		return failure
	})
	if err != nil {
		d.discard()
		if gaveUp != nil {
			err = fmt.Errorf("%w; %w", err, gaveUp)
		}
		return "", false, err
	}
	return d.path, d.resumed, nil
}

func (b *impl) Label(version Version) string {
	return fmt.Sprintf("%s@%s", strings.ToLower(b.Name), version)
}

// Unuse removes the version setting for the SDK from the specified scope
func (b *impl) Unuse(scopes ...env.UseScope) error {
	hadEntry, err := b.unuse(scopes...)
	if err != nil {
		return err
	}
	if hadEntry {
		b.printUnset()
		return nil
	}
	names := make([]string, len(scopes))
	for i, scope := range scopes {
		names[i] = scope.String()
	}
	pterm.Printf("%s is not set in the .vfox.toml of the %s scope.\n", b.Name, strings.Join(names, " or "))
	return nil
}

func (b *impl) printUnset() {
	pterm.Printf("Unset %s successfully.\n", pterm.LightGreen(b.Name))
}

type pendingUnuseScope struct {
	symlinkPkg  *RuntimePackage
	symlinkErr  error
	registryEnv *env.Envs
	// staleLinks and staleRegistryEnv are what a vfox without #873 left for an
	// alias (see staleLinks).
	staleLinks       []string
	staleRegistryEnv *env.Envs
	// registryUnknown is set if only the plugin could tell the registry entries.
	registryUnknown bool
}

// PreparedUnuse separates clearing config, restoring prior config on rollback, and removing symlinks/registry state.
type PreparedUnuse struct {
	ClearConfig   func() error
	RestoreConfig func() error
	CleanLinks    func()
	// HadEntry tells whether ClearConfig removed an entry of the SDK, whatever its
	// version is and whether or not the plugin loads.
	HadEntry bool
}

// PrepareUnuse loads config, symlink, and Windows registry state so callers can persist config changes,
// roll them back if plugin deletion fails, and remove links/registry entries after deletion succeeds.
//
// Each step locks the configs only while it runs, and the ones that change them
// load them again: another process may have changed them since the step before.
func (b *impl) PrepareUnuse(scopes ...env.UseScope) (*PreparedUnuse, error) {
	unlock, err := b.envContext.LockVfoxToml(scopes...)
	if err != nil {
		return nil, err
	}
	defer unlock()
	prepared, err := b.prepareUnuse(scopes...)
	if err != nil {
		return nil, err
	}
	locked := func(step func() error) func() error {
		return func() error {
			unlock, err := b.envContext.LockVfoxToml(scopes...)
			if err != nil {
				return err
			}
			defer unlock()
			return step()
		}
	}
	prepared.ClearConfig = locked(prepared.ClearConfig)
	prepared.RestoreConfig = locked(prepared.RestoreConfig)
	return prepared, nil
}

// prepareUnuse is PrepareUnuse for a caller that holds the lock of the configs of
// scopes, also while it runs the steps.
func (b *impl) prepareUnuse(scopes ...env.UseScope) (*PreparedUnuse, error) {
	pending := make([]pendingUnuseScope, 0, len(scopes))
	for _, scope := range scopes {
		vfoxtoml, err := b.envContext.LoadVfoxTomlByScope(scope)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s config: %w", scope, err)
		}
		var entry pendingUnuseScope
		// Check if the SDK is currently set in this scope
		if toolCfg, ok := vfoxtoml.GetToolConfig(b.Name); ok {
			if Version(toolCfg.Version) == SystemVersion {
				// The system version has no links and no registry entries.
				pending = append(pending, entry)
				continue
			}
			if !b.loaded() {
				// PLUGIN.name, which names the runtime directory and the links,
				// is unknown, and so are the registry entries. The links are
				// those that lead into the directory of the SDK.
				links, err := b.linksOfScope(scope)
				if err != nil {
					logger.Debugf("Failed to read the %s links: %v\n", scope, err)
				}
				for name, target := range links {
					if isInside(b.InstallPath, target) {
						entry.staleLinks = append(entry.staleLinks, filepath.Join(b.envContext.GetLinkDirPathByScope(scope), name))
					}
				}
				entry.registryUnknown = registryEnabled && scope == env.Global
				pending = append(pending, entry)
				continue
			}
			if registryEnabled && scope == env.Global {
				entry.registryEnv, _ = b.EnvKeysForScope(Version(toolCfg.Version), scope, ToolOptions(toolCfg.Attr))
			}
			if stale, err := b.staleLinks(scope, vfoxtoml); err == nil && len(stale) > 0 {
				entry.staleLinks = stale
				if registryEnabled && scope == env.Global {
					entry.staleRegistryEnv, _ = b.legacyEnvKeys(Version(toolCfg.Version), scope, ToolOptions(toolCfg.Attr), stale)
				}
			}
			sdkDir := b.envContext.GetLinkDirPathByScope(scope)
			if pkg, err := b.GetRuntimePackage(Version(toolCfg.Version)); err == nil {
				entry.symlinkPkg = b.linkedPackage(pkg, sdkDir)
			} else {
				entry.symlinkErr = err
			}
		}
		pending = append(pending, entry)
	}

	// removed holds what ClearConfig took out of the config of each scope.
	removed := make(map[env.UseScope]pathmeta.Tools, len(scopes))
	var prepared *PreparedUnuse
	prepared = &PreparedUnuse{
		ClearConfig: func() error {
			for _, scope := range scopes {
				vfoxtoml, err := b.envContext.LoadVfoxTomlByScope(scope)
				if err != nil {
					return fmt.Errorf("failed to read %s config: %w", scope, err)
				}
				if _, ok := vfoxtoml.GetToolConfig(b.Name); !ok {
					continue
				}
				entries := vfoxtoml.Tools.Entries(b.Name)
				vfoxtoml.RemoveTool(b.Name)
				if err := vfoxtoml.Save(); err != nil {
					return fmt.Errorf("failed to save configs: %w", err)
				}
				removed[scope] = entries
				prepared.HadEntry = true
			}
			return nil
		},
		RestoreConfig: func() error {
			for scope, entries := range removed {
				vfoxtoml, err := b.envContext.LoadVfoxTomlByScope(scope)
				if err != nil {
					return fmt.Errorf("failed to restore configs: %w", err)
				}
				vfoxtoml.Tools.Restore(b.Name, entries)
				if err := vfoxtoml.Save(); err != nil {
					return fmt.Errorf("failed to restore configs: %w", err)
				}
			}
			return nil
		},
		CleanLinks: func() {
			for _, entry := range pending {
				if entry.symlinkPkg != nil {
					_ = env.RemoveDirSymlink(entry.symlinkPkg.Path)
					for _, addition := range entry.symlinkPkg.Additions {
						_ = env.RemoveDirSymlink(addition.Path)
					}
				} else if entry.symlinkErr != nil {
					logger.Debugf("Failed to remove global symlinks: %v\n", entry.symlinkErr)
				}
				if entry.registryEnv != nil {
					if err := env.RemoveEnvsFromRegistry(entry.registryEnv); err != nil {
						logger.Debugf("Failed to remove registry envs: %v\n", err)
					}
				}
				if err := removeAll(entry.staleLinks); err != nil {
					logger.Debugf("Failed to remove old symlinks: %v\n", err)
				}
				if entry.registryUnknown {
					pterm.Warning.Printf("The plugin of %s does not load, so the variables and PATH entries it set in the registry were left there. Remove them by hand in the user environment variables.\n", b.Name)
				}
				if entry.staleRegistryEnv != nil {
					if err := env.RemoveEnvsFromRegistry(entry.staleRegistryEnv); err != nil {
						logger.Debugf("Failed to remove old registry envs: %v\n", err)
					}
				}
			}
		},
	}
	return prepared, nil
}

// unuse is Unuse without the message. It tells whether any scope had the SDK set.
func (b *impl) unuse(scopes ...env.UseScope) (hadEntry bool, err error) {
	// A project without a config has nothing to unset, and the lock file must not
	// create a .vfox directory in it. Whether a config names the SDK is only
	// certain under the lock: another process may be in the middle of a save.
	selected := slices.DeleteFunc(slices.Clone(scopes), func(scope env.UseScope) bool {
		return scope == env.Project && !pathmeta.HasConfig(b.envContext.PathMeta.Working.Directory)
	})
	unlock, err := b.envContext.LockVfoxToml(selected...)
	if err != nil {
		return false, err
	}
	defer unlock()
	prepared, err := b.prepareUnuse(selected...)
	if err != nil {
		return false, err
	}
	// Save the config before touching the links: a failed save must leave both
	// the links and the config intact, otherwise `current` and `env` keep
	// pointing at a version whose link no longer exists.
	if err := prepared.ClearConfig(); err != nil {
		return false, err
	}
	prepared.CleanLinks()
	return prepared.HadEntry, nil
}

// NewSdk creates a new SDK instance based on the provided plugin path and runtime environment context.
func NewSdk(runtimeEnvContext *env.RuntimeEnvContext, pluginPath string) (Sdk, error) {
	sdkName := strings.ToLower(filepath.Base(pluginPath))
	return NewSdkAt(runtimeEnvContext, pluginPath, sdkInstallPath(runtimeEnvContext, sdkName))
}

// NewSdkAt loads the plugin for a particular SDK directory. A migration can
// move both the current and legacy cache layouts, so it must use the exact
// directory moved rather than resolve a name against the preferred layout.
func NewSdkAt(runtimeEnvContext *env.RuntimeEnvContext, pluginPath, installPath string) (Sdk, error) {
	// The plugin directory may be spelled with capital letters by an older vfox;
	// the SDK, its install directory and the keys in .vfox.toml are lower case.
	sdkName := strings.ToLower(filepath.Base(pluginPath))
	plugin, err := plugin.CreatePlugin(pluginPath, runtimeEnvContext)
	if err != nil {
		return nil, fmt.Errorf("failed to create plugin: %w", err)
	}

	return &impl{
		Name:        sdkName,
		InstallPath: installPath,
		envContext:  runtimeEnvContext,
		plugin:      plugin,
	}, nil
}

// NewUnloadedSdk creates the SDK of a plugin that does not load. All that is
// known of the plugin is the name of its directory.
func NewUnloadedSdk(runtimeEnvContext *env.RuntimeEnvContext, pluginPath string) Removable {
	sdkName := strings.ToLower(filepath.Base(pluginPath))
	return &impl{
		Name:        sdkName,
		InstallPath: sdkInstallPath(runtimeEnvContext, sdkName),
		envContext:  runtimeEnvContext,
		plugin: &plugin.Wrapper{
			Metadata:      &plugin.Metadata{Name: sdkName},
			InstalledPath: pluginPath,
		},
	}
}

func sdkInstallPath(runtimeEnvContext *env.RuntimeEnvContext, sdkName string) string {
	// SDK install path fixed to shared root (single location)
	installPath := filepath.Join(
		runtimeEnvContext.PathMeta.Shared.Installs,
		sdkName,
	)

	if !util.FileExists(installPath) {
		// compatibility bug path introduced in v1.0.2
		newVar := filepath.Join(runtimeEnvContext.PathMeta.Shared.Installs, "cache", sdkName)
		if util.FileExists(newVar) {
			installPath = newVar
		}
	}
	return installPath
}

// ensureVfoxInGitignore adds .vfox/ to .gitignore if needed
// Returns (true, nil) if the entry was added, (false, nil) if it already existed or .gitignore doesn't exist
func ensureVfoxInGitignore(projectDir string) (bool, error) {
	gitignorePath := filepath.Join(projectDir, ".gitignore")

	// Check if .gitignore exists
	if _, err := os.Stat(gitignorePath); os.IsNotExist(err) {
		// .gitignore doesn't exist, don't create it
		return false, nil
	}

	// Read existing content
	content, err := os.ReadFile(gitignorePath)
	if err != nil {
		return false, fmt.Errorf("failed to read .gitignore: %w", err)
	}

	contentStr := string(content)

	// Check if .vfox/ or .vfox is already in the file
	lines := strings.Split(contentStr, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == ".vfox/" || trimmed == ".vfox" {
			// Already exists, no need to add
			return false, nil
		}
	}

	// Append .vfox/ to the file
	f, err := os.OpenFile(gitignorePath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return false, fmt.Errorf("failed to open .gitignore: %w", err)
	}
	// Only for the error paths: the success path closes it and checks the error.
	defer func() { _ = f.Close() }()

	// Add newline if the file doesn't end with one
	if len(contentStr) > 0 && !strings.HasSuffix(contentStr, "\n") {
		if _, err := f.WriteString("\n"); err != nil {
			return false, fmt.Errorf("failed to write to .gitignore: %w", err)
		}
	}

	if _, err := f.WriteString(".vfox/\n"); err != nil {
		return false, fmt.Errorf("failed to write to .gitignore: %w", err)
	}
	if err := f.Close(); err != nil {
		return false, fmt.Errorf("failed to write to .gitignore: %w", err)
	}

	return true, nil
}
