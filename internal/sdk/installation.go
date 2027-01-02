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
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/shared/logger"
)

// Installation is an installed version together with what vfox knows about it.
type Installation struct {
	*RuntimePackage
	Origin  Origin
	Target  string   // linked: the directory the main runtime points to
	Receipt *Receipt // nil for a version installed before receipts existed
	// ReceiptErr says why the receipt could not be read. Receipt is nil then.
	ReceiptErr error
}

// Installations describes the installed versions of s, newest first. A version that
// cannot be described is left out, and the error says why.
func Installations(s Sdk) ([]*Installation, error) {
	var result []*Installation
	var errs []error
	for _, version := range s.InstalledList() {
		inst, err := s.Installation(version)
		if err == nil {
			result = append(result, inst)
		} else if s.HasVersion(version) { // another process may have uninstalled it
			errs = append(errs, fmt.Errorf("cannot read %s: %w", version, err))
		}
	}
	return result, errors.Join(errs...)
}

// RequestedAs returns those of the installed versions that were installed as one of
// names, in the order given: a plugin can resolve a name such as stable to a release,
// and only the receipt keeps the name. Copies made with `install --as` are left out,
// because a copy is selected by its own name only.
func RequestedAs(installed []*Installation, names ...Version) []Version {
	var versions []Version
	for _, inst := range installed {
		if slices.Contains(names, inst.Version) || inst.Receipt == nil || inst.Receipt.IsCopy() {
			continue
		}
		if slices.Contains(names, Version(inst.Receipt.Requested)) {
			versions = append(versions, inst.Version)
		}
	}
	return versions
}

// InstalledAs applies RequestedAs to the versions of the SDK. An installed name comes
// first, so when anything is on disk under one of names, a broken installation
// included, there is no match. That one is not a match either, and the error says why,
// except for a link whose target is gone, which doctor reports.
func (b *impl) InstalledAs(names ...Version) ([]Version, error) {
	var requests []Version
	for _, name := range names {
		if b.HasVersion(name) {
			if b.brokenLink(name) || b.CheckRuntimeExist(name) {
				return nil, nil
			}
			if err := b.inspectError(name); err != nil {
				return nil, err
			}
			return nil, incompleteError(b.Label(name))
		}
		if name != "" && name != "latest" && name != SystemVersion {
			requests = append(requests, name)
		}
	}
	if len(requests) == 0 {
		return nil, nil
	}

	installed, err := Installations(b)
	unknown := append([]error{err}, b.unusableAs(requests)...)
	for _, inst := range installed {
		if err := receiptProblem(inst.PackagePath, inst.Receipt, inst.ReceiptErr); err != nil && !b.isCopy(inst.Version) {
			unknown = append(unknown, fmt.Errorf("cannot read the receipt of %s: %w", b.Label(inst.Version), err))
		}
	}
	if err = errors.Join(unknown...); err != nil {
		err = fmt.Errorf("vfox cannot tell what every version of %s was installed as: %w", strings.ToLower(b.Name), err)
	}
	return RequestedAs(installed, requests...), err
}

// receiptProblem says why what readReceipt returned for packagePath, receipt and err,
// tells nothing, though there is a receipt. Every receipt has a schema, so one without it
// (null or {}) is damaged, and a link to nowhere does not make a version one from before
// receipts existed.
func receiptProblem(packagePath string, receipt *Receipt, err error) error {
	if err != nil {
		return err
	}
	path := receiptPath(packagePath)
	if receipt != nil {
		if receipt.Schema == 0 {
			return fmt.Errorf("%s is empty", path)
		}
		return nil
	}
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("%s is a broken link", path)
	}
	return nil
}

func incompleteError(label string) error {
	return fmt.Errorf("the installation of %s is not complete", label)
}

// UnfinishedUninstalls returns the versions that are not installed any more, but of
// which an uninstall left files or global links (see HasLeftovers).
func (b *impl) UnfinishedUninstalls() ([]Version, error) {
	entries, err := os.ReadDir(b.InstallPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	links, err := b.linksOfScope(env.Global)
	if err != nil {
		return nil, fmt.Errorf("could not read the global links: %w", err)
	}
	candidates := make(map[Version]bool)
	for _, entry := range entries {
		// The name ends with .removing, or with .removing.1 and so on (leftoverPath).
		name, ok := strings.CutPrefix(entry.Name(), "."+packageInstalledPrefix)
		if i := strings.LastIndex(name, ".removing"); ok && i > 0 {
			candidates[Version(name[:i])] = true
		}
	}
	for _, target := range links {
		if rel, err := filepath.Rel(b.InstallPath, target); err == nil {
			dir, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			if version, ok := strings.CutPrefix(dir, packageInstalledPrefix); ok {
				candidates[Version(version)] = true
			}
		}
	}
	var versions []Version
	for _, version := range slices.Sorted(maps.Keys(candidates)) {
		if b.HasVersion(version) {
			continue
		}
		left, err := b.HasLeftovers(version)
		if err != nil {
			return nil, err
		}
		if left {
			versions = append(versions, version)
		}
	}
	return versions, nil
}

// unusableAs returns an error for each version on disk that InstalledList leaves out
// and that was, or may have been, installed as one of names: one whose directory cannot
// be entered, one whose directory is a link, and one whose installation or
// reinstallation did not finish or lost its files.
func (b *impl) unusableAs(names []Version) []error {
	entries, err := os.ReadDir(b.InstallPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []error{err}
	}
	var errs []error
	found := make(map[Version]bool)
	for _, entry := range entries {
		if version, ok := strings.CutPrefix(entry.Name(), packageInstalledPrefix); ok && version != "" {
			path := filepath.Join(b.InstallPath, entry.Name())
			if entry.IsDir() {
				found[Version(version)] = true
			} else if env.IsDirSymlink(path) {
				if err := b.linkedDirError(Version(version), path, names); err != nil {
					errs = append(errs, err)
				}
			}
		} else if version, ok := strings.CutPrefix(entry.Name(), "."+packageInstalledPrefix); ok {
			// A reinstallation that failed leaves only the receipt it kept.
			for _, suffix := range []string{".installing", ".receipt"} {
				if version, ok := strings.CutSuffix(version, suffix); ok && version != "" {
					found[Version(version)] = true
				}
			}
		}
	}
	for _, version := range slices.Sorted(maps.Keys(found)) {
		// A copy is selected by its own name only.
		if _, err := os.Lstat(b.copyMarkerPath(version)); err == nil || b.CheckRuntimeExist(version) {
			continue
		}
		if err := b.inspectError(version); err != nil {
			errs = append(errs, err)
			continue
		}
		receipt, err := b.recordedReceipt(version)
		if err != nil {
			errs = append(errs, fmt.Errorf("cannot read the receipt of %s: %w", b.Label(version), err))
		} else if b.brokenLink(version) && (receipt == nil || receipt.Origin == OriginLinked) {
			continue // as is a linked version, but a link may also be part of an installation
		} else if receipt == nil || receipt.Schema == 0 || !receipt.IsCopy() && slices.Contains(names, Version(receipt.Requested)) {
			errs = append(errs, incompleteError(b.Label(version)))
		}
	}
	return errs
}

// linkedDirError is unusableAs for a version whose directory, path, is a link. Such a
// version can work, but InstalledList skips it. One that does not work, for example
// because its disk is not mounted, may have been installed as any name.
func (b *impl) linkedDirError(version Version, path string, names []Version) error {
	if _, err := os.Lstat(b.copyMarkerPath(version)); err == nil {
		return nil // a copy is selected by its own name only
	}
	receipt, err := readReceipt(path)
	if err := receiptProblem(path, receipt, err); err != nil {
		return fmt.Errorf("%s is a link: %w", path, err)
	}
	switch {
	case receipt == nil && b.CheckRuntimeExist(version):
		return nil // from before receipts existed
	case receipt == nil:
		return fmt.Errorf("%s is a link, and there is no receipt behind it", path)
	case !receipt.IsCopy() && slices.Contains(names, Version(receipt.Requested)):
		return fmt.Errorf("%s is a link", path)
	}
	return nil
}

// Options returns the options it was installed with, as far as the receipt says.
func (i *Installation) Options() map[string]string {
	if i.Receipt == nil {
		return nil
	}
	return i.Receipt.Options
}

// Installation describes an installed version.
func (b *impl) Installation(version Version) (*Installation, error) {
	pkg, err := b.GetRuntimePackage(version)
	if err != nil {
		return nil, err
	}
	return b.describe(pkg), nil
}

func (b *impl) describe(pkg *RuntimePackage) *Installation {
	inst := &Installation{RuntimePackage: pkg, Origin: OriginInstalled}
	receipt, err := readReceipt(pkg.PackagePath)
	if err != nil {
		logger.Debugf("Ignoring unreadable receipt of %s: %v\n", pkg.PackagePath, err)
	}
	inst.Receipt, inst.ReceiptErr = receipt, err

	target, isLink := linkTarget(pkg.Path)
	switch {
	case receipt != nil && receipt.Origin != "":
		// The receipt is the record of how the version got here.
		inst.Origin = receipt.Origin
	case isLink:
		// A link nobody recorded, such as one made by hand with `ln -s`.
		inst.Origin = OriginLinked
	}
	switch {
	case isLink:
		inst.Target = target
	case receipt != nil:
		inst.Target = receipt.Target
	}
	return inst
}

// linkTarget returns where a symlink or junction points.
func linkTarget(path string) (string, bool) {
	if !env.IsDirSymlink(path) {
		return "", false
	}
	target, err := env.ReadDirSymlink(path)
	if err != nil {
		return "", false
	}
	return target, true
}

// sdkName is the name vfox lays the SDK's directories out under.
func (b *impl) sdkName() string {
	if b.plugin != nil && b.plugin.Metadata != nil {
		return b.plugin.Name
	}
	return b.Name
}

// mainRuntimeName returns the runtime directory prefix for version. When the
// plugin did not load (e.g. an aliased plugin or one whose PLUGIN.name uses
// capital letters), it inspects the version directory so the returned name
// matches the on-disk spelling even on case-insensitive file systems.
func (b *impl) mainRuntimeName(version Version) string {
	if b.loaded() {
		return b.sdkName()
	}
	pkgDir := b.packagePath(version)
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return b.Name
	}
	suffix := "-" + string(version)
	var candidates []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), suffix)
		if !ok || !plugin.IsValidName(name) || strings.HasPrefix(name, additionRuntimePrefix) {
			continue
		}
		p := filepath.Join(pkgDir, entry.Name())
		if info, err := os.Stat(p); (err == nil && info.IsDir()) || env.IsDirSymlink(p) {
			candidates = append(candidates, name)
		}
	}
	for _, name := range candidates {
		if strings.EqualFold(name, b.Name) {
			return name
		}
	}
	if receipt, err := readReceipt(pkgDir); err == nil && receipt != nil && receipt.SDK != "" {
		for _, name := range candidates {
			if strings.EqualFold(name, receipt.SDK) {
				return name
			}
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return b.Name
}

// mainRuntimePath is where the main runtime of a version lives (or is linked).
func (b *impl) mainRuntimePath(version Version) string {
	return filepath.Join(b.packagePath(version), b.mainRuntimeName(version)+"-"+string(version))
}

// brokenLink reports whether the main runtime is a link whose target is gone.
func (b *impl) brokenLink(version Version) bool {
	main := b.mainRuntimePath(version)
	if !env.IsDirSymlink(main) {
		return false
	}
	_, err := os.Stat(main)
	return err != nil
}

// linkedTarget reports whether a version is a link to somewhere else, working
// even when the target has gone away.
func (b *impl) linkedTarget(version Version) (string, bool) {
	receipt, err := readReceipt(b.packagePath(version))
	if err != nil {
		logger.Debugf("Ignoring unreadable receipt of %s: %v\n", b.Label(version), err)
	}
	target, isLink := linkTarget(b.mainRuntimePath(version))
	switch {
	case receipt != nil && receipt.Origin == OriginLinked:
		if isLink {
			return target, true
		}
		return receipt.Target, true
	case receipt != nil && receipt.Origin != "":
		return "", false // vfox installed it; a link inside is the plugin's own doing
	case isLink:
		return target, true // a link nobody recorded
	}
	return "", false
}

// checkLink refuses a linked version whose link has been replaced by a real directory.
func (b *impl) checkLink(version Version) error {
	main := b.mainRuntimePath(version)
	if _, err := os.Lstat(main); err == nil && !env.IsDirSymlink(main) {
		return fmt.Errorf("refusing to delete %s: it is a real directory, not a link", main)
	}
	return nil
}

// removeLink deletes a linked version: the link and the receipt, never the target.
func (b *impl) removeLink(version Version) error {
	if err := b.checkLink(version); err != nil {
		return err
	}
	return deletePackage(b.packagePath(version))
}

func (b *impl) vfoxVersion() string {
	if b.envContext == nil {
		return ""
	}
	return b.envContext.RuntimeVersion
}

// newReceipt starts a receipt with what is true of every kind of installation.
func (b *impl) newReceipt(version Version, origin Origin) *Receipt {
	receipt := &Receipt{
		Schema:      receiptSchema,
		SDK:         b.sdkName(),
		Version:     string(version),
		Origin:      origin,
		InstalledAt: time.Now().UTC().Truncate(time.Second),
		Vfox:        b.vfoxVersion(),
	}
	if b.plugin != nil && b.plugin.Metadata != nil {
		receipt.Plugin = ReceiptPlugin{Name: b.plugin.Name, Version: b.plugin.Version}
	}
	return receipt
}

// fingerprint asks the plugin for the facts that identify an installation. A
// plugin without the hook, or one with nothing to say, yields no facts and no error.
func (b *impl) fingerprint(version Version, sdkInfo map[string]*plugin.InstalledPackageItem, mainPath string) (map[string]string, error) {
	if b.plugin == nil || !b.plugin.HasFunction("Fingerprint") {
		return nil, nil
	}
	result, err := b.plugin.Fingerprint(&plugin.FingerprintHookCtx{
		Path:    mainPath,
		Version: string(version),
		SdkInfo: sdkInfo,
	})
	if b.plugin.IsNoResultProvided(err) {
		return nil, nil
	}
	if err != nil {
		return nil, plugin.HookError("plugin [Fingerprint] method error: ", err)
	}
	return result.Facts, nil
}

// MigrationFingerprint captures the installation's facts while its original
// paths still work. It is an in-memory observation, not a new receipt.
type MigrationFingerprint struct {
	info    os.FileInfo
	receipt *Receipt
	facts   map[string]string
}

// CaptureMigrationFingerprint runs outside migration locks. Missing receipts,
// linked runtimes and unsuccessful fingerprints provide no usable snapshot.
func (b *impl) CaptureMigrationFingerprint(version Version) *MigrationFingerprint {
	if !b.plugin.HasFunction("PostMigrate") || !b.plugin.HasFunction("Fingerprint") || !b.CheckRuntimeExist(version) {
		return nil
	}
	inst, err := b.Installation(version)
	if err != nil || inst.Origin == OriginLinked || inst.Receipt == nil {
		return nil
	}
	info, err := os.Lstat(inst.PackagePath)
	if err != nil || !info.IsDir() || env.IsDirSymlink(inst.PackagePath) {
		return nil
	}
	facts, err := b.fingerprint(version, sdkInfoOf(inst.RuntimePackage), inst.Path)
	if err != nil {
		return nil
	}
	snapshot := &MigrationFingerprint{info: info, receipt: inst.Receipt, facts: facts}
	if !snapshot.Matches(inst.PackagePath) {
		return nil
	}
	return snapshot
}

// Matches is checked again after the source migration locks are acquired,
// before any entry is moved. Do not reuse facts for a replaced installation.
func (f *MigrationFingerprint) Matches(path string) bool {
	if f == nil {
		return false
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(f.info, current) || !current.ModTime().Equal(f.info.ModTime()) {
		return false
	}
	receipt, err := readReceipt(path)
	return err == nil && reflect.DeepEqual(f.receipt, receipt)
}

// PostMigrate runs only for a complete installation owned by vfox. Linked
// runtimes belong to their owners and must never be repaired by a move.
func (b *impl) PostMigrate(version Version, oldRootPath string, snapshot *MigrationFingerprint) (repairErr, refreshErr error) {
	if !b.plugin.HasFunction("PostMigrate") || !b.CheckRuntimeExist(version) {
		return nil, nil
	}
	inst, err := b.Installation(version)
	if err != nil {
		return err, nil
	}
	if inst.Origin == OriginLinked {
		return nil, nil
	}
	original, err := os.Stat(inst.PackagePath)
	if err != nil {
		return err, nil
	}
	if !os.SameFile(original, original) {
		return fmt.Errorf("cannot identify installation before PostMigrate"), nil
	}
	receipt, receiptErr := readReceipt(inst.PackagePath)
	info := sdkInfoOf(inst.RuntimePackage)
	var before map[string]string
	var beforeErr error
	if receiptErr == nil && receipt != nil && b.plugin.HasFunction("Fingerprint") {
		if snapshot != nil && reflect.DeepEqual(snapshot.receipt, receipt) {
			before = snapshot.facts
		} else {
			// A resumed migration or an installation changed after the
			// preflight may have no trustworthy old-root observation.
			before, beforeErr = b.fingerprint(version, info, inst.Path)
		}
	}
	if err := b.plugin.PostMigrate(&plugin.PostMigrateHookCtx{
		RootPath: inst.PackagePath, OldRootPath: oldRootPath, SdkInfo: info,
	}); err != nil {
		return plugin.HookError("plugin [PostMigrate] method error: ", err), nil
	}

	// A hook may run another vfox command. Never replace the receipt of an
	// installation which it removed or replaced, or adopt a legacy version.
	if receiptErr != nil {
		return nil, fmt.Errorf("read receipt before repair: %w", receiptErr)
	}
	if receipt == nil || !b.plugin.HasFunction("Fingerprint") {
		return nil, nil
	}
	// Acquire locks only for the receipt update, not while PostMigrate runs.
	rootLock, err := b.claimRootLockForWrite()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rootLock.Close() }()
	if !b.CheckRuntimeExist(version) {
		return nil, fmt.Errorf("installation changed during PostMigrate")
	}
	versionLock, err := AcquireInstallLock(b.versionLockPath(version), b.envContext.PathMeta.Shared.DirAuth())
	if err != nil {
		return nil, err
	}
	defer func() { _ = versionLock.Close() }()
	current, err := os.Stat(inst.PackagePath)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(original, current) {
		return nil, fmt.Errorf("installation changed during PostMigrate")
	}
	saved, err := readReceipt(inst.PackagePath)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(receipt, saved) {
		return nil, fmt.Errorf("receipt changed during PostMigrate")
	}
	facts, err := b.fingerprint(version, info, inst.Path)
	if err != nil {
		return nil, fmt.Errorf("fingerprint after repair: %w", err)
	}
	if beforeErr != nil {
		// If the repaired runtime still reports exactly the receipt's facts,
		// there is nothing to refresh. Never adopt changed facts without a
		// successful pre-repair observation.
		if maps.Equal(receipt.Facts, facts) {
			return nil, nil
		}
		return nil, fmt.Errorf("fingerprint before repair: %w", beforeErr)
	}
	// Refresh only facts known to have changed during the repair. Don't hide
	// drift which was already present, or erase facts that are now unreadable.
	refreshed := maps.Clone(receipt.Facts)
	if refreshed == nil {
		refreshed = make(map[string]string)
	}
	for key, value := range facts {
		previous, hadPrevious := before[key]
		recorded, wasRecorded := receipt.Facts[key]
		if (!wasRecorded || (hadPrevious && recorded == previous)) &&
			(!hadPrevious || previous != value) {
			refreshed[key] = value
		}
	}
	if maps.Equal(receipt.Facts, refreshed) {
		return nil, nil
	}
	receipt.Facts = refreshed
	return nil, writeReceipt(inst.PackagePath, receipt)
}

// ReportedPath asks the plugin's Paths hook for the directory it reports under
// name. A version that is not installed is an error; a plugin without the hook,
// or one that reports no such name, yields "" and no error. The directory must
// be absolute and exist; it is returned cleaned, unless the cleaned path would
// not name the same directory.
func (b *impl) ReportedPath(version Version, name string) (string, error) {
	inst, err := b.Installation(version)
	if err != nil {
		return "", err
	}
	if !b.plugin.HasFunction("Paths") {
		return "", nil
	}
	result, err := b.plugin.Paths(&plugin.PathsHookCtx{
		Path:    inst.Path,
		Version: string(version),
		SdkInfo: sdkInfoOf(inst.RuntimePackage),
	})
	if b.plugin.IsNoResultProvided(err) {
		return "", nil
	}
	if err != nil {
		return "", plugin.HookError("plugin [Paths] method error: ", err)
	}
	dir, ok := result.Paths[name]
	if !ok {
		return "", nil
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("plugin [Paths] reports %s as %q, which is not an absolute path", name, dir)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("plugin [Paths] reports %s as %q, which is not an existing directory", name, dir)
	}
	// Cleaning only rewrites the text, and outside Windows a ".." that follows a
	// link leads out of the link's target, not back to where the link is.
	cleaned := filepath.Clean(dir)
	if other, err := os.Stat(cleaned); err != nil || !os.SameFile(info, other) {
		return dir, nil
	}
	return cleaned, nil
}

// sdkInfoOf is the ctx.sdkInfo of an installed version.
func sdkInfoOf(pkg *RuntimePackage) map[string]*plugin.InstalledPackageItem {
	additions := make([]*plugin.InstalledPackageItem, 0, len(pkg.Additions))
	for _, addition := range pkg.Additions {
		additions = append(additions, convertRuntime2InstalledPackageItem(addition))
	}
	return hookSdkInfo(convertRuntime2InstalledPackageItem(pkg.Runtime), additions)
}

// hookSdkInfo builds the ctx.sdkInfo of every hook, so that all of them see the
// same keys. additions are named after their directories, add-<name>, which
// released plugins look up. Each is also listed under the name PreInstall gave
// it (#1039), unless another runtime has that name.
func hookSdkInfo(main *plugin.InstalledPackageItem, additions []*plugin.InstalledPackageItem) map[string]*plugin.InstalledPackageItem {
	info := map[string]*plugin.InstalledPackageItem{main.Name: main}
	for _, addition := range additions {
		info[addition.Name] = addition
	}
	for _, addition := range additions {
		name := strings.TrimPrefix(addition.Name, additionRuntimePrefix)
		if _, taken := info[name]; taken || name == "" {
			continue
		}
		item := *addition
		item.Name = name
		info[name] = &item
	}
	return info
}

// Adopt writes a receipt for a version that has none, taking its current state
// as the baseline. It reports whether it wrote one.
func (b *impl) Adopt(version Version) (bool, error) {
	if err := CheckPathElement("version", string(version)); err != nil {
		return false, err
	}
	if err := checkMigratingToSdkRoot(b.envContext.PathMeta.Shared.Installs); err != nil {
		return false, fmt.Errorf("cannot adopt %s: %w", b.Label(version), err)
	}
	inst, err := b.Installation(version)
	if err != nil {
		return false, err
	}
	if inst.Receipt != nil {
		return false, nil
	}
	receipt := b.newReceipt(version, inst.Origin)
	receipt.Target = inst.Target
	facts, err := b.fingerprint(version, sdkInfoOf(inst.RuntimePackage), inst.Path)
	if err != nil {
		logger.Debugf("No facts recorded for %s: %v\n", b.Label(version), err)
	}
	receipt.Facts = facts
	if err := writeReceipt(inst.PackagePath, receipt); err != nil {
		return false, fmt.Errorf("write receipt: %w", err)
	}
	return true, nil
}
