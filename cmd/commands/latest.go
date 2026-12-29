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
	"errors"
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
	Usage:         "Show the version that an install would give, without installing it",
	ArgsUsage:     "<sdk>[@<version>]",
	Description:   "Without @<version>, the version is the one that `vfox install <sdk>@latest` installs. With it, it is the one the plugin resolves the request to, such as the newest 22.x for 22 if the plugin supports that.",
	ShellComplete: completeSdkArg(sdkArg{name: true}),
	Action:        latestCmd,
	Category:      CategorySDK,
}

func latestCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() != 1 {
		return cli.Exit("usage: vfox latest <sdk>[@<version>]", 1)
	}
	name, typed, pinned := strings.Cut(cmd.Args().First(), "@")
	if name == "" || (pinned && typed == "") || strings.Contains(typed, "@") {
		return cli.Exit("usage: vfox latest <sdk>[@<version>]", 1)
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

	// Unlike install, this never adds a plugin that is missing.
	s, err := manager.LookupSdk(name)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w", name, err)
	}
	version, err := latestVersion(s, sdk.Version(typed))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	_, err = fmt.Fprintln(stdout, version)
	return err
}

// latestVersion is the version `vfox install` would install for what was typed
// after "@", which it reads as install does: an alias is not resolved.
func latestVersion(s sdk.Sdk, typed sdk.Version) (sdk.Version, error) {
	request := sdk.StripVersionPrefix(s, typed)
	switch request {
	case sdk.SystemVersion:
		return "", fmt.Errorf("%q is reserved and leaves the SDK to PATH, so it has no latest version", request)
	case "", "latest":
		available, err := s.Available([]string{})
		if err != nil {
			return "", fmt.Errorf("failed to get available versions: %w", err)
		}
		version, ok := sdk.LatestAvailable(available)
		if !ok || version == "" {
			return "", errors.New("no available versions")
		}
		return version, nil
	}
	return s.ResolveRequest(request)
}
