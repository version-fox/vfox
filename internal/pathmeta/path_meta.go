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

package pathmeta

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/storagepath"
	"github.com/version-fox/vfox/internal/shared/util"
)

type UserPaths struct {
	Home     string // ~/.vfox
	Temp     string // ~/.vfox/tmp (session temporary)
	Config   string // ~/.vfox/config.yaml (user override config)
	Projects string // ~/.vfox/projects (the projects whose versions `vfox prune` keeps)
}

type SharedPaths struct {
	Separate bool   // Shared root differs from per-user directory
	Root     string // /opt/vfox or C:\Program Files\vfox (from VFOX_ROOT or default)
	Installs string // ${SharedRoot}/installs (SDK unique install location)
	Plugins  string // ${SharedRoot}/plugins (plugins)
	Config   string // ${SharedRoot}/config.yaml (global config)
}

type WorkingPaths struct {
	Directory     string // Current working directory
	ProjectSdkDir string // .vfox/sdk (project-level)
	SessionSdkDir string // Session temporary shim path
	GlobalSdkDir  string // Global shim path in user home
}

type PathMeta struct {
	User       UserPaths
	Shared     SharedPaths
	Working    WorkingPaths
	Executable string      // Executable path
	InitErrors []InitError // Best-effort directory/path initialization failures
}

// InitError records a non-fatal directory or path resolution failure encountered
// while constructing PathMeta so diagnostic commands (`doctor`, `use`) can report it
// without polluting read paths (`env`, `activate`).
type InitError struct {
	Target string
	Path   string
	Err    error
}

const (
	HookCurTmpPath = "__VFOX_CURTMPPATH"

	oldVfoxDirPrefix    = ".version-fox" // Old vfox dir prefix
	vfoxDirPrefix       = ".vfox"
	pluginDirPrefix     = "plugin" // Shared plugins directory
	tmpDirPrefix        = "tmp"    // User-level temp
	installedDirPrefix  = "cache"  // Shared installed directory
	configFilePrefix    = "config.yaml"
	projectsFilePrefix  = "projects"
	symlinkSdkDirPrefix = "sdks"

	ReadWriteAuth = 0755 // can write and read

	// SharedDirAuth is used for directories under the shared VFOX_HOME.
	// Requesting 0777 lets the process umask decide the effective mode:
	// umask 022 keeps the historical 0755, while umask 002 (required for
	// multi-user sharing, see the multi-user guide) yields group-writable
	// 0775 so other group members can install, reinstall and add plugins.
	SharedDirAuth = 0777
)

// DirAuth returns mode for directories under shared root. Only a separate
// shared root is loosened; per-user layout keeps ReadWriteAuth.
func (s SharedPaths) DirAuth() os.FileMode {
	if s.Separate {
		return SharedDirAuth
	}
	return ReadWriteAuth
}

// IsVfoxRelatedPath checks if the given path is related to vfox
func IsVfoxRelatedPath(path string) bool {
	cleanPath := filepath.Clean(path)
	parts := []string{oldVfoxDirPrefix, vfoxDirPrefix}

	for _, part := range parts {
		if containsPathSegment(cleanPath, part) {
			return true
		}
	}
	return false
}

func containsPathSegment(path string, part string) bool {
	// Normalize path to use system separator
	// This handles both Unix-style (/) and Windows-style (\) paths
	normalizedPath := filepath.FromSlash(path)

	// Split path by separator to check individual segments
	separator := string(filepath.Separator)
	segments := strings.Split(normalizedPath, separator)
	for _, segment := range segments {
		if segment == part {
			return true
		}
	}
	return false
}

func newTempPath(pid int) string {
	now := time.Now()
	dateStr := now.Format("20060102")
	name := fmt.Sprintf("%s-%d", dateStr, pid)
	return name
}

// legacyUserDirEntries are the entries that vfox itself creates or stores in
// its user directory: plugin and temp in vfox 0.x, tmp and sdks in vfox 1.x,
// and user settings/version files.
var legacyUserDirEntries = []string{
	pluginDirPrefix,
	"temp",
	tmpDirPrefix,
	symlinkSdkDirPrefix,
	configFilePrefix,
	projectsFilePrefix,
	".vfox.toml",
	"vfox.toml",
	".tool-versions",
}

// isLegacyUserDir reports whether dir is a legacy ~/.version-fox directory
// populated by vfox rather than an empty or unrelated directory.
func isLegacyUserDir(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, name := range legacyUserDirEntries {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil || !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

func sameDir(a, b string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return infoA.IsDir() && infoB.IsDir() && os.SameFile(infoA, infoB)
	}
	if (errA != nil && !errors.Is(errA, fs.ErrNotExist)) ||
		(errB != nil && !errors.Is(errB, fs.ErrNotExist)) {
		return false
	}
	resolvedA, okA := resolveDirPath(a)
	resolvedB, okB := resolveDirPath(b)
	if !okA || !okB {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(resolvedA, resolvedB)
	}
	return resolvedA == resolvedB
}

// resolveDirPath resolves every existing path component, then appends the
// missing components. This lets sameDir compare roots before either is created.
func resolveDirPath(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	current := filepath.Clean(abs)
	var missing []string
	for {
		info, err := os.Stat(current)
		if err == nil {
			if !info.IsDir() {
				return "", false
			}
			resolved, err := filepath.EvalSymlinks(current)
			if err != nil {
				return "", false
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(resolved), true
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", false
		}
		if _, err := os.Lstat(current); err == nil {
			return "", false
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", false
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

// ReadPathMeta works out the paths of NewPathMeta without creating any of them.
func ReadPathMeta(userHome, sharedRoot, currentDir string, pid int) *PathMeta {
	vfoxUserHome := filepath.Join(userHome, oldVfoxDirPrefix)
	// Compatibility check for old directory: only adopt ~/.version-fox if it
	// contains vfox-managed files/subdirectories, or is explicitly configured
	// as the shared root (VFOX_HOME).
	if !isLegacyUserDir(vfoxUserHome) && !sameDir(sharedRoot, vfoxUserHome) {
		vfoxUserHome = filepath.Join(userHome, vfoxDirPrefix)
	}
	// Use userHome as sharedRoot if not provided
	if len(sharedRoot) == 0 {
		sharedRoot = vfoxUserHome
	}
	exePath, exeErr := getExecutablePath()
	meta := &PathMeta{
		User: UserPaths{
			Home:     vfoxUserHome,
			Temp:     filepath.Join(vfoxUserHome, tmpDirPrefix),
			Config:   filepath.Join(vfoxUserHome, configFilePrefix),
			Projects: filepath.Join(vfoxUserHome, projectsFilePrefix),
		},
		Shared: SharedPaths{
			Separate: !sameDir(sharedRoot, vfoxUserHome),
			Root:     sharedRoot,
			Installs: filepath.Join(sharedRoot, installedDirPrefix),
			Plugins:  filepath.Join(sharedRoot, pluginDirPrefix),
			Config:   filepath.Join(sharedRoot, configFilePrefix),
		},
		Working: WorkingPaths{
			Directory:     currentDir,
			ProjectSdkDir: filepath.Join(currentDir, vfoxDirPrefix, symlinkSdkDirPrefix),
			SessionSdkDir: generateSessionShimPath(filepath.Join(vfoxUserHome, tmpDirPrefix), pid),
			GlobalSdkDir:  filepath.Join(vfoxUserHome, symlinkSdkDirPrefix),
		},
		Executable: exePath,
	}
	if exeErr != nil {
		meta.InitErrors = append(meta.InitErrors, InitError{
			Target: "executable path",
			Err:    exeErr,
		})
	}
	return meta
}

// NewPathMeta creates a new PathMeta instance based on the provided parameters and environment variables.
// If not provide sharedRoot, it will use userHome as sharedRoot.
func NewPathMeta(userHome, sharedRoot, currentDir string, pid int) *PathMeta {
	meta := ReadPathMeta(userHome, sharedRoot, currentDir, pid)

	// Initialize user directories and immediate shared subdirectories
	// best-effort (Shared subdirs are created only when Shared.Root already
	// exists; write commands ensure missing parents).
	ensureUserTempDirs(meta)
	if err := os.MkdirAll(meta.Working.GlobalSdkDir, ReadWriteAuth); err != nil {
		logger.Debugf("create global sdk dir failed: %v\n", err)
		meta.InitErrors = append(meta.InitErrors, InitError{
			Target: "global sdk directory",
			Path:   meta.Working.GlobalSdkDir,
			Err:    err,
		})
	}
	if util.FileExists(meta.Shared.Root) {
		for _, dir := range []string{meta.Shared.Installs, meta.Shared.Plugins} {
			if err := os.Mkdir(dir, meta.Shared.DirAuth()); err != nil && !errors.Is(err, fs.ErrExist) {
				logger.Debugf("create shared directory %s failed: %v\n", dir, err)
			}
		}
	}

	return meta
}

func isWithinDir(parent, target string) bool {
	rel, err := filepath.Rel(parent, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func ensureUserTempDirs(meta *PathMeta) {
	// Ensure User.Temp in one place: when HookCurTmpPath is unset, SessionSdkDir
	// lives directly under User.Temp so a single MkdirAll prepares both; when set,
	// fail at most once if SessionSdkDir shares the same blocked User.Temp root.
	tempReady := true
	if os.Getenv(HookCurTmpPath) != "" {
		if err := os.MkdirAll(meta.User.Temp, ReadWriteAuth); err != nil {
			logger.Debugf("create temp dir failed: %v\n", err)
			meta.InitErrors = append(meta.InitErrors, InitError{
				Target: "user temp directory",
				Path:   meta.User.Temp,
				Err:    err,
			})
			tempReady = false
		}
	}
	if !util.FileExists(meta.Working.SessionSdkDir) {
		if !tempReady && isWithinDir(meta.User.Temp, meta.Working.SessionSdkDir) {
			return
		}
		if err := os.MkdirAll(meta.Working.SessionSdkDir, ReadWriteAuth); err != nil {
			logger.Debugf("create temp dir failed: %v\n", err)
			meta.InitErrors = append(meta.InitErrors, InitError{
				Target: "temp directory",
				Path:   meta.Working.SessionSdkDir,
				Err:    err,
			})
		}
	}
}

func generateSessionShimPath(userTemp string, pid int) string {
	curTmpPath := os.Getenv(HookCurTmpPath)
	if curTmpPath == "" {
		name := newTempPath(pid)
		curTmpPath = filepath.Join(userTemp, name)
	}
	return curTmpPath
}

// Executable resolves the running binary path; tests override it to simulate lookup failures.
var Executable = os.Executable

func getExecutablePath() (string, error) {
	exePath, err := Executable()
	if err != nil {
		logger.Debugf("get executable path failed: %v\n", err)
		return "", err
	}
	return exePath, nil
}

// ApplyStoragePath applies the storage path from config to update the Installs path
// If storagePath is empty, the current Installs path is unchanged
func (p *PathMeta) ApplyStoragePath(storagePath string) error {
	if storagePath == "" {
		return nil
	}
	if err := storagepath.Validate(storagePath); err != nil {
		return err
	}

	// Update the Installs path to use the configured storage path
	p.Shared.Installs = filepath.Join(storagePath)

	// Ensure the directory exists
	if err := os.MkdirAll(p.Shared.Installs, p.Shared.DirAuth()); err != nil {
		return fmt.Errorf("failed to create storage directory: %w", err)
	}

	return nil
}
