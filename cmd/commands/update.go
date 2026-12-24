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
	"os"
	"strings"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
)

const allFlag = "all"

var Update = &cli.Command{
	Name:  "update",
	Usage: "Update specified plugin, use --all/-a to update all installed plugins",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    allFlag,
			Aliases: []string{"a"},
			Usage:   "all plugins flag",
		},
	},
	Action:   updateCmd,
	Category: CategoryPlugin,
}

func updateCmd(ctx context.Context, cmd *cli.Command) error {
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	if !cmd.Bool(allFlag) {
		args := cmd.Args()
		l := args.Len()
		if l < 1 {
			return cli.Exit("invalid arguments", 1)
		}

		return manager.Update(args.First())
	}

	sdks, err := manager.LoadAllSdk()
	if err != nil {
		return cli.Exit(err.Error(), 1)
	}
	errOut := cmd.ErrWriter
	if errOut == nil {
		errOut = os.Stderr
	}

	var failed []string
	for index, s := range sdks {
		sdkName := s.Metadata().Name
		pterm.Printf("[%s/%d]: Updating %s plugin...\n", pterm.Green(index+1), len(sdks), pterm.Green(sdkName))
		if err := manager.Update(sdkName); err != nil {
			_, _ = fmt.Fprintf(errOut, "Update plugin(%s) failed: %s\n", sdkName, err)
			failed = append(failed, sdkName)
		}
	}
	if len(failed) == 1 {
		return fmt.Errorf("failed to update plugin: %s", failed[0])
	}
	if len(failed) > 1 {
		return fmt.Errorf("failed to update plugins: %s", strings.Join(failed, ", "))
	}
	return nil
}
