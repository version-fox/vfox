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
	"io"
	"strings"
	"unicode"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
)

var Available = &cli.Command{
	Name:     "available",
	Usage:    "Show all available plugins",
	Action:   availableCmd,
	Category: CategoryPlugin,
	Flags: []cli.Flag{
		&cli.BoolFlag{Name: "long", Usage: "Show plugin descriptions from the registry"},
	},
}

func availableCmd(ctx context.Context, cmd *cli.Command) error {
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	available, err := manager.Available()
	if err != nil {
		return err
	}
	return printAvailable(cmd.Writer, available, cmd.Bool("long"))
}

// printAvailable prints one plugin per line, in a fixed layout: two spaces, the
// name padded to a common width, a mark telling whether the plugin is official,
// and the homepage. The Clink completion script, internal/shell/clink_vfox.lua,
// reads the plugin names from these lines; clink_format_test.go locks the layout.
func printAvailable(w io.Writer, available internal.RegistryIndex, long bool) error {
	if _, err := fmt.Fprintf(w, "%s\n\n", pterm.Bold.Sprint("AVAILABLE PLUGINS")); err != nil {
		return err
	}

	maxNameLen := 0
	for _, item := range available {
		if len(item.Name) > maxNameLen {
			maxNameLen = len(item.Name)
		}
	}
	nameWidth := maxNameLen + 2

	for _, item := range available {
		isOfficial := strings.HasPrefix(item.Homepage, "https://github.com/version-fox/")

		official := pterm.LightRed("✗")
		if isOfficial {
			official = pterm.LightGreen("✓")
		}

		nameCol := fmt.Sprintf("%-*s", nameWidth, item.Name)
		homepage := pterm.FgLightWhite.Sprint(item.Homepage)
		if long {
			description := strings.Join(strings.FieldsFunc(item.Desc, func(r rune) bool {
				return unicode.IsSpace(r) || unicode.IsControl(r)
			}), " ")
			if description != "" {
				homepage += "  " + description
			}
		}
		// Write descriptions literally, outside the PTerm formatting calls.
		if _, err := fmt.Fprintf(w, "  %s %s  %s\n", pterm.FgCyan.Sprint(nameCol), official, homepage); err != nil {
			return err
		}
	}

	_, err := fmt.Fprintf(w, "\n  %s\n", pterm.FgGray.Sprint("Use 'vfox add <plugin>' to install"))
	return err
}
