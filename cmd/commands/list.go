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
	"sort"
	"strings"

	"github.com/pterm/pterm"
	"github.com/pterm/pterm/putils"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/sdk"
)

var List = &cli.Command{
	Name:      "list",
	Aliases:   []string{"ls"},
	Usage:     "List all versions of the target SDK",
	ArgsUsage: "[<sdk-name>]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  "json",
			Usage: "Output the versions as JSON",
		},
		&cli.BoolFlag{
			Name:  "outdated",
			Usage: "Show which versions in use are behind",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true}),
	Action:        listCmd,
	Category:      CategorySDK,
}

// listedSDK is an added SDK in `vfox list --json`, with its installed versions
// in the order of the text output.
type listedSDK struct {
	SDK      string          `json:"sdk"`
	Versions []listedVersion `json:"versions"`
}

// listedVersion is an installed version in `vfox list --json`: what its label
// says in the text output. The current version is left to `vfox current --json`.
type listedVersion struct {
	Version  string     `json:"version"`
	Origin   sdk.Origin `json:"origin"`
	Target   *string    `json:"target"`   // where a linked version leads to
	Resolved *string    `json:"resolved"` // the version a copy made with install --as is a copy of
	Aliases  []string   `json:"aliases"`
}

func listCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() > 1 {
		return cli.Exit("usage: vfox list [<sdk>]", 1)
	}
	if cmd.Bool("outdated") {
		return listOutdated(cmd)
	}
	if cmd.Bool("json") {
		// The JSON goes to cmd.Writer: what plugins print as they load goes to stderr.
		restore := redirectStdoutToStderr()
		defer restore()
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	sdkName := cmd.Args().First()
	if sdkName == "" {
		allSdk, err := manager.LoadAllSdk()
		if err != nil {
			return err
		}
		if cmd.Bool("json") {
			return writeInstalledSdks(cmd, allSdk, manager.AliasesFor)
		}
		if len(allSdk) == 0 {
			return fmt.Errorf("you don't have any sdk installed yet")
		}
		printInstalledSdks(allSdk, manager.AliasesFor)
		return nil
	}
	source, err := manager.LookupSdk(sdkName)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w", sdkName, err)
	}
	if cmd.Bool("json") {
		return writeInstalledSdks(cmd, []sdk.Sdk{source}, manager.AliasesFor)
	}
	current := currentVersionForSDK(manager, sdkName, source)
	list := source.InstalledList()
	if len(list) == 0 {
		return fmt.Errorf("no available version")
	}
	aliases := aliasesByVersion(manager.AliasesFor(sdkName))
	for _, version := range list {
		label := versionLabel(source, version, aliases)
		if current.Installed && string(version) == *current.Required {
			pterm.Println("->", label, pterm.LightGreen("<— current"))
		} else {
			pterm.Println("->", label)
		}
	}
	return nil
}

// aliasesByVersion turns alias -> version into version -> sorted aliases.
func aliasesByVersion(aliases map[string]string) map[string][]string {
	byVersion := make(map[string][]string)
	for alias, version := range aliases {
		byVersion[version] = append(byVersion[version], alias)
	}
	for _, names := range byVersion {
		sort.Strings(names)
	}
	return byVersion
}

// versionLabel is how `vfox list` shows a version: its name, where it is linked
// to if it is a link, and the aliases it has.
func versionLabel(s sdk.Sdk, version sdk.Version, aliases map[string][]string) string {
	origin, target, resolved := versionSource(s, version)
	return formatVersionLabel(version, origin, target, resolved, aliases[string(version)])
}

// versionSource is how a version got here, where it leads to if it is a link, and
// the version its receipt says it resolved to, which is "" when there is none.
func versionSource(s sdk.Sdk, version sdk.Version) (origin sdk.Origin, target, resolved string) {
	installation, err := s.Installation(version)
	if err != nil {
		return sdk.OriginInstalled, "", ""
	}
	if installation.Receipt != nil {
		resolved = installation.Receipt.Resolved
	}
	return installation.Origin, installation.Target, resolved
}

// listedVersionOf holds what formatVersionLabel shows: a target only for a linked
// version, and a resolved version only when it differs from the name.
func listedVersionOf(s sdk.Sdk, version sdk.Version, aliases map[string][]string) listedVersion {
	origin, target, resolved := versionSource(s, version)
	listed := listedVersion{Version: string(version), Origin: origin, Aliases: []string{}}
	if origin == sdk.OriginLinked && target != "" {
		listed.Target = &target
	}
	if resolved != "" && resolved != string(version) {
		listed.Resolved = &resolved
	}
	listed.Aliases = append(listed.Aliases, aliases[string(version)]...)
	return listed
}

// writeInstalledSdks prints the SDKs with their installed versions as JSON.
// aliasesFor returns the aliases of an SDK as alias -> version.
func writeInstalledSdks(cmd *cli.Command, sdks []sdk.Sdk, aliasesFor func(sdkName string) map[string]string) error {
	listed := make([]listedSDK, 0, len(sdks))
	for _, s := range sdks {
		entry := listedSDK{SDK: s.Metadata().Name, Versions: []listedVersion{}}
		aliases := aliasesByVersion(aliasesFor(entry.SDK))
		for _, version := range s.InstalledList() {
			entry.Versions = append(entry.Versions, listedVersionOf(s, version, aliases))
		}
		listed = append(listed, entry)
	}
	return writeJSON(cmd, struct {
		SDKs []listedSDK `json:"sdks"`
	}{SDKs: listed})
}

// formatVersionLabel shows a copy made with install --as next to the version it is a
// copy of, as "3.12-db (3.12.7)"; resolved is that version, or "" for anything else.
func formatVersionLabel(version sdk.Version, origin sdk.Origin, target, resolved string, aliases []string) string {
	label := string(version)
	if resolved != "" && resolved != string(version) {
		label += " (" + resolved + ")"
	}
	if origin == sdk.OriginLinked {
		label += " (linked"
		if target != "" {
			label += " → " + target
		}
		label += ")"
	}
	if len(aliases) > 0 {
		label += " [alias: " + strings.Join(aliases, ", ") + "]"
	}
	return label
}

// printInstalledSdks prints a tree of the SDKs with their installed versions.
// The Clink completion script, internal/shell/clink_vfox.lua, reads the SDK
// names and the versions from the lines of the tree; clink_format_test.go locks
// the layout. aliasesFor returns the aliases of an SDK as alias -> version.
func printInstalledSdks(allSdk []sdk.Sdk, aliasesFor func(sdkName string) map[string]string) {
	tree := pterm.LeveledList{}

	for _, s := range allSdk {
		name := s.Metadata().Name
		tree = append(tree, pterm.LeveledListItem{Level: 0, Text: name})
		aliases := aliasesByVersion(aliasesFor(name))
		for _, version := range s.InstalledList() {
			tree = append(tree, pterm.LeveledListItem{Level: 1, Text: versionLabel(s, version, aliases)})
		}
	}
	// Generate tree from LeveledList.
	root := putils.TreeFromLeveledList(tree)
	root.Text = "All installed sdk versions"
	// Render TreePrinter
	_ = pterm.DefaultTree.WithRoot(root).Render()
}
