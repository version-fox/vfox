// Copyright 2027 Han Li and contributors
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
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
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

type lockedInstallPlan struct {
	name             string
	version          sdk.Version
	options          map[string]string
	sources          []pathmeta.LockedSource
	source           sdk.Sdk // nil if plugin is not added yet
	skipped          bool    // system or linked
	alreadyInstalled bool    // installed and receipt matches vfox.lock
	notices          []string
}

type lockedArgRequest struct {
	name         string
	typedVersion sdk.Version
}

func loadProjectLockDir() (dir string, lock *pathmeta.LockFile, err error) {
	dir, err = internal.Getwd()
	if err != nil {
		return "", nil, fmt.Errorf("get current working directory failed: %w", err)
	}
	// Loading the project of a directory that only has a .tool-versions would
	// write a .vfox.toml there.
	if !slices.ContainsFunc(pathmeta.ConfigFileNames, func(name string) bool { return util.FileExists(filepath.Join(dir, name)) }) {
		return "", nil, cli.Exit(fmt.Sprintf("There is no %s in %s. `vfox install --locked` reads %s and %s of the current directory",
			strings.Join(pathmeta.ConfigFileNames, " or "), dir, strings.Join(pathmeta.ConfigFileNames, " or "), pathmeta.LockFileName), 1)
	}
	lockFile := filepath.Join(dir, pathmeta.LockFileName)
	lock, err = pathmeta.ReadLockFile(lockFile)
	if err != nil {
		return "", nil, err
	}
	if lock.Version == 0 {
		return "", nil, cli.Exit(fmt.Sprintf("There is no %s in %s. Run `vfox lock` to create one", pathmeta.LockFileName, dir), 1)
	}
	return dir, lock, nil
}

func checkProjectCaseConflicts(project *pathmeta.VfoxToml) error {
	tools := project.GetAllTools()
	names := slices.Sorted(maps.Keys(tools))
	for _, name := range names {
		spellings := slices.DeleteFunc(slices.Clone(names), func(other string) bool { return !strings.EqualFold(other, name) })
		if slices.ContainsFunc(spellings, func(other string) bool { return tools[other] != tools[name] }) {
			return cli.Exit(fmt.Sprintf("conflicting tool keys differing only in case: %s", strings.Join(spellings, ", ")), 1)
		}
	}
	return nil
}

// checkInstalledReceiptAgainstLock compares an already-installed version's
// receipt against the platform entry in vfox.lock using the same pairing and
// digest rules as `vfox lock --check`. On a mismatch or missing/unreadable
// receipt, it returns an error naming `vfox install --reinstall --locked`.
func checkInstalledReceiptAgainstLock(name, version string, inst *sdk.Installation, platform, here pathmeta.LockedPlatform) ([]string, error) {
	label := name + "@" + version
	platformLabel := platform.OS + "/" + platform.Arch
	reinstallHint := fmt.Sprintf("vfox install --reinstall --locked %s", label)

	if inst.Receipt == nil {
		return nil, fmt.Errorf("%s is already installed, but its receipt is missing or unreadable and cannot be verified against %s; run `%s`",
			label, pathmeta.LockFileName, reinstallHint)
	}
	if len(inst.Receipt.Sources) == 0 {
		return []string{fmt.Sprintf("notice: %s: not compared, because vfox does not know what it was installed from", label)}, nil
	}
	if len(here.Sources) == 0 {
		return []string{fmt.Sprintf("notice: %s: not compared, because %s has no sources of it for %s", label, pathmeta.LockFileName, platformLabel)}, nil
	}

	installedSources := make([]pathmeta.LockedSource, 0, len(inst.Receipt.Sources))
	for _, s := range inst.Receipt.Sources {
		installedSources = append(installedSources, lockedSource(s))
	}

	var (
		notices []string
		diffs   []string
	)
	for _, pair := range pairSources(here.Sources, installedSources) {
		of := ""
		if pair.name != name {
			of = " of " + util.WithoutControls(pair.name)
		}
		switch {
		case pair.differs():
			diffs = append(diffs, fmt.Sprintf("checksum%s differs on %s (locked %s, installed %s)",
				of, platformLabel, util.WithoutControls(describeSource(pair.locked)), util.WithoutControls(describeSource(pair.installed))))
		case !pair.comparable():
			notices = append(notices, fmt.Sprintf("notice: %s: checksum%s not compared (locked %s, installed %s)",
				label, of, util.WithoutControls(describeSource(pair.locked)), util.WithoutControls(describeSource(pair.installed))))
		}
	}
	if len(diffs) > 0 {
		return nil, fmt.Errorf("%s is already installed, but differs from %s: %s; run `%s`",
			label, pathmeta.LockFileName, strings.Join(diffs, "; "), reinstallHint)
	}

	installedPlugin := inst.Receipt.Plugin.Name
	if inst.Receipt.Plugin.Version != "" {
		installedPlugin += "@" + inst.Receipt.Plugin.Version
	}
	if here.Plugin != "" && here.Plugin != installedPlugin {
		notices = append(notices, fmt.Sprintf("notice: %s: plugin differs (locked %s, installed %s)",
			label, util.WithoutControls(here.Plugin), util.WithoutControls(installedPlugin)))
	}
	return notices, nil
}

func planLockedTool(manager *internal.Manager, dir string, project *pathmeta.VfoxToml, lock *pathmeta.LockFile, platform pathmeta.LockedPlatform, name string, typedVersion sdk.Version, reinstall bool) (lockedInstallPlan, error) {
	toolCfg, ok := project.Tools.Get(name)
	if !ok || strings.TrimSpace(toolCfg.Version) == "" {
		return lockedInstallPlan{}, fmt.Errorf("%s is not in .vfox.toml of %s; `vfox install --locked` installs only tools of the current project", name, dir)
	}
	projectVersion := toolCfg.Version
	label := name + "@" + projectVersion

	entry, hasEntry := lock.SDK(name)
	if hasEntry && entry.Version != projectVersion {
		return lockedInstallPlan{}, fmt.Errorf("%s: version differs from %s (%s has %s)",
			label, pathmeta.LockFileName, pathmeta.LockFileName, util.WithoutControls(entry.Version))
	}

	var source sdk.Sdk
	lookupSource := func() (sdk.Sdk, error) {
		if source != nil {
			return source, nil
		}
		s, err := manager.LookupSdk(name)
		if err != nil && !errors.As(err, &internal.NotFoundError{}) {
			return nil, fmt.Errorf("%s not supported, error: %w", name, err)
		}
		if errors.As(err, &internal.NotFoundError{}) {
			return nil, nil
		}
		source = s
		return source, nil
	}

	if typedVersion != "" && string(typedVersion) != projectVersion {
		candidate := typedVersion
		if strings.HasPrefix(string(typedVersion), "v") {
			src, err := lookupSource()
			if err != nil {
				return lockedInstallPlan{}, err
			}
			candidate = sdk.StripVersionPrefix(src, typedVersion)
		}
		if candidate == sdk.SystemVersion {
			return lockedInstallPlan{}, systemVersionError("install", name)
		}
		if string(candidate) != projectVersion {
			if hasEntry {
				return lockedInstallPlan{}, fmt.Errorf("%s@%s does not match the version locked in %s (%s)",
					name, typedVersion, pathmeta.LockFileName, util.WithoutControls(entry.Version))
			}
			return lockedInstallPlan{}, fmt.Errorf("%s@%s does not match %s in .vfox.toml", name, typedVersion, projectVersion)
		}
	}

	if sdk.Version(projectVersion) == sdk.SystemVersion {
		if reinstall {
			return lockedInstallPlan{}, systemVersionError("install", name)
		}
		return lockedInstallPlan{
			name:    name,
			version: sdk.SystemVersion,
			skipped: true,
			notices: []string{fmt.Sprintf("Skipped %s: vfox did not install it.", label)},
		}, nil
	}

	source, err := lookupSource()
	if err != nil {
		return lockedInstallPlan{}, err
	}

	var inst *sdk.Installation
	if source != nil {
		if found, instErr := source.Installation(sdk.Version(projectVersion)); instErr == nil {
			inst = found
		}
	}

	if inst != nil && inst.Origin == sdk.OriginLinked {
		if reinstall {
			return lockedInstallPlan{}, fmt.Errorf("%s is linked to %s and was not installed by vfox; `vfox uninstall %s` removes the link",
				label, inst.Target, label)
		}
		return lockedInstallPlan{
			name:    name,
			version: sdk.Version(projectVersion),
			source:  source,
			skipped: true,
			notices: []string{fmt.Sprintf("Skipped %s: it is linked, so vfox did not install it.", label)},
		}, nil
	}

	if !hasEntry {
		return lockedInstallPlan{}, fmt.Errorf("%s is not in %s", label, pathmeta.LockFileName)
	}
	here, hasPlatform := entry.Platform(platform.OS, platform.Arch)
	if !hasPlatform {
		return lockedInstallPlan{}, fmt.Errorf("%s is not locked for %s/%s in %s",
			label, platform.OS, platform.Arch, pathmeta.LockFileName)
	}
	for _, s := range here.Sources {
		if err := sdk.ValidateLockedChecksum(s.Checksum); err != nil {
			return lockedInstallPlan{}, fmt.Errorf("%s: %w", label, err)
		}
	}

	plan := lockedInstallPlan{
		name:    name,
		version: sdk.Version(entry.Version),
		options: sdk.ToolOptions(toolCfg.Attr),
		sources: here.Sources,
		source:  source,
	}

	if !reinstall && inst != nil {
		notices, err := checkInstalledReceiptAgainstLock(name, entry.Version, inst, platform, here)
		if err != nil {
			return lockedInstallPlan{}, err
		}
		plan.alreadyInstalled = true
		plan.notices = notices
		return plan, nil
	}
	if len(here.Sources) == 0 {
		return lockedInstallPlan{}, fmt.Errorf("%s: %s has no sources recorded for %s/%s",
			label, pathmeta.LockFileName, platform.OS, platform.Arch)
	}
	return plan, nil
}

func installLockedAll(cmd *cli.Command, autoConfirm bool) error {
	dir, lock, err := loadProjectLockDir()
	if err != nil {
		return err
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
	if err := checkProjectCaseConflicts(project); err != nil {
		return err
	}

	chain := env.NewVfoxTomlChain()
	chain.Add(project, env.Project)
	toolNames := chain.ToolNames()
	for i, name := range toolNames {
		toolNames[i] = strings.ToLower(name)
	}
	slices.Sort(toolNames)

	platform := pathmeta.LockedPlatform{OS: string(util.GetOSType()), Arch: string(util.GetArchType())}
	var (
		plans          []lockedInstallPlan
		preCheckErrors []string
	)
	for _, name := range toolNames {
		version, _ := project.GetToolVersion(name)
		if strings.TrimSpace(version) == "" {
			continue
		}
		plan, err := planLockedTool(manager, dir, project, lock, platform, name, "", false)
		if err != nil {
			preCheckErrors = append(preCheckErrors, err.Error())
			continue
		}
		plans = append(plans, plan)
	}
	if len(preCheckErrors) > 0 {
		return cli.Exit(strings.Join(preCheckErrors, "\n"), 1)
	}

	for _, plan := range plans {
		for _, notice := range plan.notices {
			_, _ = fmt.Fprintln(cmd.ErrWriter, util.WithoutControls(notice))
		}
	}

	recordProject(manager)

	var (
		plugins   []string
		toInstall []lockedInstallPlan
		sdks      = make(map[string]string)
	)
	for _, plan := range plans {
		if plan.skipped || plan.alreadyInstalled {
			continue
		}
		if plan.source == nil {
			plugins = append(plugins, plan.name)
		}
		sdks[plan.name] = string(plan.version)
		toInstall = append(toInstall, plan)
	}

	if len(plugins) == 0 && len(toInstall) == 0 {
		fmt.Println("All plugins and SDKs are already installed")
		return nil
	}

	var sources map[string]string
	if len(plugins) > 0 && !autoConfirm {
		sources = pluginSources(manager, plugins)
	}

	fmt.Println("Install the following plugins and SDKs:")
	if len(plugins) > 0 && !autoConfirm {
		fmt.Println("Adding a plugin downloads it from the address shown and runs its code.")
	}
	printPlugin(plugins, sources, nil)
	printSdk(sdks, nil)

	if !autoConfirm && util.IsNonInteractiveTerminal() {
		return cli.Exit("Use the -y flag to automatically confirm installation in non-interactive environments", 1)
	}

	var refusal error
	if len(plugins) > 0 && autoConfirm {
		refusal = cli.Exit(refusePluginsMessage(plugins), 1)
		skippedPlugins := make(map[string]bool, len(plugins))
		for _, plugin := range plugins {
			skippedPlugins[plugin] = true
			delete(sdks, plugin)
		}
		toInstall = slices.DeleteFunc(toInstall, func(p lockedInstallPlan) bool { return skippedPlugins[p.name] })
		plugins = nil
	} else if len(plugins) > 0 {
		result, err := confirmPlugins(pterm.DefaultInteractiveConfirm.
			WithDefaultValue(false), "Do you want to add these plugins and run their code?")
		if errors.Is(err, printer.ErrNoAnswer) {
			return nil
		}
		if !result {
			fmt.Printf("Not added: %s. To add one later, run vfox add <name>.\n", strings.Join(plugins, ", "))
			skippedPlugins := make(map[string]bool, len(plugins))
			for _, plugin := range plugins {
				skippedPlugins[plugin] = true
				delete(sdks, plugin)
			}
			toInstall = slices.DeleteFunc(toInstall, func(p lockedInstallPlan) bool { return skippedPlugins[p.name] })
			plugins = nil
		}
	} else if !autoConfirm {
		result, _ := printer.Confirm(pterm.DefaultInteractiveConfirm.
			WithDefaultValue(true), "Do you want to install these SDKs?")
		if !result {
			return nil
		}
	}

	if len(plugins) == 0 && len(toInstall) == 0 {
		return refusal
	}

	var (
		count         = len(plugins) + len(toInstall)
		index         = 0
		failures      []string
		noticeBuf     bytes.Buffer
		stdout        = os.Stdout
		stderr        = os.Stderr
		pluginsResult = make(map[string]bool)
		sdksResult    = make(map[string]bool)
	)
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err == nil {
		os.Stdout = devNull
		os.Stderr = devNull
	} else {
		os.Stdout = nil
		os.Stderr = nil
	}
	pterm.SetDefaultOutput(os.Stdout)

	spinnerInfo := printer.StartSpinner(stdout, "Installing...", "⣾ ", "⣽ ", "⣻ ", "⢿ ", "⡿ ", "⣟ ", "⣯ ", "⣷ ")
	for _, plugin := range plugins {
		index++
		spinnerInfo.UpdateText(fmt.Sprintf("[%v/%v] %s: %s installing...\033[K", index, count, "Plugin", plugin))
		pluginsResult[plugin] = false
		if _, err := manager.Add(plugin, "", ""); err != nil {
			if errors.Is(err, internal.ErrManifestNotFound) {
				failures = append(failures, fmt.Sprintf("%s: not found in remote registry, please check the name", plugin))
			} else {
				failures = append(failures, fmt.Sprintf("%s: %s", plugin, err))
			}
			continue
		}
		pluginsResult[plugin] = true
	}
	for _, plan := range toInstall {
		index++
		sdkVersion := fmt.Sprintf("%s@%s", plan.name, plan.version)
		spinnerInfo.UpdateText(fmt.Sprintf("[%v/%v] %s: %s installing...\033[K", index, count, "SDK", sdkVersion))
		sdksResult[sdkVersion] = false
		if added, attempted := pluginsResult[plan.name]; attempted && !added {
			continue
		}
		lookupSdk := plan.source
		if lookupSdk == nil {
			lookupSdk, err = manager.LookupSdk(plan.name)
			if err != nil {
				failures = append(failures, fmt.Sprintf("%s: %s", sdkVersion, err))
				continue
			}
		}
		_, err = lookupSdk.InstallResolvedWithOptions(plan.version, sdk.InstallOptions{
			ToolOptions: plan.options,
			Locked: &sdk.LockedInstall{
				Version:      plan.version,
				Sources:      plan.sources,
				NoticeWriter: &noticeBuf,
			},
		})
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %s", sdkVersion, err))
			continue
		}
		sdksResult[sdkVersion] = true
	}
	spinnerInfo.UpdateText(fmt.Sprintf("[%v/%v] Installation completed.\033[K", count, count))
	spinnerInfo.Stop()
	os.Stdout = stdout
	os.Stderr = stderr
	pterm.SetDefaultOutput(os.Stdout)
	if devNull != nil {
		_ = devNull.Close()
	}

	if noticeBuf.Len() > 0 {
		_, _ = fmt.Fprint(cmd.ErrWriter, noticeBuf.String())
	}

	fmt.Printf("%s indicates successful installation, while %s indicates installation failure.\n", pterm.Green("Green"), pterm.Red("red"))
	printPlugin(plugins, nil, pluginsResult)
	printSdk(sdks, sdksResult)

	if len(failures) > 0 {
		installErr := fmt.Errorf("failed to install:\n%s", strings.Join(failures, "\n"))
		if refusal != nil {
			return fmt.Errorf("%w\n%w", refusal, installErr)
		}
		return installErr
	}
	return refusal
}

func installLockedArgs(cmd *cli.Command, rawArgs []string, autoConfirm, reinstall, useAfterInstall bool) error {
	reqs := make([]lockedArgRequest, 0, len(rawArgs))
	for _, sdkArg := range rawArgs {
		argArr := strings.Split(sdkArg, "@")
		if len(argArr) > 2 || argArr[0] == "" {
			return cli.Exit(fmt.Sprintf("your input is invalid: %s", sdkArg), 1)
		}
		name := strings.ToLower(argArr[0])
		var typedVersion sdk.Version
		if len(argArr) == 2 {
			typedVersion = sdk.Version(argArr[1])
		}
		if typedVersion == sdk.SystemVersion {
			return cli.Exit(systemVersionError("install", name).Error(), 1)
		}
		reqs = append(reqs, lockedArgRequest{name: name, typedVersion: typedVersion})
	}

	dir, lock, err := loadProjectLockDir()
	if err != nil {
		return err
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
	if err := checkProjectCaseConflicts(project); err != nil {
		return err
	}

	platform := pathmeta.LockedPlatform{OS: string(util.GetOSType()), Arch: string(util.GetArchType())}
	plans := make([]lockedInstallPlan, 0, len(reqs))
	var preCheckErrors []string
	for _, req := range reqs {
		plan, err := planLockedTool(manager, dir, project, lock, platform, req.name, req.typedVersion, reinstall)
		if err != nil {
			preCheckErrors = append(preCheckErrors, err.Error())
			continue
		}
		plans = append(plans, plan)
	}
	if len(preCheckErrors) > 0 {
		return cli.Exit(strings.Join(preCheckErrors, "\n"), 1)
	}

	for _, plan := range plans {
		for _, notice := range plan.notices {
			_, _ = fmt.Fprintln(cmd.ErrWriter, util.WithoutControls(notice))
		}
	}

	errorStore := util.NewErrorStore()
	switchFailed := false

	for _, plan := range plans {
		if plan.skipped {
			if useAfterInstall && plan.source != nil {
				if err := plan.source.UseWithConfig(plan.version, env.Session, false); err != nil {
					switchFailed = true
					errorStore.AddAndShow(plan.name, fmt.Errorf("switching failed: %w", err))
					continue
				}
				warnScopeShadowed(manager, plan.source, env.Session)
			}
			continue
		}
		if plan.alreadyInstalled {
			fmt.Printf("%s@%s is already installed\n", plan.name, plan.version)
			if useAfterInstall {
				if err := plan.source.UseWithConfig(plan.version, env.Session, false); err != nil {
					switchFailed = true
					errorStore.AddAndShow(plan.name, fmt.Errorf("installed, but switching failed: %w", err))
					continue
				}
				warnScopeShadowed(manager, plan.source, env.Session)
			}
			continue
		}

		sdkSource := plan.source
		if sdkSource == nil {
			sdkSource, err = manager.LookupSdkWithInstall(plan.name, autoConfirm)
			if err != nil {
				errorStore.AddAndShow(plan.name, err)
				continue
			}
		}
		if reinstall || !sdkSource.CheckRuntimeExist(plan.version) {
			noteMissingDependencies(manager, plan.name, sdkSource)
		}
		installed, err := sdkSource.InstallResolvedWithOptions(plan.version, sdk.InstallOptions{
			Reinstall:   reinstall,
			ToolOptions: plan.options,
			Locked: &sdk.LockedInstall{
				Version:      plan.version,
				Sources:      plan.sources,
				NoticeWriter: cmd.ErrWriter,
			},
		})
		if err != nil {
			errorStore.AddAndShow(plan.name, err)
			continue
		}
		if useAfterInstall {
			if err := sdkSource.UseWithConfig(installed, env.Session, false); err != nil {
				switchFailed = true
				errorStore.AddAndShow(plan.name, fmt.Errorf("installed, but switching failed: %w", err))
				continue
			}
			warnScopeShadowed(manager, sdkSource, env.Session)
		}
	}

	notes := errorStore.GetNotesSet()
	if notes.Len() == 1 && switchFailed {
		return fmt.Errorf("failed to switch %s", notes.Slice()[0])
	} else if notes.Len() == 1 {
		return fmt.Errorf("failed to install %s", notes.Slice()[0])
	} else if notes.Len() > 1 {
		return fmt.Errorf("failed to install some SDKs: %s", strings.Join(notes.Slice(), ", "))
	}
	return nil
}
