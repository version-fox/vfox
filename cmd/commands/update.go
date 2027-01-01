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
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/util"
)

const (
	allFlag   = "all"
	checkFlag = "check"
)

var Update = &cli.Command{
	Name:      "update",
	Usage:     "Update specified plugin, use --all/-a to update all installed plugins",
	ArgsUsage: "[<plugin-name>]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    allFlag,
			Aliases: []string{"a"},
			Usage:   "all plugins flag",
		},
		&cli.BoolFlag{
			Name:  checkFlag,
			Usage: "Show which plugins have a newer release, without updating them",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true}),
	Action:        updateCmd,
	Category:      CategoryPlugin,
}

func updateCmd(ctx context.Context, cmd *cli.Command) error {
	// One plugin or --all: a second name was dropped without a word.
	if n := cmd.Args().Len(); n > 1 || (n > 0 && cmd.Bool(allFlag)) {
		return cli.Exit("usage: vfox update [--check] <plugin-name> | --all", 1)
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	if cmd.Bool(checkFlag) {
		return checkUpdates(cmd, manager)
	}
	if cmd.Bool(allFlag) {
		if sdks, err := manager.LoadAllSdk(); err == nil {
			var (
				index int
				total = len(sdks)
			)
			for _, s := range sdks {
				sdkName := s.Metadata().Name
				index++
				// Updating would replace the link with the registry copy.
				if env.IsDirSymlink(s.Metadata().PluginInstalledPath) {
					pterm.Printf("[%s/%d]: Skipped %s plugin, its directory is a link\n", pterm.Green(index), total, pterm.Green(sdkName))
					continue
				}
				pterm.Printf("[%s/%d]: Updating %s plugin...\n", pterm.Green(index), total, pterm.Green(sdkName))
				if err = manager.Update(sdkName); err != nil {
					pterm.Println(fmt.Sprintf("Update plugin(%s) failed, %s", sdkName, err.Error()))
				}
			}
		} else {
			return cli.Exit(err.Error(), 1)
		}
	} else {
		args := cmd.Args()
		l := args.Len()
		if l < 1 {
			return cli.Exit("invalid arguments", 1)
		}

		return manager.Update(args.First())
	}
	return nil
}

// checkUpdates prints a line for each plugin that `vfox update` with the same
// arguments is about, and for those that do not load. A lookup that fails does
// not stop the others, but makes the exit status 1.
func checkUpdates(cmd *cli.Command, manager *internal.Manager) error {
	var names []string
	if cmd.Bool(allFlag) {
		names = manager.PluginNames()
	} else {
		name := cmd.Args().First()
		if name == "" {
			return cli.Exit("invalid arguments", 1)
		}
		if _, err := manager.LookupRemovable(name); err != nil {
			return fmt.Errorf("%s plugin not installed", name)
		}
		names = []string{name}
	}
	failed := false
	table := tabwriter.NewWriter(cmd.Writer, 0, 0, 4, ' ', 0)
	for _, name := range names {
		check, err := manager.CheckUpdate(name)
		failed = failed || err != nil
		printUpdateCheck(table, check, err)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if failed {
		return cli.Exit("", 1)
	}
	return nil
}

func printUpdateCheck(out io.Writer, check internal.UpdateCheck, err error) {
	version := check.Version
	if version == "" {
		version = "unknown"
	}
	var result string
	switch {
	case err != nil:
		// The error about an incompatible plugin has coloured text and starts
		// with "check failed: " itself.
		result = "check failed: " + strings.TrimPrefix(pterm.RemoveColorFromString(err.Error()), "check failed: ")
	case check.Linked:
		result = "skipped: its directory is a link"
	case check.Newer():
		result = "-> " + check.Latest
	case check.Latest != "":
		result = "latest"
	case check.HasUpdateUrl:
		result = "cannot check: no manifest (updateUrl)"
	default:
		result = "cannot check: not in the registry and no manifestUrl"
	}
	// The versions are what the plugin and the manifest say they are.
	_, _ = fmt.Fprintf(out, "%s\t%s\t%s\n", check.Name, util.WithoutControls(version), util.WithoutControls(result))
}
