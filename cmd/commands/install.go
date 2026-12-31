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
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/logger"
	"github.com/version-fox/vfox/internal/shared/printer"
	"github.com/version-fox/vfox/internal/shared/util"
)

var Install = &cli.Command{
	Name:      "install",
	Aliases:   []string{"i"},
	Usage:     "Install a version of the target SDK",
	ArgsUsage: "<sdk-name>[@<version>]...",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "all",
			Aliases: []string{"a"},
			Usage:   "Install all SDK versions recorded in .vfox.toml; plugins that are not added yet are added only after you confirm",
		},
		&cli.BoolFlag{
			Name:    "yes",
			Aliases: []string{"y"},
			Usage:   "Quick installation, skip interactive prompts; does not add plugins that only a .vfox.toml names",
		},
		&cli.BoolFlag{
			Name:  "reinstall",
			Usage: "Replace an installed version with a fresh copy, for example after the SDK modified itself in place",
		},
		&cli.BoolFlag{
			Name:    "use",
			Aliases: []string{"u"},
			Usage:   "Use the installed version in the current shell session",
		},
		&cli.StringFlag{
			Name:  "as",
			Usage: "Install the version as a second copy under this name, so that the same version can be installed more than once, for example python@3.12 --as 3.12-db",
		},
		&cli.BoolFlag{
			Name:  "locked",
			Usage: "Install only what vfox.lock records, verifying downloads against its checksums before unpacking",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true, available: true, list: true, severalVersions: true}),
	Action:        installCmd,
	Category:      CategorySDK,
}

func installCmd(ctx context.Context, cmd *cli.Command) error {
	yes := cmd.Bool("yes")
	reinstall := cmd.Bool("reinstall")
	useAfterInstall := cmd.Bool("use")
	asName := cmd.String("as")
	named := cmd.IsSet("as")
	locked := cmd.Bool("locked")

	if locked && named {
		return cli.Exit("--locked cannot be combined with --as", 1)
	}

	if cmd.Bool("all") {
		if reinstall {
			return cli.Exit("--reinstall cannot be combined with --all", 1)
		}
		if useAfterInstall {
			return cli.Exit("--use cannot be combined with --all", 1)
		}
		if named {
			return cli.Exit("--as cannot be combined with --all", 1)
		}
		if cmd.Args().Len() > 0 {
			if locked {
				return cli.Exit("usage: vfox install --locked --all [-y]", 1)
			}
			return cli.Exit("usage: vfox install --all [-y]", 1)
		}
		if locked {
			return installLockedAll(cmd, yes)
		}
		return installAll(yes)
	}

	args := cmd.Args()
	if args.First() == "" {
		return cli.Exit("sdk name is required", 1)
	}

	if named {
		if reinstall {
			return cli.Exit("--as cannot be combined with --reinstall", 1)
		}
		if err := sdk.ValidCopyName(asName); err != nil {
			return cli.Exit(err.Error(), 1)
		}
		if args.Len() != 1 {
			return cli.Exit("--as names one installation, so give one sdk@version", 1)
		}
	}

	if useAfterInstall {
		seen := make(map[string]bool, args.Len())
		for i := 0; i < args.Len(); i++ {
			name := strings.ToLower(strings.Split(args.Get(i), "@")[0])
			if seen[name] {
				return cli.Exit(fmt.Sprintf("--use cannot switch two versions of %s, give one", name), 1)
			}
			seen[name] = true
		}
	}

	if locked {
		return installLockedArgs(cmd, args.Slice(), yes, reinstall, useAfterInstall)
	}

	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	if named {
		// An alias of the same name would stop working once the copy is installed.
		sdkName := strings.ToLower(strings.Split(args.First(), "@")[0])
		if err := manager.CheckNotAlias(sdkName, sdk.Version(asName)); err != nil {
			return cli.Exit(err.Error(), 1)
		}
	}

	errorStore := util.NewErrorStore()
	switchFailed := false

	for i := 0; i < args.Len(); i++ {
		sdkArg := args.Get(i)
		argArr := strings.Split(sdkArg, "@")
		argsLen := len(argArr)

		if argsLen > 2 {
			errorStore.AddAndShow(sdkArg, fmt.Errorf("your input is invalid: %s", sdkArg))
		} else {
			var name string
			var typedVersion sdk.Version
			if argsLen == 2 {
				name = strings.ToLower(argArr[0])
				typedVersion = sdk.Version(argArr[1])
			} else {
				name = strings.ToLower(argArr[0])
			}

			// Refused before the lookup, which adds the plugin when it is missing.
			if typedVersion == sdk.SystemVersion {
				errorStore.AddAndShow(name, systemVersionError("install", name))
				continue
			}

			sdkSource, err := manager.LookupSdkWithInstall(name, yes)

			if err != nil {
				errorStore.AddAndShow(name, err)
				continue
			}
			sdkMetadata := sdkSource.Metadata()

			// Remove 'v' prefix if present (e.g., "v20.0.0" -> "20.0.0"), unless a
			// version is installed under that very name, as a linked one can be.
			version := sdk.StripVersionPrefix(sdkSource, typedVersion)

			// Handle @latest tag
			if version == "latest" {
				availableVersions, err := sdkSource.Available([]string{})
				if err != nil {
					errorStore.AddAndShow(name, fmt.Errorf("failed to get available versions: %w", err))
					continue
				}
				latestVersion, ok := sdk.LatestAvailable(availableVersions)
				if !ok {
					errorStore.AddAndShow(name, fmt.Errorf("no available versions"))
					continue
				}
				pterm.Printf("Using latest version: %s\n", pterm.LightGreen(latestVersion))
				version = latestVersion
			}

			resolvedVersion, options, err := manager.ResolveVersionAndOptions(sdkMetadata.Name, version)
			if err != nil {
				// The workspace config is shared by every argument: report the
				// error once and stop instead of trying the remaining SDKs.
				return err
			}
			logger.Debugf("resolved version: %s\n", resolvedVersion)
			// Compared again here so that it covers "vsystem" and a version read from the
			// project file, not only a typed "system".
			if resolvedVersion == sdk.SystemVersion {
				errorStore.AddAndShow(name, systemVersionError("install", name))
				continue
			}
			if resolvedVersion == "" {
				if useAfterInstall {
					return cli.Exit(fmt.Sprintf("install --use needs a version for %s, for example %s@latest", name, name), 1)
				}
				if named {
					return cli.Exit(fmt.Sprintf("install --as needs a version for %s, for example %s@latest", name, name), 1)
				}
				if util.IsNonInteractiveTerminal() {
					return cli.Exit(fmt.Sprintf("install requires specifying a version for %s", name), 1)
				}
				showAvailable, _ := printer.Confirm(&pterm.DefaultInteractiveConfirm, fmt.Sprintf("No %s version provided, do you want to select a version to install?", pterm.Red(name)))
				if showAvailable {
					err := RunSearch(name, []string{})
					if err != nil {
						errorStore.AddAndShow(name, err)
					}
					continue
				}
			} else {
				if reinstall || named || !sdkSource.CheckRuntimeExist(resolvedVersion) {
					noteMissingDependencies(manager, name, sdkSource)
				}
				installed, err := sdkSource.InstallResolvedWithOptions(resolvedVersion, sdk.InstallOptions{
					Reinstall:   reinstall,
					Name:        sdk.Version(asName),
					ToolOptions: options,
				})
				if err != nil {
					errorStore.AddAndShow(name, err)
					continue
				}
				if useAfterInstall {
					if err = sdkSource.UseWithConfig(installed, env.Session, false); err != nil {
						switchFailed = true
						errorStore.AddAndShow(name, fmt.Errorf("installed, but switching failed: %w", err))
						continue
					}
					warnScopeShadowed(manager, sdkSource, env.Session)
				}
			}
		}
	}

	notes := errorStore.GetNotesSet()

	if notes.Len() == 1 && switchFailed {
		return fmt.Errorf("failed to switch %s", notes.Slice()[0])
	} else if notes.Len() == 1 {
		return fmt.Errorf("failed to install %s", notes.Slice()[0])
	} else if notes.Len() > 1 {
		return fmt.Errorf("failed to install some SDKs: %s", strings.Join(notes.Slice(), ", "))
	}

	return nil
}

// confirmPlugins asks whether to add plugins. It is a variable so that a test can
// give an answer together with an error, as a Windows console does.
var confirmPlugins = printer.Confirm

// noteMissingDependencies says which SDKs that the plugin of source declares in
// PLUGIN.depends have no version in effect here, unless the user ignores the
// finding `vfox doctor` has for it. The installation goes on.
func noteMissingDependencies(manager *internal.Manager, name string, source sdk.Sdk) {
	if manager.RuntimeEnvContext.UserConfig.Diagnostics.Ignores(sdk.FindingDependencyUnselected, name, "") {
		return
	}
	for _, dependency := range source.Metadata().PluginMetadata.Depends {
		if version, _ := dependencyInEffect(manager, dependency); version == "" {
			pterm.Printf("%s declares that it needs %s at run time, and no installed version of %s is in effect here (vfox use %s@<version>, or vfox use %s@system if it comes from outside vfox)\n",
				name, dependency, dependency, dependency, dependency)
		}
	}
}

func installAll(autoConfirm bool) error {
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	plugins, sdks, options, err := notInstalled(manager)
	if err != nil {
		return err
	}
	recordProject(manager)
	if len(plugins) == 0 && len(sdks) == 0 {
		fmt.Println("All plugins and SDKs are already installed")
		return nil
	}

	sources := pluginSources(manager, plugins)

	fmt.Println("Install the following plugins and SDKs:")
	if len(plugins) > 0 {
		fmt.Println("Adding a plugin downloads it from the address shown and runs its code.")
	}
	printPlugin(plugins, sources, nil)
	printSdk(sdks, nil)

	if !autoConfirm && util.IsNonInteractiveTerminal() {
		return cli.Exit("Use the -y flag to automatically confirm installation in non-interactive environments", 1)
	}

	var refusal error
	if len(plugins) > 0 && autoConfirm {
		// A .vfox.toml arrives with the checkout: naming a plugin there is
		// not the person asking for its code to be downloaded and run.
		refusal = cli.Exit(refusePluginsMessage(plugins), 1)
		for _, plugin := range plugins {
			delete(sdks, plugin)
		}
		plugins = nil
	} else if len(plugins) > 0 {
		result, err := confirmPlugins(pterm.DefaultInteractiveConfirm.
			WithDefaultValue(false), "Do you want to add these plugins and run their code?")
		if errors.Is(err, printer.ErrNoAnswer) {
			// Ctrl-D or a closed input is not a No: nothing is installed. Another
			// error can come with an answer: a Windows console whose stderr is
			// redirected fails to reset after the key press.
			return nil
		}
		if !result {
			// No is about the plugins. As with -y, they and their SDKs are left
			// out and the SDKs of the plugins that are already added install.
			fmt.Printf("Not added: %s. To add one later, run vfox add <name>.\n", strings.Join(plugins, ", "))
			for _, plugin := range plugins {
				delete(sdks, plugin)
			}
			plugins = nil
		}
	} else if !autoConfirm {
		result, _ := printer.Confirm(pterm.DefaultInteractiveConfirm.
			WithDefaultValue(true), "Do you want to install these SDKs?")
		if !result {
			return nil
		}
	}

	if len(plugins) == 0 && len(sdks) == 0 {
		return refusal
	}

	var (
		count         = len(plugins) + len(sdks)
		index         = 0
		failures      []string
		stdout        = os.Stdout
		stderr        = os.Stderr
		pluginsResult = make(map[string]bool)
		sdksResult    = make(map[string]bool)
	)
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err == nil {
		os.Stdout = devNull
		os.Stderr = devNull
	} else {
		os.Stdout = nil
		os.Stderr = nil
	}
	pterm.SetDefaultOutput(os.Stdout)

	spinnerInfo := printer.StartSpinner(stdout, "Installing...", "⣾ ", "⣽ ", "⣻ ", "⢿ ", "⡿ ", "⣟ ", "⣯ ", "⣷ ")
	for _, plugin := range plugins {
		index++
		spinnerInfo.UpdateText(fmt.Sprintf("[%v/%v] %s: %s installing...\033[K", index, count, "Plugin", plugin))
		pluginsResult[plugin] = false
		if _, err := manager.Add(plugin, "", ""); err != nil {
			if errors.Is(err, internal.ErrManifestNotFound) {
				failures = append(failures, fmt.Sprintf("%s: not found in remote registry, please check the name", plugin))
			} else {
				failures = append(failures, fmt.Sprintf("%s: %s", plugin, err))
			}
			continue
		}
		pluginsResult[plugin] = true
	}
	for _, sdkName := range slices.Sorted(maps.Keys(sdks)) {
		version := sdks[sdkName]
		index++
		spinnerInfo.UpdateText(fmt.Sprintf("[%v/%v] %s: %s@%s installing...\033[K", index, count, "SDK", sdkName, version))
		sdkVersion := fmt.Sprintf("%s@%s", sdkName, version)
		sdksResult[sdkVersion] = false
		if added, attempted := pluginsResult[sdkName]; attempted && !added {
			continue
		}
		lookupSdk, err := manager.LookupSdk(sdkName)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", sdkVersion, err))
			continue
		}
		_, err = lookupSdk.InstallResolvedWithOptions(sdk.Version(version), sdk.InstallOptions{ToolOptions: options[sdkName]})
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", sdkVersion, err))
			continue
		}
		sdksResult[sdkVersion] = true
	}
	spinnerInfo.UpdateText(fmt.Sprintf("[%v/%v] Installation completed.\033[K", count, count))
	spinnerInfo.Stop()
	os.Stdout = stdout
	os.Stderr = stderr
	pterm.SetDefaultOutput(os.Stdout)
	if devNull != nil {
		_ = devNull.Close()
	}

	fmt.Printf("%s indicates successful installation, while %s indicates installation failure.\n", pterm.Green("Green"), pterm.Red("red"))
	printPlugin(plugins, nil, pluginsResult)
	printSdk(sdks, sdksResult)

	if len(failures) > 0 {
		installErr := fmt.Errorf("failed to install:\n%s", strings.Join(failures, "\n"))
		if refusal != nil {
			return fmt.Errorf("%w\n%w", refusal, installErr)
		}
		return installErr
	}
	return refusal
}

// notInstalled returns the plugins and SDK versions that are missing, and the
// options of each SDK from the entry that sets its version.
func notInstalled(manager *internal.Manager) (plugins []string, sdks map[string]string, options map[string]map[string]string, err error) {
	envContext := manager.RuntimeEnvContext

	// Load configs from all scopes with priority: Global < Session < Project
	chain, err := envContext.LoadVfoxTomlChainByScopes(env.Global, env.Session, env.Project)
	if err != nil {
		return
	}

	// A file that spells a tool in two ways with different versions contradicts
	// itself. Across files the higher scope wins, as with a single spelling.
	for i := range chain.Length() {
		tools := chain.GetByIndex(i).GetAllTools()
		names := slices.Sorted(maps.Keys(tools))
		for _, name := range names {
			spellings := slices.DeleteFunc(slices.Clone(names), func(other string) bool { return !strings.EqualFold(other, name) })
			if slices.ContainsFunc(spellings, func(other string) bool { return tools[other] != tools[name] }) {
				return nil, nil, nil, cli.Exit(fmt.Sprintf("conflicting tool keys differing only in case: %s", strings.Join(spellings, ", ")), 1)
			}
		}
	}

	sdks = make(map[string]string)
	options = make(map[string]map[string]string)
	toolNames := chain.ToolNames()
	for i, name := range toolNames {
		toolNames[i] = strings.ToLower(name)
	}
	slices.Sort(toolNames)

	var (
		pluginEntries  []os.DirEntry
		pluginReadDone bool
	)
	for _, name := range toolNames {
		requested, ok := chain.GetRequestedTool(name)
		if !ok {
			continue // no scope sets a version, so there is nothing to install
		}
		version := requested.Config.Version
		// The system version leaves the SDK to PATH: there is nothing to install.
		if sdk.Version(version) == sdk.SystemVersion {
			continue
		}

		options[name] = sdk.ToolOptions(requested.Config.Attr)

		lookupSdk, err := manager.LookupSdk(name)
		if err != nil {
			if !pluginReadDone {
				pluginEntries, _ = os.ReadDir(envContext.PathMeta.Shared.Plugins)
				pluginReadDone = true
			}
			for _, entry := range pluginEntries {
				if strings.EqualFold(entry.Name(), name) && entry.Name() != name {
					return nil, nil, nil, cli.Exit(fmt.Sprintf("plugin named %s already exists", entry.Name()), 1)
				}
			}
			// Plugin not installed: queue both the plugin and its SDK version so
			// installAll installs the version once the plugin has been added.
			plugins = append(plugins, name)
			sdks[name] = version
		} else if !lookupSdk.CheckRuntimeExist(sdk.Version(version)) {
			// SDK not installed
			sdks[name] = version
		}
	}
	return
}

// pluginSources shows, for each plugin that is not added yet, where adding it
// would download it from: the downloadUrl of its registry manifest. It reads
// the manifest only and neither adds the plugin nor runs its code.
func pluginSources(manager *internal.Manager, plugins []string) map[string]string {
	if len(plugins) == 0 {
		return nil
	}
	sources := make(map[string]string, len(plugins))
	for _, plugin := range plugins {
		manifest, err := manager.PluginManifest(plugin)
		switch {
		case err == nil:
			sources[plugin] = "downloaded from " + util.RedactSourceURL(manifest.DownloadUrl)
		case errors.Is(err, internal.ErrManifestNotFound):
			sources[plugin] = "not found in remote registry"
		default:
			sources[plugin] = "source unavailable: " + err.Error()
		}
	}
	return sources
}

// refusePluginsMessage says which plugins install --all will not add without
// asking, and how to add each one.
func refusePluginsMessage(plugins []string) string {
	commands := make([]string, 0, len(plugins))
	for _, plugin := range plugins {
		commands = append(commands, "  vfox add "+plugin)
	}
	return fmt.Sprintf("install --all does not add plugins that a .vfox.toml names without asking. Add each one first, then run install --all again:\n%s", strings.Join(commands, "\n"))
}

func printPlugin(plugins []string, sources map[string]string, result map[string]bool) {
	if len(plugins) == 0 {
		return
	}
	fmt.Println("Plugin:")
	for _, plugin := range plugins {
		if result != nil {
			if result[plugin] {
				plugin = pterm.Green(plugin)
			} else {
				plugin = pterm.Red(plugin)
			}
			fmt.Printf("  %s\n", plugin)
			continue
		}
		if source := sources[plugin]; source != "" {
			fmt.Printf("  %s (%s)\n", plugin, source)
			continue
		}
		fmt.Printf("  %s\n", plugin)
	}
}

func printSdk(sdks map[string]string, result map[string]bool) {
	fmt.Println("SDK:")
	for _, sdk := range slices.Sorted(maps.Keys(sdks)) {
		version := sdks[sdk]
		sdkVersion := fmt.Sprintf("%s@%s", sdk, version)
		if result != nil {
			if result[sdkVersion] {
				sdkVersion = pterm.Green(sdkVersion)
			} else {
				sdkVersion = pterm.Red(sdkVersion)
			}
		}

		fmt.Printf("  %s\n", sdkVersion)
	}
}
