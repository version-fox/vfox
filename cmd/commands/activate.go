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
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"text/template"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shell"
	"golang.org/x/sync/errgroup"
)

var Activate = &cli.Command{
	Name:      "activate",
	ArgsUsage: "<shell> [<config-dir>]",
	Hidden:    true,
	Action:    activateCmd,
	Category:  CategorySDK,
}

func activateCmd(ctx context.Context, cmd *cli.Command) error {
	name := cmd.Args().First()
	if name == "" {
		return cli.Exit("shell name is required", 1)
	}
	if env.IsInheritedHookSession() {
		_ = os.Unsetenv(pathmeta.HookCurTmpPath)
		// The baseline belongs to the shell that recorded it, not to its children.
		_ = os.Unsetenv(env.OrigPathFlag)
	}
	// Read before HookFlag names the shell that is being activated.
	sharesParentSession := env.SharesParentSession()
	// The shell evaluates everything on stdout, so it gets the script only, which
	// goes to cmd.Writer: what plugins print as they load and run goes to stderr.
	restore := redirectStdoutToStderr()
	defer restore()
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	runtimeEnvContext := manager.RuntimeEnvContext

	// Remember the PATH this shell had before vfox touched it, once per shell
	// session. Later runs use it to tell what the environment brought along
	// from what was added after activation. It is recorded before PATH is
	// split below, so that split can already use it.
	var baseline *env.Paths
	if os.Getenv(env.OrigPathFlag) == "" {
		baseline = runtimeEnvContext.BaselinePath()
		_ = os.Setenv(env.OrigPathFlag, strings.Join(baseline.Slice(), string(os.PathListSeparator)))
	}

	// 1. Load Project and Global configs with scope information, and the legacy
	// version files of the project
	chain, err := loadToolChain(manager, env.Global, env.Project)
	if err != nil {
		return err
	}

	// 2. Process each SDK: check if link is needed, create symlinks if necessary
	// Collect envs by scope to ensure proper PATH priority: Project > Session > Global > System
	// Each tool once: two goroutines on one SDK would race on its plugin and links.
	toolNames := chain.ToolNames()
	envsByScope := map[env.UseScope]*env.Envs{
		env.Project: env.NewEnvs(),
		env.Session: env.NewEnvs(),
		env.Global:  env.NewEnvs(),
	}
	var mu sync.Mutex

	// Process SDKs concurrently using errgroup
	g, _ := errgroup.WithContext(ctx)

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

			// Create symlinks if needed (internal logic checks if symlink already exists)
			if err := sdkObj.CreateSymlinksForScope(sdkVersion, actualScope); err != nil {
				logger.Debugf("Failed to create symlinks for %s@%s (scope: %s): %v",
					sdkName, sdkVersion, actualScope.String(), err)
				return nil // Continue processing other SDKs
			}

			// Get environment variables pointing to symlinks
			sdkEnvs, err := sdkObj.EnvKeysForScope(sdkVersion, actualScope, sdk.ToolOptions(toolConfig.Attr))
			if err != nil {
				logger.Debugf("Failed to get env keys for %s@%s: %v", sdkName, sdkVersion, err)
				return nil // Continue processing other SDKs
			}

			// Collect envs by scope to ensure proper PATH priority (thread-safe)
			mu.Lock()
			envsByScope[actualScope].Merge(sdkEnvs)
			mu.Unlock()

			return nil
		})
	}

	// Wait for all SDK processing to complete
	if err := g.Wait(); err != nil {
		return err
	}

	// 3. Merge envs by scope priority: Project > Session > Global
	// This ensures proper priority for both PATH (Project first) and Vars (Project overrides)
	finalEnvs := env.NewEnvs()
	scopePriority := []env.UseScope{env.Project, env.Session, env.Global}
	finalEnvs.MergeByScopePriority(envsByScope, scopePriority)

	// 3. Build final PATH with proper priority:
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

	// 4. Export environment variables
	// Note: This step must be the first.
	// the Paths will handle the path format of GitBash which is different from other shells.
	// So we need to set the env.HookFlag first to let the Paths know
	// which shell we are using.
	_ = os.Setenv(env.HookFlag, name)

	exportEnvs := make(env.Vars)
	for k, v := range finalEnvs.Variables {
		exportEnvs[k] = v
	}
	env.TrackSDKVars(exportEnvs)

	// Add PATH with proper priority
	pathStr := finalEnvs.Paths.String()
	exportEnvs["PATH"] = &pathStr

	// Export the baseline in the format the shell uses for PATH (Git Bash
	// wants POSIX-style paths), now that the shell is known.
	if baseline != nil {
		origStr := baseline.String()
		exportEnvs[env.OrigPathFlag] = &origStr
	}

	// Export __VFOX_CURTMFPATH so that vfox env can use the same session directory
	// This ensures state cache works across multiple vfox env calls in the same session
	curTmpPath := runtimeEnvContext.PathMeta.Working.SessionSdkDir
	exportEnvs[pathmeta.HookCurTmpPath] = &curTmpPath

	logger.Debugf("Export envs: %+v", exportEnvs)

	// Only Windows separates directories with a backslash; elsewhere it is part of a name.
	vfoxPath := filepath.ToSlash(activationExecutable(runtimeEnvContext.PathMeta.Executable))

	script, err := renderActivateScript(name, vfoxPath, cmd.Args().Tail(), exportEnvs, env.IsMultiplexerEnvironment(), sharesParentSession)
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(cmd.Writer, script)
	return err
}

// activationExecutable keeps a package manager's stable link in shell hooks.
// On Linux os.Executable resolves that link into a versioned directory that
// an upgrade can remove. Never switch to another installation on PATH or
// store a relative path that changes meaning when the shell changes directory.
func activationExecutable(self string) string {
	// MSIX paths are Windows text. Check them on every GOOS so a test can cover
	// the rule without a Windows runner. A non-Windows path never matches.
	if alias := windowsActivationExecutable(self); alias != self {
		return alias
	}
	if runtime.GOOS != "linux" {
		return self
	}
	current, err := os.Stat(self)
	if err != nil {
		return self
	}
	sameExecutable := func(path string) bool {
		if !filepath.IsAbs(path) || path == self {
			return false
		}
		candidate, err := os.Stat(path)
		return err == nil && os.SameFile(current, candidate)
	}
	// A saved vfox.nu calls its original link by absolute path, even if
	// another vfox now comes first on PATH.
	if path := os.Args[0]; sameExecutable(path) {
		return path
	}
	if path, err := exec.LookPath("vfox"); err == nil && sameExecutable(path) {
		return path
	}
	return self
}

// windowsActivationExecutable replaces a versioned MSIX package path with the
// stable WindowsApps alias. An upgrade removes the package directory, so a hook
// or a saved vfox.nu that names it stops working. The alias is not the same
// file, so os.SameFile cannot find it the way it finds a Homebrew link.
func windowsActivationExecutable(self string) string {
	if !isVersionedMsixExecutable(self) {
		return self
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		return self
	}
	alias := filepath.Join(local, "Microsoft", "WindowsApps", "vfox.exe")
	if _, err := os.Stat(alias); err != nil {
		return self
	}
	return alias
}

// isVersionedMsixExecutable reports a vfox.exe under Program Files\WindowsApps
// whose folder name starts with VersionFox.vfox_. That folder name includes the
// package version, which changes on upgrade. The check uses the path text, not
// filepath, so a Windows path is recognized on any GOOS.
func isVersionedMsixExecutable(self string) bool {
	parts := strings.FieldsFunc(self, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) < 4 {
		return false
	}
	file := parts[len(parts)-1]
	pkg := parts[len(parts)-2]
	apps := parts[len(parts)-3]
	program := parts[len(parts)-4]
	if !strings.EqualFold(file, "vfox.exe") || !strings.EqualFold(apps, "WindowsApps") || !strings.EqualFold(program, "Program Files") {
		return false
	}
	return strings.HasPrefix(strings.ToLower(pkg), "versionfox.vfox_")
}

func renderActivateScript(name, selfPath string, args []string, exportEnvs env.Vars, enablePidCheck, sharesParentSession bool) (string, error) {
	s := shell.NewShell(name)
	if s == nil {
		return "", fmt.Errorf("unknown target shell %s", name)
	}

	if env.IsIDEEnvironmentResolution() {
		exportOnly := make(env.Vars, len(exportEnvs))
		for k, v := range exportEnvs {
			switch k {
			case env.PidFlag, env.HookFlag, env.InitializedFlag, env.OrigPathFlag, pathmeta.HookCurTmpPath:
				continue
			default:
				exportOnly[k] = v
			}
		}
		// Explicitly unset hook session vars so they cannot be inherited by the
		// IDE process. When VSCode (or other IDEs) resolves the shell
		// environment, it spawns a login shell that inherits its own
		// process.env. If the IDE itself was launched from a terminal where
		// vfox was already activated, those vars leak through the captured
		// environment into every integrated terminal, causing them to reuse
		// the parent shell's session directory and cached state and breaking
		// per-project version activation. __VFOX_INITIALIZED is the PowerShell
		// hook's own mark for the session it was set in.
		exportOnly[env.HookFlag] = nil
		exportOnly[env.PidFlag] = nil
		exportOnly[env.InitializedFlag] = nil
		// A baseline leaking into the integrated terminals would make them
		// reuse a stale PATH instead of recording their own.
		exportOnly[env.OrigPathFlag] = nil
		exportOnly[pathmeta.HookCurTmpPath] = nil
		// An IDE started under `vfox exec` gets this PATH instead, which follows
		// the version files and not what exec selected.
		exportOnly[env.ExecVersionsFlag] = nil
		return s.Export(exportOnly), nil
	}

	exportStr := s.Export(exportEnvs)
	str, err := s.Activate(
		shell.ActivateConfig{
			SelfPath:       selfPath,
			Args:           args,
			EnablePidCheck: enablePidCheck,
		},
	)
	if err != nil {
		return "", err
	}
	hookTemplate, err := template.New("hook").Parse(str)
	if err != nil {
		return "", err
	}
	tmpCtx := struct {
		SelfPath            string
		EnvContent          string
		EnablePidCheck      bool
		SharesParentSession bool
	}{
		SelfPath:            selfPath,
		EnvContent:          exportStr,
		EnablePidCheck:      enablePidCheck,
		SharesParentSession: sharesParentSession,
	}
	var buf bytes.Buffer
	if err := hookTemplate.Execute(&buf, tmpCtx); err != nil {
		return "", err
	}
	return buf.String(), nil
}
