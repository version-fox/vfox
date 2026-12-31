// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package commands

import (
	"context"
	"fmt"
	"os"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/shell"
)

var Cd = &cli.Command{
	Name:      "cd",
	Usage:     "Launch a shell in the VFOX_HOME or SDK directory",
	ArgsUsage: "[<sdk-name>]",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "plugin",
			Aliases: []string{"p"},
			Usage:   "Launch a shell in the plugin directory",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true}),
	Action:        cdCmd,
}

func cdCmd(ctx context.Context, cmd *cli.Command) error {
	var dir string

	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	if cmd.Args().Len() == 0 {
		dir = manager.RuntimeEnvContext.PathMeta.Shared.Root
	} else {
		sdkName := cmd.Args().First()
		sdk, err := manager.LookupSdk(sdkName)
		if err != nil {
			return err
		}
		if cmd.Bool("plugin") {
			dir = sdk.Metadata().PluginInstalledPath
		} else {
			current := cdVersion(manager, sdkName, sdk)
			if current == "" {
				return fmt.Errorf("no current version of %s", sdkName)
			}
			sdkPackage, err := sdk.GetRuntimePackage(current)
			if err != nil {
				return err
			}
			dir = sdkPackage.Path
		}
	}

	err = os.Chdir(dir)
	if err != nil {
		return err
	}
	return shell.Open(os.Getppid())
}
