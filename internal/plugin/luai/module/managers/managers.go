/*
 *    Copyright 2027 Han Li and contributors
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

// Package managers tells plugins where other version managers keep their
// installs, as `vfox.managers`.
package managers

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/env"
)

// maxLinks bounds how many links are followed, so a loop of links ends.
const maxLinks = 40

type Options struct {
	// Getenv replaces os.Getenv, which every directory is looked up with.
	Getenv func(string) string
	// NoDefaultPrefix leaves out the fixed Homebrew prefixes, which no
	// variable names, so that `vfox plugin test` never reads the host.
	NoDefaultPrefix bool
}

type finder struct {
	getenv          func(string) string
	noDefaultPrefix bool
}

// install is one version that a manager installed.
type install struct {
	manager, name, path string
}

type manager struct {
	name string
	// roots returns the directories that hold <tool>/<version>.
	roots func(*finder) []string
	// skip reports entries that are never a version, whether links or not.
	skip func(version string) bool
}

// managers is in the order in which installs lists them.
var managers = []manager{
	{name: "mise", roots: (*finder).miseRoots},
	{name: "asdf", roots: (*finder).asdfRoots},
	{name: "scoop", roots: (*finder).scoopRoots, skip: func(version string) bool {
		// The names that Get-InstalledVersion of Scoop leaves out.
		return version == "current" || strings.HasPrefix(version, "_") && strings.Contains(version, ".old")
	}},
	{name: "brew", roots: (*finder).brewRoots},
	{name: "nvm", roots: (*finder).nvmRoots},
}

// Preload adds the module to the given Lua state's package.preload table. After it
// has been preloaded, it can be loaded using require:
//
//	local managers = require("vfox.managers")
//	managers.installs({ mise = { "node" }, scoop = { "nodejs" } })
//	managers.resolve("/home/user/scoop/apps/nodejs/current")
func Preload(L *lua.LState, options Options) {
	f := &finder{getenv: options.Getenv, noDefaultPrefix: options.NoDefaultPrefix}
	if f.getenv == nil {
		f.getenv = os.Getenv
	}
	L.PreloadModule("vfox.managers", f.loader)
}

func (f *finder) loader(L *lua.LState) int {
	t := L.NewTable()
	L.SetFuncs(t, map[string]lua.LGFunction{
		"installs": f.luaInstalls,
		"resolve":  f.luaResolve,
	})
	L.Push(t)
	return 1
}

// luaInstalls ignores managers it does not know, so that a plugin can name one
// that only a later vfox has.
func (f *finder) luaInstalls(L *lua.LState) int {
	request := L.CheckTable(1)
	result := L.NewTable()
	for _, m := range managers {
		value := request.RawGetString(m.name)
		if value == lua.LNil {
			continue
		}
		for _, found := range f.installs(m, checkNames(L, m.name, value)) {
			result.Append(toTable(L, found))
		}
	}
	L.Push(result)
	return 1
}

func (f *finder) luaResolve(L *lua.LState) int {
	if found, ok := f.resolve(L.CheckString(1)); ok {
		L.Push(toTable(L, found))
	} else {
		L.Push(lua.LNil)
	}
	return 1
}

func toTable(L *lua.LState, i install) *lua.LTable {
	t := L.NewTable()
	t.RawSetString("manager", lua.LString(i.manager))
	t.RawSetString("name", lua.LString(i.name))
	t.RawSetString("path", lua.LString(i.path))
	return t
}

func checkNames(L *lua.LState, manager string, value lua.LValue) []string {
	list, ok := value.(*lua.LTable)
	if !ok {
		L.ArgError(1, manager+": expected a list of names, got "+value.Type().String())
	}
	names := make([]string, 0, list.Len())
	for i := 1; i <= list.Len(); i++ {
		name, ok := list.RawGetInt(i).(lua.LString)
		if !ok {
			L.ArgError(1, manager+": names must be strings")
		}
		// A name is one directory, so it cannot lead out of the manager's.
		if name == "" || name == "." || name == ".." || strings.ContainsAny(string(name), `/\`) {
			L.ArgError(1, manager+`: "`+string(name)+`" is not the name of a directory`)
		}
		names = append(names, string(name))
	}
	return names
}

func (f *finder) installs(m manager, names []string) []install {
	var found []install
	var seen []os.FileInfo
	for _, root := range m.roots(f) {
		for _, name := range names {
			dir := filepath.Join(root, name)
			info, err := os.Stat(dir)
			if err != nil || !info.IsDir() {
				continue
			}
			// Two roots or two names can be the same directory.
			if slices.ContainsFunc(seen, func(other os.FileInfo) bool { return os.SameFile(info, other) }) {
				continue
			}
			seen = append(seen, info)
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if _, alias := sibling(dir, info, entry.Name()); alias || !m.isVersion(dir, entry.Name()) {
					continue
				}
				found = append(found, install{m.name, entry.Name(), filepath.Join(dir, entry.Name())})
			}
		}
	}
	return found
}

// isVersion reports whether an entry of a tool's directory can be a version.
// Files and hidden entries are the manager's own records.
func (m manager) isVersion(dir, name string) bool {
	if strings.HasPrefix(name, ".") || m.skip != nil && m.skip(name) {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, name))
	return err == nil && info.IsDir()
}

// resolve follows path one link at a time, from the left, until it is in the
// directory of a version. Resolving it in one go would lose a version that is
// itself a link to a directory elsewhere, as `mise link` makes them.
func (f *finder) resolve(path string) (install, bool) {
	if path == "" {
		return install{}, false
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return install{}, false
	}
	if _, err := os.Stat(path); err != nil {
		return install{}, false
	}
	for range maxLinks {
		for _, m := range managers {
			for _, root := range m.roots(f) {
				if found, ok := m.versionOf(root, path); ok {
					return found, true
				}
			}
		}
		next, ok := followFirstLink(path)
		if !ok {
			break
		}
		path = next
	}
	return install{}, false
}

// versionOf returns the version below root that path is in.
func (m manager) versionOf(root, path string) (install, bool) {
	rootInfo, err := os.Stat(root)
	if err != nil {
		return install{}, false
	}
	parts, ok := below(rootInfo, path)
	if !ok || len(parts) < 2 {
		return install{}, false
	}
	dir, version := filepath.Join(root, parts[0]), parts[1]
	info, err := os.Stat(dir)
	if err != nil {
		return install{}, false
	}
	for range maxLinks {
		target, alias := sibling(dir, info, version)
		if !alias {
			break
		}
		version = target
	}
	if _, alias := sibling(dir, info, version); alias || !m.isVersion(dir, version) {
		return install{}, false
	}
	return install{m.name, version, filepath.Join(dir, version)}, true
}

// sibling returns the entry of dir that the entry name links to. It is false for
// an entry that is no link and for a link that leaves dir.
func sibling(dir string, dirInfo os.FileInfo, name string) (string, bool) {
	target, err := env.ReadDirSymlink(filepath.Join(dir, name))
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(target) {
		// A relative target starts at the real directory of the link.
		if real, err := env.EvalDirLinks(dir); err == nil {
			dir = real
		}
		target = filepath.Join(dir, target)
	}
	parts, ok := below(dirInfo, target)
	if !ok || len(parts) == 0 {
		return "", false
	}
	return parts[0], true
}

// below returns the elements of path after the directory dir. It compares the
// directories, not their names, which can differ in case, by a link or by a
// short Windows name.
func below(dir os.FileInfo, path string) ([]string, bool) {
	var parts []string
	for {
		if info, err := os.Stat(path); err == nil && os.SameFile(info, dir) {
			slices.Reverse(parts)
			return parts, true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return nil, false
		}
		parts = append(parts, filepath.Base(path))
		path = parent
	}
}

// followFirstLink replaces the first link in an absolute path by its target. It
// is false when path has no link.
func followFirstLink(path string) (string, bool) {
	dir := filepath.VolumeName(path) + string(filepath.Separator)
	parts := strings.Split(strings.TrimPrefix(path, dir), string(filepath.Separator))
	for i, part := range parts {
		next := filepath.Join(dir, part)
		target, err := env.ReadDirSymlink(next)
		if err != nil {
			dir = next
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		return filepath.Join(append([]string{target}, parts[i+1:]...)...), true
	}
	return "", false
}

// under joins elements to the directory that a variable names, or returns "".
func (f *finder) under(variable string, elements ...string) string {
	dir := f.getenv(variable)
	if dir == "" {
		return ""
	}
	return filepath.Join(append([]string{dir}, elements...)...)
}

// home is under for the home directory, as os.UserHomeDir finds it.
func (f *finder) home(elements ...string) string {
	if runtime.GOOS == "windows" {
		return f.under("USERPROFILE", elements...)
	}
	return f.under("HOME", elements...)
}

// first returns the first directory whose variable is set, as a list.
func first(dirs ...string) []string {
	for _, dir := range dirs {
		if dir != "" {
			return []string{dir}
		}
	}
	return nil
}

// https://mise.jdx.dev/directories.html
func (f *finder) miseRoots() []string {
	fallback := f.home(".local", "share", "mise", "installs")
	if runtime.GOOS == "windows" {
		fallback = f.under("LOCALAPPDATA", "mise", "installs")
	}
	return first(
		f.under("MISE_INSTALLS_DIR"),
		f.under("MISE_DATA_DIR", "installs"),
		f.under("XDG_DATA_HOME", "mise", "installs"),
		fallback,
	)
}

// https://asdf-vm.com/manage/configuration.html
func (f *finder) asdfRoots() []string {
	return first(f.under("ASDF_DATA_DIR", "installs"), f.home(".asdf", "installs"))
}

// https://github.com/ScoopInstaller/Scoop/wiki/Scoop-Folder-Layout
func (f *finder) scoopRoots() []string {
	return append(
		first(f.under("SCOOP", "apps"), f.home("scoop", "apps")),
		first(f.under("SCOOP_GLOBAL", "apps"), f.under("ProgramData", "scoop", "apps"))...,
	)
}

// https://docs.brew.sh/Installation has the default prefixes.
func (f *finder) brewRoots() []string {
	if root := f.under("HOMEBREW_PREFIX", "Cellar"); root != "" {
		return []string{root}
	}
	if f.noDefaultPrefix {
		return nil
	}
	switch runtime.GOOS {
	case "darwin":
		return []string{"/opt/homebrew/Cellar", "/usr/local/Cellar"}
	case "linux":
		return []string{"/home/linuxbrew/.linuxbrew/Cellar"}
	}
	return nil
}

// https://github.com/nvm-sh/nvm#installing-and-updating
func (f *finder) nvmRoots() []string {
	return first(
		f.under("NVM_DIR", "versions"),
		f.under("XDG_CONFIG_HOME", "nvm", "versions"),
		f.home(".nvm", "versions"),
	)
}
