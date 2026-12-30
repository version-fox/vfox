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
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/shared/logger"
)

// LinkOptions tune Link.
type LinkOptions struct {
	// Force points an already linked version somewhere else. It never replaces
	// a version vfox installed.
	Force bool
}

var versionNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+\-]*$`)

// SystemVersion is the version that selects no version of an SDK, as in asdf and
// mise: where it is the version in effect, vfox puts nothing of the SDK on PATH
// and does not fall back to a lower scope, so the shell finds whatever is on PATH
// outside vfox.
const SystemVersion Version = "system"

// ValidVersionName reports whether name can serve as a version name the user
// picks: it becomes a directory name and is typed in commands. latest and system
// are reserved.
func ValidVersionName(name string) bool {
	return versionNamePattern.MatchString(name) && name != "latest" && name != string(SystemVersion)
}

// versionNumberPattern matches a name made of digits and dots only, which reads as a
// version number.
var versionNumberPattern = regexp.MustCompile(`^[0-9.]+$`)

// ValidCopyName returns nil when name can name a copy made with InstallAs, and says
// why not otherwise. A copy's name is a valid version name that is not only digits and
// dots: such a name reads as a version number, and a copy under it would take the
// lookups of that version.
func ValidCopyName(name string) error {
	if !ValidVersionName(name) {
		return fmt.Errorf("%q is not a usable name: use letters, digits, '.', '_', '+' and '-', and not \"latest\" or \"system\"", name)
	}
	if versionNumberPattern.MatchString(name) {
		return fmt.Errorf("%q is only a version number: a copy needs a name with something besides digits and dots, for example 3.12-db", name)
	}
	return nil
}

// StripVersionPrefix returns the version a user means by what they typed after
// "@". A leading "v" is the usual way to spell a version (v20.1.0 for 20.1.0),
// but a name the user picked can start with one too, such as a linked version
// called vendor. So a version that is on disk under the name as typed is left
// alone, even when it is broken, and the "v" only goes when there is none.
// s may be nil.
func StripVersionPrefix(s Removable, typed Version) Version {
	if typed == "" || (s != nil && s.HasVersion(typed)) {
		return typed
	}
	return Version(strings.TrimPrefix(string(typed), "v"))
}

// Link registers an existing SDK directory as a version. Nothing is downloaded
// or copied: the version directory holds a link to the SDK, which stays where
// it is and stays its owner's. Uninstalling the version removes the link only.
func (b *impl) Link(version Version, target string, opts LinkOptions) (linkErr error) {
	label := b.Label(version)
	if !ValidVersionName(string(version)) {
		return fmt.Errorf("%q is not a usable version name: use letters, digits, '.', '_', '+' and '-', and not \"latest\" or \"system\"", version)
	}
	abs, err := b.resolveLinkTarget(version, target)
	if err != nil {
		return err
	}

	// The link is made under the installation root, so the root is claimed
	// like an installation claims it: the shared lock keeps a migration of
	// the root out, and the marker such a migration leaves in the root it
	// moved names the root that replaced this one, which an SDK resolved
	// before the move still points at.
	rootLock, err := b.claimRootLockForWrite()
	if err != nil {
		return fmt.Errorf("cannot link %s: %w", label, err)
	}
	lock, err := acquireInstallLock(b.versionLockPath(version), exclusiveLock)
	// The version lock is what the link holds from the claim on, so the root
	// lock can go: a migration that starts now finds the version lock, as one
	// that starts later during the link does.
	rootErr := rootLock.Close()
	if err != nil {
		return fmt.Errorf("cannot link %s: %w", label, errors.Join(err, rootErr))
	}
	if rootErr != nil {
		return fmt.Errorf("close installation root lock: %w", rootErr)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			linkErr = errors.Join(linkErr, fmt.Errorf("close installation lock: %w", err))
		}
	}()
	if b.hasPendingInstall(version) {
		return fmt.Errorf("cannot link %s: it is being installed", label)
	}

	packagePath := b.packagePath(version)
	if _, err := os.Lstat(packagePath); err == nil {
		existing, linked := b.linkedTarget(version)
		switch {
		case linked && opts.Force:
			if err := b.removeLink(version); err != nil {
				return err
			}
		case linked:
			return fmt.Errorf("%s is already linked to %s; use --force to point it elsewhere", label, existing)
		default:
			return fmt.Errorf("%s is already installed; uninstall it first to link a different copy under this name", label)
		}
	}

	if err := b.dropKeptReceipt(version); err != nil {
		return fmt.Errorf("cannot link %s: %w", label, err)
	}
	if err := os.MkdirAll(packagePath, pathmeta.ReadWriteAuth); err != nil {
		return fmt.Errorf("create %s: %w", packagePath, err)
	}
	linked := false
	defer func() {
		if !linked {
			if err := b.removeLink(version); err != nil {
				logger.Debugf("Failed to clean up after linking %s: %v\n", label, err)
			}
		}
	}()
	if err := env.CreateDirSymlink(abs, b.mainRuntimePath(version)); err != nil {
		return fmt.Errorf("link %s: %w", label, err)
	}

	receipt := b.newReceipt(version, OriginLinked)
	receipt.Requested = string(version)
	receipt.Target = abs
	if pkg, err := b.GetRuntimePackage(version); err == nil {
		facts, err := b.fingerprint(version, sdkInfoOf(pkg), pkg.Path)
		if err != nil {
			logger.Debugf("No facts recorded for %s: %v\n", label, err)
		}
		receipt.Facts = facts
	}
	if err := writeReceipt(packagePath, receipt); err != nil {
		// Without a receipt the link still counts as linked: it is a link.
		logger.Debugf("Failed to write the receipt of %s: %v\n", label, err)
	}
	linked = true

	pterm.Printf("Linked %s -> %s\n", pterm.LightGreen(label), abs)
	pterm.Printf("Please use `%s` to use it.\n", pterm.LightBlue("vfox use "+label))
	return nil
}

// CheckLinkTarget returns the error Link would return for target, without linking
// anything, so that callers can filter candidates before they list them.
func (b *impl) CheckLinkTarget(version Version, target string) error {
	_, err := b.resolveLinkTarget(version, target)
	return err
}

// resolveLinkTarget returns the absolute path of target, which must be a
// directory that looks like one of the plugin's SDKs.
func (b *impl) resolveLinkTarget(version Version, target string) (string, error) {
	label := b.Label(version)
	abs, err := filepath.Abs(target)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", target, err)
	}
	// Outside Windows the system follows a symlink before it takes a "..", and the
	// working directory can be reached through one. filepath.Abs takes the ".." from
	// the text instead, as Windows does. What comes after the last ".." stays as
	// given: a link there may follow upgrades.
	if i := strings.LastIndex("/"+target+"/", "/../"); i >= 0 && runtime.GOOS != "windows" {
		dir, err := env.AbsDirPathText(target[:i+len("..")])
		if err != nil {
			return "", fmt.Errorf("cannot link %s: %w", label, err)
		}
		abs = filepath.Join(dir, target[i+len(".."):])
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("cannot link %s: %w", label, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("cannot link %s: %s is not a directory", label, abs)
	}
	return abs, b.validateLinkTarget(version, abs)
}

// pathsInside returns the directories of paths that are inside root, or all of
// paths when none is. A plugin may also put a directory of the user's own on PATH,
// such as the bin of a GOPATH, whose commands say nothing about the installation.
func pathsInside(root string, paths []string) []string {
	var inside []string
	for _, path := range paths {
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			inside = append(inside, path)
		}
	}
	if len(inside) == 0 {
		return paths
	}
	return inside
}

// validateLinkTarget asks the plugin whether the directory looks like one of its
// SDKs: the directories its EnvKeys puts on PATH must hold commands.
func (b *impl) validateLinkTarget(version Version, target string) error {
	pkg := &RuntimePackage{
		Runtime:     &Runtime{Name: b.sdkName(), Version: version, Path: target},
		PackagePath: target,
	}
	envs, err := b.EnvKeys(pkg)
	if err != nil {
		return fmt.Errorf("%s does not look like a %s installation: %w", target, b.sdkName(), err)
	}
	dirs := pathsInside(target, envs.Paths.Slice())
	if len(dirs) == 0 || len(env.ListExecutables(dirs)) > 0 {
		return nil // nothing to check, or it checks out
	}
	return fmt.Errorf("%s does not look like a %s installation: none of the directories the plugin puts on PATH %v holds a command", target, b.sdkName(), dirs)
}

// DetectedRuntime is an SDK found on this machine that vfox did not install.
type DetectedRuntime struct {
	Version Version // the name to link it under
	Path    string
	Note    string
}

// ErrDetectNotSupported is returned by Detect for a plugin without a Detect hook.
var ErrDetectNotSupported = errors.New("the plugin cannot detect SDKs installed elsewhere")

// Detect asks the plugin for SDKs on this machine that could be linked. It also returns one
// line for each result that no version can be made from.
func (b *impl) Detect() ([]DetectedRuntime, []string, error) {
	if b.plugin == nil || !b.plugin.HasFunction("Detect") {
		return nil, nil, ErrDetectNotSupported
	}
	items, err := b.plugin.Detect(&plugin.DetectHookCtx{})
	if b.plugin.IsNoResultProvided(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, plugin.HookError("plugin [Detect] method error: ", err)
	}
	var found []DetectedRuntime
	var skipped []string
	seen := make(map[string]struct{})
	for _, item := range items {
		if item == nil {
			continue
		}
		if !ValidVersionName(item.Version) {
			skipped = append(skipped, fmt.Sprintf("%q: not a usable version name", item.Version))
			continue
		}
		if item.Path == "" {
			skipped = append(skipped, fmt.Sprintf("%s: the plugin gave no path", item.Version))
			continue
		}
		if _, dup := seen[item.Version]; dup {
			continue
		}
		seen[item.Version] = struct{}{}
		found = append(found, DetectedRuntime{Version: Version(item.Version), Path: item.Path, Note: item.Note})
	}
	return found, skipped, nil
}
