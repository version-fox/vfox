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
	"strings"
	"text/template"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/pathmeta"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shell"
)

var Activate = &cli.Command{
	Name:     "activate",
	Hidden:   true,
	Action:   activateCmd,
	Category: CategorySDK,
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

	// 2. Make the links of the selected versions and collect what they export,
	// as `vfox env` does
	inputs := readEnvInputs(runtimeEnvContext, chain)
	resolved, err := resolveShellEnv(manager, chain)
	if err != nil {
		return err
	}

	// 3. Export environment variables
	// Note: This step must be the first.
	// the Paths will handle the path format of GitBash which is different from other shells.
	// So we need to set the env.HookFlag first to let the Paths know
	// which shell we are using.
	_ = os.Setenv(env.HookFlag, name)

	exportEnvs := resolved.exports(runtimeEnvContext)
	if !env.IsIDEEnvironmentResolution() {
		storeFirstPrompt(runtimeEnvContext, chain, inputs, resolved, name)
	}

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

	vfoxPath := runtimeEnvContext.PathMeta.Executable
	vfoxPath = strings.ReplaceAll(vfoxPath, "\\", "/")

	script, err := renderActivateScript(name, vfoxPath, cmd.Args().Tail(), exportEnvs, env.IsMultiplexerEnvironment())
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(cmd.Writer, script)
	return err
}

// storeFirstPrompt caches what the first `vfox env` of the shell would print.
// The shell runs it right after it evaluated the activation script, so without
// this every plugin is loaded and asked for its environment a second time
// before the first prompt shows. `vfox env` checks the stored output like its
// own: it is not used once the PATH, a version file, a link or anything else
// envInputs holds has changed since.
func storeFirstPrompt(ctx *env.RuntimeEnvContext, chain env.VfoxTomlChain, inputs envInputs, resolved *shellEnv, shellName string) {
	s := shell.NewShell(shellName)
	if s == nil || resolved.linkFailed || resolved.hookFailed {
		return // the first prompt tries again
	}
	// From here on this process has the PATH that the shell is going to have.
	_ = os.Setenv(env.PathVarName, strings.Join(resolved.path(ctx).Slice(), string(os.PathListSeparator)))
	// A new state, not the one of a shell that activates vfox again: that one can
	// hold the time of a session version file, which activation does not read.
	state := env.NewConfigState(envStateFile(ctx))
	storeEnvOutput(ctx, chain, inputs, resolved, state, s.Export(resolved.exports(ctx)), shellName)
}

func renderActivateScript(name, selfPath string, args []string, exportEnvs env.Vars, enablePidCheck bool) (string, error) {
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
		// per-project version activation. __VFOX_INITIALIZED has the same
		// problem for PowerShell: if it leaks through, integrated terminals
		// skip prompt-hook registration entirely.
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
		SelfPath       string
		EnvContent     string
		EnablePidCheck bool
	}{
		SelfPath:       selfPath,
		EnvContent:     exportStr,
		EnablePidCheck: enablePidCheck,
	}
	var buf bytes.Buffer
	if err := hookTemplate.Execute(&buf, tmpCtx); err != nil {
		return "", err
	}
	return buf.String(), nil
}
