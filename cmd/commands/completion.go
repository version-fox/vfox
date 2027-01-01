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
	"maps"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/sdk"
)

// sdkArg says what shell completion offers for an argument of a command: the first
// one, or each one with list.
type sdkArg struct {
	name            bool // <sdk>
	versions        bool // <sdk>@<version>, installed versions and aliases
	installedByVfox bool // with versions: neither linked versions nor aliases
	system          bool // <sdk>@system
	installedOnly   bool // only SDKs with an installed version
	available       bool // <sdk>@<version>, versions from the cache of the Available hook, and <sdk>@latest
	list            bool // later arguments too, without the SDKs already given
	severalVersions bool // with list: other versions of an SDK already given too
}

// completeSdkArg completes a flag, or the arguments of a command that arg says.
// A shell asks at every Tab and offers what is printed: it reads directories and the
// config only, loads no plugin, writes nothing and reports no error.
func completeSdkArg(arg sdkArg) cli.ShellCompleteFunc {
	return func(ctx context.Context, cmd *cli.Command) {
		if last := lastCompletedWord(cmd); strings.HasPrefix(last, "-") {
			name, _, hasValue := strings.Cut(last, "=") // --ignore=x is a finished flag
			flag := findFlag(cmd, name)
			if flag == nil {
				// A flag that is being typed. The view without a parent makes cli
				// read the words as typed, and offers no help command.
				cli.DefaultCompleteWithFlags(ctx, &cli.Command{Flags: cmd.Flags, Writer: cmd.Root().Writer})
				return
			}
			if _, ok := flag.(*cli.BoolFlag); !ok && !hasValue {
				return // its value comes next
			}
		}
		// Commands that skip flag parsing have their flags among the arguments.
		given := slices.DeleteFunc(cmd.Args().Slice(), func(word string) bool { return strings.HasPrefix(word, "-") })
		if len(given) > 0 && !arg.list {
			return
		}
		// install --all takes no SDK, and install --as takes one.
		if arg.available && (cmd.Bool("all") || cmd.IsSet("as") && len(given) > 0) {
			return
		}
		manager, err := internal.NewReadOnlySdkManager()
		if err != nil {
			return
		}
		defer manager.Close()
		// A plugin can list a version twice, or list latest itself: offer each
		// once, and no word that is given already.
		offered := make(map[string]bool)
		for i, word := range given {
			name, version, pinned := strings.Cut(word, "@")
			given[i] = strings.ToLower(name)
			if pinned {
				offered[given[i]+"@"+version] = true
			} else {
				offered[given[i]] = true
			}
		}
		for _, candidate := range sdkCandidates(manager, arg) {
			if name, _ := parseSdkArg(candidate); !arg.severalVersions && slices.Contains(given, name) {
				continue
			}
			if offered[candidate] {
				continue
			}
			offered[candidate] = true
			_, _ = fmt.Fprintln(cmd.Root().Writer, candidate)
		}
	}
}

// lastCompletedWord returns the word before --generate-shell-completion.
func lastCompletedWord(cmd *cli.Command) string {
	raw := execRawArgs(cmd)
	if len(raw) < 2 {
		return ""
	}
	return raw[len(raw)-2]
}

// findFlag returns the flag of cmd or of vfox itself that word is, spelled as in
// the help: -g or --global. --g is the start of a longer one.
func findFlag(cmd *cli.Command, word string) cli.Flag {
	name := strings.TrimLeft(word, "-")
	if dashes := len(word) - len(name); dashes != min(len(name), 2) {
		return nil
	}
	for _, flag := range slices.Concat(cmd.Flags, cmd.Root().Flags) {
		if slices.Contains(flag.Names(), name) {
			return flag
		}
	}
	return nil
}

func sdkCandidates(manager *internal.Manager, arg sdkArg) []string {
	var candidates []string
	for _, name := range manager.PluginNames() {
		var versions []sdk.Version
		if arg.versions || arg.installedOnly {
			versions = sdk.InstalledVersions(manager.RuntimeEnvContext, name)
		}
		if arg.installedOnly && len(versions) == 0 {
			continue
		}
		if arg.name {
			candidates = append(candidates, name)
		}
		if arg.versions {
			for _, version := range versions {
				if arg.installedByVfox && sdk.IsLinkedVersion(manager.RuntimeEnvContext, name, version) {
					continue
				}
				candidates = append(candidates, name+"@"+string(version))
			}
			for _, alias := range slices.Sorted(maps.Keys(manager.AliasesFor(name))) {
				// The config is edited by hand too. An installed version wins over
				// an alias of the same name.
				if !arg.installedByVfox && sdk.ValidVersionName(alias) && !slices.Contains(versions, sdk.Version(alias)) {
					candidates = append(candidates, name+"@"+alias)
				}
			}
		}
		if arg.available {
			for _, version := range sdk.CachedAvailableVersions(manager.RuntimeEnvContext, name) {
				candidates = append(candidates, name+"@"+string(version))
			}
			candidates = append(candidates, name+"@latest")
		}
		if arg.system {
			candidates = append(candidates, name+"@"+string(sdk.SystemVersion))
		}
	}
	return candidates
}
