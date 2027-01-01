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

package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

const skipInstallerCleanupFlag = "skip-installer-cleanup"

var Uninstall = &cli.Command{
	Name:      "uninstall",
	Aliases:   []string{"un"},
	Usage:     "Uninstall one or more SDK versions",
	ArgsUsage: "<sdk>@<version>...",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  skipInstallerCleanupFlag,
			Usage: "Windows: remove one installed version without the cleanup of its installer",
		},
	},
	ShellComplete: completeUninstall,
	Action:        uninstallCmd,
	Category:      CategorySDK,
}

// completeUninstall offers one version with --skip-installer-cleanup, and neither a
// linked version nor an alias, as the command refuses anything else.
func completeUninstall(ctx context.Context, cmd *cli.Command) {
	arg := sdkArg{versions: true, list: true, severalVersions: true}
	if cmd.Bool(skipInstallerCleanupFlag) {
		arg = sdkArg{versions: true, installedByVfox: true}
	}
	completeSdkArg(arg)(ctx, cmd)
}

func uninstallCmd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args()
	if args.Len() <= 1 && args.First() == "" {
		return cli.Exit("sdk name is required", 1)
	}
	skipInstallerCleanup := cmd.Bool(skipInstallerCleanupFlag)
	if skipInstallerCleanup && args.Len() != 1 {
		return cli.Exit("--"+skipInstallerCleanupFlag+" takes exactly one <sdk>@<version>, nothing was uninstalled", 1)
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	if skipInstallerCleanup {
		return uninstallSkippingInstallerCleanup(manager, args.First(), cmd.ErrWriter)
	}
	return forEachArg(cmd, func(sdkArg string) error {
		return uninstallVersion(manager, sdkArg)
	})
}

// lookupUninstallArg splits <sdk>@<version> and looks the SDK up.
func lookupUninstallArg(manager *internal.Manager, sdkArg string) (string, sdk.Removable, sdk.Version, error) {
	argArr := strings.Split(sdkArg, "@")
	argsLen := len(argArr)
	// An empty version is refused: it must not stand for the one the project pins.
	if argsLen != 2 || argArr[1] == "" {
		return "", nil, "", cli.Exit("sdk version is invalid", 1)
	}

	name := strings.ToLower(argArr[0])
	source, err := manager.LookupRemovable(name)
	if err != nil {
		return "", nil, "", fmt.Errorf("%s not supported, error: %w", name, err)
	}
	return name, source, sdk.Version(argArr[1]), nil
}

// uninstallSkippingInstallerCleanup takes the version as it is typed: an alias, a
// prefix or a name it was installed as is refused, as it could stand for another one.
func uninstallSkippingInstallerCleanup(manager *internal.Manager, sdkArg string, warnings io.Writer) error {
	name, source, version, err := lookupUninstallArg(manager, sdkArg)
	if err != nil {
		return err
	}
	return uninstallResolved(manager, name, source, version, sdk.UninstallOptions{SkipInstallerCleanup: true, Warnings: warnings})
}

func uninstallVersion(manager *internal.Manager, sdkArg string) error {
	name, source, typedVersion, err := lookupUninstallArg(manager, sdkArg)
	if err != nil {
		return err
	}
	resolvedVersion := manager.ResolveVersionName(name, source, typedVersion)
	if !source.HasVersion(resolvedVersion) {
		// Files and links left of a version that is gone are found under the name as
		// typed, but only when nothing is installed under that name or without its "v".
		typedLeft, err := source.HasLeftovers(typedVersion)
		if err != nil {
			return err
		}
		resolvedLeft, err := source.HasLeftovers(resolvedVersion)
		if err != nil {
			return err
		}
		if typedLeft {
			resolvedVersion = typedVersion
		} else if !resolvedLeft {
			resolvedVersion, err = onlyVersionInstalledAs(manager, name, source, typedVersion, resolvedVersion)
			if err != nil {
				return err
			}
		}
	}
	return uninstallResolved(manager, name, source, resolvedVersion, sdk.UninstallOptions{})
}

// onlyVersionInstalledAs returns the version to uninstall for a name that nothing is
// installed under: the one that was installed as that name, or resolved when there is
// none. As this version is deleted, it has to be the only one the name can stand for,
// the one `vfox use` selects for it included, and nothing may be unknown.
func onlyVersionInstalledAs(manager *internal.Manager, name string, source sdk.Removable, typed, resolved sdk.Version) (sdk.Version, error) {
	names := namesInstalledAs(manager, name, source, typed)
	matches, err := source.InstalledAs(names...)
	refuse := func(err error) (sdk.Version, error) {
		instead := "name the version instead"
		if len(matches) > 1 {
			instead = "name one of the versions instead"
		}
		var versions []string
		for _, version := range matches {
			versions = append(versions, fmt.Sprintf("%s@%s", name, version))
		}
		return "", fmt.Errorf("%s@%s was not uninstalled, %s (%s): %w", name, typed, instead, strings.Join(versions, ", "), err)
	}
	if len(matches) == 0 {
		if err != nil {
			return "", fmt.Errorf("%s@%s is not installed; %w", name, resolved, err)
		}
		return resolved, nil
	}
	if err != nil {
		return refuse(err)
	}
	// Only a plugin that loads can say what `vfox use` selects.
	loaded, err := manager.LookupSdk(name)
	if err != nil {
		return refuse(err)
	}
	selected, err := loaded.ResolveInstalledVersion(resolved)
	if err != nil {
		return refuse(err)
	}
	// The PreUse hook takes its time, and another process can install or uninstall a
	// version meanwhile. Only one that still matches may go, never just the selected one.
	again, err := source.InstalledAs(names...)
	if err != nil {
		return refuse(err)
	}
	if matches = again; len(matches) == 0 {
		return resolved, nil
	}
	if !slices.Contains(matches, selected) && source.CheckRuntimeExist(selected) {
		matches = append(matches, selected)
	}
	if len(matches) > 1 {
		var versions []string
		for _, version := range source.InstalledList() { // newest first
			if slices.Contains(matches, version) {
				versions = append(versions, string(version))
			}
		}
		return "", cli.Exit(fmt.Sprintf("%s@%s matches several installed versions: %s. Uninstall one of them by its version.",
			name, typed, strings.Join(versions, ", ")), 1)
	}
	// This may be the second try of an uninstall that left files. If the name was an
	// alias then, that is gone, and the name must not turn to another version.
	unfinished, err := source.UnfinishedUninstalls()
	if err != nil {
		return refuse(err)
	}
	if len(unfinished) > 0 {
		return refuse(fmt.Errorf("files or links of %s@%s are left, uninstall %s@%s again to delete them", name, unfinished[0], name, unfinished[0]))
	}
	return matches[0], nil
}

// uninstallResolved removes an installed version and what must not outlive it:
// its aliases, and the directory of the SDK once no version is left in it.
func uninstallResolved(manager *internal.Manager, name string, source sdk.Removable, version sdk.Version, opts sdk.UninstallOptions) error {
	// If the global scope asks for this version, Uninstall switches it to the
	// first of these that can be used. A version only a project or session asks
	// for is left alone.
	fallbacks := fallbackVersions(source, otherVersions(source.InstalledList(), version))
	uninstallErr := source.UninstallWithOptions(version, opts, fallbacks...)
	if uninstallErr != nil && !errors.Is(uninstallErr, sdk.ErrFilesLeft) && !errors.Is(uninstallErr, sdk.ErrLinksLeft) {
		return uninstallErr
	}
	// An alias must not outlive the version it names.
	if removed, err := manager.RemoveAliasesFor(name, version); err != nil {
		pterm.Printf("%s\n", pterm.LightYellow(fmt.Sprintf("Could not update the aliases of %s@%s: %v", name, version, err)))
	} else if len(removed) > 0 {
		pterm.Printf("Removed the alias(es) %s of %s@%s.\n", strings.Join(removed, ", "), name, version)
	}
	// A version that no longer works keeps its directory: doctor reports it.
	if !source.HasVersionDirs() {
		_ = util.RemoveTree(source.Metadata().SdkInstalledPath)
	}
	return uninstallErr
}

// otherVersions returns the versions other than version.
func otherVersions(versions []sdk.Version, version sdk.Version) []sdk.Version {
	var others []sdk.Version
	for _, v := range versions {
		if v != version {
			others = append(others, v)
		}
	}
	return others
}

// fallbackVersions orders the installed versions that may take over when the
// version in use is uninstalled: installations of a version first, then copies
// made with install --as, which were made for one purpose. Within each, the
// order of remaining is kept.
func fallbackVersions(s sdk.Removable, remaining []sdk.Version) []sdk.Version {
	var versions, copies []sdk.Version
	for _, v := range remaining {
		if inst, err := s.Installation(v); err == nil && inst.Receipt.IsCopy() {
			copies = append(copies, v)
		} else {
			versions = append(versions, v)
		}
	}
	return append(versions, copies...)
}
