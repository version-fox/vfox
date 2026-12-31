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

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/sdk"
)

// Latest prints the version an install would give, for scripts.
var Latest = &cli.Command{
	Name:          "latest",
	Usage:         "Show the version that install would pick, without installing it",
	ArgsUsage:     "<sdk>[@<request>]",
	Description:   "Without @<request>, the newest version that is not marked as a pre-release. With one, such as nodejs@22, the version the plugin resolves it to.",
	ShellComplete: completeSdkArg(sdkArg{name: true}),
	Action:        latestCmd,
	Category:      CategorySDK,
}

func latestCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() != 1 {
		return cli.Exit("invalid arguments", 1)
	}
	name, typed, pinned := strings.Cut(cmd.Args().First(), "@")
	if name == "" || (pinned && typed == "") || strings.Contains(typed, "@") {
		return cli.Exit("invalid arguments", 1)
	}
	// The version is all that stdout gets: what plugins print as they load and
	// run, and --debug lines, go to stderr.
	stdout := os.Stdout
	restore := redirectStdoutToStderr()
	defer restore()
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	source, err := manager.LookupSdk(name)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w", name, err)
	}
	version, err := latestVersion(source, name, sdk.Version(typed))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, version)
	return err
}

// latestVersion reads request as install does, so aliases are not resolved, and
// returns the version install would ask for.
func latestVersion(source sdk.Sdk, name string, request sdk.Version) (sdk.Version, error) {
	switch request = sdk.StripVersionPrefix(source, request); request {
	case sdk.SystemVersion:
		return "", systemVersionError("look up", name)
	case "", "latest":
		available, err := source.Available([]string{})
		if err != nil {
			return "", fmt.Errorf("failed to get available versions for %s: %w", name, err)
		}
		// A plugin can list an entry without a version, which install fails on too.
		version, ok := sdk.LatestAvailable(available)
		if !ok || version == "" {
			return "", fmt.Errorf("no available versions for %s", name)
		}
		return version, nil
	}
	version, err := source.ResolveRequest(request, nil)
	if err != nil {
		return "", fmt.Errorf("%s@%s: %w", name, request, err)
	}
	return version, nil
}
