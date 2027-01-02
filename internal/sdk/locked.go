// Copyright 2027 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package sdk

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/shared"
	"github.com/version-fox/vfox/internal/shared/util"
)

// LockedInstall holds the version and platform sources from vfox.lock that an
// installation must match before anything is unpacked or PostInstall runs.
type LockedInstall struct {
	Version Version
	Sources []pathmeta.LockedSource
	// NoticeWriter receives notices, such as locked sources without a checksum.
	// Defaults to os.Stderr when nil.
	NoticeWriter io.Writer
}

// lockedPlan pairs each PreInstall package item with the locked checksum it
// must match, and collects notices for locked sources without a checksum.
type lockedPlan struct {
	main      *shared.Checksum
	additions []*shared.Checksum
	notices   []string
}

func (p *lockedPlan) additionChecksum(index int) *shared.Checksum {
	if p == nil || index < 0 || index >= len(p.additions) {
		return nil
	}
	return p.additions[index]
}

// ValidateLockedChecksum checks that a checksum entry from vfox.lock is either
// empty (absent) or a valid "<type>:<value>" digest using a supported algorithm.
func ValidateLockedChecksum(raw string) error {
	_, err := parseLockedChecksum(raw)
	return err
}

// parseLockedChecksum parses a "<type>:<value>" digest from vfox.lock.
// An empty string means the lock recorded no checksum for that source.
func parseLockedChecksum(raw string) (*shared.Checksum, error) {
	if raw == "" {
		return nil, nil
	}
	algo, val, ok := strings.Cut(raw, ":")
	if !ok || val == "" {
		return nil, fmt.Errorf("invalid checksum %q in %s", util.WithoutControls(raw), pathmeta.LockFileName)
	}
	switch algo {
	case "sha256", "sha512", "sha1", "md5":
		return &shared.Checksum{Type: algo, Value: val}, nil
	default:
		return nil, fmt.Errorf("unsupported checksum type %q in %s", util.WithoutControls(algo), pathmeta.LockFileName)
	}
}

// validateLockedPreInstall checks that PreInstall returned the exact locked
// version and the exact same source names (main and additions) as vfox.lock,
// before anything is downloaded or removed.
func validateLockedPreInstall(label string, info *plugin.PreInstallHookResult, locked *LockedInstall) (*lockedPlan, error) {
	if locked == nil {
		return nil, nil
	}
	if Version(info.Version) != locked.Version {
		return nil, fmt.Errorf("%s: plugin [PreInstall] resolved to %s, which differs from the locked version %s in %s: nothing was downloaded",
			label, info.Version, util.WithoutControls(string(locked.Version)), pathmeta.LockFileName)
	}
	if len(locked.Sources) == 0 {
		return nil, fmt.Errorf("%s: %s has no sources recorded for this platform: nothing was downloaded", label, pathmeta.LockFileName)
	}

	remaining := slices.Clone(locked.Sources)
	match := func(item *plugin.PreInstallPackageItem, addition bool) (*shared.Checksum, string, error) {
		idx := slices.IndexFunc(remaining, func(s pathmeta.LockedSource) bool { return s.Name == item.Name })
		if idx < 0 {
			if addition {
				return nil, "", fmt.Errorf("%s: plugin [PreInstall] returned addition %q which is not in %s: nothing was downloaded",
					label, item.Name, pathmeta.LockFileName)
			}
			return nil, "", fmt.Errorf("%s: plugin [PreInstall] returned source %q which is not in %s: nothing was downloaded",
				label, item.Name, pathmeta.LockFileName)
		}
		lockedSrc := remaining[idx]
		remaining = slices.Delete(remaining, idx, idx+1)

		cs, err := parseLockedChecksum(lockedSrc.Checksum)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w: nothing was downloaded", label, err)
		}
		if cs != nil {
			if item.Path == "" {
				return nil, "", fmt.Errorf("%s: %s locks a checksum for %q, but plugin [PreInstall] returned no download url: nothing was downloaded",
					label, pathmeta.LockFileName, item.Name)
			}
			if !isRemoteURL(item.Path) {
				if stat, err := os.Stat(item.Path); err == nil && stat.IsDir() {
					return nil, "", fmt.Errorf("%s: %s locks a checksum for %q, which cannot be verified against a directory: nothing was downloaded",
						label, pathmeta.LockFileName, item.Name)
				}
			}
			return cs, "", nil
		}
		if addition {
			return nil, fmt.Sprintf("notice: %s (addition %s) has no checksum in %s", label, item.Name, pathmeta.LockFileName), nil
		}
		return nil, fmt.Sprintf("notice: %s has no checksum in %s", label, pathmeta.LockFileName), nil
	}

	plan := &lockedPlan{additions: make([]*shared.Checksum, len(info.Addition))}
	mainCS, notice, err := match(info.PreInstallPackageItem, false)
	if err != nil {
		return nil, err
	}
	plan.main = mainCS
	if notice != "" {
		plan.notices = append(plan.notices, notice)
	}

	for i, add := range info.Addition {
		if add == nil {
			continue
		}
		cs, addNotice, err := match(add, true)
		if err != nil {
			return nil, err
		}
		plan.additions[i] = cs
		if addNotice != "" {
			plan.notices = append(plan.notices, addNotice)
		}
	}

	if len(remaining) > 0 {
		missing := make([]string, 0, len(remaining))
		for _, s := range remaining {
			missing = append(missing, util.WithoutControls(s.Name))
		}
		return nil, fmt.Errorf("%s: plugin [PreInstall] did not return locked source(s) %s from %s: nothing was downloaded",
			label, strings.Join(missing, ", "), pathmeta.LockFileName)
	}

	return plan, nil
}

func isRemoteURL(path string) bool {
	return strings.HasPrefix(path, "https://") || strings.HasPrefix(path, "http://")
}

func emitLockedNotices(w io.Writer, notices []string) {
	if len(notices) == 0 {
		return
	}
	if w == nil {
		w = os.Stderr
	}
	for _, notice := range notices {
		_, _ = fmt.Fprintln(w, util.WithoutControls(notice))
	}
}

// checksumCheck pairs a checksum with whether it came from vfox.lock so that
// a mismatch against the lockfile produces a self-contained error naming the
// locked and actual digests.
type checksumCheck struct {
	checksum *shared.Checksum
	locked   bool
}

func buildChecksumChecks(item *plugin.PreInstallPackageItem, locked *shared.Checksum) []checksumCheck {
	pluginChecksums := item.Checksums()
	checks := make([]checksumCheck, 0, len(pluginChecksums)+1)
	lockedCovered := false
	for _, cs := range pluginChecksums {
		if locked != nil && cs.Type == locked.Type && strings.EqualFold(cs.Value, locked.Value) {
			checks = append(checks, checksumCheck{checksum: cs, locked: true})
			lockedCovered = true
		} else {
			checks = append(checks, checksumCheck{checksum: cs})
		}
	}
	if locked != nil && !lockedCovered {
		checks = append(checks, checksumCheck{checksum: locked, locked: true})
	}
	if len(checks) == 0 {
		// Verifying it warns that nothing is checked.
		checks = append(checks, checksumCheck{checksum: shared.NoneChecksum})
	}
	return checks
}

// verifyLockedChecksums verifies a local file against every plugin checksum and
// the optional locked checksum.
func verifyLockedChecksums(label string, item *plugin.PreInstallPackageItem, locked *shared.Checksum) error {
	for _, check := range buildChecksumChecks(item, locked) {
		if check.checksum.Type == "none" {
			continue
		}
		mismatch, lockedErr := checkFileDigest(label, check, item.Path)
		if lockedErr != nil {
			return lockedErr
		}
		if mismatch != "" {
			return reportMismatch(mismatch)
		}
	}
	return nil
}

// checkFileDigest verifies one checksum against path. For a locked checksum, it
// returns a self-contained error with locked and actual digests; for a plugin
// checksum, it returns the formatted mismatch text as checksumMismatch does.
func checkFileDigest(label string, check checksumCheck, path string) (mismatch string, lockedErr error) {
	pterm.Printf("Verifying checksum %s...\n", util.WithoutControls(check.checksum.Value))
	actual, ok := check.checksum.Verify(path)
	if ok {
		return "", nil
	}
	if actual == "" {
		actual = "the file could not be read"
	}
	if check.locked {
		return "", fmt.Errorf("checksum of %s does not match %s (%s): locked %s, actual %s",
			label, pathmeta.LockFileName, check.checksum.Type, util.WithoutControls(check.checksum.Value), actual)
	}
	return fmt.Sprintf("Checksum error: %s does not match.\n  expected: %s\n  actual:   %s\n  file:     %s\n",
		check.checksum.Type, check.checksum.Value, actual, path), nil
}

// stagedLockedSource records a remote archive already downloaded and verified
// before unpacking or removing any existing version directory.
type stagedLockedSource struct {
	main      string
	additions []string
}

func (s *stagedLockedSource) cleanup() {
	if s == nil {
		return
	}
	if s.main != "" {
		removeDownload(s.main)
		s.main = ""
	}
	for i, path := range s.additions {
		if path != "" {
			removeDownload(path)
			s.additions[i] = ""
		}
	}
}

// stageLockedSources downloads and verifies every remote source (and verifies
// every existing external local file source) before removing an existing
// installation or unpacking anything.
func (b *impl) stageLockedSources(mainDownload *plugin.PreInstallPackageItem, additions []*plugin.PreInstallPackageItem, versionDir string, plan *lockedPlan) (*stagedLockedSource, error) {
	staged := &stagedLockedSource{additions: make([]string, len(additions))}
	ok := false
	defer func() {
		if !ok {
			staged.cleanup()
		}
	}()

	verifyLocal := func(item *plugin.PreInstallPackageItem, locked *shared.Checksum) error {
		if item == nil || item.Path == "" || isWithinDir(item.Path, versionDir) {
			return nil
		}
		stat, err := os.Stat(item.Path)
		if err != nil {
			var pathErr *fs.PathError
			if errors.As(err, &pathErr) {
				redacted := *pathErr
				redacted.Path = util.RedactSourceURL(pathErr.Path)
				err = &redacted
			}
			return fmt.Errorf("failed to stat local source %s: %w", item.Label(), err)
		}
		if stat.IsDir() {
			if locked != nil {
				return fmt.Errorf("%s: %s locks a checksum, which cannot be verified against a directory", item.Label(), pathmeta.LockFileName)
			}
			return nil
		}
		return verifyLockedChecksums(item.Label(), item, locked)
	}

	if mainDownload.Path != "" {
		if isRemoteURL(mainDownload.Path) {
			path, err := b.fetchAndVerifyRemoteFile(mainDownload, plan.main)
			if err != nil {
				return nil, err
			}
			staged.main = path
		} else if err := verifyLocal(mainDownload, plan.main); err != nil {
			return nil, err
		}
	}
	for i, add := range additions {
		if add == nil || add.Path == "" {
			continue
		}
		locked := plan.additionChecksum(i)
		if isRemoteURL(add.Path) {
			path, err := b.fetchAndVerifyRemoteFile(add, locked)
			if err != nil {
				return nil, err
			}
			staged.additions[i] = path
		} else if err := verifyLocal(add, locked); err != nil {
			return nil, err
		}
	}

	ok = true
	return staged, nil
}

// verifyInstalledAgainstLock checks an already-installed version's receipt
// against locked when an SDK caller invokes InstallResolvedWithOptions with
// Locked set and Reinstall false, following `vfox lock --check` semantics.
func (b *impl) verifyInstalledAgainstLock(label string, version Version, locked *LockedInstall) error {
	parsed := make([]*shared.Checksum, len(locked.Sources))
	for i, lockedSrc := range locked.Sources {
		cs, err := parseLockedChecksum(lockedSrc.Checksum)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		parsed[i] = cs
	}

	inst, err := b.Installation(version)
	if err != nil {
		return fmt.Errorf("%s is installed, but its installation could not be read: %w; run `vfox install --reinstall --locked %s`", label, err, label)
	}
	if inst.Origin == OriginLinked {
		return nil
	}
	if inst.Receipt == nil {
		return fmt.Errorf("%s is already installed, but its receipt is missing or unreadable and cannot be verified against %s; run `vfox install --reinstall --locked %s`",
			label, pathmeta.LockFileName, label)
	}
	if len(inst.Receipt.Sources) == 0 {
		emitLockedNotices(locked.NoticeWriter, []string{
			fmt.Sprintf("notice: %s: not compared, because vfox does not know what it was installed from", label),
		})
		return nil
	}
	if len(locked.Sources) == 0 {
		emitLockedNotices(locked.NoticeWriter, []string{
			fmt.Sprintf("notice: %s: not compared, because %s has no sources recorded for this platform", label, pathmeta.LockFileName),
		})
		return nil
	}
	installed := make([]pathmeta.LockedSource, 0, len(inst.Receipt.Sources))
	for _, s := range inst.Receipt.Sources {
		ls := pathmeta.LockedSource{Name: s.Name, Checksum: s.Checksum}
		if isRemoteURL(s.URL) {
			ls.URL = s.URL
		}
		installed = append(installed, ls)
	}
	var notices []string
	for i, lockedSrc := range locked.Sources {
		idx := slices.IndexFunc(installed, func(s pathmeta.LockedSource) bool { return s.Name == lockedSrc.Name })
		if idx < 0 {
			return fmt.Errorf("%s is already installed, but source %q in %s is missing from its receipt; run `vfox install --reinstall --locked %s`",
				label, util.WithoutControls(lockedSrc.Name), pathmeta.LockFileName, label)
		}
		instSrc := installed[idx]
		installed = slices.Delete(installed, idx, idx+1)
		cs := parsed[i]
		instType, instVal, _ := strings.Cut(instSrc.Checksum, ":")
		of := ""
		if lockedSrc.Name != b.sdkName() {
			of = " of " + util.WithoutControls(lockedSrc.Name)
		}
		if cs == nil || instVal == "" || cs.Type != instType {
			notices = append(notices, fmt.Sprintf("notice: %s: checksum%s not compared (locked %s, installed %s)",
				label, of, util.WithoutControls(cmpOrNone(lockedSrc.Checksum)), util.WithoutControls(cmpOrNone(instSrc.Checksum))))
			continue
		}
		if !strings.EqualFold(cs.Value, instVal) {
			return fmt.Errorf("%s is already installed, but its receipt (%s) differs from %s (%s); run `vfox install --reinstall --locked %s`",
				label, cmpOrNone(instSrc.Checksum), pathmeta.LockFileName, util.WithoutControls(lockedSrc.Checksum), label)
		}
	}
	if len(installed) > 0 {
		return fmt.Errorf("%s is already installed, but its receipt has unexpected source %q not in %s; run `vfox install --reinstall --locked %s`",
			label, installed[0].Name, pathmeta.LockFileName, label)
	}
	emitLockedNotices(locked.NoticeWriter, notices)
	return nil
}

func cmpOrNone(checksum string) string {
	if checksum == "" {
		return "no checksum"
	}
	return checksum
}

// applyLockedReceiptChecksum records the verified locked checksum on a receipt
// source when the plugin did not provide a checksum of the same type.
func applyLockedReceiptChecksum(source ReceiptSource, locked *shared.Checksum) ReceiptSource {
	if locked == nil || locked.Value == "" {
		return source
	}
	existingType, existingVal, _ := strings.Cut(source.Checksum, ":")
	if existingVal == "" || existingType != locked.Type {
		source.Checksum = locked.Type + ":" + locked.Value
	}
	return source
}
