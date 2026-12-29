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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"

	"github.com/pterm/pterm"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/printer"

	"github.com/urfave/cli/v3"
)

var Use = &cli.Command{
	Name:      "use",
	Aliases:   []string{"u"},
	Usage:     "Use a version of one or more SDKs",
	ArgsUsage: "<sdk-name>[@<version>]...",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "global",
			Aliases: []string{"g"},
			Usage:   "Used with the global environment",
		},
		&cli.BoolFlag{
			Name:    "project",
			Aliases: []string{"p"},
			Usage:   "Used with the current directory",
		},
		&cli.BoolFlag{
			Name:    "session",
			Aliases: []string{"s"},
			Usage:   "Used with the current shell session",
		},
		&cli.BoolFlag{
			Name:  "unlink",
			Usage: "Do not create symlinks for project scope (downgrade to session scope)",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true, versions: true, system: true, installedOnly: true, list: true}),
	Action:        useCmd,
	Category:      CategorySDK,
}

func useCmd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args()
	if args.First() == "" {
		return fmt.Errorf("invalid parameter. format: <sdk-name>[@<version>]")
	}
	list := args.Len() > 1
	if list {
		if err := checkUseList(args.Slice()); err != nil {
			return err
		}
	}

	scope := determineScopeFromFlags(cmd)
	// For a list the missing hook is dealt with once and not for every SDK.
	openShell := false
	if list && !env.IsHookEnv() {
		var err error
		if scope, err = sdk.ScopeWithoutHook(scope); err != nil {
			return err
		}
		openShell = true
	}

	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	if manager.DiagnosticsOnUse() {
		sdk.PrintFindings(manager.PathFindings(), sdk.SeverityWarn)
	}

	// Only valid for project scope
	unlink := cmd.Bool("unlink")
	used := false
	err = forEachArg(cmd, func(sdkArg string) error {
		if err := useSdk(manager, sdkArg, scope, unlink, list); err != nil {
			return err
		}
		used = true
		return nil
	})
	// Without the hook, Windows applies the version globally whatever was asked for.
	if used && scope == env.Project && env.IsHookEnv() {
		recordProject(manager)
	}
	if used && openShell {
		// It blocks until the user leaves it, so it comes after the last SDK.
		if shellErr := sdk.OpenShell(); err == nil {
			err = shellErr
		}
	}
	return err
}

// useSdk selects the version that sdkArg names in scope. In a list it never asks
// for a version, and leaves the new shell of a shell without the hook to the caller.
func useSdk(manager *internal.Manager, sdkArg string, scope env.UseScope, unlink, list bool) error {
	name, version := parseSdkArg(sdkArg)

	sdkSource, err := manager.LookupSdk(name)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w", name, err)
	}

	// Resolve version (with interactive prompt if needed). The system version is
	// not installed, so there is nothing to resolve.
	resolvedVersion := version
	var installedAs []sdk.Version
	if version != sdk.SystemVersion {
		// Only a typed name is looked up in the receipts, not one from a version file.
		installedAs = namesInstalledAs(manager, name, sdkSource, version)
		resolvedVersion, err = resolveVersion(sdkSource, manager, version, name, !list)
		if err != nil {
			return err
		}
	}

	use := sdkSource.UseWithConfig
	if list {
		use = sdkSource.UseWithoutShell
	}
	if err := use(resolvedVersion, scope, unlink, installedAs...); err != nil {
		return err
	}
	warnScopeShadowed(manager, sdkSource, scope)
	return nil
}

// checkUseList refuses a list that cannot be what the user meant, before
// anything changes: a version typed as an argument of its own, and two versions
// of one SDK. After an SDK without a version, any name that is not an added
// plugin counts as a version, because it can be one such as stable or lts.
func checkUseList(args []string) error {
	const usage = "usage: vfox use <sdk>[@<version>]..."
	var added []string // the plugins, read when an argument may be a version
	for i, arg := range args {
		if name, _ := parseSdkArg(arg); name == "" {
			return cli.Exit(usage, 1)
		}
		followsBareName := i > 0 && !strings.Contains(args[i-1], "@")
		if strings.Contains(arg, "@") || !followsBareName && !looksLikeVersion(arg) {
			continue
		}
		if added == nil {
			// Refusing creates nothing, not even the directories of vfox.
			manager, err := internal.NewReadOnlySdkManager()
			if err != nil {
				return err
			}
			added = append([]string{}, manager.PluginNames()...)
			manager.Close()
		}
		if slices.Contains(added, strings.ToLower(arg)) {
			continue
		}
		message := usage
		if followsBareName {
			message += fmt.Sprintf("\nIf %s is a version, use %s@%s", arg, args[i-1], arg)
		}
		return cli.Exit(message, 1)
	}

	seen := make(map[string]bool, len(args))
	for _, arg := range args {
		name, _ := parseSdkArg(arg)
		name = strings.ToLower(name)
		if seen[name] {
			return cli.Exit(fmt.Sprintf("use cannot switch two versions of %s, give one", name), 1)
		}
		seen[name] = true
	}
	return nil
}

// versionLikePattern matches 3.2.0 and v20, and the names vfox reserves.
var versionLikePattern = regexp.MustCompile(`^(?i:v?[0-9].*|latest|system)$`)

// looksLikeVersion reports whether arg reads as a version and not as an SDK. A
// plugin can still have such a name, v8 for one.
func looksLikeVersion(arg string) bool {
	return versionLikePattern.MatchString(arg)
}

// warnScopeShadowed says so when the version just written to scope is not the one
// the shell runs in this directory, because a closer scope selects another one.
func warnScopeShadowed(manager *internal.Manager, s sdk.Sdk, scope env.UseScope) {
	// Without the hook nothing runs `vfox env`, so no scope takes precedence.
	if scope == env.Project || !env.IsHookEnv() || !manager.DiagnosticsOnUse() {
		return
	}
	name := s.Metadata().Name
	chain, err := loadToolChainForSDK(manager, name, env.Global, env.Session, env.Project)
	if err != nil {
		logger.Debugf("Cannot tell which version of %s is in effect: %v\n", name, err)
		return
	}
	written, ok := chain.GetTomlByScope(scope)
	if !ok {
		return
	}
	// Not the version that was asked for: the PreUse hook may have chosen another.
	selected, _ := written.GetToolVersion(name)
	winner, ok := effectiveToolConfig(chain, s, name)
	if !ok || winner.Config.Version == selected {
		return
	}

	where, flag, source := "globally", "-p", "a legacy version file"
	if scope == env.Session {
		where = "for this shell session"
	}
	if winner.Scope == env.Session {
		flag, source = "-s", "this shell session"
	} else if project, err := manager.RuntimeEnvContext.LoadVfoxTomlByScope(env.Project); err == nil {
		// The chain holds the versions of the legacy files too, the file does not.
		if _, ok := project.GetToolVersion(name); ok {
			source = project.Path
			// Where vfox may not create it, the versions come from .tool-versions.
			if !util.FileExists(source) {
				source = filepath.Join(filepath.Dir(source), ".tool-versions")
			}
		}
	}
	// Not that it runs: vfox may be unable to create the links of the project.
	picks := fmt.Sprintf("picks %s@%s", name, winner.Config.Version)
	if winner.Config.Version == string(sdk.SystemVersion) {
		picks = fmt.Sprintf("leaves %s to PATH", name)
	}
	findings := []sdk.Finding{{
		ID:       sdk.FindingScopeShadowed,
		Severity: sdk.SeverityWarn,
		SDK:      name,
		Version:  selected,
		Message: fmt.Sprintf("%s@%s is selected %s, but %s selects %s@%s and the %s scope comes first, so vfox %s in this directory.",
			name, selected, where, source, name, winner.Config.Version, winner.Scope, picks),
		Fix: []string{fmt.Sprintf("vfox use %s %s@%s", flag, name, selected)},
	}}
	sdk.ApplyIgnore(findings, manager.RuntimeEnvContext.UserConfig.Diagnostics.Ignores)
	sdk.PrintFindings(findings, sdk.SeverityWarn)
}

// parseSdkArg parses the SDK argument in format "name@version". The version is
// returned as typed: whether a leading 'v' is part of it (a linked version or an
// alias can be called vendor) is for Manager.ResolveVersionName to say.
func parseSdkArg(sdkArg string) (name string, version sdk.Version) {
	parts := strings.Split(sdkArg, "@")
	name = parts[0]
	if len(parts) > 1 {
		version = sdk.Version(parts[1])
	}
	return
}

// determineScopeFromFlags determines the scope based on command flags
func determineScopeFromFlags(cmd *cli.Command) env.UseScope {
	if cmd.Bool("global") {
		return env.Global
	}
	if cmd.Bool("project") {
		return env.Project
	}
	// Default to session if no scope specified
	return env.Session
}

// resolveVersion resolves the version, with interactive selection if needed.
// Where interactive is false it is an error if there is a choice to make.
func resolveVersion(sdkSource sdk.Sdk, manager *internal.Manager, version sdk.Version, name string, interactive bool) (sdk.Version, error) {
	// A name the user gave to an installed version stands for that version. A
	// leading 'v' (v20.0.0 for 20.0.0) only goes when nothing has the name as typed.
	version = manager.ResolveVersionName(name, sdkSource, version)

	// Handle @latest tag
	if version == "latest" {
		availableVersions, err := sdkSource.Available([]string{})
		if err != nil {
			return "", fmt.Errorf("failed to get available versions for %s: %w", name, err)
		}
		latestVersion, ok := sdk.LatestAvailable(availableVersions)
		if !ok {
			return "", fmt.Errorf("no available versions for %s", name)
		}
		pterm.Printf("Using latest version: %s\n", pterm.LightGreen(latestVersion))
		version = latestVersion
	}

	// Try to resolve version first
	resolvedVersion, err := manager.ResolveVersion(name, version)
	if err != nil {
		return "", err
	}
	if resolvedVersion != "" {
		return resolvedVersion, nil
	}

	// If not resolved, try interactive selection
	installedVersions := sdkSource.InstalledList()
	if len(installedVersions) == 0 {
		return "", fmt.Errorf("no versions available for %s", name)
	}

	if !interactive {
		return "", fmt.Errorf("give a version, for example %s@%s", name, installedVersions[0])
	}
	if util.IsNonInteractiveTerminal() {
		return "", cli.Exit("Please specify a version to use in non-interactive environments", 1)
	}

	// Convert versions to strings for selection
	versionStrings := make([]string, len(installedVersions))
	for i, v := range installedVersions {
		versionStrings[i] = string(v)
	}

	// Interactive selection
	selectedVersion, err := selectFromOptions(versionStrings, name)
	if err != nil {
		return "", err
	}

	return sdk.Version(selectedVersion), nil
}

// selectFromOptions displays an interactive selection prompt. Where the keys of
// the terminal cannot be read by the keyboard library, the choice is made with
// the arrow keys in raw mode, or else as a line (see printer.Prompt).
func selectFromOptions(options []string, sdkName string) (string, error) {
	prompt := printer.StdinPrompt()
	if prompt.Input != printer.Keyboard {
		return selectVersionWith(prompt, options, sdkName)
	}
	selectPrinter := pterm.InteractiveSelectPrinter{
		TextStyle:     &pterm.ThemeDefault.DefaultText,
		OptionStyle:   &pterm.ThemeDefault.DefaultText,
		Options:       options,
		DefaultOption: "",
		MaxHeight:     5,
		Selector:      "->",
		SelectorStyle: &pterm.ThemeDefault.SuccessMessageStyle,
		Filter:        true,
		OnInterruptFunc: func() {
			os.Exit(0)
		},
	}

	result, err := selectPrinter.Show(fmt.Sprintf("Please select a version of %s", sdkName))
	if err != nil {
		return "", fmt.Errorf("version selection failed: %w", err)
	}

	logger.Debugf("Selected version: %s for SDK: %s\n", result, sdkName)
	return result, nil
}

// selectVersionByLine chooses a version by reading a line from in, for a terminal
// that cannot deliver single key presses.
func selectVersionByLine(in io.Reader, out io.Writer, options []string, sdkName string) (string, error) {
	return selectVersionWith(printer.Prompt{Input: printer.Line, In: in, Out: out}, options, sdkName)
}

// selectVersionWith chooses a version with prompt, which is not the keyboard. A
// cancelled selection is an error, since there is then no version to use.
func selectVersionWith(prompt printer.Prompt, options []string, sdkName string) (string, error) {
	entries := make([]*printer.KV, len(options))
	for i, option := range options {
		entries[i] = &printer.KV{Key: option, Value: option}
	}
	selected, err := prompt.Choose(fmt.Sprintf("Please select a version of %s", sdkName), entries, nil)
	if err != nil {
		return "", fmt.Errorf("version selection failed: %w", err)
	}
	if selected == nil {
		return "", cli.Exit(fmt.Sprintf("No version of %s selected", sdkName), 1)
	}
	logger.Debugf("Selected version: %s for SDK: %s\n", selected.Key, sdkName)
	return selected.Key, nil
}
