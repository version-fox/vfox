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
	"strings"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/shared/printer"
	"github.com/version-fox/vfox/internal/shared/util"
)

var Remove = &cli.Command{
	Name:      "remove",
	Usage:     "Remove one or more plugins",
	ArgsUsage: "<plugin>...",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "yes",
			Aliases: []string{"y"},
			Usage:   "Skip confirmation prompt",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true, several: true}),
	Action:        removeCmd,
	Category:      CategoryPlugin,
}

func removeCmd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args()
	if args.Len() == 0 {
		return cli.Exit("invalid arguments", 1)
	}
	yes := cmd.Bool("yes")

	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	if args.Len() == 1 {
		pluginName := args.First()
		normalizedName := strings.ToLower(pluginName)
		if plugin.IsValidName(normalizedName) && !util.FileExists(plugin.DirPath(manager.RuntimeEnvContext.PathMeta.Shared.Plugins, normalizedName)) {
			return internal.NotFoundError{Msg: fmt.Sprintf("%s not installed", pluginName)}
		}
	}

	pterm.Printf("Removing the following plugins will also remove their installed SDKs: %s\n", strings.Join(args.Slice(), ", "))

	if !yes {
		if util.IsNonInteractiveTerminal() {
			return cli.Exit("Use the -y flag to skip confirmation in non-interactive environments", 1)
		}
		result, _ := printer.Confirm(pterm.DefaultInteractiveConfirm.
			WithTextStyle(&pterm.ThemeDefault.DefaultText).
			WithConfirmStyle(&pterm.ThemeDefault.DefaultText).
			WithRejectStyle(&pterm.ThemeDefault.DefaultText).
			WithDefaultText("Please confirm"), "")
		if !result {
			return cli.Exit("remove canceled", 1)
		}
	}

	return forEachArg(cmd, manager.Remove)
}
