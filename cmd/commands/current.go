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
	"errors"
	"fmt"
	"strings"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/logger"
)

var Current = &cli.Command{
	Name:        "current",
	Aliases:     []string{"c"},
	Usage:       "Show current version of the target SDK",
	ArgsUsage:   "[<sdk-name>]",
	Description: "Show current version of all SDK's if no parameters are passed",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:  "long",
			Usage: "Show the scope and the file that select each version",
		},
		&cli.BoolFlag{
			Name:  "json",
			Usage: "Output the versions as JSON",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true}),
	Action:        currentCmd,
	Category:      CategorySDK,
}

// currentVersion is what `vfox current` reports for an SDK: the version the
// version files ask for first (the selection rule of Sdk.Current), the file it
// was read from and whether it is installed, next to the version `vfox env`
// exports.
type currentVersion struct {
	SDK       string  `json:"sdk"`
	Required  *string `json:"required"`
	Scope     *string `json:"scope"`
	Source    *string `json:"source"`
	Installed bool    `json:"installed"`
	Active    *string `json:"active"`
}

// currentVersionOf reads the versions the way env does (loadToolChain), so
// legacy version files count, and checks them with CheckRuntimeExist: a
// version that only a prefix match would find is not installed, as for env.
// A blank version configures nothing, so the next scope down decides.
func currentVersionOf(chain env.VfoxTomlChain, s sdk.Sdk) currentVersion {
	name := s.Metadata().Name
	current := currentVersion{SDK: name}
	for _, toolConfig := range chain.GetToolConfigsByPriority(name) {
		version := toolConfig.Config.Version
		if strings.TrimSpace(version) == "" {
			continue
		}
		scopeName := toolConfig.Scope.String()
		current.Required, current.Scope = &version, &scopeName
		if toolConfig.Source != "" {
			current.Source = &toolConfig.Source
		}
		current.Installed = s.CheckRuntimeExist(sdk.Version(version))
		break
	}
	if _, _, version, ok := resolveInstalledToolConfig(chain, s, name); ok {
		active := string(version)
		current.Active = &active
	}
	return current
}

// isSystem reports whether the version asked for first is the system version,
// which leaves the SDK to PATH and is current without being installed.
func (c currentVersion) isSystem() bool {
	return c.Required != nil && sdk.Version(*c.Required) == sdk.SystemVersion
}

// notInstalled is the reason a configured version is not current, with the file
// that asks for it if long is set.
func (c currentVersion) notInstalled(long bool) string {
	reason := fmt.Sprintf("%s in %s scope, not installed", *c.Required, *c.Scope)
	if long && c.Source != nil {
		reason += ", " + *c.Source
	}
	return reason
}

// selectedBy is what --long adds to a current version: the scope and the file.
func (c currentVersion) selectedBy(long bool) string {
	if !long || c.Source == nil {
		return ""
	}
	return fmt.Sprintf(" (%s, %s)", *c.Scope, *c.Source)
}

func currentCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Len() > 1 {
		return cli.Exit("usage: vfox current [<sdk>]", 1)
	}
	if cmd.Bool("json") {
		// The JSON goes to cmd.Writer: what plugins print as they load and run goes
		// to stderr.
		restore := redirectStdoutToStderr()
		defer restore()
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	sdkName := cmd.Args().First()
	long := cmd.Bool("long")
	// A legacy version file that cannot be read configures nothing, as before. Keep
	// the failures so that `vfox current <sdk>` can say why it found no version.
	var legacyFailures []*sdk.LegacyFileError
	chain, err := loadToolChainWithLegacyErrors(manager, sdkName, func(_ string, err error) {
		var failure *sdk.LegacyFileError
		if errors.As(err, &failure) {
			legacyFailures = append(legacyFailures, failure)
		}
	}, env.Global, env.Session, env.Project)
	if err != nil {
		// as Sdk.Current did: version files that cannot be read configure nothing
		logger.Debugf("Cannot read the version files: %v\n", err)
		chain = env.NewVfoxTomlChain()
	}
	if sdkName == "" {
		allSdk, err := manager.LoadAllSdkForCurrent()
		if err != nil {
			return err
		}
		versions := make([]currentVersion, 0, len(allSdk))
		for _, s := range allSdk {
			versions = append(versions, currentVersionOf(chain, s))
		}
		if cmd.Bool("json") {
			return writeJSON(cmd, struct {
				SDKs []currentVersion `json:"sdks"`
			}{SDKs: versions})
		}
		for _, current := range versions {
			switch {
			case current.Installed, current.isSystem():
				pterm.Printf("%s -> %s%s\n", current.SDK, pterm.LightGreen(*current.Required), current.selectedBy(long))
			case current.Required != nil:
				pterm.Printf("%s -> N/A (%s)\n", current.SDK, current.notInstalled(long))
			default:
				pterm.Printf("%s -> N/A \n", current.SDK)
			}
		}
		return nil
	}
	source, err := manager.LookupSdk(sdkName)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w", sdkName, err)
	}
	current := currentVersionOf(chain, source)
	if cmd.Bool("json") {
		if err := writeJSON(cmd, struct {
			SDKs []currentVersion `json:"sdks"`
		}{SDKs: []currentVersion{current}}); err != nil {
			return err
		}
		if !current.Installed && !current.isSystem() {
			return cli.Exit("", 1)
		}
		return nil
	}
	if !current.Installed && !current.isSystem() {
		if current.Required != nil {
			return fmt.Errorf("no current version of %s (%s)", sdkName, current.notInstalled(long))
		}
		if len(legacyFailures) > 0 {
			// Skip the legacy file reason when .vfox.toml already names this SDK
			// (e.g. an empty string or a table without version), matching prune.go.
			if projectToml, ok := chain.GetTomlByScope(env.Project); ok && projectToml != nil {
				if _, set := projectToml.GetToolVersion(sdkName); set {
					return fmt.Errorf("no current version of %s", sdkName)
				}
			}
			failure := legacyFailures[0]
			if reason := failure.Reason(); reason != "" {
				return fmt.Errorf("no current version of %s (%s could not be read: %s)", sdkName, failure.Filename, reason)
			}
			return fmt.Errorf("no current version of %s (%s could not be read)", sdkName, failure.Filename)
		}
		return fmt.Errorf("no current version of %s", sdkName)
	}
	pterm.Println("->", pterm.LightGreen(*current.Required)+current.selectedBy(long))
	return nil
}
