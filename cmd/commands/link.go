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
	"os"
	"path/filepath"
	"strings"

	"github.com/pterm/pterm"
	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/printer"
	"github.com/version-fox/vfox/internal/shared/util"
)

var Link = &cli.Command{
	Name:      "link",
	Aliases:   []string{"ln"},
	Usage:     "Use an SDK that is already on this machine as a version",
	ArgsUsage: "<sdk>@<version> <path> | --detect <sdk>",
	Flags: []cli.Flag{
		&cli.BoolFlag{
			Name:    "force",
			Aliases: []string{"f"},
			Usage:   "Point an already linked version to a different directory",
		},
		&cli.BoolFlag{
			Name:  "detect",
			Usage: "Let the plugin look for SDKs on this machine and link what it finds",
		},
		&cli.BoolFlag{
			Name:    "yes",
			Aliases: []string{"y"},
			Usage:   "With --detect, link everything found without asking",
		},
	},
	ShellComplete: completeSdkArg(sdkArg{name: true}),
	Action:        linkCmd,
	Category:      CategorySDK,
}

func linkCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Bool("detect") {
		return linkDetected(cmd)
	}
	if cmd.Args().Len() != 2 {
		return cli.Exit("usage: vfox link <sdk>@<version> <path>", 1)
	}
	name, version, err := parseLinkSpec(cmd.Args().Get(0))
	if err != nil {
		return err
	}
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	source, err := manager.LookupSdk(name)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w (add its plugin first: vfox add %s)", name, err, name)
	}
	// An alias of the same name would stop working once the link is there.
	if err := manager.CheckNotAlias(name, version); err != nil {
		return err
	}
	return source.Link(version, cmd.Args().Get(1), sdk.LinkOptions{Force: cmd.Bool("force")})
}

// parseLinkSpec splits <sdk>@<version>. The version is used exactly as written:
// it is a name the user picks, not something the plugin resolves.
func parseLinkSpec(spec string) (string, sdk.Version, error) {
	name, version, ok := strings.Cut(spec, "@")
	if !ok || name == "" || version == "" || strings.Contains(version, "@") {
		return "", "", fmt.Errorf("invalid parameter %q. format: <sdk-name>@<version>", spec)
	}
	return strings.ToLower(name), sdk.Version(version), nil
}

func linkDetected(cmd *cli.Command) error {
	if cmd.Args().Len() != 1 {
		return cli.Exit("usage: vfox link --detect <sdk>", 1)
	}
	name := strings.ToLower(cmd.Args().First())
	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()

	source, err := manager.LookupSdk(name)
	if err != nil {
		return fmt.Errorf("%s not supported, error: %w (add its plugin first: vfox add %s)", name, err, name)
	}
	found, unusable, err := source.Detect()
	if errors.Is(err, sdk.ErrDetectNotSupported) {
		return fmt.Errorf("%s: %w", name, err)
	}
	if err != nil {
		return err
	}

	candidates, skipped := detectCandidates(source, found, manager.AliasesFor(name), vfoxDirectories(manager.RuntimeEnvContext.PathMeta))
	skipped = append(unusable, skipped...)
	for _, line := range skipped {
		pterm.Println(pterm.LightYellow("Skipping " + line))
	}
	if len(candidates) == 0 {
		pterm.Println("No new " + name + " installations found.")
		return nil
	}
	pterm.Println("Found:")
	for _, candidate := range candidates {
		line := fmt.Sprintf("  %s@%s  %s", name, candidate.Version, candidate.Path)
		if candidate.Note != "" {
			line += "  (" + candidate.Note + ")"
		}
		pterm.Println(line)
	}

	if !cmd.Bool("yes") {
		if util.IsNonInteractiveTerminal() {
			return cli.Exit("Use the -y flag to link what was found in non-interactive environments", 1)
		}
		confirmed, _ := printer.Confirm(pterm.DefaultInteractiveConfirm.
			WithDefaultValue(true), fmt.Sprintf("Link %d %s installation(s)?", len(candidates), name))
		if !confirmed {
			return nil
		}
	}

	var failed []string
	for _, candidate := range candidates {
		if err := source.Link(candidate.Version, candidate.Path, sdk.LinkOptions{}); err != nil {
			pterm.Println(pterm.Red(fmt.Sprintf("Could not link %s@%s: %v", name, candidate.Version, err)))
			failed = append(failed, string(candidate.Version))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed to link %s", strings.Join(failed, ", "))
	}
	return nil
}

// vfoxDirectory is a directory that vfox manages, with the name a user reads.
type vfoxDirectory struct {
	path string
	name string
}

func vfoxDirectories(meta *pathmeta.PathMeta) []vfoxDirectory {
	return []vfoxDirectory{
		{meta.Shared.Installs, "install directory"},
		{meta.Working.GlobalSdkDir, "global link directory"},
		{meta.Working.ProjectSdkDir, "project link directory"},
		{meta.Working.SessionSdkDir, "session link directory"},
		{meta.Shared.Plugins, "plugin directory"},
	}
}

// directoryAbove returns the directory of dirs that is path or one of its
// parents. It compares the directories themselves rather than their names, so a
// link in the spelling of either does not hide the match.
func directoryAbove(path string, dirs []vfoxDirectory) (vfoxDirectory, bool) {
	for current := path; ; current = filepath.Dir(current) {
		if info, err := os.Stat(current); err == nil {
			for _, dir := range dirs {
				if owned, err := os.Stat(dir.path); err == nil && os.SameFile(info, owned) {
					return dir, true
				}
			}
		}
		if current == filepath.Dir(current) {
			return vfoxDirectory{}, false
		}
	}
}

// The plugin can report a moving link like "current". Check where it is
// written as well as where it leads, then pin the version at its destination.
func detectedTarget(path string, managed []vfoxDirectory) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if dir, ok := directoryAbove(abs, managed); ok {
		return "", fmt.Errorf("%s is inside vfox's own %s", path, dir.name)
	}
	resolved, err := env.EvalDirLinks(abs)
	if err != nil {
		return "", fmt.Errorf("cannot resolve %s: %w", path, err)
	}
	if resolved != abs {
		if dir, ok := directoryAbove(resolved, managed); ok {
			return "", fmt.Errorf("%s is inside vfox's own %s", path, dir.name)
		}
	}
	return resolved, nil
}

// detectCandidates drops what is already registered: a name that is taken, a name
// that is an alias of the SDK, a directory some version already links to, or a
// directory inside one of managed, which vfox changes or removes itself. It
// explains each omission. aliases maps the SDK's aliases to the versions they name.
func detectCandidates(s sdk.Sdk, found []sdk.DetectedRuntime, aliases map[string]string, managed []vfoxDirectory) (candidates []sdk.DetectedRuntime, skipped []string) {
	linkedTargets := make(map[string]sdk.Version)
	for _, version := range s.InstalledList() {
		if installation, err := s.Installation(version); err == nil && installation.Target != "" {
			linkedTargets[filepath.Clean(installation.Target)] = version
			// A manual link may name the same installation through a different path.
			if resolved, err := env.EvalDirLinks(installation.Target); err == nil {
				linkedTargets[resolved] = version
			}
		}
	}
	for _, candidate := range found {
		if s.CheckRuntimeExist(candidate.Version) {
			skipped = append(skipped, fmt.Sprintf("%s: a version of that name is already installed", candidate.Version))
			continue
		}
		if s.HasVersion(candidate.Version) {
			skipped = append(skipped, fmt.Sprintf("%s: a version of that name exists but cannot be used; uninstall it first", candidate.Version))
			continue
		}
		if target, isAlias := aliases[string(candidate.Version)]; isAlias {
			skipped = append(skipped, fmt.Sprintf("%s: an alias of that name already points to %s", candidate.Version, target))
			continue
		}
		resolved, err := detectedTarget(candidate.Path, managed)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", candidate.Version, err))
			continue
		}
		version, linked := linkedTargets[filepath.Clean(candidate.Path)]
		if !linked {
			version, linked = linkedTargets[resolved]
		}
		if linked {
			skipped = append(skipped, fmt.Sprintf("%s: %s is already linked as %s", candidate.Version, candidate.Path, version))
			continue
		}
		candidate.Path = resolved
		if err := s.CheckLinkTarget(candidate.Version, candidate.Path); err != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", candidate.Version, err))
			continue
		}
		candidates = append(candidates, candidate)
	}
	return candidates, skipped
}
