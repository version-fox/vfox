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

package env

import (
	"slices"
	"strings"
)

// ApplyEnvsToRegistry writes envs to the user's environment in the Windows
// registry, and RemoveEnvsFromRegistry takes them out again.
// RewriteInstallRootInRegistry rewrites values under
// HKEY_CURRENT_USER\Environment that contain the old install root as a full
// path segment. All three do nothing on other systems. They are variables so
// that a test can replace them and leave the registry of whoever runs it alone.
var (
	ApplyEnvsToRegistry          = applyEnvsToRegistry
	RemoveEnvsFromRegistry       = removeEnvsFromRegistry
	RewriteInstallRootInRegistry = rewriteInstallRootInRegistry
)

// RegistryState is the user's environment in the Windows registry as
// ReadRegistry found it: every string value, Path included, by name. It is nil
// on other systems.
type RegistryState map[string]RegistryValue

// RegistryValue is a string value of the environment and whether it is
// expanded (REG_EXPAND_SZ).
type RegistryValue struct {
	Data   string
	Expand bool
}

// ReadRegistry reads the user's environment in the Windows registry, and
// WriteRegistry sets it back to a state that ReadRegistry returned: every value
// gets its data and type back, and a string value that was not there is
// deleted. Both do nothing on other systems. They are variables for the same
// reason as ApplyEnvsToRegistry.
var (
	ReadRegistry  = readRegistry
	WriteRegistry = writeRegistry
)

// UndoRegistryChange returns current with the change from before to after
// taken back, for a write with WriteRegistry. A variable the change set,
// changed or deleted gets its value from before back, or goes if before did
// not have it. A PATH entry the change took out, or moved in front of an entry
// that preceded it, goes back after the nearest entry that preceded it in
// before and is still there, or in front if there is none, so the PATH keeps
// the order it had before; entries the change added come out. Only the first
// copy of each entry in before counts, so when an entry is in it twice, the
// result is the old PATH minus the later copy. Every other value
// and PATH entry keeps what current has, so changes made since after stay. It returns
// nil, which WriteRegistry leaves alone, when any state is nil.
func UndoRegistryChange(before, after, current RegistryState) RegistryState {
	if before == nil || after == nil || current == nil {
		return nil
	}
	result := RegistryState{}
	for name, value := range current {
		if !isPathName(name) {
			result[name] = value
		}
	}
	for _, state := range []RegistryState{before, after} {
		for name := range state {
			if isPathName(name) {
				continue
			}
			old, inBefore := before[name]
			changed, inAfter := after[name]
			if inBefore == inAfter && old == changed {
				continue
			}
			if inBefore {
				result[name] = old
			} else {
				delete(result, name)
			}
		}
	}

	beforePath, _ := pathEntry(before)
	afterPath, _ := pathEntry(after)
	// Only the first copy of an entry in the reading from before counts, so when
	// an entry is in it twice, the restored PATH is the old one minus the later
	// copy.
	beforePaths, afterPaths := dedupOrderedPaths(splitSemicolonSeparated(beforePath.Data)), splitSemicolonSeparated(afterPath.Data)
	removed := removePaths(beforePaths, afterPaths)
	added := removePaths(afterPaths, beforePaths)
	currentPath, hasPath := pathEntry(current)
	kept := removePaths(splitSemicolonSeparated(currentPath.Data), added)
	// Applying a version that takes over also moves the entries both versions
	// have to the front. Those go back by the same rule as the removed ones.
	moved := slices.DeleteFunc(movedPaths(beforePaths, afterPaths), func(p string) bool { return indexOfPath(kept, p) < 0 })
	paths := restorePaths(beforePaths, append(removed, moved...), removePaths(kept, moved))
	if !hasPath {
		if len(paths) == 0 {
			return result
		}
		currentPath = RegistryValue{Expand: beforePath.Expand || beforePath.Data == ""}
	}
	currentPath.Data = strings.Join(paths, ";")
	result[pathName(current)] = currentPath
	return result
}

// movedPaths returns the entries of before that after has in front of an entry
// that preceded them in before.
func movedPaths(before, after []string) []string {
	var moved []string
	for i, path := range before {
		at := indexOfPath(after, path)
		if at >= 0 && slices.ContainsFunc(before[:i], func(p string) bool { return indexOfPath(after, p) > at }) {
			moved = append(moved, path)
		}
	}
	return moved
}

// restorePaths puts each of removed back into paths after the nearest entry
// that preceded it in before and is in paths by then, or in front if there is
// none. Entries are compared as dedupOrderedPaths compares them.
func restorePaths(before, removed, paths []string) []string {
	result := dedupOrderedPaths(paths)
	put := make(map[string]struct{}, len(removed))
	for _, path := range removed {
		put[normalizePath(path)] = struct{}{}
	}
	for i, path := range before {
		if _, ok := put[normalizePath(path)]; !ok {
			continue
		}
		at := 0
		for j := i - 1; j >= 0 && at == 0; j-- {
			at = indexOfPath(result, before[j]) + 1
		}
		result = slices.Insert(result, at, path)
	}
	return dedupOrderedPaths(result)
}

// indexOfPath returns where path is in paths, or -1.
func indexOfPath(paths []string, path string) int {
	norm := normalizePath(path)
	return slices.IndexFunc(paths, func(p string) bool { return normalizePath(p) == norm })
}

func isPathName(name string) bool {
	return strings.EqualFold(name, "Path")
}

// pathEntry returns the Path value of state, whatever the case of its name.
func pathEntry(state RegistryState) (RegistryValue, bool) {
	for name, value := range state {
		if isPathName(name) {
			return value, true
		}
	}
	return RegistryValue{}, false
}

// pathName returns the name state has for Path, or "Path".
func pathName(state RegistryState) string {
	for name := range state {
		if isPathName(name) {
			return name
		}
	}
	return "Path"
}
