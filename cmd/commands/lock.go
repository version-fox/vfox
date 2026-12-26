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
	"path/filepath"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

var Lock = &cli.Command{
	Name:     "lock",
	Usage:    "Record in vfox.lock what the versions in .vfox.toml were installed from",
	Action:   lockCmd,
	Category: CategorySDK,
}

func lockCmd(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Present() {
		return cli.Exit("usage: vfox lock", 1)
	}
	dir, err := internal.Getwd()
	if err != nil {
		return fmt.Errorf("get current working directory failed: %w", err)
	}
	// Loading the project of a directory that only has a .tool-versions would
	// write a .vfox.toml there.
	if !slices.ContainsFunc(pathmeta.ConfigFileNames, func(name string) bool { return util.FileExists(filepath.Join(dir, name)) }) {
		return cli.Exit(fmt.Sprintf("There is no %s in %s, so there is nothing to lock. `vfox use -p <sdk>@<version>` writes one", strings.Join(pathmeta.ConfigFileNames, " or "), dir), 1)
	}

	manager, err := internal.NewSdkManager()
	if err != nil {
		return err
	}
	defer manager.Close()
	project, err := manager.RuntimeEnvContext.LoadVfoxTomlByScope(env.Project)
	if err != nil {
		return err
	}
	tools, err := toolsToLock(manager, project)
	if err != nil {
		return err
	}
	platform := pathmeta.LockedPlatform{OS: string(util.GetOSType()), Arch: string(util.GetArchType())}
	var locked int
	err = pathmeta.UpdateLockFile(filepath.Join(dir, pathmeta.LockFileName), func(old *pathmeta.LockFile) []pathmeta.LockedSDK {
		var sdks []pathmeta.LockedSDK
		sdks, locked = lockTools(old, tools, platform)
		return sdks
	})
	if err != nil {
		return err
	}
	for _, tool := range tools {
		if tool.notice != "" {
			_, _ = fmt.Fprintln(cmd.ErrWriter, tool.notice)
		}
	}
	_, err = fmt.Fprintf(cmd.Writer, "Locked %s for %s/%s in %s.\n", plural(locked, "tool"), platform.OS, platform.Arch, pathmeta.LockFileName)
	return err
}

// toolToLock is a tool of .vfox.toml with what the receipt of its version says.
type toolToLock struct {
	name, version string
	skipped       bool // vfox did not install it: system, or a linked version
	plugin        string
	sources       []pathmeta.LockedSource // none when the receipt does not know them
	notice        string
}

// toolsToLock looks up the installed versions that the project names. It fails
// when one of them is not installed. It calls no hook of a plugin.
func toolsToLock(manager *internal.Manager, project *pathmeta.VfoxToml) ([]toolToLock, error) {
	chain := env.NewVfoxTomlChain()
	chain.Add(project, env.Project)
	var tools []toolToLock
	var missing []string
	for _, name := range chain.ToolNames() {
		version, _ := project.GetToolVersion(name)
		tool := toolToLock{name: strings.ToLower(name), version: version}
		label := tool.name + "@" + version
		if strings.TrimSpace(version) == "" {
			continue // it configures nothing, as for env
		}
		if sdk.Version(version) == sdk.SystemVersion {
			tool.skipped = true
			tool.notice = fmt.Sprintf("Skipped %s: vfox did not install it.", label)
			tools = append(tools, tool)
			continue
		}

		source, err := manager.LookupSdk(name)
		if errors.As(err, &internal.NotFoundError{}) {
			missing = append(missing, label)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s not supported, error: %w", name, err)
		}
		installation, err := source.Installation(sdk.Version(version))
		if err != nil {
			missing = append(missing, label)
			continue
		}

		receipt := installation.Receipt
		switch {
		case installation.Origin == sdk.OriginLinked:
			tool.skipped = true
			tool.notice = fmt.Sprintf("Skipped %s: it is linked, so vfox did not install it.", label)
		case receipt == nil || len(receipt.Sources) == 0:
			// An older vfox installed it, or `vfox doctor --adopt` wrote the receipt.
			tool.notice = fmt.Sprintf("vfox does not know what %s was installed from, so this run records no URL or checksum for it. `vfox install --reinstall %s` downloads it again and notes them.", label, label)
		default:
			tool.plugin = receipt.Plugin.Name
			if receipt.Plugin.Version != "" {
				tool.plugin += "@" + receipt.Plugin.Version
			}
			for _, source := range receipt.Sources {
				tool.sources = append(tool.sources, lockedSource(source))
			}
		}
		tools = append(tools, tool)
	}
	if len(missing) > 0 {
		return nil, cli.Exit(fmt.Sprintf("Not installed: %s. %s was not written. `vfox install --all` installs what .vfox.toml names; a partial version there has to be replaced by the exact one, which `vfox use -p` writes",
			strings.Join(missing, ", "), pathmeta.LockFileName), 1)
	}
	return tools, nil
}

func lockedSource(source sdk.ReceiptSource) pathmeta.LockedSource {
	locked := pathmeta.LockedSource{Name: source.Name, Checksum: source.Checksum}
	// Anything else is a path on this machine, as for the install.
	if strings.HasPrefix(source.URL, "https://") || strings.HasPrefix(source.URL, "http://") {
		locked.URL = source.URL
	}
	return locked
}

// lockTools returns the entries of the tools, and how many of them have one for
// this platform from this run. Of the old entries it keeps what other platforms
// recorded for the same version: the checksums of another version say nothing
// about this one. What this machine does not know leaves the old entry alone.
func lockTools(old *pathmeta.LockFile, tools []toolToLock, platform pathmeta.LockedPlatform) (sdks []pathmeta.LockedSDK, locked int) {
	for _, tool := range tools {
		entry, ok := old.SDK(tool.name)
		if !ok || entry.Version != tool.version {
			entry = pathmeta.LockedSDK{Name: tool.name, Version: tool.version}
		}
		if tool.skipped {
			if len(entry.Platforms) > 0 {
				sdks = append(sdks, entry)
			}
			continue
		}
		i := slices.IndexFunc(entry.Platforms, func(p pathmeta.LockedPlatform) bool { return p.OS == platform.OS && p.Arch == platform.Arch })
		if i < 0 {
			i = len(entry.Platforms)
			entry.Platforms = append(entry.Platforms, platform)
		}
		if len(tool.sources) > 0 {
			entry.Platforms[i].Plugin = tool.plugin
			entry.Platforms[i].Sources = tool.sources
		}
		sdks = append(sdks, entry)
		locked++
	}
	return sdks, locked
}
