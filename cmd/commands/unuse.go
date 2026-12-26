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
	"runtime"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
)

var Unuse = &cli.Command{
	Name:      "unuse",
	Usage:     "Unset the versions of one or more SDKs",
	ArgsUsage: "<sdk>...",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "global",
			Aliases: []string{"g"},
			Usage:   "Unset from the global environment",
		},
		&cli.BoolFlag{
			Name:    "project",
			Aliases: []string{"p"},
			Usage:   "Unset from the current directory",
		},
		&cli.BoolFlag{
			Name:    "session",
			Aliases: []string{"s"},
			Usage:   "Unset from the current shell session",
		},
	},
	Action:   unuseCmd,
	Category: CategorySDK,
}

func resolveUnuseScope(scope env.UseScope, hookEnv bool, goos string) (env.UseScope, error) {
	if scope != env.Session || hookEnv {
		return scope, nil
	}
	if goos == "windows" {
		pterm.Printf("Warning: The current shell lacks hook support. Switching to global scope automatically.\n")
		return env.Global, nil
	}
	return scope, fmt.Errorf("vfox requires hook support. Please ensure vfox is properly initialized with 'vfox activate'")
}

func unuseCmd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args()
	if args.Len() <= 1 && args.First() == "" {
		return fmt.Errorf("invalid parameter. format: <sdk-name>")
	}

	scope := env.Session
	if cmd.Bool("global") {
		scope = env.Global
	} else if cmd.Bool("project") {
		scope = env.Project
	}

	scope, err := resolveUnuseScope(scope, env.IsHookEnv(), runtime.GOOS)
	if err != nil {
		return err
	}

	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	return forEachArg(cmd, func(sdkName string) error {
		source, err := manager.LookupRemovable(sdkName)
		if err != nil {
			return fmt.Errorf("%s not supported, error: %w", sdkName, err)
		}
		return source.Unuse(scope)
	})
}
