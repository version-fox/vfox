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

package commands

import (
	"fmt"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

// lockStatus is the result of comparing one tool with vfox.lock.
type lockStatus string

const (
	lockOK           lockStatus = "ok"
	lockNotLocked    lockStatus = "not-locked"    // no entry for the tool or for this platform
	lockVersion      lockStatus = "version"       // locked for another version
	lockNotInstalled lockStatus = "not-installed" // the locked version is not installed
	lockChecksum     lockStatus = "checksum"      // installed from something else
	lockStale        lockStatus = "stale"         // locked, but not in .vfox.toml
	lockNoReceipt    lockStatus = "no-receipt"    // a source has no checksums to compare
	lockPlugin       lockStatus = "plugin"        // the same sources from another plugin version
	lockLinked       lockStatus = "linked"
	lockSystem       lockStatus = "system"
)

// differs reports whether the status fails the check. The others are at most
// worth a notice.
func (s lockStatus) differs() bool {
	switch s {
	case lockNotLocked, lockVersion, lockNotInstalled, lockChecksum, lockStale:
		return true
	default:
		return false
	}
}

// checkedTool is a tool of .vfox.toml or vfox.lock with both sides of the
// comparison, as `vfox lock --json` prints it.
type checkedTool struct {
	SDK       string      `json:"sdk"`
	Required  *string     `json:"required"` // the version in .vfox.toml, as in `current --json`
	Status    lockStatus  `json:"status"`
	Locked    *lockRecord `json:"locked"`    // null without an entry in vfox.lock
	Installed *lockRecord `json:"installed"` // null for system and what is not installed
}

// lockRecord is what a version was installed from on this platform.
type lockRecord struct {
	Version string                  `json:"version"`
	Plugin  string                  `json:"plugin,omitempty"`
	Sources []pathmeta.LockedSource `json:"sources"`
}

func newLockRecord(version, plugin string, sources []pathmeta.LockedSource) *lockRecord {
	if sources == nil {
		sources = []pathmeta.LockedSource{} // [] in the JSON, not null
	}
	return &lockRecord{Version: version, Plugin: plugin, Sources: sources}
}

// checkTools compares the tools of .vfox.toml with their entries for the
// platform, and adds the tools that only the lock has. The result is sorted.
func checkTools(lock *pathmeta.LockFile, tools []toolToLock, platform pathmeta.LockedPlatform) []checkedTool {
	checked := make([]checkedTool, 0, len(tools))
	for _, tool := range tools {
		c := checkedTool{SDK: tool.name, Required: &tool.version}
		isSystem := sdk.Version(tool.version) == sdk.SystemVersion
		if !tool.missing && !isSystem {
			c.Installed = newLockRecord(tool.version, tool.plugin, tool.sources)
		}
		entry, locked := lock.SDK(tool.name)
		here, lockedHere := entry.Platform(platform.OS, platform.Arch)
		if locked {
			c.Locked = newLockRecord(entry.Version, here.Plugin, here.Sources)
		}
		switch {
		case locked && entry.Version != tool.version:
			c.Status = lockVersion
		case isSystem:
			c.Status = lockSystem
		case tool.skipped:
			c.Status = lockLinked
		case !lockedHere:
			c.Status = lockNotLocked
		case tool.missing:
			c.Status = lockNotInstalled
		default:
			c.Status = compareSources(here.Sources, tool.sources)
			if c.Status == lockOK && here.Plugin != tool.plugin {
				c.Status = lockPlugin
			}
		}
		checked = append(checked, c)
	}
	for _, entry := range lock.SDKs {
		if !slices.ContainsFunc(tools, func(tool toolToLock) bool { return tool.name == entry.Name }) {
			here, _ := entry.Platform(platform.OS, platform.Arch)
			checked = append(checked, checkedTool{SDK: entry.Name, Status: lockStale, Locked: newLockRecord(entry.Version, here.Plugin, here.Sources)})
		}
	}
	slices.SortFunc(checked, func(a, b checkedTool) int { return strings.Compare(a.SDK, b.SDK) })
	return checked
}

// compareSources returns lockOK, lockChecksum or lockNoReceipt.
func compareSources(locked, installed []pathmeta.LockedSource) lockStatus {
	if len(locked) == 0 || len(installed) == 0 {
		return lockNoReceipt
	}
	status := lockOK
	for _, pair := range pairSources(locked, installed) {
		switch {
		case pair.differs():
			return lockChecksum
		case !pair.comparable():
			status = lockNoReceipt
		}
	}
	return status
}

// sourcePair is a source on both sides, or on one of them only.
type sourcePair struct {
	name              string
	locked, installed *pathmeta.LockedSource
}

// pairSources matches the sources by name, in the order of the lock and then of
// the receipt.
func pairSources(locked, installed []pathmeta.LockedSource) []sourcePair {
	var pairs []sourcePair
	left := slices.Clone(installed)
	for _, source := range locked {
		pair := sourcePair{name: source.Name, locked: &source}
		if i := slices.IndexFunc(left, func(s pathmeta.LockedSource) bool { return s.Name == source.Name }); i >= 0 {
			other := left[i]
			pair.installed = &other
			left = slices.Delete(left, i, i+1)
		}
		pairs = append(pairs, pair)
	}
	for _, source := range left {
		pairs = append(pairs, sourcePair{name: source.Name, installed: &source})
	}
	return pairs
}

// comparable reports whether both sides have a checksum of the same type. A
// receipt keeps only one of those the plugin gave.
func (p sourcePair) comparable() bool {
	if p.locked == nil || p.installed == nil {
		return false
	}
	lockedType, locked, _ := strings.Cut(p.locked.Checksum, ":")
	installedType, installed, _ := strings.Cut(p.installed.Checksum, ":")
	return locked != "" && installed != "" && lockedType == installedType
}

// differs reports whether the source is on one side only or has another checksum
// there. Hex digits are the same in either case, as for shared.Checksum.Verify.
func (p sourcePair) differs() bool {
	if p.locked == nil || p.installed == nil {
		return true
	}
	return p.comparable() && !strings.EqualFold(p.locked.Checksum, p.installed.Checksum)
}

func writeLockJSON(cmd *cli.Command, checked []checkedTool) error {
	return writeJSON(cmd, struct {
		SDKs []checkedTool `json:"sdks"`
	}{SDKs: checked})
}

// reportLockCheck prints the result of `vfox lock --check`, which fails when a
// tool differs.
func reportLockCheck(cmd *cli.Command, checked []checkedTool, platform pathmeta.LockedPlatform) error {
	differ := 0
	for _, c := range checked {
		if c.Status.differs() {
			differ++
		}
	}
	if cmd.Bool("json") {
		if err := writeLockJSON(cmd, checked); err != nil {
			return err
		}
	} else if _, err := fmt.Fprint(cmd.Writer, renderLockCheck(checked, differ, platform.OS+"/"+platform.Arch)); err != nil {
		return err
	}
	if differ > 0 {
		return cli.Exit("", 1)
	}
	return nil
}

// renderLockCheck returns what a person reads: the tools that are not ok, and a
// line that sums up. The lock comes with the project, so anyone can have written
// it, and its text goes without control characters.
func renderLockCheck(checked []checkedTool, differ int, platform string) string {
	labels := make([]string, len(checked))
	width, compared := 0, 0
	for i, c := range checked {
		version := c.Required
		if version == nil {
			version = &c.Locked.Version
		}
		labels[i] = util.WithoutControls(c.SDK + "@" + *version)
		if c.Status != lockOK {
			width = max(width, len(labels[i]))
		}
		if c.Status == lockOK || c.Status == lockPlugin {
			compared++
		}
	}

	var out strings.Builder
	for i, c := range checked {
		label := labels[i]
		for _, line := range lockCheckLines(c, platform) {
			fmt.Fprintf(&out, "%-*s   %s\n", width, label, util.WithoutControls(line))
			label = ""
		}
	}
	if differ > 0 {
		fmt.Fprintf(&out, "Differs from %s on %s: %d of %s.\n", pathmeta.LockFileName, platform, differ, plural(len(checked), "tool"))
	} else {
		fmt.Fprintf(&out, "No difference from %s on %s. Compared %d of %s.\n", pathmeta.LockFileName, platform, compared, plural(len(checked), "tool"))
	}
	return out.String()
}

// lockCheckLines describes what is not ok about a tool.
func lockCheckLines(c checkedTool, platform string) []string {
	switch c.Status {
	case lockNotLocked:
		if c.Installed == nil {
			// `vfox lock` writes nothing until the exact version is installed.
			return []string{
				fmt.Sprintf("not locked for %s, and not installed under that name. Run `vfox install --all` first, then `vfox lock`", platform),
				"a partial version has to be replaced by the exact one in between, which `vfox use -p` does",
			}
		}
		return []string{fmt.Sprintf("not locked for %s. `vfox lock` adds it", platform)}
	case lockVersion:
		return []string{fmt.Sprintf("version differs: %s has %s", pathmeta.LockFileName, c.Locked.Version)}
	case lockNotInstalled:
		return []string{"locked, but not installed. `vfox install --all` installs it"}
	case lockStale:
		return []string{"locked, but not in .vfox.toml. `vfox lock` removes it"}
	case lockLinked:
		return []string{"notice: not compared, because it is linked"}
	case lockSystem:
		return []string{"notice: not compared, because vfox did not install it"}
	}

	var lines []string
	if c.Status == lockChecksum || c.Status == lockNoReceipt {
		switch {
		case len(c.Installed.Sources) == 0:
			return []string{"notice: not compared, because vfox does not know what it was installed from"}
		case len(c.Locked.Sources) == 0:
			return []string{fmt.Sprintf("notice: not compared, because %s has no sources of it for %s", pathmeta.LockFileName, platform)}
		}
		for _, pair := range pairSources(c.Locked.Sources, c.Installed.Sources) {
			of := ""
			if pair.name != c.SDK {
				of = " of " + pair.name
			}
			switch {
			case pair.differs():
				lines = append(lines, fmt.Sprintf("checksum%s differs on %s", of, platform),
					"locked    "+describeSource(pair.locked), "installed "+describeSource(pair.installed))
			case !pair.comparable():
				lines = append(lines, fmt.Sprintf("notice: checksum%s not compared", of),
					"locked    "+describeSource(pair.locked), "installed "+describeSource(pair.installed))
			}
		}
	}
	if c.Status != lockOK && c.Locked.Plugin != c.Installed.Plugin {
		lines = append(lines, "notice: plugin differs", "locked    "+c.Locked.Plugin, "installed "+c.Installed.Plugin)
	}
	return lines
}

func describeSource(source *pathmeta.LockedSource) string {
	switch {
	case source == nil:
		return "nothing of that name"
	case source.Checksum == "":
		return "no checksum"
	default:
		return source.Checksum
	}
}
