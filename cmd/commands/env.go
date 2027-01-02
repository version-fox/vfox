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

package commands

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shell"
	"golang.org/x/sync/errgroup"
)

var Env = &cli.Command{
	Name: "env",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:    "shell",
			Aliases: []string{"s"},
			Usage:   "shell name",
		},
		&cli.BoolFlag{
			Name:    "cleanup",
			Aliases: []string{"c"},
			Usage:   "cleanup old temp files",
		},
		&cli.BoolFlag{
			Name:    "json",
			Aliases: []string{"j"},
			Usage:   "output json format",
		},
		&cli.BoolFlag{
			Name:  "full",
			Usage: "output full env",
		},
	},
	Action:   envCmd,
	Category: CategorySDK,
}

func envCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Bool("json") {
		return outputJSON()
	} else if cmd.Bool("cleanup") {
		return cleanTmp()
	} else {
		return envFlag(cmd)
	}
}

func outputJSON() error {
	// The JSON is all that stdout gets: what plugins print as they load and run
	// goes to stderr.
	stdout := os.Stdout
	restore := redirectStdoutToStderr()
	defer restore()

	type SDKs map[string]map[string]*string
	data := struct {
		IsHookEnv bool     `json:"is_hook_env"`
		Paths     []string `json:"paths"`
		SDKs      SDKs     `json:"sdks"`
	}{
		IsHookEnv: env.IsHookEnv(),
		Paths:     []string{},
		SDKs:      make(SDKs),
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	// Resolve the versions the way `env -s <shell>` does: the version files of
	// all scopes and the project's legacy files, and for each tool the
	// highest-priority configured version that is installed.
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		return err
	}

	for _, name := range chain.ToolNames() {
		lookupSdk, err := manager.LookupSdk(name)
		if err != nil {
			continue
		}
		toolConfig, _, version, ok := resolveInstalledToolConfig(chain, lookupSdk, name)
		if !ok {
			continue
		}
		if runtimePackage, err := lookupSdk.GetRuntimePackage(version); err == nil {
			if keys, err := lookupSdk.EnvKeys(runtimePackage, sdk.ToolOptions(toolConfig.Attr)); err == nil {
				metadata := lookupSdk.Metadata()
				data.SDKs[metadata.Name] = keys.Variables
				data.Paths = append(data.Paths, keys.Paths.Slice()...)
			}
		}
	}
	jsonData, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, string(jsonData))
	return err
}

func cleanTmp() error {
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	// Clean up the old temp files, before today.
	manager.CleanTmp()
	return nil
}

func envFlag(cmd *cli.Command) error {
	shellName := cmd.String("shell")
	if shellName == "" {
		return cli.Exit("shell name is required", 1)
	}
	s := shell.NewShell(shellName)
	if s == nil {
		return fmt.Errorf("unknown target shell %s", shellName)
	}

	// The shell evaluates everything on stdout, so it gets the generated code
	// only: what plugins print as they load and run goes to stderr.
	stdout := os.Stdout
	restore := redirectStdoutToStderr()
	defer restore()

	// Create manager
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	runtimeEnvContext := manager.RuntimeEnvContext

	// 1. Load configs from all scopes with priority: Global < Session < Project,
	// and the legacy version files of the project
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		return err
	}

	// 2. Collect config file paths for change detection
	// Only include paths that actually exist to avoid false positives
	configPaths := map[env.UseScope]string{}
	// The times stored with the output are the ones from when the files were
	// read, so a change written since then still counts as one.
	configMtimes := map[env.UseScope]int64{}
	for _, scope := range []env.UseScope{env.Global, env.Session, env.Project} {
		if toml, ok := chain.GetTomlByScope(scope); ok && toml != nil && toml.Path != "" {
			// Only track files that exist (empty configs have a Path but don't exist yet)
			if _, err := os.Stat(toml.Path); err == nil {
				configPaths[scope] = toml.Path
				if toml.ModTime != 0 {
					configMtimes[scope] = toml.ModTime
				}
			}
		}
	}

	// 3. Initialize and load state
	// State file path: ~/.vfox/tmp/env-state.json
	stateFile := filepath.Join(runtimeEnvContext.PathMeta.Working.SessionSdkDir, "env-state.json")
	state := env.NewConfigState(stateFile)
	if err := state.Load(); err != nil {
		logger.Debugf("Failed to load state, will recalculate: %v\n", err)
	}

	// 4. Check if config has changed
	changed, err := state.HasChanged(configPaths)
	if err != nil {
		logger.Debugf("Failed to check config changes, will recalculate: %v\n", err)
		changed = true // Assume changed on error
	}
	// Output rendered under another PATH ordering policy is stale. `path.mode`
	// and `path.preserve` are in config.yaml, which configPaths does not track.
	pathPolicy := runtimeEnvContext.PathPolicyKey()
	if state.PathPolicyChanged(pathPolicy) {
		changed = true
	}
	// What the tools resolve to also depends on files configPaths does not
	// track: legacy version files (.nvmrc and the like) read into the project
	// scope, the project SDK directory, the installed versions and plugins, the
	// install root they live under, and the links the output points at. All of
	// them go into the resolution key.
	projectKey := projectToolsKey(chain, runtimeEnvContext.PathMeta.Working.ProjectSdkDir)
	installs := scopeToolsDigest(chain) + "\n" + installsStamp(runtimeEnvContext, chain)
	installRoot := installRootStamp(runtimeEnvContext)
	// Output that puts variables back must run once and not at every later
	// prompt, where it would undo what the user sets. It changes the record of
	// the variables, so with the record in the key it is not used again.
	sdkVars := sdkVarsStamp()
	links := linksStamp(runtimeEnvContext, chain) + additionLinksStamp(state.AdditionLinks())
	if state.ResolutionKeyChanged(resolutionKey(projectKey, installs, links, installRoot, sdkVars)) {
		changed = true
	}

	logger.Debugf("Config changed: %v, configPaths: %+v\n", changed, configPaths)

	// 5. Fast path: return cached output if no changes
	if !changed {
		cachedOutput := state.GetCachedOutput(shellName)
		if cachedOutput != "" {
			logger.Debugf("Using cached output")
			_, err := fmt.Fprint(stdout, cachedOutput)
			return err
		}
	}

	// 6. Slow path: recalculate env (full computation)
	// Process each SDK concurrently (same logic as before)
	// Each tool once: two goroutines on one SDK would race on its plugin and links.
	toolNames := chain.ToolNames()
	envsByScope := map[env.UseScope]*env.Envs{
		env.Project: env.NewEnvs(),
		env.Session: env.NewEnvs(),
		env.Global:  env.NewEnvs(),
	}
	var mu sync.Mutex
	// Set when a link could not be made; such output must not be cached.
	linkFailed := false

	type sdkScopedEnvs struct {
		scope     env.UseScope
		envs      *env.Envs
		additions []string // the names of the links of its additions
	}
	results := make(map[string]*sdkScopedEnvs, len(toolNames))

	// Process SDKs concurrently using errgroup
	g, _ := errgroup.WithContext(context.Background())

	for _, sdkName := range toolNames {
		sdkName := sdkName // Capture loop variable

		g.Go(func() error {
			// Lookup SDK
			sdkObj, err := manager.LookupSdk(sdkName)
			if err != nil {
				logger.Debugf("SDK %s not found: %v", sdkName, err)
				return nil // Continue processing other SDKs
			}

			// Resolve to the highest-priority installed version across scopes
			toolConfig, scope, sdkVersion, ok := resolveInstalledToolConfig(chain, sdkObj, sdkName)
			if !ok {
				return nil
			}

			// Determine the actual scope to use
			// - If the scope is Project but linking is not enabled, downgrade to Session
			// - Global always uses link (no change)
			// - Session always uses link (no change)
			actualScope := scope
			if env.Project == scope && sdk.IsUseUnLink(toolConfig.Attr) {
				actualScope = env.Session
			}

			// Early validation point: the addition link names come from
			// directories read off disk and must be checked BEFORE the first
			// CreateSymlinksForScope call below. That call creates the
			// addition links too, and on Windows its helper RemoveAll's a
			// directory already at the link path: for a `".."` addition
			// name Join(linkDir, "..") is the link directory's parent, so
			// the first call itself could delete it, long before the
			// clearing loop further down validates the name. When any name
			// is invalid, mark the links failed and skip both
			// CreateSymlinksForScope calls for this SDK (the initial one
			// here and the recreation after clearing); the rest of this
			// SDK's flow (clearing loop, intact check, EnvKeysForScope)
			// still runs, so the main env flow is not aborted.
			//
			// The links of the additions go into the resolution key, so that a
			// removed one is made again (#944).
			additions, err := sdkObj.AdditionLinkNames(sdkVersion)
			if err != nil {
				logger.Debugf("Failed to list the additions of %s@%s: %v", sdkName, sdkVersion, err)
			}
			additionsValid := true
			for _, addition := range additions {
				if !validAdditionLinkName(addition) {
					logger.Debugf("Refusing to create addition links for %s@%s with invalid addition name %q", sdkName, sdkVersion, addition)
					mu.Lock()
					linkFailed = true
					mu.Unlock()
					additionsValid = false
					break
				}
			}

			// Create symlinks if needed (internal logic checks if symlink already exists)
			if additionsValid {
				if err := sdkObj.CreateSymlinksForScope(sdkVersion, actualScope); err != nil {
					logger.Debugf("Failed to create symlinks for %s@%s (scope: %s): %v",
						sdkName, sdkVersion, actualScope.String(), err)
					mu.Lock()
					linkFailed = true
					mu.Unlock()
					return nil // Continue processing other SDKs
				}
			}

			// CreateDirSymlink only os.Remove's what is already at the path, so a
			// real, non-empty directory blocks addition links (and createSymlinks
			// only logs that). Clear those paths here, then remake; if RemoveAll
			// fails, do not cache a "-" stamp (#958).
			linkDir := runtimeEnvContext.GetLinkDirPathByScope(actualScope)
			// Expected targets, so a link left pointing at another directory by a
			// failed repair is not mistaken for intact (#958).
			expected := map[string]string{}
			if pkg, err := sdkObj.GetRuntimePackage(sdkVersion); err == nil && pkg != nil {
				expected = additionExpectedTargets(pkg, additions, sdkObj.Metadata().Name)
			}
			clearedAddition := false
			for _, addition := range additions {
				linkPath := filepath.Join(linkDir, addition)
				// The name comes from directories read off disk and is not
				// trusted: ".." would make Join escape the link directory and
				// RemoveAll below delete its parent. Refuse such names, and
				// require the path to stay directly inside the link directory.
				// Ownership of the link path cannot be proven; it is the
				// vfox-managed link path inside the link directory.
				if !validAdditionLinkName(addition) || filepath.Dir(linkPath) != filepath.Clean(linkDir) {
					logger.Debugf("Refusing to clear addition link path %s for invalid addition name %q", linkPath, addition)
					mu.Lock()
					linkFailed = true
					mu.Unlock()
					continue
				}
				fi, err := os.Lstat(linkPath)
				if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
					continue
				}
				if err := os.RemoveAll(linkPath); err != nil {
					logger.Debugf("Failed to clear addition link path %s: %v", linkPath, err)
					mu.Lock()
					linkFailed = true
					mu.Unlock()
					continue
				}
				clearedAddition = true
			}
			if clearedAddition && additionsValid {
				if err := sdkObj.CreateSymlinksForScope(sdkVersion, actualScope); err != nil {
					logger.Debugf("Failed to recreate symlinks for %s@%s after clearing additions: %v",
						sdkName, sdkVersion, err)
					mu.Lock()
					linkFailed = true
					mu.Unlock()
					return nil
				}
			}
			// A repair that could not be made (createSymlinksForScope only logs
			// addition failures) leaves the link broken: presence is not enough,
			// it must still resolve to the addition directory. Otherwise the
			// "-" stamp would be cached and never retried (#958).
			for _, addition := range additions {
				linkPath := filepath.Join(linkDir, addition)
				if !additionLinkIntact(linkPath, expected[addition]) {
					mu.Lock()
					linkFailed = true
					mu.Unlock()
					break
				}
			}

			// Get environment variables pointing to symlinks
			sdkEnvs, err := sdkObj.EnvKeysForScope(sdkVersion, actualScope, sdk.ToolOptions(toolConfig.Attr))
			if err != nil {
				logger.Debugf("Failed to get env keys for %s@%s: %v", sdkName, sdkVersion, err)
				return nil // Continue processing other SDKs
			}

			// Collect the result per SDK; merging happens after g.Wait()
			// in a deterministic order (thread-safe)
			mu.Lock()
			results[sdkName] = &sdkScopedEnvs{scope: actualScope, envs: sdkEnvs, additions: additions}
			mu.Unlock()

			return nil
		})
	}

	// Wait for all SDK processing to complete
	if err := g.Wait(); err != nil {
		return err
	}

	// Merge per-SDK envs in deterministic (sorted-by-name) order.
	// Goroutine completion order is scheduling-dependent: merging inside the
	// goroutines reshuffles same-scope PATH entries between rebuilds, so the
	// emitted PATH almost never equals the PATH recorded in env-state.json
	// (cached_path), permanently invalidating the cache once the caller
	// eval's the output. Scope priority is untouched — only the ordering of
	// same-scope entries (previously random) is fixed.
	names := make([]string, 0, len(results))
	for name := range results {
		names = append(names, name)
	}
	sort.Strings(names)
	var additionLinks []string
	for _, name := range names {
		result := results[name]
		envsByScope[result.scope].Merge(result.envs)
		linkDir := runtimeEnvContext.GetLinkDirPathByScope(result.scope)
		for _, addition := range result.additions {
			linkPath := filepath.Join(linkDir, addition)
			// Record the resolved target directory the slow path left, so the
			// stamp can tell a retargeted link from an intact one without a
			// new state field. The resolved directory, not the raw link text:
			// retargeting an intermediate link the text points through must
			// not move the recorded target with it (#958).
			if target, err := env.ReadDirSymlink(linkPath); err == nil {
				recorded := target
				if resolved, err := env.AbsDirLinkTarget(linkPath, target); err == nil {
					recorded = resolved
				}
				additionLinks = append(additionLinks, formatAdditionLink(linkPath, recorded))
			} else {
				additionLinks = append(additionLinks, linkPath)
			}
		}
	}

	// 7. Merge envs by scope priority: Project > Session > Global
	// This ensures proper priority for both PATH (Project first) and Vars (Project overrides)
	finalEnvs := env.NewEnvs()
	scopePriority := []env.UseScope{env.Project, env.Session, env.Global}
	finalEnvs.MergeByScopePriority(envsByScope, scopePriority)

	// 8. Build final PATH with proper priority:
	// User-injected paths (e.g., virtualenv) > Project > Session > Global > Cleaned System PATH
	//
	// SplitSystemPaths separates:
	// - prefixPaths: paths appearing BEFORE first vfox path (user-injected, highest priority)
	// - cleanSystemPaths: remaining non-vfox paths (lowest priority)
	prefixPaths, cleanSystemPaths := runtimeEnvContext.SplitSystemPaths()

	// Build final path order: prefix > vfox > clean system
	// We need to prepend prefixPaths to maintain their highest priority
	newPaths := env.NewPaths(env.EmptyPaths)
	newPaths.Merge(prefixPaths)
	newPaths.Merge(finalEnvs.Paths)
	newPaths.Merge(cleanSystemPaths)
	finalEnvs.Paths = newPaths

	// 9. Export environment variables
	exportEnvs := make(env.Vars)
	for k, v := range finalEnvs.Variables {
		exportEnvs[k] = v
	}
	hasUserValues := env.TrackSDKVars(exportEnvs)

	if len(exportEnvs) == 0 && len(finalEnvs.Paths.Slice()) == 0 {
		return nil
	}

	// Add PATH with proper priority
	pathStr := finalEnvs.Paths.String()
	exportEnvs["PATH"] = &pathStr

	exportStr := s.Export(exportEnvs)

	// 10. Update state with new output
	state.SetPathPolicy(pathPolicy)
	// The slow path made the links again, so take their stamp after it. If a
	// link could not be made, its stamp is the same as before the slow path,
	// so recording it would keep later prompts on the cached output instead of
	// trying again; an empty key never matches, so the next prompt retries.
	state.SetAdditionLinks(additionLinks)
	if linkFailed {
		state.SetResolutionKey("")
	} else {
		links = linksStamp(runtimeEnvContext, chain) + additionLinksStamp(additionLinks)
		state.SetResolutionKey(resolutionKey(projectKey, installs, links, installRoot, sdkVars))
	}
	// This output changes the record of the variables, so it would not be used
	// again anyway (see sdkVarsStamp).
	cachedOutput := exportStr
	if hasUserValues {
		cachedOutput = ""
	}
	if err := state.UpdateWithMtimes(configPaths, configMtimes, cachedOutput, shellName); err != nil {
		logger.Debugf("Failed to update state: %v", err)
	}

	_, err = fmt.Fprint(stdout, exportStr)
	return err
}

// projectToolsKey describes the tools of the project scope, including those
// read from legacy version files, and the project SDK directory they are
// exported through, so that `env` can tell when either changes. Without
// project tools the key is empty, so a cd between plain directories still
// hits the cache.
func projectToolsKey(chain env.VfoxTomlChain, projectSdkDir string) string {
	projectToml, ok := chain.GetTomlByScope(env.Project)
	if !ok || projectToml == nil || len(projectToml.Tools) == 0 {
		return ""
	}
	tools := projectToml.Tools
	lines := []string{projectSdkDir}
	for _, name := range tools.SortedKeys() {
		lines = append(lines, name+" = "+tools[name].MarshalInline())
	}
	return strings.Join(lines, "\n")
}

// resolutionKey joins the parts of the key the cached output is stored under.
func resolutionKey(projectKey, installs, links, installRoot, sdkVars string) string {
	return projectKey + "\n--\n" + installs + "\n--\n" + links + "\n--\n" + installRoot + "\n--\n" + sdkVars
}

// sdkVarsStamp identifies the record of the variables vfox set in this shell.
// It is a digest because the record holds values the user gave them before.
func sdkVarsStamp() string {
	record := os.Getenv(env.SDKVarsFlag)
	if record == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(record)))
}

// installRootStamp names the install root the cached output was resolved
// against: `storage.sdkPath` when it is set, `$VFOX_HOME/cache` otherwise,
// with symlinks resolved. `vfox migrate` moves the installs to another root
// and retargets the links of the invoking project, but the links of other
// projects keep pointing at the old root, and nothing else the key describes
// changes: a moved directory keeps its modification time, and a link pointing
// at the old root still exists. With the root in the key, the next `vfox env`
// in any project drops the cached output and relinks.
func installRootStamp(ctx *env.RuntimeEnvContext) string {
	root := ctx.PathMeta.Shared.Installs
	if root == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		return resolved
	}
	// A root that does not exist yet holds nothing installed, and one that
	// cannot be resolved is still named best by its absolute path.
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

// stampNames returns the lower-cased names of all configured tools, sorted.
func stampNames(chain env.VfoxTomlChain) []string {
	tools := chain.GetAllTools()
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, strings.ToLower(name))
	}
	sort.Strings(names)
	return names
}

func scopeToolsDigest(chain env.VfoxTomlChain) string {
	h := sha256.New()
	for i := 0; i < 2; i++ {
		scope := env.Session
		if i == 1 {
			scope = env.Global
		}
		_, _ = fmt.Fprintf(h, "scope %q\n", scope.String())
		vt, ok := chain.GetTomlByScope(scope)
		if !ok || vt == nil || len(vt.Tools) == 0 {
			continue
		}
		tools := vt.Tools
		for _, name := range tools.SortedKeys() {
			tool := tools[name]
			if tool == nil {
				_, _ = fmt.Fprintf(h, "tool %q nil\n", name)
				continue
			}
			_, _ = fmt.Fprintf(h, "tool %q %q\n", name, tool.MarshalInline())
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// installsStamp describes what is installed for each configured tool: whether
// its plugin is added and the modification time of its install directory,
// which moves when a version is installed or removed. `vfox install` and
// `vfox add` change these without touching a tracked file. The plugin counts
// by presence and by the modification time and size of the Lua files that
// define it (see pluginCodeStamp), so that updating it in place changes the
// key. Its directory time is not used, since a plugin may write into its own
// directory.
func installsStamp(ctx *env.RuntimeEnvContext, chain env.VfoxTomlChain) string {
	shared := ctx.PathMeta.Shared
	var b strings.Builder
	for _, name := range stampNames(chain) {
		pluginMark := "-"
		installed := "-"
		if plugin.IsValidName(name) {
			pluginDir := plugin.DirPath(shared.Plugins, name)
			if _, err := os.Stat(pluginDir); err == nil {
				pluginMark = "+" + pluginCodeStamp(pluginDir)
			}
			// The same fallback as sdk.NewSdk.
			for _, dir := range []string{filepath.Join(shared.Installs, name), filepath.Join(shared.Installs, "cache", name)} {
				if info, err := os.Stat(dir); err == nil {
					installed = fmt.Sprint(info.ModTime().UnixNano())
					break
				}
			}
		}
		fmt.Fprintf(&b, "%s %s %s\n", name, pluginMark, installed)
	}
	return b.String()
}

// pluginCodeStamp describes the Lua files the loader of the plugin in dir can
// read, by path, modification time and size. For a plugin with main.lua that
// is every .lua file of the plugin, since its require searches the whole
// directory. Otherwise it is metadata.lua and the .lua files under hooks and
// lib, nested ones included, since the hooks are read from hooks and require
// searches hooks and then lib. So `vfox update`, a git pull or an edit in
// place is seen, also in a module that is only required, and a file of
// another kind written beside them is not. Hidden files and directories, such
// as .git, are skipped. The plugin directory may be a link, as for a plugin
// under development, and so may hooks and lib of a plugin with metadata.lua
// and any .lua file; other linked directories are not followed.
// Files are listed in lexical order, so the same tree gives the same stamp.
func pluginCodeStamp(dir string) string {
	var b strings.Builder
	addInfo := func(name string, info os.FileInfo) {
		fmt.Fprintf(&b, ";%s:%d:%d", name, info.ModTime().UnixNano(), info.Size())
	}
	addTree := func(label, root string) {
		base, err := filepath.EvalSymlinks(root)
		if err != nil {
			return
		}
		_ = filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				// An entry that cannot be read cannot be loaded either.
				return nil
			}
			name := entry.Name()
			if path != base && strings.HasPrefix(name, ".") {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if entry.IsDir() || !strings.HasSuffix(name, ".lua") {
				return nil
			}
			var info os.FileInfo
			if entry.Type()&fs.ModeSymlink != 0 {
				info, err = os.Stat(path)
			} else {
				info, err = entry.Info()
			}
			if err != nil || info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(base, path)
			if err != nil {
				return nil
			}
			addInfo(label+filepath.ToSlash(rel), info)
			return nil
		})
	}
	if info, err := os.Stat(filepath.Join(dir, "main.lua")); err == nil && !info.IsDir() {
		addTree("", dir)
		return b.String()
	}
	if info, err := os.Stat(filepath.Join(dir, "metadata.lua")); err == nil && !info.IsDir() {
		addInfo("metadata.lua", info)
	}
	addTree("hooks/", filepath.Join(dir, "hooks"))
	addTree("lib/", filepath.Join(dir, "lib"))
	return b.String()
}

// linksStamp describes the links the output can point at, in the project,
// session and global link directories: which of them exist, and where each
// one points. A cache hit does not make them again, so a removed .vfox
// directory must count as a change, and so must a link repointed outside
// `vfox use` (ln -sfn, a recreated junction): the slow path puts it back on
// the configured version, while the cached output would keep the wrong one.
func linksStamp(ctx *env.RuntimeEnvContext, chain env.VfoxTomlChain) string {
	var linked []func(name string) (string, bool)
	for _, scope := range []env.UseScope{env.Project, env.Session, env.Global} {
		linked = append(linked, linkFinder(ctx.GetLinkDirPathByScope(scope)))
	}
	var b strings.Builder
	for _, name := range stampNames(chain) {
		b.WriteString(name)
		validName := plugin.IsValidName(name)
		for _, find := range linked {
			mark := " -"
			if validName {
				if path, ok := find(name); ok {
					mark = " +"
					// Anything but a link (a directory left behind) has no
					// target and counts by presence only.
					if target, err := env.ReadDirSymlink(path); err == nil {
						mark += ">" + target
					}
				}
			}
			b.WriteString(mark)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// additionLinkSep separates the link path from its recorded target in a
// CachedAdditionLinks entry. Older state files store the path alone.
const additionLinkSep = "\x00"

func formatAdditionLink(path, target string) string {
	if target == "" {
		return path
	}
	return path + additionLinkSep + target
}

func parseAdditionLink(entry string) (path, target string) {
	path, target, _ = strings.Cut(entry, additionLinkSep)
	return path, target
}

// validAdditionLinkName reports whether name may be used as a path element
// inside a link directory: the whole name must be non-empty and pass
// sdk.CheckPathElement (so ".", ".." and names with a path separator
// fail). No separate segment check is needed: a '.'-split segment can
// never be "." or "..", because those contain the very character that
// was split on, so such a loop could never fire. Names like "a..b",
// ".a" and "a." therefore stay single elements inside the link
// directory, and a name plugin.IsValidName would refuse, such as "7zip",
// is accepted.
func validAdditionLinkName(name string) bool {
	return name != "" && sdk.CheckPathElement("addition link name", name) == nil
}

// additionExpectedTargets maps each addition link name to the directory the
// slow path makes it point at, keyed by the exact link name: the addition
// name itself, or (for an SDK added under an alias, sdkName != PLUGIN.name)
// the lower-cased SDK name and a dot in front of it, as sdk's
// additionLinkName computes it. A link name from AdditionLinkNames that is
// not exactly the computed name of an addition gets no expected target.
func additionExpectedTargets(pkg *sdk.RuntimePackage, linkNames []string, sdkName string) map[string]string {
	expected := make(map[string]string, len(linkNames))
	if pkg == nil {
		return expected
	}
	linkSet := make(map[string]bool, len(linkNames))
	for _, linkName := range linkNames {
		linkSet[linkName] = true
	}
	aliased := sdkName != "" && pkg.Runtime != nil && !strings.EqualFold(sdkName, pkg.Name)
	for _, addition := range pkg.Additions {
		if addition == nil {
			continue
		}
		linkName := addition.Name
		if aliased {
			linkName = strings.ToLower(sdkName) + "." + addition.Name
		}
		if linkSet[linkName] {
			expected[linkName] = addition.Path
		}
	}
	return expected
}

// additionLinkIntact reports whether path is still the directory link the
// slow path recorded. A plain directory satisfies Lstat, so presence alone
// is not enough; when a target was recorded, it must still match. The link
// text is resolved against the link directory and evaluated to a real
// directory (env.AbsDirLinkTarget), as createDirSymlinks does, so a dangling
// link or a file target does not count as intact. The wanted target is an
// expected runtime path and keeps its own base (env.AbsDirTargetFromCwd),
// as in createDirSymlinks: a relative runtime path from a relative
// storage.sdkPath is resolved against the process cwd, not against the link
// directory. Both sides use EvalDirLinks for existing paths (never Clean-only
// Abs), so macOS /var vs /private/var and a parent-directory symlink do not
// make a correct link look broken (#958). A recorded stamp target is already
// resolved and is compared directly instead (additionLinkMatchesRecorded).
func additionLinkIntact(path, wantTarget string) bool {
	if !env.IsDirSymlink(path) {
		return false
	}
	got, err := env.ReadDirSymlink(path)
	if err != nil {
		return false
	}
	gotAbs, err := env.AbsDirLinkTarget(path, got)
	if err != nil {
		return false
	}
	if wantTarget == "" {
		return true
	}
	wantAbs, err := env.AbsDirTargetFromCwd(wantTarget)
	return err == nil && gotAbs == wantAbs
}

// additionLinkMatchesRecorded reports whether path is still the directory
// link the stamp recorded. Unlike additionLinkIntact's wantTarget, a
// recorded target is already the resolved absolute directory the slow path
// left, so it is compared directly with the current link text resolved by
// env.AbsDirLinkTarget, never resolved again: re-resolving it would follow
// a component replaced by a link to another directory and move the
// recorded target with the link, keeping a stale stamp intact.
func additionLinkMatchesRecorded(path, recorded string) bool {
	if !env.IsDirSymlink(path) {
		return false
	}
	got, err := env.ReadDirSymlink(path)
	if err != nil {
		return false
	}
	gotAbs, err := env.AbsDirLinkTarget(path, got)
	if err != nil {
		return false
	}
	if recorded == "" {
		return true
	}
	return gotAbs == recorded
}

// additionLinksStamp describes which of the addition links the last slow path
// made are still intact (see ConfigState.CachedAdditionLinks). linksStamp
// knows the configured tools only, and the names of the additions come from
// the installed versions, so a removed, replaced or retargeted addition link
// would otherwise keep the cached output. The heading is there even without
// additions, so that a key stored by a vfox that did not record them differs
// and is replaced once.
func additionLinksStamp(links []string) string {
	var b strings.Builder
	b.WriteString("additions:\n")
	for _, entry := range links {
		link, wantTarget := parseAdditionLink(entry)
		mark := "-"
		if additionLinkMatchesRecorded(link, wantTarget) {
			mark = "+"
		}
		fmt.Fprintf(&b, "%s %s\n", link, mark)
	}
	return b.String()
}

// linkFinder lists dir once and returns the path of the link it holds for a
// tool, whatever the case of its name: the link of a runtime is named after
// PLUGIN.name, while stampNames lower-cases the tool names.
func linkFinder(dir string) func(name string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		// A directory that cannot be listed may still be searchable (execute
		// without read permission), so look the name up as given.
		return func(name string) (string, bool) {
			path := filepath.Join(dir, name)
			_, err := os.Lstat(path)
			return path, err == nil
		}
	}
	return func(name string) (string, bool) {
		i := slices.IndexFunc(entries, func(entry os.DirEntry) bool {
			return strings.EqualFold(entry.Name(), name)
		})
		if i < 0 {
			return "", false
		}
		return filepath.Join(dir, entries[i].Name()), true
	}
}
