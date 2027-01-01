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

package cmd

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/cmd/commands"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/shared/logger"
)

func Execute(args []string) {
	newCmd().Execute(args)
}

type cmd struct {
	app     *cli.Command
	version string
}

func (c *cmd) Execute(args []string) {
	if isCompletionAfterSeparator(args) {
		return
	}
	if c.app.Metadata == nil {
		c.app.Metadata = make(map[string]any, 1)
	}
	c.app.Metadata["rawArgs"] = args
	if err := c.app.Run(context.Background(), args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// isCompletionAfterSeparator reports whether a shell asks for completions on a
// line that holds "--". There urfave/cli drops the flag and runs the command,
// so pressing Tab would do what was being typed. Nothing is completed instead.
func isCompletionAfterSeparator(args []string) bool {
	last := len(args) - 1
	return last >= 0 && args[last] == "--generate-shell-completion" && slices.Contains(args[:last], "--")
}

func newCmd() *cmd {
	version := internal.RuntimeVersion
	cli.VersionFlag = &cli.BoolFlag{
		Name:    "version",
		Aliases: []string{"v", "V"},
		Usage:   "print version",
		Action: func(ctx context.Context, cmd *cli.Command, b bool) error {
			println(version)
			return nil
		},
	}

	app := &cli.Command{}
	app.EnableShellCompletion = true
	app.Name = "vfox"
	app.Usage = "vfox is a tool for runtime version management."
	app.UsageText = "vfox [command] [command options]"
	app.Copyright = "Copyright 2027 Han Li. All rights reserved."
	app.Version = version
	app.Description = "vfox is a cross-platform version manager, extendable via plugins. It allows you to quickly install and switch between different environment you need via the command line."
	app.Suggest = true
	app.ShellComplete = completeCommand

	debugFlags := &cli.BoolFlag{
		Name:  "debug",
		Usage: "show debug information",
		Action: func(ctx context.Context, cmd *cli.Command, b bool) error {
			if b {
				logger.SetLevel(logger.DebugLevel)
			} else {
				logger.SetLevel(logger.InfoLevel)
			}
			return nil
		},
	}

	app.Flags = []cli.Flag{
		debugFlags,
	}
	app.Commands = []*cli.Command{
		commands.Info,
		commands.Install,
		commands.Current,
		commands.IncludePath,
		commands.LibPath,
		commands.Use,
		commands.Unuse,
		commands.List,
		commands.Uninstall,
		commands.Prune,
		commands.Lock,
		commands.Link,
		commands.Alias,
		commands.Doctor,
		commands.Available,
		commands.Search,
		commands.Latest,
		commands.Update,
		commands.Upgrade,
		commands.Remove,
		commands.Add,
		commands.Plugin,
		commands.Activate,
		commands.Env,
		commands.Config,
		commands.Migrate,
		commands.Exec,
		commands.Cd,
	}
	for _, command := range app.Commands {
		if command.ShellComplete == nil {
			command.ShellComplete = completeCommand
		}
	}

	return &cmd{app: app, version: version}
}
