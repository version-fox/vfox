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

package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// usageLine returns the line after the USAGE heading of a help text.
func usageLine(help string) string {
	lines := strings.Split(help, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "USAGE:" && i+1 < len(lines) {
			return strings.TrimSpace(lines[i+1])
		}
	}
	return ""
}

// helpOf runs `vfox <name> --help` through the registered root command and
// returns what it printed.
func helpOf(t *testing.T, name string) string {
	t.Helper()
	var out bytes.Buffer
	c := newCmd()
	c.app.Writer = &out
	c.app.ErrWriter = &out
	if err := c.app.Run(context.Background(), []string{"vfox", name, "--help"}); err != nil {
		t.Fatalf("vfox %s --help: %v", name, err)
	}
	return out.String()
}

// argumentsOfCommand is the argument part of the USAGE line of each registered
// command that takes arguments.
var argumentsOfCommand = map[string]string{
	"add":          "<plugin-name> [<plugin-name2>...] | --link <dir> [<name>]",
	"cd":           "[<sdk-name>]",
	"config":       "[<key>] [<value>]",
	"install":      "<sdk-name>[@<version>]...",
	"latest":       "<sdk>[@<request>]",
	"list":         "[<sdk-name>]",
	"remove":       "<plugin>...",
	"search":       "<sdk-name> [...optionArgs]",
	"uninstall":    "<sdk>@<version>...",
	"unuse":        "<sdk>...",
	"update":       "[<plugin-name>]",
	"use":          "<sdk-name>[@<version>]...",
	"current":      "[<sdk-name>]",
	"activate":     "<shell> [<config-dir>]",
	"info":         "<sdk>[@<version>]",
	"include-path": "<sdk>[@<version>]",
	"lib-path":     "<sdk>[@<version>]",
	"link":         "<sdk>@<version> <path> | --detect <sdk>",
	"doctor":       "[<sdk>[@<version>]]",
	"migrate":      "<path>",
	"prune":        "[<sdk>...]",
	"exec":         "<sdk>[@<version>]... -- <command> [args...] | <sdk>[@<version>] <command> [args...] | -- <command> [args...]",
}

// commandsWithoutArguments take no argument, so their USAGE line ends with the
// options. Add a command here only when it really takes none.
var commandsWithoutArguments = map[string]bool{
	"available": true,
	"env":       true,
	"lock":      true,
	"upgrade":   true,
	"alias":     true,
	"plugin":    true,
}

// Every registered command has to be listed in one of the two tables above, so
// a command added later without ArgsUsage fails this test.
func TestCommandsUsageLineNamesArguments(t *testing.T) {
	for _, command := range newCmd().app.Commands {
		name := command.Name
		if commandsWithoutArguments[name] {
			help := helpOf(t, name)
			// alias and plugin have subcommands, so their USAGE line names [command] instead.
			if got := usageLine(help); !strings.HasPrefix(got, "vfox "+name+" ") || strings.Contains(got, "<") {
				t.Errorf("%s: USAGE line = %q, want no argument after the options\n%s", name, got, help)
			}
			continue
		}
		args, ok := argumentsOfCommand[name]
		if !ok {
			t.Errorf("command %q is registered but not listed in this test; add its arguments to argumentsOfCommand or commandsWithoutArguments", name)
			continue
		}
		help := helpOf(t, name)
		if got, want := usageLine(help), "vfox "+name+" [options] "+args; got != want {
			t.Errorf("%s: USAGE line = %q, want %q\n%s", name, got, want, help)
		}
	}
}

// The --session flag of use says what it does and nothing about a default.
func TestUseHelpSessionFlagText(t *testing.T) {
	var line string
	for _, l := range strings.Split(helpOf(t, "use"), "\n") {
		if strings.Contains(l, "--session") {
			line = l
			break
		}
	}
	if line == "" {
		t.Fatal("vfox use --help has no --session flag")
	}
	if !strings.Contains(line, "Used with the current shell session") || strings.Contains(line, "(default)") {
		t.Errorf("--session help line = %q, want the usage without \"(default)\"", line)
	}
}
