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
	"strings"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

var Uninstall = &cli.Command{
	Name:          "uninstall",
	Aliases:       []string{"un"},
	Usage:         "Uninstall one or more SDK versions",
	ArgsUsage:     "<sdk>@<version>...",
	ShellComplete: completeSdkArg(sdkArg{versions: true, list: true, severalVersions: true}),
	Action:        uninstallCmd,
	Category:      CategorySDK,
}

func uninstallCmd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args()
	if args.Len() <= 1 && args.First() == "" {
		return cli.Exit("sdk name is required", 1)
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	return forEachArg(cmd, func(sdkArg string) error {
		return uninstallVersion(manager, sdkArg)
	})
}

func uninstallVersion(manager *internal.Manager, sdkArg string) error {
	argArr := strings.Split(sdkArg, "@")
	argsLen := len(argArr)
	// An empty version is refused: it must not stand for the one the project pins.
	if argsLen != 2 || argArr[1] == "" {
		return cli.Exit("sdk version is invalid", 1)
	}

	name := strings.ToLower(argArr[0])
	typedVersion := sdk.Version(argArr[1])

	source, err := manager.LookupRemovable(name)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w", name, err)
	}
	resolvedVersion := manager.ResolveVersionName(name, source, typedVersion)
	// Files and links left of a version that is gone are found under the name as
	// typed, but only when nothing is installed under that name or without its "v".
	if !source.HasVersion(resolvedVersion) && source.HasLeftovers(typedVersion) {
		resolvedVersion = typedVersion
	}
	return uninstallResolved(manager, name, source, resolvedVersion)
}

// uninstallResolved removes an installed version and what must not outlive it:
// its aliases, and the directory of the SDK once no version is left in it.
func uninstallResolved(manager *internal.Manager, name string, source sdk.Removable, version sdk.Version) error {
	// If the global scope asks for this version, Uninstall switches it to the
	// first of these that can be used. A version only a project or session asks
	// for is left alone.
	fallbacks := fallbackVersions(source, otherVersions(source.InstalledList(), version))
	uninstallErr := source.Uninstall(version, fallbacks...)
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
