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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/util"
)

type execSDKSpec struct {
	Name    string
	Version sdk.Version
	Scope   env.UseScope
}

type execOptions struct {
	ShowHelp bool
	Debug    bool
	DebugSet bool
}

const (
	execCommandName  = "exec"
	execCommandAlias = "x"
)

var Exec = &cli.Command{
	Name:            execCommandName,
	Aliases:         []string{execCommandAlias},
	Usage:           "Execute a command in vfox managed environment",
	ArgsUsage:       "<sdk>[@<version>]... -- <command> [args...] | <sdk>[@<version>] <command> [args...] | -- <command> [args...]",
	Description:     "The first '--' always separates SDK specs from the command. If <command> itself takes '--', pass '--' before <command>, for example: vfox exec nodejs@24.14.0 -- npm run build -- --watch",
	SkipFlagParsing: true,
	ShellComplete:   completeExec,
	Action:          execCmd,
}

func execRawArgs(cmd *cli.Command) []string {
	root := cmd.Root()
	raw := os.Args
	if root != nil && root.Metadata != nil {
		if metaArgs, ok := root.Metadata["rawArgs"].([]string); ok && len(metaArgs) > 0 {
			raw = metaArgs
		}
	}
	return raw
}

func hasExecSDKSpecBeforeCompletion(raw []string) bool {
	const completionFlag = "--generate-shell-completion"
	end := len(raw)
	if end > 0 && raw[end-1] == completionFlag {
		end--
	}
	cmdIdx := -1
	for i := 1; i < end; i++ {
		if strings.HasPrefix(raw[i], "-") {
			continue
		}
		if raw[i] == execCommandName || raw[i] == execCommandAlias {
			cmdIdx = i + 1
		}
		break
	}
	if cmdIdx < 0 || cmdIdx >= end {
		return false
	}
	for _, tok := range raw[cmdIdx:end] {
		if tok == "--" || !strings.HasPrefix(tok, "-") {
			return true
		}
	}
	return false
}

func completeExec(ctx context.Context, cmd *cli.Command) {
	if hasExecSDKSpecBeforeCompletion(execRawArgs(cmd)) {
		return
	}
	completeSdkArg(sdkArg{name: true, versions: true, installedOnly: true})(ctx, cmd)
}

func execCmd(ctx context.Context, cmd *cli.Command) error {
	if hasTrailingCompletionFlag(cmd) {
		return nil
	}
	sdkSpecs, command, cmdArgs, opts, hasSeparator, err := parseExecArgs(cmd.Args().Slice())
	if opts.DebugSet {
		if opts.Debug {
			logger.SetLevel(logger.DebugLevel)
		} else {
			logger.SetLevel(logger.InfoLevel)
		}
	}
	if err != nil {
		return err
	}
	if opts.ShowHelp {
		return showExecHelp(cmd)
	}
	err = executeInVfoxEnvWithSeparator(sdkSpecs, command, cmdArgs, hasSeparator)
	return err
}

func hasTrailingCompletionFlag(cmd *cli.Command) bool {
	root := cmd.Root()
	if root == nil || !root.EnableShellCompletion {
		return false
	}
	raw := execRawArgs(cmd)
	const completionFlag = "--generate-shell-completion"
	return len(raw) > 0 && raw[len(raw)-1] == completionFlag
}

func showExecHelp(cmd *cli.Command) error {
	tmpl := cmd.CustomHelpTemplate
	if tmpl == "" {
		tmpl = cli.CommandHelpTemplate
	}
	cli.HelpPrinter(cmd.Root().Writer, tmpl, cmd)
	return nil
}

func parseExecDebugFlag(arg string) (bool, bool) {
	switch arg {
	case "--debug", "-debug":
		return true, true
	}
	var raw string
	switch {
	case strings.HasPrefix(arg, "--debug="):
		raw = strings.TrimPrefix(arg, "--debug=")
	case strings.HasPrefix(arg, "-debug="):
		raw = strings.TrimPrefix(arg, "-debug=")
	default:
		return false, false
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return false, false
	}
	return parsed, true
}

func parseExecLeadingArgs(args []string) ([]string, execOptions, error) {
	var opts execOptions
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
			return args[i:], opts, nil
		}
		switch arg {
		case "--help", "-help", "-h":
			opts.ShowHelp = true
		case "-v", "-V", "--version":
			return nil, opts, fmt.Errorf("unexpected flag %q before SDK (use 'vfox --version' to print the vfox version)\n%s", arg, execUsageLine())
		default:
			if debug, ok := parseExecDebugFlag(arg); ok {
				opts.Debug = debug
				opts.DebugSet = true
				continue
			}
			return nil, opts, fmt.Errorf("unexpected flag %q before SDK\n%s", arg, execUsageLine())
		}
	}
	return nil, opts, nil
}

func parseExecArgs(raw []string) ([]execSDKSpec, string, []string, execOptions, bool, error) {
	args, opts, err := parseExecLeadingArgs(raw)
	if err != nil || opts.ShowHelp {
		return nil, "", nil, opts, false, err
	}

	sepIdx := slices.Index(args, "--")
	hasSeparator := sepIdx >= 0
	if hasSeparator {
		filtered := make([]string, 0, len(args))
		for _, tok := range args[:sepIdx] {
			if debug, ok := parseExecDebugFlag(tok); ok {
				opts.Debug = debug
				opts.DebugSet = true
				continue
			}
			filtered = append(filtered, tok)
		}
		filtered = append(filtered, args[sepIdx:]...)
		args = filtered
	} else if len(args) > 1 {
		restIdx := 1
		for restIdx < len(args) {
			if debug, ok := parseExecDebugFlag(args[restIdx]); ok {
				opts.Debug = debug
				opts.DebugSet = true
				restIdx++
				continue
			}
			break
		}
		filtered := make([]string, 0, len(args)-(restIdx-1))
		filtered = append(filtered, args[0])
		filtered = append(filtered, args[restIdx:]...)
		args = filtered
	}

	sdkSpecs, command, cmdArgs, err := parseExecInvocation(args)
	return sdkSpecs, command, cmdArgs, opts, hasSeparator, err
}

func parseExecInvocation(args []string) ([]execSDKSpec, string, []string, error) {
	if len(args) < 2 {
		return nil, "", nil, execUsageError()
	}

	if separatorIndex := slices.Index(args, "--"); separatorIndex >= 0 {
		sdkArgs := args[:separatorIndex]
		commandArgs := args[separatorIndex+1:]
		if len(commandArgs) == 0 {
			return nil, "", nil, execUsageError()
		}
		if len(sdkArgs) == 0 {
			// No SDK is named, so the command runs with the versions the
			// version files configure, as `vfox env` reads them.
			return nil, commandArgs[0], commandArgs[1:], nil
		}

		sdkSpecs := make([]execSDKSpec, 0, len(sdkArgs))
		for _, sdkArg := range sdkArgs {
			spec, err := parseExecSDKSpec(sdkArg)
			if err != nil {
				return nil, "", nil, err
			}
			sdkSpecs = append(sdkSpecs, spec)
		}
		return sdkSpecs, commandArgs[0], commandArgs[1:], nil
	}

	if len(args) > 2 && looksLikeExecSDKSpec(args[1]) {
		return nil, "", nil, fmt.Errorf("multiple SDKs require '--' before the command\n%s", execUsageLine())
	}

	spec, err := parseExecSDKSpec(args[0])
	if err != nil {
		return nil, "", nil, err
	}
	if args[1] != "-" && strings.HasPrefix(args[1], "-") {
		return nil, "", nil, fmt.Errorf("unexpected flag %q instead of command\n%s", args[1], execUsageLine())
	}
	return []execSDKSpec{spec}, args[1], args[2:], nil
}

func looksLikeExecSDKSpec(arg string) bool {
	if strings.HasPrefix(arg, "-") || strings.ContainsAny(arg, "/\\") {
		return false
	}
	name, _, hasAt := strings.Cut(arg, "@")
	return hasAt && strings.TrimSpace(name) != ""
}

func parseExecSDKSpec(arg string) (execSDKSpec, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return execSDKSpec{}, execUsageError()
	}
	if strings.HasPrefix(arg, "-") {
		return execSDKSpec{}, fmt.Errorf("unexpected flag %q in SDK spec\n%s", arg, execUsageLine())
	}

	parts := strings.SplitN(arg, "@", 2)
	spec := execSDKSpec{Name: parts[0]}
	if spec.Name == "" {
		return execSDKSpec{}, fmt.Errorf("invalid SDK spec %q", arg)
	}
	if len(parts) == 2 {
		// As typed: see Manager.ResolveVersionName for what happens to a leading 'v'.
		spec.Version = sdk.Version(parts[1])
	}
	return spec, nil
}

func execUsageLine() string {
	return "usage: vfox exec <sdk>[@<version>]... -- <command> [args...]\n" +
		"       vfox exec <sdk>[@<version>] <command> [args...]\n" +
		"       vfox exec -- <command> [args...]\n" +
		"The first '--' always separates SDK specs from the command. If <command> itself takes '--', pass '--' before <command> (for example: vfox exec nodejs@24.14.0 -- npm run build -- --watch).\n" +
		"Example: vfox exec nodejs@24.14.0 golang@1.25.6 -- npm install -g pnpm"
}

func execUsageError() error {
	return fmt.Errorf("%s", execUsageLine())
}

// redirectStdoutToStderr routes setup, auto-install, plugin and debug output to
// stderr until the returned function restores the caller's stdout. exec restores
// it before running the target command; include-path, lib-path, latest, env, activate
// and the commands with --json write their result to the stdout they kept.
func redirectStdoutToStderr() func() {
	origStdout := os.Stdout
	os.Stdout = os.Stderr
	pterm.SetDefaultOutput(os.Stderr)
	restorePlugin := plugin.RedirectStdIO(func() io.Writer { return os.Stderr })
	return func() {
		restorePlugin()
		os.Stdout = origStdout
		pterm.SetDefaultOutput(origStdout)
	}
}

type execCommandNotFoundError struct {
	command string
	err     error
}

func (e *execCommandNotFoundError) Error() string {
	return fmt.Sprintf("command not found: %s: %v", e.command, e.err)
}

func (e *execCommandNotFoundError) Unwrap() error {
	return e.err
}

func resolveExecCommandEnv(manager *internal.Manager, sdkSpecs []execSDKSpec, hasSeparator bool) (map[string]string, error) {
	restore := redirectStdoutToStderr()
	defer restore()

	fromConfig := len(sdkSpecs) == 0
	if fromConfig {
		configured, err := configuredExecSDKSpecs(manager)
		if err != nil {
			return nil, err
		}
		sdkSpecs = configured
	}

	sdkEnvs := make([]*env.Envs, 0, len(sdkSpecs))
	selected := make(map[string]env.ExecSelection, len(sdkSpecs))
	for i, sdkSpec := range sdkSpecs {
		specEnvs, version, err := resolveExecSDKEnv(manager, sdkSpec)
		if err != nil {
			if !fromConfig && hasSeparator && len(sdkSpecs) > 1 && i > 0 && sdkSpec.Version == "" {
				return nil, fmt.Errorf("%w\nnote: arguments before the first '--' are read as SDK names, so %q was treated as an SDK", err, sdkSpec.Name)
			}
			return nil, err
		}
		sdkEnvs = append(sdkEnvs, specEnvs)
		// The first spec of an SDK is the one whose paths come first.
		name := strings.ToLower(sdkSpec.Name)
		selection, again := selected[name]
		if !again {
			selection.Version = string(version)
		}
		selection.Paths = append(selection.Paths, filepath.SplitList(buildExecPath(specEnvs.Paths))...)
		selected[name] = selection
	}

	// An outer exec's selection stays for the SDKs this one does not name, and
	// so do their directories on PATH, which splitting the system PATH takes out
	// along with the rest of vfox's.
	outer := env.ExecSelections()
	dependencyEnvs := selectExecDependencies(manager, sdkSpecs, selected, outer)
	var mergedEnvs *env.Envs
	if fromConfig {
		mergedEnvs = mergeConfiguredExecEnvs(sdkSpecs, sdkEnvs)
		if len(dependencyEnvs) > 0 {
			mergedEnvs = mergeExecEnvsByPriority([]*env.Envs{mergedEnvs, mergeExecEnvsByPriority(dependencyEnvs)})
		}
	} else {
		sdkEnvs = append(sdkEnvs, dependencyEnvs...)
		mergedEnvs = mergeExecEnvsByPriority(sdkEnvs)
	}
	maps.DeleteFunc(outer, func(name string, _ env.ExecSelection) bool {
		_, named := selected[name]
		return named
	})
	mergedEnvs.Paths.Merge(env.SelectedPaths(os.Getenv("PATH"), outer))
	applyExecSystemPaths(manager.RuntimeEnvContext, mergedEnvs)

	envMap := make(map[string]string, len(mergedEnvs.Variables)+1)
	for key, value := range mergedEnvs.Variables {
		if value != nil {
			envMap[key] = *value
		}
	}
	envMap["PATH"] = buildExecPath(mergedEnvs.Paths)
	maps.Copy(outer, selected)
	envMap[env.ExecVersionsFlag] = env.EncodeExecSelections(outer)
	return envMap, nil
}

// configuredExecSDKSpecs names every tool the version files configure, in the
// order `vfox env` reads them, so `vfox exec -- cmd` runs the way an activated
// shell would. Each name keeps an empty version, so resolveExecSDKVersion picks
// the configured one the way `vfox exec <sdk>` does.
func configuredExecSDKSpecs(manager *internal.Manager) ([]execSDKSpec, error) {
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	names := chain.ToolNames()
	// A blank version configures nothing, and GetRequestedTool is the reader that
	// skips it, also for a table with attributes and no version: `vfox env`,
	// `install --all` and `vfox exec <sdk>` leave such an entry out, so one blank
	// entry does not fail the run of every other tool.
	configured := make([]string, 0, len(names))
	for _, name := range names {
		if _, ok := chain.GetRequestedTool(name); ok {
			configured = append(configured, name)
		}
	}
	if len(configured) == 0 {
		return nil, fmt.Errorf("no SDK is configured. Please use 'vfox use' to set a version first")
	}
	// Ordered as `vfox env` merges: Project, then Session, then Global, and the
	// tools of one scope in name order, which is how ToolNames lists them.
	byScope := map[env.UseScope][]string{}
	for _, name := range configured {
		scope := execMergeScope(manager, chain, name)
		byScope[scope] = append(byScope[scope], name)
	}
	specs := make([]execSDKSpec, 0, len(names))
	for _, scope := range []env.UseScope{env.Project, env.Session, env.Global} {
		for _, name := range byScope[scope] {
			specs = append(specs, execSDKSpec{Name: name, Scope: scope})
		}
	}
	return specs, nil
}

// execMergeScope is the scope `vfox env` merges the tool in: the scope of the
// configuration that supplies the version it puts on PATH, which is the highest
// one that selects an installed version or `system`, and otherwise the highest
// one that configures the tool. A Project tool marked `unlink` counts as
// Session, because env links it at that scope instead.
func execMergeScope(manager *internal.Manager, chain env.VfoxTomlChain, name string) env.UseScope {
	configs := chain.GetToolConfigsByPriority(name)
	if len(configs) == 0 {
		return env.Global
	}
	chosen := configs[0]
	if source, err := manager.LookupSdk(name); err == nil && source != nil {
		for _, config := range configs {
			version := sdk.Version(config.Config.Version)
			if version == sdk.SystemVersion || source.CheckRuntimeExist(version) {
				chosen = config
				break
			}
		}
	}
	if chosen.Scope == env.Project && sdk.IsUseUnLink(chosen.Config.Attr) {
		return env.Session
	}
	return chosen.Scope
}

// mergeConfiguredExecEnvs merges the configured SDKs the way `vfox env` does, so
// the unnamed form puts the same tool first on PATH and gives the same value to
// a variable two SDKs set. The tools of one scope merge in name order: the
// earlier one comes first on PATH and a later one overrides its variables. The
// scopes then merge Project over Session over Global, so a Project tool comes
// before a Global one on PATH and a Project variable wins.
func mergeConfiguredExecEnvs(specs []execSDKSpec, sdkEnvs []*env.Envs) *env.Envs {
	byScope := map[env.UseScope]*env.Envs{}
	for i, spec := range specs {
		envs := byScope[spec.Scope]
		if envs == nil {
			envs = env.NewEnvs()
			byScope[spec.Scope] = envs
		}
		envs.Merge(sdkEnvs[i])
	}
	merged := env.NewEnvs()
	merged.MergeByScopePriority(byScope, []env.UseScope{env.Project, env.Session, env.Global})
	return merged
}

// selectExecDependencies returns the environments of the SDKs that the plugins of
// the named ones declare in PLUGIN.depends, then of those that theirs do, and adds
// them to selected. One that is named, or that an outer exec selected, stays as it
// is. One without a version in effect gets a line on stderr, and the command runs.
func selectExecDependencies(manager *internal.Manager, sdkSpecs []execSDKSpec, selected, outer map[string]env.ExecSelection) []*env.Envs {
	var dependencyEnvs []*env.Envs
	seen := make(map[string]bool)
	queue := make([]string, 0, len(sdkSpecs))
	for _, sdkSpec := range sdkSpecs {
		seen[strings.ToLower(sdkSpec.Name)] = true
		queue = append(queue, sdkSpec.Name)
	}
	for name := range outer {
		seen[name] = true
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		source, err := manager.LookupSdk(name)
		if err != nil {
			continue // only an SDK that was found is in the queue
		}
		for _, dependency := range source.Metadata().PluginMetadata.Depends {
			if seen[dependency] {
				continue
			}
			seen[dependency] = true
			version, options := dependencyInEffect(manager, dependency)
			if version == sdk.SystemVersion {
				continue
			}
			if version == "" {
				fmt.Fprintf(os.Stderr, "SDK %s needs %s at run time, but no installed version of %s is in effect here (vfox use %s@<version>)\n",
					name, dependency, dependency, dependency)
				continue
			}
			specEnvs, err := dependencyEnv(manager, dependency, version, options)
			if err != nil {
				fmt.Fprintf(os.Stderr, "SDK %s needs %s at run time, which is left out: %v\n", name, dependency, err)
				continue
			}
			dependencyEnvs = append(dependencyEnvs, specEnvs)
			selected[dependency] = env.ExecSelection{
				Version: string(version),
				Paths:   filepath.SplitList(buildExecPath(specEnvs.Paths)),
			}
			queue = append(queue, dependency)
		}
	}
	return dependencyEnvs
}

func executeInVfoxEnvWithSeparator(sdkSpecs []execSDKSpec, command string, cmdArgs []string, hasSeparator bool) error {
	manager, err := internal.NewSdkManager()
	if err != nil {
		return fmt.Errorf("failed to create sdk manager: %w", err)
	}
	closed := false
	closeManager := func() {
		if !closed {
			closed = true
			manager.Close()
		}
	}
	defer closeManager()

	envMap, err := resolveExecCommandEnv(manager, sdkSpecs, hasSeparator)
	if err != nil {
		return err
	}

	// On Unix the command replaces this process, so the manager is closed
	// before it starts rather than by the deferred Close, which would not run.
	err = executeCommand(command, cmdArgs, envMap, closeManager)
	var notFoundErr *execCommandNotFoundError
	if err != nil && len(sdkSpecs) > 0 && errors.As(err, &notFoundErr) {
		if hasSeparator && len(sdkSpecs) > 1 && sdkSpecs[len(sdkSpecs)-1].Version == "" && strings.HasPrefix(command, "-") {
			return fmt.Errorf("%w\nnote: arguments before the first '--' are read as SDK names, so %q was treated as an SDK instead of the command", err, sdkSpecs[len(sdkSpecs)-1].Name)
		}
		if !hasSeparator && len(cmdArgs) > 0 && !strings.HasPrefix(cmdArgs[0], "-") && isBareSDKName(command) {
			if _, lookupErr := manager.LookupSdk(command); lookupErr == nil {
				return fmt.Errorf("%w\nnote: without '--', %q is parsed as a single SDK and %q as the command; pass '--' before the command to use multiple SDKs", err, sdkSpecs[0].Name, command)
			}
		}
	}
	return err
}

func isBareSDKName(command string) bool {
	return command != "" && command != "." && command != ".." && !strings.ContainsAny(command, `/\`)
}

// buildExecPath builds the PATH passed to the process that exec launches.
// Paths.String() is shell-facing and uses a POSIX ":" separator in bash/zsh
// sessions on Windows, which a native child process cannot split (it uses ";").
// Join with the platform separator so exec can locate SDK tools in every shell.
func buildExecPath(paths *env.Paths) string {
	return strings.Join(paths.Slice(), string(os.PathListSeparator))
}

// dependencyEnv returns the environment of version, which is the one in effect of
// the SDK called name (see dependencyInEffect).
func dependencyEnv(manager *internal.Manager, name string, version sdk.Version, options map[string]string) (*env.Envs, error) {
	source, err := manager.LookupSdk(name)
	if err != nil {
		return nil, fmt.Errorf("%s not supported, error: %w", name, err)
	}
	runtimePackage, err := source.GetRuntimePackage(version)
	if err != nil {
		return nil, fmt.Errorf("failed to get runtime package for %s@%s: %w", name, version, err)
	}
	envKeys, err := source.EnvKeys(runtimePackage, options)
	if err != nil {
		return nil, fmt.Errorf("failed to get env keys for %s@%s: %w", name, version, err)
	}
	return envKeys, nil
}

// resolveExecSDKEnv returns the environment of the version a spec selects, and
// that version.
func resolveExecSDKEnv(manager *internal.Manager, sdkSpec execSDKSpec) (*env.Envs, sdk.Version, error) {
	restore := redirectStdoutToStderr()
	defer restore()

	sdkSource, err := manager.LookupSdk(sdkSpec.Name)
	if err != nil {
		return nil, "", fmt.Errorf("%s not supported, error: %w", sdkSpec.Name, err)
	}

	resolvedVersion, options, err := resolveExecSDKVersion(manager, sdkSpec)
	if err != nil {
		return nil, "", err
	}
	if resolvedVersion == sdk.SystemVersion {
		return env.NewEnvs(), resolvedVersion, nil
	}
	if sdkSpec.Version != "" && !sdkSource.CheckRuntimeExist(resolvedVersion) {
		fmt.Fprintf(os.Stderr, "SDK %s@%s not found, installing...\n", sdkSpec.Name, resolvedVersion)
		installedVersion, err := sdkSource.InstallResolvedWithOptions(resolvedVersion, sdk.InstallOptions{NoClipboard: true})
		if err != nil {
			err = fmt.Errorf("failed to install %s@%s: %w", sdkSpec.Name, resolvedVersion, err)
			// exec follows a channel, so the plugin is asked first. When it cannot say,
			// for example without a network, a version installed as that name runs. An
			// installation that fails later on is an error: the release is known then.
			var unresolved *sdk.UnresolvedRequestError
			if !errors.As(err, &unresolved) {
				return nil, "", err
			}
			versions, unknown := sdkSource.InstalledAs(namesInstalledAs(manager, sdkSpec.Name, sdkSource, sdkSpec.Version)...)
			if unknown != nil {
				err = fmt.Errorf("%w; %w", err, unknown)
			}
			if len(versions) == 0 {
				return nil, "", err
			}
			installedVersion = versions[0]
			fmt.Fprintf(os.Stderr, "%v\nUsing the installed %s@%s, which was installed as %s\n", err, sdkSpec.Name, installedVersion, sdkSpec.Version)
		}
		resolvedVersion = installedVersion
	}

	runtimePackage, err := sdkSource.GetRuntimePackage(resolvedVersion)
	if err != nil {
		// A version that a version file names is not installed for exec, as a typed
		// one is: the project asked for it. Name the version and the way out instead
		// of the directory that is missing. Only the message differs, and only for
		// a version that is not there: any other failure, such as a directory that
		// cannot be read, keeps its own error. GetRuntimePackage returns that error,
		// not ErrRuntimeNotFound, where it was refused a look.
		if sdkSpec.Version == "" && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, sdk.ErrRuntimeNotFound)) {
			command := installCommandFor(sdkSpec.Name, string(resolvedVersion))
			if resolvedVersion == manager.VersionWithOptions(sdkSpec.Name) {
				command = "vfox install --all"
			}
			return nil, "", notInstalledError(sdkSpec.Name, string(resolvedVersion), command, installedVersionNames(sdkSource))
		}
		return nil, "", fmt.Errorf("failed to get runtime package for %s@%s: %w", sdkSpec.Name, resolvedVersion, err)
	}

	envKeys, err := sdkSource.EnvKeys(runtimePackage, options)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get env keys for %s@%s: %w", sdkSpec.Name, resolvedVersion, err)
	}
	return envKeys, resolvedVersion, nil
}

// notInstalledError is what exec says about a version from .vfox.toml that is not
// installed. command installs it, and is named only for text an install can act on,
// as for a legacy version file (installCommandLeadsOut). An install does not always
// settle the file: `1` can land as 1.0.0, and a version from .vfox.toml is used as
// written. So the message carries the other way out too, as the legacy one does.
// It says "the file" and no name: the version can come from vfox.toml, and a new
// .vfox.toml beside that one would hide it.
func notInstalledError(sdkName, version, command string, installed []string) error {
	if installCommandLeadsOut(version) {
		if len(installed) > 0 {
			return fmt.Errorf("%s@%s is not installed. Install it with '%s'; if that fails or exec still does not run it, write an installed version in the file instead: %s",
				sdkName, version, command, strings.Join(installed, ", "))
		}
		return fmt.Errorf("%s@%s is not installed. Install it with '%s'; if that fails or exec still does not run it, install a version and write it in the file",
			sdkName, version, command)
	}
	if len(installed) > 0 {
		return fmt.Errorf("%s@%s is not installed. Install a version and write it in the file instead; installed: %s",
			sdkName, version, strings.Join(installed, ", "))
	}
	return fmt.Errorf("%s@%s is not installed. Install a version and write it in the file instead", sdkName, version)
}

// resolveExecSDKVersion returns the version a spec selects, and the options of the
// entry that selects it. A version that was typed has none.
func resolveExecSDKVersion(manager *internal.Manager, sdkSpec execSDKSpec) (sdk.Version, map[string]string, error) {
	if sdkSpec.Version != "" {
		source, _ := manager.LookupSdk(sdkSpec.Name)
		version := manager.ResolveVersionName(sdkSpec.Name, source, sdkSpec.Version)
		// Compared after a leading "v" is dropped, so "vsystem" is refused too.
		if version == sdk.SystemVersion {
			return "", nil, systemVersionError("exec", sdkSpec.Name)
		}
		if source == nil || source.CheckRuntimeExist(version) {
			return version, nil, nil
		}
		// A partial version stands for the installed version it extends (4.5 for an
		// installed 4.5.0), as it does for `vfox use`, rather than for a version to
		// install. Only a version nothing installed matches is left to be installed.
		installed, err := source.ResolveInstalledVersion(version)
		if err != nil {
			return "", nil, fmt.Errorf("failed to resolve %s@%s: %w", sdkSpec.Name, version, err)
		}
		if source.CheckRuntimeExist(installed) {
			return installed, nil, nil
		}
		return version, nil, nil
	}

	// Read the chain the way the other commands do, so the project's legacy
	// version files (.nvmrc and the like) fill in the tools .vfox.toml does not
	// name. Loading the scopes directly here would skip them, and exec is the
	// command CI, Docker and IDEs rely on, where no shell has been activated to
	// hide the difference.
	chain, err := loadToolChain(manager, env.Global, env.Session, env.Project)
	if err != nil {
		return "", nil, fmt.Errorf("failed to load config: %w", err)
	}

	requested, ok := chain.GetRequestedTool(sdkSpec.Name)
	if !ok {
		return "", nil, fmt.Errorf("no version configured for %s. Please use 'vfox use' to set a version first", sdkSpec.Name)
	}
	version, options := requested.Config.Version, sdk.ToolOptions(requested.Config.Attr)
	resolved := sdk.Version(version)
	// Whichever file names it, legacy ones included, as `vfox env` does.
	if resolved == sdk.SystemVersion {
		return resolved, options, nil
	}
	source, _ := manager.LookupSdk(sdkSpec.Name)
	if source == nil {
		return resolved, options, nil
	}
	if source.CheckRuntimeExist(resolved) {
		return resolved, options, nil
	}
	// A version that only a legacy file names need not be installed under that
	// exact name: `20` while 20.19.0 is installed, or an `lts/*` range. `vfox
	// env`, `activate` and `doctor` fall back to the installed version of a
	// lower-priority scope there, and exec does the same, so a project whose
	// only version source is such a file keeps running the version it ran
	// before legacy files were read here. A version from .vfox.toml keeps
	// failing: the project asked for that version.
	if !versionFromLegacyFile(manager, sdkSpec.Name, version) {
		return resolved, options, nil
	}
	if fallback, _, installed, found := resolveInstalledToolConfig(chain, source, sdkSpec.Name); found {
		fmt.Fprintf(os.Stderr, "SDK %s@%s from a legacy version file is not installed, using %s instead\n",
			sdkSpec.Name, version, installed)
		return installed, sdk.ToolOptions(fallback.Attr), nil
	}
	// No lower-priority scope asks for an installed version. The version the file
	// names can still stand for one that is installed, the way a typed version
	// does: `20` for an installed 20.19.5, `v2` for an installed 2.0.0, or a range
	// the plugin resolves. Without this, a file that says 20 keeps failing after the
	// user installs 20.19.5, and the install command in the error leads in a circle.
	// An alias in a version file still does not resolve, and a version from
	// .vfox.toml is used as written, which is why this comes after the legacy file
	// check above.
	installed, found, err := resolveInstalledLegacyVersion(source, resolved)
	if err != nil {
		// A PreUse hook that fails has a reason of its own. Surface it, the way the
		// typed path does, instead of reporting the version as not installed.
		return "", nil, fmt.Errorf("failed to resolve %s@%s: %w", sdkSpec.Name, resolved, err)
	}
	if found {
		// The notice is for a version that differs from the one the file names, not
		// for the same version spelled with a leading v.
		if stripped := sdk.StripVersionPrefix(source, resolved); installed != stripped {
			fmt.Fprintf(os.Stderr, "SDK %s@%s from a legacy version file is not installed, using %s instead\n",
				sdkSpec.Name, version, installed)
		}
		return installed, options, nil
	}
	// Nothing installed matches. The command is named for text that looks like a
	// version, because an install of one usually settles the file. Whether it does
	// is up to the plugin, and no reading of the text can tell: an install of
	// `21.0.5` can land as `21.0.5+11` and leave the file unresolved. So the same
	// message carries the other way out, for an install that fails or an exec that
	// does not move afterwards. Text that is plainly not a version gets no command.
	installedVersions := installedVersionNames(source)
	if installCommandLeadsOut(version) {
		command := installCommandFor(sdkSpec.Name, version)
		if len(installedVersions) > 0 {
			return "", nil, fmt.Errorf("%s@%s comes from a legacy version file and is not installed. Install it with '%s'; if that fails or exec still does not run it, write an installed version in the file instead: %s",
				sdkSpec.Name, version, command, strings.Join(installedVersions, ", "))
		}
		return "", nil, fmt.Errorf("%s@%s comes from a legacy version file and is not installed. Install it with '%s'; if that fails or exec still does not run it, install a version and write it in the file",
			sdkSpec.Name, version, command)
	}
	if len(installedVersions) > 0 {
		return "", nil, fmt.Errorf("%s@%s comes from a legacy version file and is not installed. Install a version and write it in the file instead; installed: %s",
			sdkSpec.Name, version, strings.Join(installedVersions, ", "))
	}
	return "", nil, fmt.Errorf("%s@%s comes from a legacy version file and is not installed. Install a version and write it in the file instead",
		sdkSpec.Name, version)
}

// resolveInstalledLegacyVersion returns the installed version a legacy version file's
// version stands for. The stripped name is tried first, so `v2` reaches an installed
// 2.0.0, and the name as written second, because a linked version can be named with a
// v and `v2` then reaches an installed v2.0.0. Each name gets the exact lookup and the
// resolution a typed version gets. It reports false when nothing installed matches.
func resolveInstalledLegacyVersion(source sdk.Sdk, resolved sdk.Version) (sdk.Version, bool, error) {
	candidates := []sdk.Version{resolved}
	if stripped := sdk.StripVersionPrefix(source, resolved); stripped != resolved {
		candidates = []sdk.Version{stripped, resolved}
	}
	for _, candidate := range candidates {
		if source.CheckRuntimeExist(candidate) {
			return candidate, true, nil
		}
		installed, err := source.ResolveInstalledVersion(candidate)
		if err != nil {
			return "", false, err
		}
		if installed != candidate && source.CheckRuntimeExist(installed) {
			return installed, true, nil
		}
	}
	return "", false, nil
}

// installCommandFor returns the install command the message names for a version. The
// `lts/*` range is the one text it quotes: the asterisk is a glob in zsh and fish, so
// an unquoted `vfox install nodejs@lts/*` never reaches vfox in those shells and the
// next exec gives the same message.
func installCommandFor(sdk, version string) string {
	if strings.EqualFold(version, "lts/*") {
		return fmt.Sprintf("vfox install \"%s@%s\"", sdk, version)
	}
	return fmt.Sprintf("vfox install %s@%s", sdk, version)
}

// installCommandLeadsOut reports whether the version a legacy file holds is text an
// install can act on, which is the only case that gets a command. The check runs the
// other way round from a list of names to leave out, because the text ends up in a
// command the user is told to run and a file can hold anything: a range such as
// `>=18`, a name such as `default`, or a shell metacharacter as in `20;id` would
// reach bash. So the text has to be made of letters, digits, '.', '+', '-' and '_',
// it has to contain a digit, and it must have no `x` part, which is the wildcard
// that names no version. `lts/*` is the one exception: it is a range the install
// resolves, and the message quotes it, because its asterisk is a glob in zsh and
// fish. The message says what to do when the install does not settle the file.
func installCommandLeadsOut(version string) bool {
	if strings.EqualFold(version, "lts/*") {
		return true
	}
	hasDigit := false
	for _, r := range version {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '+', r == '-', r == '_':
		default:
			return false
		}
	}
	if !hasDigit {
		return false
	}
	for _, part := range strings.FieldsFunc(version, func(r rune) bool {
		return r == '.' || r == '+' || r == '-' || r == '_'
	}) {
		if strings.EqualFold(part, "x") {
			return false
		}
	}
	return true
}

// installedVersionNames lists what is installed for the SDK, in the order
// InstalledList keeps them, newest first, which is the order `vfox list` shows.
func installedVersionNames(source sdk.Sdk) []string {
	installed := source.InstalledList()
	names := make([]string, 0, len(installed))
	for _, version := range installed {
		names = append(names, string(version))
	}
	return names
}

func mergeExecEnvsByPriority(envsByPriority []*env.Envs) *env.Envs {
	merged := env.NewEnvs()
	for _, sdkEnvs := range envsByPriority {
		if sdkEnvs == nil {
			continue
		}
		merged.Paths.Merge(sdkEnvs.Paths)
	}
	for i := len(envsByPriority) - 1; i >= 0; i-- {
		if sdkEnvs := envsByPriority[i]; sdkEnvs != nil {
			merged.Variables.Merge(sdkEnvs.Variables)
		}
	}
	return merged
}

func applyExecSystemPaths(runtimeEnvContext *env.RuntimeEnvContext, sdkEnvs *env.Envs) {
	if sdkEnvs == nil {
		return
	}
	prefixPaths, cleanSystemPaths := runtimeEnvContext.SplitSystemPaths()
	sdkEnvs.Paths.Merge(prefixPaths)
	sdkEnvs.Paths.Merge(cleanSystemPaths)
}

// executeCommand executes a command in the specified environment
func executeCommand(command string, args []string, envMap map[string]string, beforeExec ...func()) error {
	// Build environment variable array
	envVars := os.Environ()

	// First, clean vfox paths from PATH
	cleanedEnvVars := make([]string, 0, len(envVars))
	for _, entry := range envVars {
		// Skip environment variables containing vfox sdk paths (checked via PathMeta.IsVfoxRelatedPath)
		if strings.HasPrefix(entry, "PATH=") {
			// Keep system PATH, vfox will add correct PATH via envMap
			cleanedEnvVars = append(cleanedEnvVars, entry)
		} else if !strings.HasPrefix(entry, "VFOX_") || strings.HasPrefix(entry, env.HomeFromEnv+"=") {
			// Keep non-vfox related environment variables, and VFOX_HOME:
			// without it a vfox that the command runs looks elsewhere for its
			// plugins and SDKs.
			cleanedEnvVars = append(cleanedEnvVars, entry)
		}
	}

	// Add vfox managed environment variables (note: PATH will override system PATH)
	for key, value := range envMap {
		cleanedEnvVars = append(cleanedEnvVars, fmt.Sprintf("%s=%s", key, value))
	}

	// Build temporary environment for finding executable
	tmpEnv := make(map[string]string)
	for _, env := range cleanedEnvVars {
		parts := strings.SplitN(env, "=", 2)
		if len(parts) == 2 {
			tmpEnv[parts[0]] = parts[1]
		}
	}

	// Find executable - first search in new PATH
	pathExtEnv := tmpEnv["PATHEXT"]
	if pathExtEnv == "" {
		pathExtEnv = os.Getenv("PATHEXT")
	}
	execPath, err := lookPathInEnvWithExt(command, tmpEnv["PATH"], pathExtEnv)
	if err != nil {
		return &execCommandNotFoundError{command: command, err: err}
	}
	execCmd, err := util.ProgramCommand(execPath, args)
	if err != nil {
		return err
	}
	execCmd.Env = cleanedEnvVars
	execCmd.Stdin = os.Stdin
	execCmd.Stdout = os.Stdout
	execCmd.Stderr = os.Stderr

	for _, fn := range beforeExec {
		fn()
	}
	// Start process and wait
	return commandExit(startAndWaitExec(execCmd))
}

// commandExit makes vfox end the way the command did. How the command failed is
// not an error of vfox, so nothing is printed for it. A command that a signal
// killed has no exit code: it becomes 128+N, as a shell reports it.
func commandExit(err error) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return err
	}
	code := exitErr.ExitCode()
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		code = 128 + int(status.Signal())
	}
	return cli.Exit("", code)
}

// lookPathInEnvWithExt is util.LookPathInEnv with a fallback: a command that is
// not on pathEnv is looked for on the PATH of vfox itself.
func lookPathInEnvWithExt(command, pathEnv, pathExtEnv string) (string, error) {
	if pathEnv == "" {
		return exec.LookPath(command)
	}
	found, err := util.LookPathInEnv(command, pathEnv, pathExtEnv)
	if err == nil || strings.ContainsAny(command, `/\`) {
		return found, err
	}
	if runtime.GOOS == "windows" {
		// The same rules, so that an entry exec.LookPath would accept but
		// CreateProcess cannot start (a .ps1 or .js that comes first on PATH)
		// does not win over a later .cmd or .exe.
		return util.LookPathInEnv(command, os.Getenv("PATH"), os.Getenv("PATHEXT"))
	}
	fallback, fallbackErr := exec.LookPath(command)
	if fallbackErr != nil && errors.Is(err, os.ErrPermission) {
		return "", err
	}
	return fallback, fallbackErr
}
