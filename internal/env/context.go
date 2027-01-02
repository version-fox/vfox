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

package env

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/shared/filelock"
	"github.com/version-fox/vfox/internal/shared/util"
)

// RuntimeEnvContext represents the runtime environment context.
type RuntimeEnvContext struct {
	UserConfig        *config.Config     // UserConfig holds the user configuration.
	CurrentWorkingDir string             // CurrentWorkingDir is the current working directory.
	PathMeta          *pathmeta.PathMeta // PathMeta holds the path info of the environment.
	RuntimeVersion    string             // RuntimeVersion is the version of vfox
}

// LoadVfoxTomlByScope loads the config for the specified scope
// pathmeta is not aware of scope, but we don't need to track it in VfoxToml
func (m *RuntimeEnvContext) LoadVfoxTomlByScope(scope UseScope) (*pathmeta.VfoxToml, error) {
	dir, err := m.configDir(scope)
	if err != nil {
		return nil, err
	}
	return pathmeta.LoadConfig(dir)
}

func (m *RuntimeEnvContext) configDir(scope UseScope) (string, error) {
	switch scope {
	case Global:
		return m.PathMeta.User.Home, nil
	case Project:
		return m.PathMeta.Working.Directory, nil
	case Session:
		return m.PathMeta.Working.SessionSdkDir, nil
	default:
		return "", fmt.Errorf("unknown scope: %v", scope)
	}
}

// vfoxTomlLockName is the lock file that a change of a scope's config takes. It
// stays in place after the change.
const vfoxTomlLockName = ".vfox.toml.lock"

// LockVfoxToml keeps other processes from changing the configs of scopes until
// unlock is called. Take it before loading a config that is going to be saved:
// without it, two processes load the same file, and the one that saves last
// drops the change of the other. It is not reentrant.
//
// A config is not locked where this user may not create the lock file, as in a
// read-only project. A command that has nothing to change there still works, and
// one that has fails when it saves.
func (m *RuntimeEnvContext) LockVfoxToml(scopes ...UseScope) (unlock func(), err error) {
	var paths []string
	for _, scope := range scopes {
		path, err := m.vfoxTomlLockPath(scope)
		if err != nil {
			return nil, err
		}
		// In the home directory the project and the global scope share a lock.
		if !slices.ContainsFunc(paths, func(p string) bool { return sameDir(filepath.Dir(p), filepath.Dir(path)) }) {
			paths = append(paths, path)
		}
	}
	// Every process takes several locks in the same order, so that no two of them
	// wait for each other.
	slices.Sort(paths)

	var held []*os.File
	unlock = func() {
		for _, file := range held {
			_ = file.Close() // Nothing was written to it; this only releases the lock.
		}
	}
	for _, path := range paths {
		err := m.makeLockDir(filepath.Dir(path))
		var file *os.File
		if err == nil {
			file, err = filelock.Acquire(path)
		}
		if filelock.IsReadOnlyOpenError(err) {
			continue
		}
		if err != nil {
			unlock()
			return nil, fmt.Errorf("cannot lock the version config: %w", err)
		}
		held = append(held, file)
	}
	return unlock, nil
}

// makeLockDir creates the directory of a lock file if it does not exist. A command
// that puts links in the .vfox directory of a project also adds the directory to
// the project's .gitignore. One that only needs the lock, such as unuse, leaves
// that file alone, so the .vfox directory it creates ignores itself.
func (m *RuntimeEnvContext) makeLockDir(dir string) error {
	if dir == filepath.Dir(m.PathMeta.Working.ProjectSdkDir) && os.Mkdir(dir, pathmeta.ReadWriteAuth) == nil {
		if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0644); err != nil {
			return err
		}
	}
	return os.MkdirAll(dir, pathmeta.ReadWriteAuth)
}

// vfoxTomlLockPath returns the lock file for the config of scope. It is next to
// the config, except for a project: there it is in the .vfox directory, which
// is not committed, unlike the .vfox.toml next to it.
func (m *RuntimeEnvContext) vfoxTomlLockPath(scope UseScope) (string, error) {
	home := m.PathMeta.User.Home
	switch scope {
	case Global:
		return filepath.Join(home, vfoxTomlLockName), nil
	case Project:
		if sameDir(m.PathMeta.Working.Directory, home) {
			// Run inside the vfox home, the project config is the global one.
			return filepath.Join(home, vfoxTomlLockName), nil
		}
		return filepath.Join(filepath.Dir(m.PathMeta.Working.ProjectSdkDir), vfoxTomlLockName), nil
	case Session:
		return filepath.Join(m.PathMeta.Working.SessionSdkDir, vfoxTomlLockName), nil
	default:
		return "", fmt.Errorf("unknown scope: %v", scope)
	}
}

// LoadVfoxTomlChainByScopes loads configs for multiple scopes and returns a chain
// Scopes are added in order (first added = lowest priority)
// Example: LoadVfoxTomlChainByScopes(Global, Session, Project) → Project has highest priority
func (m *RuntimeEnvContext) LoadVfoxTomlChainByScopes(scopes ...UseScope) (VfoxTomlChain, error) {
	chain := NewVfoxTomlChain()

	for _, scope := range scopes {
		c, err := m.LoadVfoxTomlByScope(scope)
		if err != nil {
			return chain, err
		}
		chain.Add(c, scope)
	}

	return chain, nil
}

// ReadVfoxTomlChainByScopes is LoadVfoxTomlChainByScopes for a command that only
// reads: it writes nothing (see pathmeta.ReadConfig).
func (m *RuntimeEnvContext) ReadVfoxTomlChainByScopes(scopes ...UseScope) (VfoxTomlChain, error) {
	chain := NewVfoxTomlChain()
	for _, scope := range scopes {
		dir, err := m.configDir(scope)
		if err != nil {
			return chain, err
		}
		c, err := pathmeta.ReadConfig(dir)
		if err != nil {
			return chain, err
		}
		chain.Add(c, scope)
	}
	return chain, nil
}

// HttpClient creates an HTTP client based on the proxy settings in the user configuration.
// Its requests carry the vfox User-Agent unless they set one themselves.
// It returns an error when the proxy is enabled and its URL does not parse.
func (m *RuntimeEnvContext) HttpClient() (*http.Client, error) {
	base := http.DefaultTransport
	if m.UserConfig.Proxy.Enable {
		uri, err := url.Parse(m.UserConfig.Proxy.Url)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy url: %w", util.RedactError(err))
		}
		base = &http.Transport{
			Proxy: http.ProxyURL(uri),
		}
	}
	// The default transport can use a proxy too, from the environment.
	if transport, ok := base.(*http.Transport); ok {
		transport = transport.Clone()
		util.KeepProxyStatus(transport)
		base = transport
	}
	return &http.Client{
		Transport: util.WithDefaultUserAgent(
			util.WithHostOverrideProxyFix(base),
			util.UserAgent(m.RuntimeVersion, "", ""),
		),
	}, nil
}

// GetLinkDirPathByScope returns the symlink directory path for the given scope.
func (m *RuntimeEnvContext) GetLinkDirPathByScope(scope UseScope) string {
	var linkDir string
	switch scope {
	case Global:
		linkDir = m.PathMeta.Working.GlobalSdkDir
	case Project:
		linkDir = m.PathMeta.Working.ProjectSdkDir
		// In the home directory the project link directory is the global one;
		// linking project versions there would repoint the global links that
		// every other shell uses, so they go to the session directory instead.
		if sameDir(linkDir, m.PathMeta.Working.GlobalSdkDir) {
			linkDir = m.PathMeta.Working.SessionSdkDir
		}
	case Session:
		linkDir = m.PathMeta.Working.SessionSdkDir
	}
	return linkDir
}

// sameDir reports whether a and b name the same directory. Paths that are
// equal as text match without touching the file system; otherwise both are
// compared with os.SameFile, so a symlink, another case on a case-insensitive
// volume or another spelling of the drive letter does not matter. A directory
// that does not exist yet (the global sdks directory before the first link)
// is compared through its nearest existing parent: a and b are the same when
// those parents are and the rest of the two paths is the same.
func sameDir(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	ai, aRest := existingAncestor(a)
	bi, bRest := existingAncestor(b)
	if ai == nil || bi == nil || aRest != bRest {
		return false
	}
	return os.SameFile(ai, bi)
}

// existingAncestor stats path or, when it cannot, the nearest of its parents
// that it can, and returns the part of path below that parent.
func existingAncestor(path string) (os.FileInfo, string) {
	rest := ""
	for {
		if info, err := os.Stat(path); err == nil {
			return info, rest
		}
		parent := filepath.Dir(path)
		if parent == path {
			return nil, ""
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = parent
	}
}

// CleanSystemPaths returns system PATH with all vfox-managed paths removed (prefix match).
// This ensures the system PATH is clean before adding vfox paths back in priority order.
func (m *RuntimeEnvContext) CleanSystemPaths() *Paths {
	_, cleanPaths := m.SplitSystemPaths()
	return cleanPaths
}

// PathPolicyKey identifies the PATH ordering policy in effect: the `path.mode`
// setting, the directories `path.preserve` expands to and those of an active
// virtualenv or conda environment. Output cached under another key is stale
// even when the PATH and the version files are as they were.
func (m *RuntimeEnvContext) PathPolicyKey() string {
	return m.pathPolicy().key()
}

// SplitSystemPaths splits the current PATH into two parts:
// 1. prefixPaths: paths that appear BEFORE the first vfox-managed path and stay in front of it
// 2. cleanPaths: remaining non-vfox paths (lower priority than vfox)
//
// This preserves the priority of paths like Python virtual environments that users activate
// after vfox has set up the environment. Which of the entries in front of vfox's directories
// count as such is decided by the `path.mode` setting: "baseline" (the default) keeps only
// those added after `vfox activate` ran, "legacy" keeps all of them, and "aggressive" keeps
// only active virtualenv/conda directories and `path.preserve`.
func (m *RuntimeEnvContext) SplitSystemPaths() (prefixPaths *Paths, cleanPaths *Paths) {
	return splitSystemPaths(os.Getenv("PATH"), m.pathPolicy())
}
