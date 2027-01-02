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

package internal

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/sdk"
	"github.com/version-fox/vfox/internal/shared/util"
)

// VersionInEffect says which version of an SDK the shell uses, or "" when it
// uses none, and the options of the entry that selects it.
type VersionInEffect func(s sdk.Sdk) (version sdk.Version, options map[string]string)

// VersionRequired says which version of an SDK the version files ask for
// first, and the scope that asks for it, or "" when they ask for none.
type VersionRequired func(s sdk.Sdk) (version sdk.Version, scope string)

// Diagnose runs the checks of `vfox doctor`. name and version narrow them down
// to one SDK, or to one version of it; both empty checks everything. The PATH
// is only looked at for the version in effect, which inEffect names; without it
// that is the version Sdk.Current reports, which does not know about the
// fallback to an installed version that `vfox env` makes. required names the
// version the version files ask for, which is reported when it is not
// installed; nil skips that check. It only reads, so it is safe to run at any
// time.
func (m *Manager) Diagnose(name string, version sdk.Version, inEffect VersionInEffect, required VersionRequired) ([]sdk.Finding, error) {
	var findings []sdk.Finding
	findings = append(findings, m.activationFindings()...)
	findings = append(findings, m.pathFindings()...)

	var sdks []sdk.Sdk
	if name != "" {
		s, err := m.LookupSdk(name)
		if err != nil {
			return nil, fmt.Errorf("%s not supported, error: %w", name, err)
		}
		// HasVersion also counts what the checks report on: an interrupted
		// installation, a dangling link, a directory without a runtime.
		if version != "" && !s.HasVersion(version) {
			return nil, fmt.Errorf("%s@%s is not installed", name, version)
		}
		sdks = append(sdks, s)
	} else {
		all, err := m.loadAllSdk(false, func(name, path string, err error) {
			if m.isAddedPlugin(name, path) {
				findings = append(findings, pluginLoadFinding(name, path, err))
			}
		})
		if err != nil {
			return nil, err
		}
		sdks = all
		findings = append(findings, m.orphanedInstallFindings()...)
	}

	for _, s := range sdks {
		meta := s.Metadata()
		findings = append(findings, pluginFindings(meta)...)

		opts := sdk.DiagnoseOptions{Version: version, WithOptions: m.VersionWithOptions(meta.Name), Redact: m.RedactFindings}
		current, options := versionInUse(s, inEffect)
		opts.Selected, opts.ToolOptions = current, options
		// Only the version in effect can be shadowed in a way that matters.
		if version != "" {
			opts.PathFor = version
		} else if current != "" {
			opts.PathFor = current
		} else {
			opts.NoPath = true
		}
		sdkFindings := s.Diagnose(opts)
		findings = append(findings, sdkFindings...)

		if version == "" {
			findings = append(findings, m.aliasFindings(s)...)
			findings = append(findings, m.notInstalledFindings(s, required, opts.PathFor, opts.WithOptions, sdkFindings)...)
			if opts.PathFor != "" {
				findings = append(findings, m.dependencyFindings(s, required)...)
			}
		}
	}

	sdk.ApplyIgnore(findings, m.ignores)
	sdk.SortFindings(findings)
	return findings, nil
}

func versionInUse(s sdk.Sdk, inEffect VersionInEffect) (sdk.Version, map[string]string) {
	if inEffect != nil {
		return inEffect(s)
	}
	return s.Current(), nil
}

func (m *Manager) ignores(id, sdkName, version string) bool {
	if m.RuntimeEnvContext == nil || m.RuntimeEnvContext.UserConfig == nil {
		return false
	}
	return m.RuntimeEnvContext.UserConfig.Diagnostics.Ignores(id, sdkName, version)
}

// PathFindings returns unusable directory and path initialization diagnostics
// recorded during Manager / PathMeta setup, marked with ignore rules applied.
func (m *Manager) PathFindings() []sdk.Finding {
	findings := m.pathFindings()
	sdk.ApplyIgnore(findings, m.ignores)
	sdk.SortFindings(findings)
	return findings
}

// DiagnosticsOnUse reports whether `vfox use` should print non-fatal diagnostics.
func (m *Manager) DiagnosticsOnUse() bool {
	if m.RuntimeEnvContext == nil || m.RuntimeEnvContext.UserConfig == nil || m.RuntimeEnvContext.UserConfig.Diagnostics == nil {
		return true
	}
	return m.RuntimeEnvContext.UserConfig.Diagnostics.OnUse
}

func (m *Manager) pathFindings() []sdk.Finding {
	var findings []sdk.Finding
	if m.RuntimeEnvContext != nil && m.RuntimeEnvContext.PathMeta != nil {
		for _, issue := range m.RuntimeEnvContext.PathMeta.InitErrors {
			severity := sdk.SeverityError
			msg := fmt.Sprintf("Cannot use %s (%s): %v.", issue.Target, issue.Path, issue.Err)
			var detail map[string]string
			if issue.Path != "" {
				detail = map[string]string{"path": issue.Path}
			} else {
				severity = sdk.SeverityWarn
				msg = fmt.Sprintf("Cannot determine %s: %v.", issue.Target, issue.Err)
			}
			findings = append(findings, sdk.Finding{
				ID:       sdk.FindingPathUnusable,
				Severity: severity,
				Message:  msg,
				Detail:   detail,
			})
		}
	}
	if m.workingDirErr != nil {
		findings = append(findings, sdk.Finding{
			ID:       sdk.FindingPathUnusable,
			Severity: sdk.SeverityError,
			Message:  fmt.Sprintf("Cannot determine current working directory: %v.", m.workingDirErr),
		})
	}
	return findings
}

// activationFindings checks that this shell went through `vfox activate`.
func (m *Manager) activationFindings() []sdk.Finding {
	if env.IsHookEnv() {
		return nil
	}
	severity := sdk.SeverityError
	if runtime.GOOS == "windows" {
		severity = sdk.SeverityWarn // without a hook only the global scope works there
	}
	return []sdk.Finding{{
		ID:       sdk.FindingPathNotActivated,
		Severity: severity,
		Message:  "vfox is not activated in this shell, so version changes do not reach it.",
		Hints: []string{
			"Add the activation line for your shell to its startup file, for example: eval \"$(vfox activate bash)\"",
			"See https://vfox.dev/guides/quick-start.html",
		},
	}}
}

func pluginFindings(meta *sdk.Metadata) []sdk.Finding {
	if meta == nil || meta.PluginMetadata == nil {
		return nil
	}
	required := meta.PluginMetadata.MinRuntimeVersion
	if required == "" || util.CompareVersion(required, RuntimeVersion) <= 0 {
		return nil
	}
	return []sdk.Finding{{
		ID:       sdk.FindingPluginIncompatible,
		Severity: sdk.SeverityWarn,
		SDK:      strings.ToLower(meta.Name),
		Message:  fmt.Sprintf("The %s plugin needs vfox %s or newer; this is %s.", meta.Name, required, RuntimeVersion),
		Fix:      []string{"vfox upgrade"},
	}}
}

// isAddedPlugin tells a plugin that does not load from a directory that only
// happens to be in the plugin directory, such as .git: a plugin has a file to
// load, or it is a link, or its SDK has installed versions. An older vfox kept the
// spelling it was given for the install directory too, so that is matched in any case.
func (m *Manager) isAddedPlugin(name, path string) bool {
	if util.FileExists(filepath.Join(path, "main.lua")) || util.FileExists(filepath.Join(path, "metadata.lua")) {
		return true
	}
	if plugin.IsValidName(name) && env.IsDirSymlink(path) {
		return true
	}
	installs := m.RuntimeEnvContext.PathMeta.Shared.Installs
	entries, err := os.ReadDir(installs)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), name) && hasInstalledVersions(filepath.Join(installs, entry.Name())) {
			return true
		}
	}
	return false
}

// hasInstalledVersions reports whether dir, the install directory of an SDK,
// has a version directory.
func hasInstalledVersions(dir string) bool {
	children, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, child := range children {
		if child.IsDir() && strings.HasPrefix(child.Name(), "v-") {
			return true
		}
	}
	return false
}

// pluginLoadFinding reports a plugin that is added but does not load, so that
// the commands that go through all SDKs leave its SDK out. There is no fix to
// run as it is: where the plugin came from is not known.
func pluginLoadFinding(name, path string, err error) sdk.Finding {
	return sdk.Finding{
		ID:       sdk.FindingPluginLoadFailed,
		Severity: sdk.SeverityError,
		SDK:      name,
		Message:  fmt.Sprintf("The %s plugin does not load, so vfox leaves %s out: %s", name, name, strings.TrimSpace(err.Error())),
		Detail:   map[string]string{"path": path},
		Hints: []string{
			"To repair it, " + pluginRepair(name, path) + ". The installed versions are kept.",
		},
	}
}

// orphanedInstallFindings reports SDK directories that have installed versions
// but no plugin to manage them.
func (m *Manager) orphanedInstallFindings() []sdk.Finding {
	installs := m.RuntimeEnvContext.PathMeta.Shared.Installs
	plugins := m.RuntimeEnvContext.PathMeta.Shared.Plugins
	entries, err := os.ReadDir(installs)
	if err != nil {
		return nil
	}
	var findings []sdk.Finding
	for _, entry := range entries {
		if !entry.IsDir() || plugin.IsAdded(plugin.DirPath(plugins, entry.Name())) {
			continue
		}
		if hasInstalledVersions(filepath.Join(installs, entry.Name())) {
			findings = append(findings, sdk.Finding{
				ID:       sdk.FindingPluginMissing,
				Severity: sdk.SeverityWarn,
				SDK:      strings.ToLower(entry.Name()),
				Message:  fmt.Sprintf("%s has installed versions, but its plugin is not added.", entry.Name()),
				Fix:      []string{"vfox add " + entry.Name()},
			})
		}
	}
	return findings
}

// notInstalledFindings reports a version the version files ask for that is not
// installed, so the shell uses inUse, the installed version of a lower scope
// that `vfox env` falls back to, or none at all. A version that is already
// reported among found, such as a dangling link, is left to that finding, whose
// fix is the right one: installing it again may not even be possible. withOptions
// is DiagnoseOptions.WithOptions.
func (m *Manager) notInstalledFindings(s sdk.Sdk, required VersionRequired, inUse, withOptions sdk.Version, found []sdk.Finding) []sdk.Finding {
	if required == nil {
		return nil
	}
	version, scope := required(s)
	// The system version is not installed by vfox, it leaves the SDK to PATH.
	if version == "" || version == sdk.SystemVersion || s.CheckRuntimeExist(version) {
		return nil
	}
	for _, f := range found {
		if f.Version == string(version) {
			return nil
		}
	}
	name := strings.ToLower(s.Metadata().Name)
	// The version comes from a file anyone can write. One that is not a usable
	// version name, such as "1.0.0; touch PWNED", a range or one holding a
	// newline or an escape sequence, is quoted in the message only, and given
	// no fix: a line built from it may run more than install when pasted.
	if version != "latest" && !sdk.ValidVersionName(string(version)) {
		msg := fmt.Sprintf("The %s scope asks for version %q of %s, which is not a version vfox can install; ", scope, string(version), name)
		if inUse != "" {
			msg += fmt.Sprintf("%s@%s is in use.", name, inUse)
		} else {
			msg += fmt.Sprintf("no version of %s is in use.", name)
		}
		return []sdk.Finding{{
			ID:       sdk.FindingNotInstalled,
			Severity: sdk.SeverityWarn,
			SDK:      name,
			Message:  msg,
		}}
	}
	msg := fmt.Sprintf("The %s scope asks for %s@%s, which is not installed; ", scope, name, version)
	if inUse != "" {
		msg += fmt.Sprintf("%s@%s is in use.", name, inUse)
	} else {
		msg += fmt.Sprintf("no version of %s is in use.", name)
	}
	// Neither does `vfox env` resolve an alias, nor `vfox install`, which
	// fails on one or installs whatever the plugin makes of the name. The
	// version file must name the version the alias stands for, which gets the
	// same advice as a version written in it: an alias, too, can stand for
	// latest, a version with a leading v or a partial version.
	if aliased := m.ResolveAlias(name, s, version); aliased != version {
		if aliased != "latest" && !sdk.ValidVersionName(string(aliased)) {
			msg += fmt.Sprintf(" vfox env does not resolve aliases: %s is an alias for %q, which is not a version vfox can install.", version, string(aliased))
			return []sdk.Finding{{ID: sdk.FindingNotInstalled, Severity: sdk.SeverityWarn, SDK: name, Version: string(version), Message: msg}}
		}
		msg += fmt.Sprintf(" vfox env does not resolve aliases: %s is an alias for %s", version, aliased)
		// A version the alias names that is installed, or has a finding of
		// its own such as a dangling link, which is left to that finding's
		// fix, only has to be named.
		reported := s.CheckRuntimeExist(aliased)
		for _, f := range found {
			reported = reported || f.Version == string(aliased)
		}
		advice, fix := versionAdvice(s, name, scope, aliased)
		if reported || advice == "" {
			msg += fmt.Sprintf(", so the %s version file must name %s.", scope, aliased)
		} else {
			msg += "." + advice
		}
		// With options, the way to install it is --all once the file names it.
		if reported || version == withOptions {
			fix = nil
		}
		return []sdk.Finding{{ID: sdk.FindingNotInstalled, Severity: sdk.SeverityWarn, SDK: name, Version: string(version), Message: msg, Fix: fix}}
	}
	advice, fix := versionAdvice(s, name, scope, version)
	if version == withOptions && len(fix) > 0 {
		// A typed install would leave the options out. --all installs what the file
		// names, which has to change first if vfox drops a leading v from it.
		if fix[0] == fmt.Sprintf("vfox install %s@%s", name, version) {
			fix = []string{"vfox install --all"}
		} else {
			fix = nil
		}
	}
	return []sdk.Finding{{
		ID:       sdk.FindingNotInstalled,
		Severity: sdk.SeverityWarn,
		SDK:      name,
		Version:  string(version),
		Message:  msg + advice,
		Fix:      fix,
	}}
}

// dependencyFindings reports the SDKs that the plugin of s declares in
// PLUGIN.depends and that nothing selects, so a command of s that runs one of
// theirs may not find it. A dependency set to system is left to PATH, and one
// whose version is not installed is left to notInstalledFindings, just as a
// plugin that does not load is left to pluginLoadFinding.
func (m *Manager) dependencyFindings(s sdk.Sdk, required VersionRequired) []sdk.Finding {
	if required == nil {
		return nil
	}
	name := strings.ToLower(s.Metadata().Name)
	var findings []sdk.Finding
	for _, dependency := range s.Metadata().PluginMetadata.Depends {
		finding := sdk.Finding{
			ID:       sdk.FindingDependencyUnselected,
			Severity: sdk.SeverityWarn,
			SDK:      name,
			Fix:      []string{fmt.Sprintf("vfox use %s@<version>", dependency)},
		}
		source, err := m.LookupSdk(dependency)
		switch {
		case errors.As(err, &NotFoundError{}):
			if chain, err := m.RuntimeEnvContext.LoadVfoxTomlChainByScopes(env.Global, env.Session, env.Project); err == nil && SelectsSystem(chain, dependency) {
				continue
			}
			finding.Message = fmt.Sprintf("%s needs %s at run time, but the %s plugin is not added.", name, dependency, dependency)
		case err != nil:
			continue
		default:
			if version, _ := required(source); version != "" {
				continue
			}
			finding.Message = fmt.Sprintf("%s needs %s at run time, but no version of %s is selected.", name, dependency, dependency)
		}
		if source == nil || len(source.InstalledList()) == 0 {
			finding.Fix = append([]string{fmt.Sprintf("vfox install %s@<version>", dependency)}, finding.Fix...)
		}
		findings = append(findings, finding)
	}
	return findings
}

// SelectsSystem reports whether a scope leaves the SDK called name to PATH.
func SelectsSystem(chain env.VfoxTomlChain, name string) bool {
	for _, toolConfig := range chain.GetToolConfigsByPriority(name) {
		if sdk.Version(toolConfig.Config.Version) == sdk.SystemVersion {
			return true
		}
	}
	return false
}

// versionAdvice tells what to do about version, which a version file of scope
// asks for and which is not installed: the text to add to the message, ""
// when installing it is all there is to do, and the fix.
//
// Installing what the version file names does not always make it installed:
// install resolves latest and a partial version such as 22 to a full version
// and drops a leading "v" before a version number, which `vfox env` does not.
// Then the version file must change.
func versionAdvice(s sdk.Sdk, name, scope string, version sdk.Version) (string, []string) {
	// target is what install is asked for once the v is dropped.
	target := version
	if stripped := sdk.StripVersionPrefix(s, version); stripped != version && leadingVBeforeDigit(version) {
		target = stripped
	}
	renamed := installedAs(s, version)
	if renamed == "" && target != version {
		renamed = installedAs(s, target)
	}
	match := installedMatch(s, target)
	fix := []string{fmt.Sprintf("vfox install %s@%s", name, target)}
	msg := ""
	switch {
	case version == "latest":
		msg = fmt.Sprintf(" vfox env does not resolve latest: the %s version file needs a concrete version of %s.", scope, name)
		fix = nil
	case target != version && s.CheckRuntimeExist(target):
		msg = fmt.Sprintf(" vfox env does not drop the leading v: the %s version file must name %s.", scope, target)
		fix = nil
	case renamed != "":
		msg = fmt.Sprintf(" vfox install %s@%s installed it as %s@%s, which vfox env does not find under %s: the %s version file must name %s.", name, version, name, renamed, version, scope, renamed)
		fix = nil
	case match != "" && majorOnly.MatchString(string(target)):
		msg = fmt.Sprintf(" vfox env does not resolve %s to a full version: %s@%s is installed, so the %s version file must name %s.", version, name, match, scope, match)
		fix = nil
	case match != "":
		// 8.10 may be a release of its own, which install then puts there
		// under that name, so the install fix stays.
		msg = fmt.Sprintf(" vfox env does not resolve %s to %s: if %s is not a release of its own, the %s version file can name the installed %s instead.", version, match, target, scope, match)
	case target != version:
		msg = fmt.Sprintf(" vfox env does not drop the leading v: the %s version file must name %s.", scope, target)
		if partialVersion.MatchString(string(target)) {
			msg += fmt.Sprintf(" vfox install may resolve %s to another version, which the %s version file then has to name.", target, scope)
		}
	case partialVersion.MatchString(string(version)):
		msg = fmt.Sprintf(" vfox install may resolve %s to another version, which the %s version file then has to name.", version, scope)
	}
	return msg, fix
}

// partialVersion matches a version that names a major, or a major and a minor
// version only, which install may resolve to a full version.
var partialVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// leadingVBeforeDigit reports whether version starts with a "v" that install
// drops, the one of a version number such as v1.0.0, and not of a name such as
// vendor.
func leadingVBeforeDigit(version sdk.Version) bool {
	return len(version) > 1 && version[0] == 'v' && version[1] >= '0' && version[1] <= '9'
}

// majorOnly matches a version that names a major version only, such as 22,
// which install resolves to a full version.
var majorOnly = regexp.MustCompile(`^[0-9]+$`)

// installedMatch returns the installed version that vfox selects for version
// when the plugin does not say, such as 22.23.5 for 22, or "" when none is
// installed. Like `vfox use`, it leaves out copies made with `vfox install
// --as`, which are selected by their own name only. The PreUse hook of the
// plugin is not run: doctor only reads, and a hook may print or write.
func installedMatch(s sdk.Sdk, version sdk.Version) sdk.Version {
	match := s.MatchInstalledVersion(version)
	if match == version || !s.CheckRuntimeExist(match) {
		return ""
	}
	return match
}

// installedAs returns the name install gave to version when it installed it
// under another one, as a plugin that names an install after its build does
// (21.0.5+11-tem for 21.0.5-tem), from the receipt that records what was
// requested. Copies made with `vfox install --as` are left out. It returns ""
// when no installed version was requested as version.
func installedAs(s sdk.Sdk, version sdk.Version) sdk.Version {
	installed, _ := sdk.Installations(s) // one that cannot be read is left out
	if versions := sdk.RequestedAs(installed, version); len(versions) > 0 {
		return versions[0]
	}
	return ""
}

// aliasFindings reports aliases that name a version which is no longer installed.
func (m *Manager) aliasFindings(s sdk.Sdk) []sdk.Finding {
	name := strings.ToLower(s.Metadata().Name)
	aliases := m.AliasesFor(name)
	names := make([]string, 0, len(aliases))
	for alias := range aliases {
		names = append(names, alias)
	}
	sort.Strings(names)
	var findings []sdk.Finding
	for _, alias := range names {
		version := aliases[alias]
		if s.CheckRuntimeExist(sdk.Version(version)) {
			continue
		}
		findings = append(findings, sdk.Finding{
			ID:       sdk.FindingAliasDangling,
			Severity: sdk.SeverityWarn,
			SDK:      name,
			Version:  version,
			Message:  fmt.Sprintf("The alias %s names %s@%s, which is not installed.", alias, name, version),
			Fix:      []string{fmt.Sprintf("vfox alias unset %s %s", name, alias)},
		})
	}
	return findings
}
