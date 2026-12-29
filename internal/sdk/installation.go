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
	"fmt"
	"os"
	"path/filepath"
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
	inst.Receipt = receipt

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
