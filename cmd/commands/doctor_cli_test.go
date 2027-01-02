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

package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

type doctorJSON struct {
	OK       bool
	Findings []struct {
		ID       string
		Severity string
		SDK      string
		Version  string
		Message  string
		Hints    []string
		Fix      []string
		Ignored  bool
	}
}

func (d doctorJSON) find(id string) (severity string, found bool) {
	for _, f := range d.Findings {
		if f.ID == id {
			return f.Severity, true
		}
	}
	return "", false
}

func parseDoctor(t *testing.T, r cliResult) doctorJSON {
	t.Helper()
	var report doctorJSON
	if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
		t.Fatalf("doctor --json printed %q: %v", r.stdout, err)
	}
	return report
}

func TestDoctorOnAnEmptyHome(t *testing.T) {
	f := newCLIFixture(t, false)
	out := f.run(t, "doctor").mustSucceed(t, "doctor").output()
	mustContain(t, "doctor", out, "No problems found.")

	report := parseDoctor(t, f.run(t, "doctor", "--json").mustSucceed(t, "doctor --json"))
	if !report.OK || report.Findings == nil || len(report.Findings) != 0 {
		t.Errorf("report = %+v, want ok with an empty list (not null)", report)
	}
}

func TestDoctorNeedsAnActivatedShell(t *testing.T) {
	f := newCLIFixture(t, false)
	f.env["__VFOX_SHELL"] = "-"

	// Without a hook only the global scope works on Windows, which is still
	// something: there it is a warning, and it does not fail the check.
	severity, passes := "error", false
	if runtime.GOOS == "windows" {
		severity, passes = "warn", true
	}
	r := f.run(t, "doctor")
	if (r.code == 0) != passes {
		t.Fatalf("doctor in a shell that did not activate vfox exited with %d, want success: %v\nstdout: %s\nstderr: %s", r.code, passes, r.stdout, r.stderr)
	}
	mustContain(t, "doctor", r.output(), severity, "path.not-activated", "vfox activate")

	report := parseDoctor(t, f.run(t, "doctor", "--json"))
	if got, ok := report.find("path.not-activated"); !ok || got != severity || report.OK != passes {
		t.Errorf("report = %+v", report)
	}
}

func TestDoctorReportsABrokenLink(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link")
	must(t, os.RemoveAll(external))

	r := f.run(t, "doctor").mustFail(t, "doctor with a broken link")
	mustContain(t, "doctor", r.stdout,
		"Found 1 error, 0 warnings and 0 notices.",
		"error  sdk.link-dangling  alpha@sys",
		external,
		"fix: vfox uninstall alpha@sys")

	report := parseDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
	if severity, ok := report.find("sdk.link-dangling"); !ok || severity != "error" || report.OK {
		t.Errorf("report = %+v", report)
	}

	// Narrowed to what is broken, or to something else.
	f.run(t, "doctor", "alpha@sys").mustFail(t, "doctor alpha@sys")
	f.run(t, "doctor", "alpha").mustFail(t, "doctor alpha")
	f.run(t, "doctor", "plain").mustSucceed(t, "doctor plain")
	f.run(t, "doctor", "nosuch").mustFail(t, "doctor of an SDK without a plugin")

	// The fix it names works, and leaves the SDK's directory (gone as it is) alone.
	f.run(t, "uninstall", "alpha@sys").mustSucceed(t, "uninstall of a broken link")
	f.run(t, "doctor").mustSucceed(t, "doctor after the fix")
}

func TestDoctorAdoptsOldInstallationsAndNoticesWhenTheyChange(t *testing.T) {
	f := newCLIFixture(t, false)
	main := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(main, "VERSION"), []byte("1.0.0"), 0644))

	// Installed before vfox kept receipts: nothing to compare against.
	r := f.run(t, "doctor").mustSucceed(t, "doctor")
	mustContain(t, "doctor", r.stdout, "Found 0 errors, 0 warnings and 1 notice.", "info   sdk.no-receipt  alpha@1.0.0", "fix: vfox doctor --adopt alpha@1.0.0")

	out := f.run(t, "doctor", "--adopt").mustSucceed(t, "doctor --adopt").output()
	mustContain(t, "adopt", out, "Adopted alpha@1.0.0", "1 receipt written.")
	mustContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").output(), "No problems found.")
	mustContain(t, "second adopt", f.run(t, "doctor", "--adopt").mustSucceed(t, "doctor --adopt").output(), "0 receipts written.")
	mustNotContain(t, "second adopt", f.run(t, "doctor", "--adopt").output(), "Adopted")

	// The SDK modifies itself.
	must(t, os.WriteFile(filepath.Join(main, "VERSION"), []byte("1.0.1"), 0644))
	r = f.run(t, "doctor").mustSucceed(t, "a warning does not fail doctor")
	mustContain(t, "doctor", r.stdout,
		"Found 0 errors, 1 warning and 0 notices.",
		"warn   sdk.drift  alpha@1.0.0",
		"has changed since vfox installed it",
		"fix: vfox install --reinstall alpha@1.0.0")
	report := parseDoctor(t, f.run(t, "doctor", "--json", "alpha").mustSucceed(t, "doctor --json"))
	if severity, ok := report.find("sdk.drift"); !ok || severity != "warn" || !report.OK {
		t.Errorf("report = %+v", report)
	}
}

func TestDoctorAdoptNarrowsToTheArgument(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	f.installOnDisk(t, "plain", "1.0.0", "plaintool")

	out := f.run(t, "doctor", "--adopt", "alpha@2.0.0").mustSucceed(t, "doctor --adopt alpha@2.0.0").output()
	mustContain(t, "adopt", out, "Adopted alpha@2.0.0", "1 receipt written.")
	mustNotContain(t, "adopt", out, "alpha@1.0.0", "plain@1.0.0")

	out = f.run(t, "doctor", "--adopt", "alpha").mustSucceed(t, "doctor --adopt alpha").output()
	mustContain(t, "adopt", out, "Adopted alpha@1.0.0", "1 receipt written.")

	f.run(t, "doctor", "--adopt", "alpha@9.9.9").mustFail(t, "adopting a version that is not installed")
	mustContain(t, "adopt", f.run(t, "doctor", "--adopt", "nosuch").mustFail(t, "adopting for an SDK without a plugin").output(), "not supported")
}

func TestDoctorReportsInstalledVersionsWithoutPlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.MkdirAll(filepath.Join(f.shared, "cache", "orphan", "v-1.0.0", "orphan-1.0.0"), 0755))

	r := f.run(t, "doctor").mustSucceed(t, "doctor")
	mustContain(t, "doctor", r.stdout, "warn   sdk.plugin-missing  orphan", "fix: vfox add orphan")
}

func TestDoctorReportsAPluginThatDoesNotLoad(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.writePlugin(t, "alpha", "this is not lua (")
	dir := filepath.Join(f.shared, "plugin", "alpha")

	r := f.run(t, "doctor").mustFail(t, "doctor with a plugin that does not load")
	mustContain(t, "doctor", r.stdout, "error  plugin.load-failed  alpha", "parse error", dir, "vfox add --source <url-or-path> alpha")

	report := parseDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json with a plugin that does not load"))
	if severity, _ := report.find("plugin.load-failed"); report.OK || severity != "error" {
		t.Errorf("report = %+v, want the plugin as an error", report)
	}
	// It is added, only broken.
	if _, found := report.find("sdk.plugin-missing"); found {
		t.Errorf("report = %+v, want no missing plugin", report)
	}

	f.run(t, "doctor", "--ignore", "plugin.load-failed:alpha").mustSucceed(t, "doctor with the plugin ignored")
}

// `vfox add` does not replace a link, so doctor must not suggest it.
func TestDoctorReportsALinkedPluginThatDoesNotLoad(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", "this is not lua (")
	dir := filepath.Join(f.shared, "plugin", "alpha")
	target := filepath.Join(f.root, "vfox-alpha")
	must(t, os.Rename(dir, target))
	must(t, env.CreateDirSymlink(target, dir))

	r := f.run(t, "doctor").mustFail(t, "doctor with a linked plugin that does not load")
	mustContain(t, "doctor", r.stdout, "error  plugin.load-failed  alpha", "To repair it, correct the plugin that the link "+dir+" leads to.")
	if strings.Contains(r.stdout, "vfox add") {
		t.Errorf("doctor suggests vfox add, which refuses a link:\n%s", r.stdout)
	}
}

// An older vfox kept the spelling a plugin was added under; the SDK is lower case.
func TestDoctorReportsAPluginThatDoesNotLoadInLowerCase(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "Beta", "this is not lua (")
	dir := filepath.Join(f.shared, "plugin", "Beta")

	r := f.run(t, "doctor").mustFail(t, "doctor with a mixed-case plugin directory")
	mustContain(t, "doctor", r.stdout, "error  plugin.load-failed  beta", dir, "vfox add --source <url-or-path> beta")
	f.run(t, "doctor", "--ignore", "plugin.load-failed:beta").mustSucceed(t, "doctor ignoring the plugin")
}

// The install directory can have the old spelling as well.
func TestDoctorReportsAMixedCasePluginThatLostItsFiles(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.MkdirAll(filepath.Join(f.shared, "plugin", "Gamma"), 0755))
	f.installOnDisk(t, "Gamma", "1.0.0", "gammatool")

	r := f.run(t, "doctor").mustFail(t, "doctor with an empty mixed-case plugin directory")
	mustContain(t, "doctor", r.stdout, "error  plugin.load-failed  gamma")
}

// A plugin without main.lua is loaded from metadata.lua and its hooks.
func TestDoctorReportsAPluginWhoseMetadataDoesNotLoad(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", strings.Replace(plainPlugin, `name="plain"`, `name="alpha"`, 1))
	dir := filepath.Join(f.shared, "plugin", "delta")
	must(t, os.MkdirAll(filepath.Join(dir, "hooks"), 0755))
	must(t, os.WriteFile(filepath.Join(dir, "metadata.lua"), []byte("this is not lua ("), 0644))

	r := f.run(t, "doctor").mustFail(t, "doctor with a metadata.lua that does not load")
	mustContain(t, "doctor", r.stdout, "error  plugin.load-failed  delta", "parse error")
}

func TestDoctorLeavesOutDirectoriesThatAreNoPlugin(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "plain", plainPlugin)
	for _, name := range []string{".git", "my.dir", "node_modules", "empty"} {
		must(t, os.MkdirAll(filepath.Join(f.shared, "plugin", name), 0755))
	}
	r := f.run(t, "doctor").mustSucceed(t, "doctor with stray directories")
	mustContain(t, "doctor", r.stdout, "No problems found.")

	// With installed versions, the directory is a plugin that lost its files.
	f.installOnDisk(t, "empty", "1.0.0", "emptytool")
	r = f.run(t, "doctor").mustFail(t, "doctor with an empty plugin directory of an installed SDK")
	mustContain(t, "doctor", r.stdout, "error  plugin.load-failed  empty")
	if strings.Contains(r.stdout, ".git") || strings.Contains(r.stdout, "node_modules") {
		t.Errorf("doctor reports a stray directory:\n%s", r.stdout)
	}
}

func TestDoctorReportsAPluginThatNeedsANewerVfox(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "future", strings.Replace(plainPlugin, `name="plain"`, `name="future"`, 1)+"PLUGIN.minRuntimeVersion = \"99.0.0\"\n")

	r := f.run(t, "doctor").mustSucceed(t, "doctor")
	mustContain(t, "doctor", r.stdout, "plugin.incompatible  future", "needs vfox 99.0.0", "fix: vfox upgrade")
}

func TestDoctorHonorsTheIgnoreList(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link")
	must(t, os.RemoveAll(external))
	f.run(t, "doctor").mustFail(t, "doctor with a broken link")

	// An ignored error does not fail the check either.
	f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - sdk.link-dangling\n")
	out := f.run(t, "doctor").mustSucceed(t, "doctor with the broken link ignored").stdout
	mustContain(t, "doctor", out, "No problems found.", "1 finding ignored by diagnostics.ignore or --ignore.", "(ignored)")

	report := parseDoctor(t, f.run(t, "doctor", "--json").mustSucceed(t, "doctor --json"))
	if len(report.Findings) != 1 || !report.Findings[0].Ignored || !report.OK {
		t.Errorf("report = %+v, want the one finding kept and marked", report)
	}
}

func TestDoctorIgnoresFindingsForOneRun(t *testing.T) {
	f := newCLIFixture(t, false)
	f.env["__VFOX_SHELL"] = "-"

	ignoreShell := []string{"doctor", "--json", "--ignore", "path.not-activated"}
	report := parseDoctor(t, f.run(t, ignoreShell...).mustSucceed(t, "doctor --json --ignore"))
	if len(report.Findings) != 1 || report.Findings[0].ID != "path.not-activated" || !report.Findings[0].Ignored || !report.OK {
		t.Errorf("report = %+v, want the one finding kept and marked", report)
	}
	out := f.run(t, "doctor", "--ignore", "path.not-activated").mustSucceed(t, "doctor --ignore").stdout
	mustContain(t, "doctor --ignore", out, "No problems found.", "1 finding ignored by diagnostics.ignore or --ignore.")

	// Only for that run.
	report = parseDoctor(t, f.run(t, "doctor", "--json"))
	if len(report.Findings) != 1 || report.Findings[0].Ignored {
		t.Errorf("report = %+v, want the finding not to be ignored without --ignore", report)
	}

	// The other findings still count.
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link")
	must(t, os.RemoveAll(external))
	report = parseDoctor(t, f.run(t, ignoreShell...).mustFail(t, "doctor --ignore with a broken link"))
	for _, finding := range report.Findings {
		if finding.Ignored != (finding.ID == "path.not-activated") {
			t.Errorf("finding = %+v, want only path.not-activated ignored", finding)
		}
	}
	if _, ok := report.find("sdk.link-dangling"); !ok || report.OK {
		t.Errorf("report = %+v, want the broken link to fail the check", report)
	}

	// It can be repeated, narrowed down like an entry of diagnostics.ignore, and
	// adds to that list.
	f.run(t, append(ignoreShell, "--ignore", "sdk.link-dangling:plain")...).mustFail(t, "doctor --ignore for another SDK")
	f.run(t, append(ignoreShell, "--ignore", "sdk.link-dangling:alpha@sys")...).mustSucceed(t, "doctor with two --ignore")
	f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - sdk.link-dangling\n")
	f.run(t, ignoreShell...).mustSucceed(t, "doctor --ignore with diagnostics.ignore")
}

func TestDoctorHonorsTheIgnoreListForNotices(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool") // no receipt: an info finding
	f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - sdk.no-receipt:alpha\n")

	out := f.run(t, "doctor").mustSucceed(t, "doctor").stdout
	mustContain(t, "doctor", out, "No problems found.", "1 finding ignored by diagnostics.ignore or --ignore.", "(ignored)")

	report := parseDoctor(t, f.run(t, "doctor", "--json").mustSucceed(t, "doctor --json"))
	if len(report.Findings) != 1 || !report.Findings[0].Ignored {
		t.Errorf("findings = %+v, want the one finding kept and marked", report.Findings)
	}
}

// shadowFixture is the situation behind pnpm.md: a command of the SDK exists a
// second time in a directory that comes before vfox's in PATH.
type shadowFixture struct {
	*cliFixture
	shadowDir string
}

func newShadowFixture(t *testing.T, dirName string) shadowFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	shadowDir := filepath.Join(f.root, dirName, "bin")
	must(t, os.MkdirAll(shadowDir, 0755))
	writeCommand(t, shadowDir, "alphatool")
	f.env["PATH"] = pathList(shadowDir, filepath.Join(f.userHome, "sdks", "alpha", "bin"), f.system)
	return shadowFixture{cliFixture: f, shadowDir: shadowDir}
}

func TestUseSaysWhenACommandIsShadowed(t *testing.T) {
	f := newShadowFixture(t, "pnpm")

	r := f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use must not fail because of a warning")
	out := r.output()
	mustContain(t, "use", out,
		"Now using", "alpha@1.0.0",
		"`alphatool` runs "+filepath.Join(f.shadowDir, commandFile("alphatool"))+" instead of alpha@1.0.0",
		"comes before vfox in PATH",
		"pnpm put its own alphatool first. See https://example.com/pnpm",
		"path.mode aggressive")
	// The same diagnosis is available on demand, with the same words.
	doctor := f.run(t, "doctor", "alpha").mustSucceed(t, "doctor alpha").stdout
	mustContain(t, "doctor", doctor, "warn   path.shadowed  alpha@1.0.0", "pnpm put its own alphatool first.")
}

// `vfox env` falls back to an installed version when the one a closer scope asks
// for is not installed. `doctor` has to look at the PATH of the version the shell
// really uses, and not skip the check because no configured version is installed.
func TestDoctorChecksTheVersionEnvFallsBackTo(t *testing.T) {
	f := newShadowFixture(t, "pnpm") // alpha@1.0.0 is installed; a pnpm directory comes before vfox's in PATH
	vfoxBin := filepath.Join(f.userHome, "sdks", "alpha", "bin")
	global := filepath.Join(f.userHome, ".vfox.toml")
	project := filepath.Join(f.work, ".vfox.toml")
	must(t, os.WriteFile(global, []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	must(t, os.WriteFile(project, []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644)) // not installed

	// What the shell uses is the global version.
	mustContain(t, "env", f.run(t, "env", "-s", "bash").mustSucceed(t, "env").stdout, shellPath(vfoxBin))

	out := f.run(t, "doctor", "alpha").mustSucceed(t, "doctor alpha").stdout
	mustContain(t, "doctor alpha", out, "warn   path.shadowed  alpha@1.0.0", "pnpm put its own alphatool first.")
	mustContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "path.shadowed  alpha@1.0.0")

	// With nothing installed to fall back to, no version is in use and none can be shadowed.
	must(t, os.Remove(global))
	mustNotContain(t, "doctor alpha", f.run(t, "doctor", "alpha").mustSucceed(t, "doctor alpha").stdout, "path.shadowed")
}

// legacyPlugin reads .legacy-version, the way plugins for .nvmrc and the like do.
const legacyPlugin = `PLUGIN = {name="legacy", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".legacy-version"}}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  local version = content:gsub("%s+", "")
  return {version=version}
end
`

// A version that only a legacy version file asks for is in use as well.
func TestDoctorFollowsALegacyVersionFileLikeEnv(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "legacy", legacyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
	shadowDir := filepath.Join(f.root, "pnpm", "bin")
	must(t, os.MkdirAll(shadowDir, 0755))
	writeCommand(t, shadowDir, "legacytool")
	f.env["PATH"] = pathList(shadowDir, filepath.Join(f.userHome, "sdks", "legacy", "bin"), f.system)

	out := f.run(t, "doctor", "legacy").mustSucceed(t, "doctor legacy").stdout
	mustContain(t, "doctor legacy", out, "warn   path.shadowed  legacy@1.0.0")

	// Switched off, the file is not read by env either, so nothing is in use.
	f.writeUserConfig(t, "legacyVersionFile:\n  enable: false\n")
	mustNotContain(t, "doctor legacy", f.run(t, "doctor", "legacy").mustSucceed(t, "doctor legacy").stdout, "path.shadowed")
}

// A plugin can fail to interpret an existing project version file even though
// its installations are healthy. This should be visible to doctor, not env.
func TestDoctorReportsLegacyHookFailure(t *testing.T) {
	f := newCLIFixture(t, false)
	const readVersion = `  local version = content:gsub("%s+", "")`
	const validateVersion = `  if not version:match("^%d+%.%d+%.%d+$") then error("expected a numeric version") end`
	if !strings.Contains(legacyPlugin, readVersion) {
		t.Fatal("legacy fixture no longer reads the version as expected")
	}
	picky := strings.Replace(legacyPlugin, readVersion, readVersion+"\n"+validateVersion, 1)
	f.writePlugin(t, "legacy", picky)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	f.run(t, "doctor", "--adopt", "legacy@1.0.0").mustSucceed(t, "adopt legacy test installation")
	file := filepath.Join(f.work, ".legacy-version")
	doctor := func(spec string) doctorJSON {
		return parseDoctor(t, f.run(t, "doctor", spec, "--json").mustSucceed(t, "doctor "+spec+" --json"))
	}
	const findingID = "sdk.legacy-parse-failed"
	for _, value := range []string{"", "1.0.0\n"} {
		if value != "" {
			must(t, os.WriteFile(file, []byte(value), 0644))
		}
		if got := doctor("legacy"); len(got.Findings) != 0 {
			t.Errorf("doctor for %q = %+v, want no findings", value, got)
		}
	}
	must(t, os.Remove(file))
	withoutFile := f.run(t, "env", "-s", "bash").mustSucceed(t, "env without file").output()
	must(t, os.WriteFile(file, []byte("lts/*\n"), 0644))
	withInvalidFile := f.run(t, "env", "-s", "bash").mustSucceed(t, "env with invalid file").output()
	if withoutFile != withInvalidFile {
		t.Errorf("legacy parse failure changed env: before %q, after %q", withoutFile, withInvalidFile)
	}
	report := doctor("legacy")
	if !report.OK || len(report.Findings) != 1 {
		t.Fatalf("doctor = %+v, want one non-fatal finding", report)
	}
	finding := report.Findings[0]
	if finding.ID != findingID || finding.Severity != "warn" || finding.SDK != "legacy" || finding.Ignored {
		t.Errorf("finding = %+v, want active warning for legacy", finding)
	}
	mustContain(t, "doctor finding message", finding.Message, ".legacy-version")
	// The reason belongs in the message, as `vfox current` says it (#1138).
	mustContain(t, "doctor finding reason", finding.Message, "expected a numeric version")
	text := f.run(t, "doctor", "legacy").mustSucceed(t, "plain doctor").stdout
	mustContain(t, "plain doctor", text, "sdk.legacy-parse-failed", "warn", ".legacy-version")
	mustNotContain(t, "explicit installed version", f.run(t, "doctor", "legacy@1.0.0").mustSucceed(t, "doctor legacy@1.0.0").stdout, findingID)

	// A file that exists but is not a regular file never reaches the plugin,
	// and it is reported all the same.
	must(t, os.Remove(file))
	must(t, os.Mkdir(file, 0755))
	notRegular := doctor("legacy")
	if len(notRegular.Findings) != 1 || notRegular.Findings[0].ID != findingID {
		t.Fatalf("doctor for a directory = %+v, want one legacy-parse finding", notRegular)
	}
	mustContain(t, "not a regular file", notRegular.Findings[0].Message, ".legacy-version", "is not an ordinary file")
	must(t, os.Remove(file))
	// A link to a device would make the plugin's read hang, so it is refused too.
	// On Windows a link to NUL reads as an ordinary empty file, so this is not
	// the same case there.
	if runtime.GOOS == "windows" {
		t.Logf("skipping the link to %s on Windows", os.DevNull)
	} else if err := os.Symlink(os.DevNull, file); err != nil {
		t.Logf("cannot create a symlink: %v", err)
	} else {
		linked := doctor("legacy")
		if len(linked.Findings) != 1 || linked.Findings[0].ID != findingID {
			t.Fatalf("doctor for a link to %s = %+v, want one legacy-parse finding", os.DevNull, linked)
		}
		mustContain(t, "link to a device", linked.Findings[0].Message, "is not an ordinary file")
		must(t, os.Remove(file))
	}

	// The callback hears about every SDK, so one SDK's failing file must not be
	// reported for another.
	other := strings.NewReplacer(`name="legacy"`, `name="other"`, `".legacy-version"`, `".other-version"`).Replace(legacyPlugin)
	f.writePlugin(t, "other", strings.Replace(other, readVersion, readVersion+"\n"+validateVersion, 1))
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\nother true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".other-version"), []byte("lts/*\n"), 0644))
	must(t, os.WriteFile(file, []byte("lts/*\n"), 0644))
	for _, finding := range doctor("legacy").Findings {
		if finding.SDK == "other" || strings.Contains(finding.Message, ".other-version") {
			t.Errorf("doctor legacy = %+v, want nothing about another SDK's file", finding)
		}
	}
	otherParseFindings := 0
	for _, finding := range doctor("other").Findings {
		if finding.ID == findingID {
			otherParseFindings++
			mustContain(t, "other sdk failure", finding.Message, ".other-version", "expected a numeric version")
		}
	}
	if otherParseFindings != 1 {
		t.Fatalf("doctor other = %+v, want its own legacy-parse finding", doctor("other").Findings)
	}

	f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - sdk.legacy-parse-failed:legacy\n")
	ignored := doctor("legacy")
	if len(ignored.Findings) != 1 || !ignored.Findings[0].Ignored {
		t.Errorf("ignored doctor = %+v, want marked ignored finding", ignored)
	}
}

// Linking a system or Homebrew installation is the usual way to meet this: a
// directory in front of vfox's holds a link to the very command the SDK provides.
func TestDoctorDoesNotCallALinkToTheSDKsOwnCommandAShadow(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link")
	front := filepath.Join(f.root, "homebrew", "bin")
	must(t, os.MkdirAll(front, 0755))
	command := filepath.Join(front, commandFile("alphatool"))
	linkFile(t, filepath.Join(external, "bin", commandFile("alphatool")), command)
	f.env["PATH"] = pathList(front, filepath.Join(f.userHome, "sdks", "alpha", "bin"), f.system)

	out := f.run(t, "use", "-g", "alpha@sys").mustSucceed(t, "use").output()
	mustContain(t, "use", out, "Now using", "alpha@sys")
	mustNotContain(t, "use", out, "comes before vfox")
	mustContain(t, "doctor", f.run(t, "doctor", "alpha").mustSucceed(t, "doctor").stdout, "No problems found.")

	// Another file of that name in the same place is a shadow.
	must(t, os.Remove(command))
	writeCommand(t, front, "alphatool")
	out = f.run(t, "use", "-g", "alpha@sys").mustSucceed(t, "use").output()
	mustContain(t, "use", out, "`alphatool` runs "+command+" instead of alpha@sys")
	mustContain(t, "doctor", f.run(t, "doctor", "alpha").mustSucceed(t, "doctor").stdout, "warn   path.shadowed  alpha@sys")
}

func TestUseStaysQuietWhenNothingIsShadowed(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.env["PATH"] = pathList(filepath.Join(f.userHome, "sdks", "alpha", "bin"), f.system)
	out := f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output()
	mustContain(t, "use", out, "Now using")
	mustNotContain(t, "use", out, "comes before vfox", "WARNING")
}

func TestUseWarningCanBeSwitchedOffOrIgnored(t *testing.T) {
	t.Run("diagnostics.onUse", func(t *testing.T) {
		f := newShadowFixture(t, "pnpm")
		f.writeUserConfig(t, "diagnostics:\n  onUse: false\n")
		mustNotContain(t, "use", f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output(), "comes before vfox")
		// Switching it off for `use` does not switch off `doctor`.
		mustContain(t, "doctor", f.run(t, "doctor", "alpha").mustSucceed(t, "doctor").stdout, "path.shadowed")
	})
	t.Run("diagnostics.ignore", func(t *testing.T) {
		f := newShadowFixture(t, "pnpm")
		f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - path.shadowed:alpha\n")
		mustNotContain(t, "use", f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output(), "comes before vfox")
	})
	t.Run("an entry for another SDK", func(t *testing.T) {
		f := newShadowFixture(t, "pnpm")
		f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - path.shadowed:plain\n")
		mustContain(t, "use", f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output(), "comes before vfox")
	})
}

func TestUseStaysQuietAboutAnActiveVirtualenv(t *testing.T) {
	f := newShadowFixture(t, "venv")
	f.env["VIRTUAL_ENV"] = filepath.Join(f.root, "venv")
	out := f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output()
	mustContain(t, "use", out, "Now using")
	mustNotContain(t, "use", out, "comes before vfox")
	// It is still on record for whoever asks.
	mustContain(t, "doctor", f.run(t, "doctor", "alpha").mustSucceed(t, "doctor").stdout, "info   path.shadowed")
}

func TestUseUnderTheBaselineMode(t *testing.T) {
	// A directory that was in PATH when vfox was activated, and a mode that puts
	// such directories behind vfox's: nothing shadows vfox any more. That mode is
	// the default, so it makes no difference whether the file says so.
	f := newShadowFixture(t, "system-path-helper")
	f.env["__VFOX_ORIG_PATH"] = pathList(f.shadowDir, f.system)
	for _, content := range []string{"", "path:\n  mode: baseline\n"} {
		f.writeUserConfig(t, content)
		out := f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output()
		mustNotContain(t, "use", out, "comes before vfox")
	}

	// The legacy mode keeps it in front, and says where it came from and how to
	// change that.
	f.writeUserConfig(t, "path:\n  mode: legacy\n")
	out := f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use").output()
	mustContain(t, "use", out, "comes before vfox", "already in PATH when vfox was activated", "`path.mode` is `legacy`", "path.mode baseline")
}

// mustFindNotInstalled checks that doctor names version of sdk as configured
// but not installed, in its text and in its JSON, without failing because of it.
func mustFindNotInstalled(t *testing.T, f *cliFixture, sdkName, version, message string) {
	t.Helper()
	mustFindNotInstalledWithFix(t, f, sdkName, version, message, "vfox install "+sdkName+"@"+version)
}

// mustFindNotInstalledWithFix is mustFindNotInstalled with the fix doctor must
// give, or none when fix is empty.
func mustFindNotInstalledWithFix(t *testing.T, f *cliFixture, sdkName, version, message, fix string) {
	t.Helper()
	subject := sdkName + "@" + version
	out := f.run(t, "doctor", sdkName).mustSucceed(t, "doctor "+sdkName+" must not fail because of a warning").stdout
	mustContain(t, "doctor "+sdkName, out, "warn   sdk.not-installed  "+subject, message)
	if fix != "" {
		mustContain(t, "doctor "+sdkName, out, "fix: "+fix)
	} else if block := out[strings.Index(out, "sdk.not-installed  "+subject):]; strings.Contains(strings.SplitN(block, "\n\n", 2)[0], "fix:") {
		t.Errorf("doctor %s gives a fix for %s, want none:\n%s", sdkName, subject, out)
	}
	mustContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "sdk.not-installed  "+subject)

	report := parseDoctor(t, f.run(t, "doctor", sdkName, "--json").mustSucceed(t, "doctor "+sdkName+" --json"))
	for _, finding := range report.Findings {
		if finding.ID != "sdk.not-installed" {
			continue
		}
		wantFix := []string{}
		if fix != "" {
			wantFix = []string{fix}
		}
		if finding.Severity != "warn" || finding.SDK != sdkName || finding.Version != version || finding.Message != message ||
			strings.Join(finding.Fix, "\n") != strings.Join(wantFix, "\n") {
			t.Errorf("doctor --json reported %+v", finding)
		}
		return
	}
	t.Errorf("doctor --json = %+v, want a sdk.not-installed finding", report)
}

// A project that asks for a version that is not installed gets the one of the
// global scope, which env falls back to; doctor says so.
func TestDoctorReportsAProjectVersionThatIsNotInstalled(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644))

	mustFindNotInstalled(t, f, "alpha", "2.0.0",
		"The project scope asks for alpha@2.0.0, which is not installed; alpha@1.0.0 is in use.")

	// Asked about another version, doctor checks only that one.
	mustNotContain(t, "doctor alpha@1.0.0", f.run(t, "doctor", "alpha@1.0.0").mustSucceed(t, "doctor alpha@1.0.0").stdout, "sdk.not-installed")

	// With nothing to fall back to, no version is in use.
	must(t, os.Remove(filepath.Join(f.userHome, ".vfox.toml")))
	mustFindNotInstalled(t, f, "alpha", "2.0.0",
		"The project scope asks for alpha@2.0.0, which is not installed; no version of alpha is in use.")

	// Once it is installed, there is nothing to report.
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	mustNotContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "sdk.not-installed")
}

// A legacy version file, such as the one of a wrapper, counts as the project's.
func TestDoctorReportsALegacyVersionThatIsNotInstalled(t *testing.T) {
	f := newLegacyCurrentFixture(t, "2.0.0")
	f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))

	mustFindNotInstalled(t, f, "legacy", "3.0.0",
		"The project scope asks for legacy@3.0.0, which is not installed; legacy@2.0.0 is in use.")
}

// install drops a leading "v" and env does not, so installing what the version
// file names does not help: doctor says to name the version without the v.
func TestDoctorReportsAVersionWithALeadingV(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"v1.0.0\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "alpha", "v1.0.0",
		"The project scope asks for alpha@v1.0.0, which is not installed; no version of alpha is in use. "+
			"vfox env does not drop the leading v: the project version file must name 1.0.0.",
		"vfox install alpha@1.0.0")

	// Where install puts it, which env does not find under v1.0.0.
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	mustFindNotInstalledWithFix(t, f, "alpha", "v1.0.0",
		"The project scope asks for alpha@v1.0.0, which is not installed; no version of alpha is in use. "+
			"vfox env does not drop the leading v: the project version file must name 1.0.0.",
		"")

	// Named without the v, it is installed.
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	mustNotContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "sdk.not-installed")
}

// install resolves latest to a version number and env does not, so doctor says
// that the version file needs a concrete version.
func TestDoctorReportsLatest(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "3.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"3.0.0\"\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"latest\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "alpha", "latest",
		"The project scope asks for alpha@latest, which is not installed; alpha@3.0.0 is in use. "+
			"vfox env does not resolve latest: the project version file needs a concrete version of alpha.",
		"")
}

// A v that does not start a version number is part of the name: doctor does
// not cut it off.
func TestDoctorKeepsTheVOfAName(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"vendor\"\n"), 0644))

	mustFindNotInstalled(t, f, "alpha", "vendor",
		"The project scope asks for alpha@vendor, which is not installed; no version of alpha is in use.")
}

// install resolves a partial version such as 22 to a full one and env does
// not, so doctor names the installed release the version file must name, or
// says that install may resolve it to another version.
func TestDoctorReportsAPartialVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"22\"\n"), 0644))

	mustFindNotInstalled(t, f, "alpha", "22",
		"The project scope asks for alpha@22, which is not installed; no version of alpha is in use. "+
			"vfox install may resolve 22 to another version, which the project version file then has to name.")

	// What install puts there, which env does not find under 22.
	f.installOnDisk(t, "alpha", "22.1.0", "alphatool")
	f.installOnDisk(t, "alpha", "22.10.2", "alphatool")
	f.installOnDisk(t, "alpha", "220.0.0", "alphatool")
	mustFindNotInstalledWithFix(t, f, "alpha", "22",
		"The project scope asks for alpha@22, which is not installed; no version of alpha is in use. "+
			"vfox env does not resolve 22 to a full version: alpha@22.10.2 is installed, so the project version file must name 22.10.2.",
		"")

	// Named in full, it is installed.
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"22.10.2\"\n"), 0644))
	mustNotContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "sdk.not-installed")
}

// The same holds for a partial version in a legacy version file, such as an
// .nvmrc that holds 22.
func TestDoctorReportsAPartialLegacyVersion(t *testing.T) {
	f := newLegacyCurrentFixture(t, "2.0.0")
	f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	f.installOnDisk(t, "legacy", "3.1.4", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "legacy", "3",
		"The project scope asks for legacy@3, which is not installed; legacy@2.0.0 is in use. "+
			"vfox env does not resolve 3 to a full version: legacy@3.1.4 is installed, so the project version file must name 3.1.4.",
		"")
}

// A linked version whose target is gone is reported as a dangling link only:
// installing it again is not the fix, and may not even be possible.
func TestDoctorLeavesADanglingLinkToItsOwnFinding(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@jdk", external).mustSucceed(t, "link")
	f.run(t, "alias", "set", "alpha", "work", "jdk").mustSucceed(t, "alias set")
	must(t, os.RemoveAll(external))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"jdk\"\n"), 0644))

	out := f.run(t, "doctor", "alpha").mustFail(t, "doctor with a broken link").stdout
	mustContain(t, "doctor alpha", out, "error  sdk.link-dangling  alpha@jdk", "fix: vfox uninstall alpha@jdk")
	mustNotContain(t, "doctor alpha", out, "sdk.not-installed", "vfox install")

	// Nor is it when the version file names an alias of it.
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"work\"\n"), 0644))
	out = f.run(t, "doctor", "alpha").mustFail(t, "doctor with an alias of a broken link").stdout
	mustContain(t, "doctor alpha", out, "error  sdk.link-dangling  alpha@jdk", "fix: vfox uninstall alpha@jdk",
		"sdk.not-installed  alpha@work", "work is an alias for jdk")
	mustNotContain(t, "doctor alpha", out, "vfox install")
}

// installWith installs sdk@version with its plugin and gives the installation,
// which the test plugins leave empty, a command under name.
func installWith(t *testing.T, f *cliFixture, sdkName, request, name string, args ...string) {
	t.Helper()
	f.run(t, append(append([]string{"install"}, args...), sdkName+"@"+request)...).mustSucceed(t, "install "+sdkName+"@"+request)
	bin := filepath.Join(f.shared, "cache", sdkName, "v-"+name, sdkName+"-"+name, "bin")
	must(t, os.MkdirAll(bin, 0755))
	writeCommand(t, bin, sdkName+"tool")
}

// gradlePlugin installs a version under the name it is asked for, as vfox-gradle
// does: 8.10 is a release of its own, beside 8.10.2.
const gradlePlugin = `PLUGIN = {name="eta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="8.10.2"}, {version="8.10"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

// A version such as 8.10 may be a release of its own, so doctor keeps the
// install fix and offers the installed 8.10.2 as an alternative.
func TestDoctorKeepsTheInstallFixOfAFullVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "eta", gradlePlugin)
	installWith(t, f, "eta", "8.10.2", "8.10.2")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\neta = \"8.10\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "eta", "8.10",
		"The project scope asks for eta@8.10, which is not installed; no version of eta is in use. "+
			"vfox env does not resolve 8.10 to 8.10.2: if 8.10 is not a release of its own, the project version file can name the installed 8.10.2 instead.",
		"vfox install eta@8.10")

	// Following the fix clears the finding.
	installWith(t, f, "eta", "8.10", "8.10")
	mustNotContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "sdk.not-installed")
}

// A copy made with install --as is selected by its own name only, as by vfox
// use, so doctor does not offer it for a version it merely starts with.
func TestDoctorDoesNotOfferACopy(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "gamma", gammaPlugin)
	installWith(t, f, "gamma", "3.12", "3.12.7-db", "--as", "3.12.7-db")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\ngamma = \"3\"\n"), 0644))
	f.run(t, "use", "-p", "gamma@3").mustFail(t, "use -p gamma@3 must not select the copy")

	mustFindNotInstalledWithFix(t, f, "gamma", "3",
		"The project scope asks for gamma@3, which is not installed; no version of gamma is in use. "+
			"vfox install may resolve 3 to another version, which the project version file then has to name.",
		"vfox install gamma@3")
}

// install resolves 3.12 to 3.12.7, whose receipt says 3.12 was asked for, so
// doctor names it instead of suggesting the same install again.
func TestDoctorNamesWhatInstallResolvedTheVersionTo(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "gamma", gammaPlugin)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\ngamma = \"3.12\"\n"), 0644))
	installWith(t, f, "gamma", "3.12", "3.12.7")

	mustFindNotInstalledWithFix(t, f, "gamma", "3.12",
		"The project scope asks for gamma@3.12, which is not installed; no version of gamma is in use. "+
			"vfox install gamma@3.12 installed it as gamma@3.12.7, which vfox env does not find under 3.12: the project version file must name 3.12.7.",
		"")
}

// epsilonPlugin names an install after its build, as vfox-java does: a request
// for 21.0.5-tem is installed as 21.0.5+11-tem.
const epsilonPlugin = `PLUGIN = {name="epsilon", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="21.0.5+11-tem"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.version == "21.0.5-tem" then return {version="21.0.5+11-tem"} end
  return {version=ctx.version}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

func TestDoctorNamesTheVersionInstallRenamedTo(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "epsilon", epsilonPlugin)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nepsilon = \"21.0.5-tem\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "epsilon", "21.0.5-tem",
		"The project scope asks for epsilon@21.0.5-tem, which is not installed; no version of epsilon is in use.",
		"vfox install epsilon@21.0.5-tem")

	installWith(t, f, "epsilon", "21.0.5-tem", "21.0.5+11-tem")
	mustFindNotInstalledWithFix(t, f, "epsilon", "21.0.5-tem",
		"The project scope asks for epsilon@21.0.5-tem, which is not installed; no version of epsilon is in use. "+
			"vfox install epsilon@21.0.5-tem installed it as epsilon@21.0.5+11-tem, which vfox env does not find under 21.0.5-tem: the project version file must name 21.0.5+11-tem.",
		"")

	// Named as installed, it is found.
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nepsilon = \"21.0.5+11-tem\"\n"), 0644))
	mustNotContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "sdk.not-installed")
}

// A leading v and a partial version together: once install has put 22.1.0
// there, doctor names it instead of the same install again.
func TestDoctorReportsAPartialVersionWithALeadingV(t *testing.T) {
	f := newCLIFixture(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"v22\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "alpha", "v22",
		"The project scope asks for alpha@v22, which is not installed; no version of alpha is in use. "+
			"vfox env does not drop the leading v: the project version file must name 22. "+
			"vfox install may resolve 22 to another version, which the project version file then has to name.",
		"vfox install alpha@22")

	f.installOnDisk(t, "alpha", "22.1.0", "alphatool")
	mustFindNotInstalledWithFix(t, f, "alpha", "v22",
		"The project scope asks for alpha@v22, which is not installed; no version of alpha is in use. "+
			"vfox env does not resolve v22 to a full version: alpha@22.1.0 is installed, so the project version file must name 22.1.0.",
		"")
}

// hookPlugin has a PreUse hook that prints a line and leaves a file behind,
// neither of which doctor, which only reads, may cause.
func hookPlugin(mark string) string {
	return `PLUGIN = {name="theta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:PreUse(ctx)
  print("PREUSE RAN")
  local file = io.open(` + strconv.Quote(mark) + `, "a")
  file:write(ctx.version .. "\n")
  file:close()
  return nil
end
`
}

func TestDoctorDoesNotRunPreUse(t *testing.T) {
	f := newCLIFixture(t, false)
	mark := filepath.Join(f.root, "preuse-ran")
	f.writePlugin(t, "theta", hookPlugin(mark))
	f.installOnDisk(t, "theta", "22.1.0", "thetatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\ntheta = \"22\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "theta", "22",
		"The project scope asks for theta@22, which is not installed; no version of theta is in use. "+
			"vfox env does not resolve 22 to a full version: theta@22.1.0 is installed, so the project version file must name 22.1.0.",
		"")
	mustNotContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").output(), "PREUSE RAN")
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Errorf("doctor ran the PreUse hook of the plugin, which wrote %s (stat: %v)", mark, err)
	}
}

// The version comes from a file anyone can write: doctor must not turn one
// that is not a version name into a fix line, or print it as it is.
func TestDoctorDoesNotPrintAnUnsafeVersionAsIs(t *testing.T) {
	for _, version := range []string{"1.0.0; touch PWNED", "$(touch PWNED)", "1.0.0\nvfox uninstall alpha@1.0.0", "1.0.0\x1b[2K\x1b[1A", ">=18 <20"} {
		t.Run(strconv.Quote(version), func(t *testing.T) {
			f := newCLIFixture(t, false)
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = "+strconv.Quote(version)+"\n"), 0644))

			out := f.run(t, "doctor", "alpha").mustSucceed(t, "doctor alpha").stdout
			want := fmt.Sprintf("The project scope asks for version %q of alpha, which is not a version vfox can install; no version of alpha is in use.", version)
			mustContain(t, "doctor alpha", out, "warn   sdk.not-installed  alpha\n", want)
			mustNotContain(t, "doctor alpha", out, "fix:", "\x1b", "PWNED;", "alpha@1.0.0;")
			for _, line := range strings.Split(out, "\n") {
				if strings.TrimSpace(line) == "vfox uninstall alpha@1.0.0" {
					t.Errorf("doctor printed the text after the newline as a line of its own:\n%s", out)
				}
			}

			report := parseDoctor(t, f.run(t, "doctor", "alpha", "--json").mustSucceed(t, "doctor alpha --json"))
			found := false
			for _, finding := range report.Findings {
				if finding.ID == "sdk.not-installed" {
					found = true
					if finding.Version != "" || finding.Message != want || len(finding.Fix) != 0 {
						t.Errorf("doctor --json reported %+v", finding)
					}
				}
			}
			if !found {
				t.Errorf("doctor --json = %+v, want a sdk.not-installed finding", report)
			}
		})
	}
}

// A health check of one version must not pass because the version is not there.
func TestDoctorRefusesAVersionThatIsNotInstalled(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.1.0", "alphatool")
	f.run(t, "doctor", "alpha@1.1.0").mustSucceed(t, "doctor of an installed version")

	for _, spec := range []string{"alpha@9.9.9", "alpha@1.1"} {
		for _, args := range [][]string{{"doctor", spec}, {"doctor", "--json", spec}, {"doctor", "--ignore", "sdk.not-installed", spec}} {
			what := strings.Join(args, " ")
			r := f.run(t, args...).mustFail(t, what)
			mustContain(t, what, r.stderr, spec+" is not installed")
			if r.stdout != "" {
				t.Errorf("%s printed a report: %q", what, r.stdout)
			}
		}
	}
}

func TestDoctorRefusesAVersionThatIsAPath(t *testing.T) {
	f := newCLIFixture(t, false)
	notes := filepath.Join(f.root, "Documents", "notes.txt")
	must(t, os.MkdirAll(filepath.Dir(notes), 0755))
	must(t, os.WriteFile(notes, []byte("keep me"), 0644))
	f.writeUserConfig(t, "aliases:\n  alpha:\n    stable: x/../../../../Documents\n")

	outside := filepath.Dir(notes)
	for _, version := range []string{
		"stable",
		"x/../../../../Documents",
		"..",
		".",
		`x\..\..\..\..\Documents`,
	} {
		for _, adopt := range []bool{false, true} {
			what := "doctor alpha@" + version
			args := []string{"doctor", "alpha@" + version}
			if adopt {
				what = "doctor --adopt alpha@" + version
				args = []string{"doctor", "--adopt", "alpha@" + version}
			}
			t.Run(what, func(t *testing.T) {
				r := f.run(t, args...).mustFail(t, what)
				mustContain(t, what, r.stderr, "invalid version", `it must not be ".", ".." or contain '/' or '\'`)
				mustNotContain(t, what, r.output(), "sdk.payload-empty", "Remove that directory", "runtime not found", "Could not adopt", "receipt", outside)
				if _, err := os.Stat(notes); err != nil {
					t.Errorf("a folder outside the SDK is gone: %v", err)
				}
			})
		}
	}
}

// Neither env nor install resolves an alias in a version file, so doctor names
// the version the alias stands for, and offers to install only that one.
func TestDoctorReportsAnAlias(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "alias", "set", "alpha", "work", "1.0.0").mustSucceed(t, "alias set")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"work\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "alpha", "work",
		"The project scope asks for alpha@work, which is not installed; no version of alpha is in use. "+
			"vfox env does not resolve aliases: work is an alias for 1.0.0, so the project version file must name 1.0.0.",
		"")

	// The version the alias stands for is gone: installing it is the fix.
	must(t, os.RemoveAll(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0")))
	mustFindNotInstalledWithFix(t, f, "alpha", "work",
		"The project scope asks for alpha@work, which is not installed; no version of alpha is in use. "+
			"vfox env does not resolve aliases: work is an alias for 1.0.0, so the project version file must name 1.0.0.",
		"vfox install alpha@1.0.0")

	// Named by its version, it is installed.
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	mustNotContain(t, "doctor", f.run(t, "doctor").mustSucceed(t, "doctor").stdout, "sdk.not-installed")
}

// An alias from a hand-edited or shared config may stand for something that
// is no version: doctor quotes it and builds no fix from it.
func TestDoctorGivesNoFixForAnAliasOfNoVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writeUserConfig(t, "aliases:\n  alpha:\n    work: \"1.0.0; touch PWNED\"\n")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"work\"\n"), 0644))

	mustFindNotInstalledWithFix(t, f, "alpha", "work",
		"The project scope asks for alpha@work, which is not installed; no version of alpha is in use. "+
			"vfox env does not resolve aliases: work is an alias for \"1.0.0; touch PWNED\", which is not a version vfox can install.",
		"")
}

// An alias from a hand-edited or shared config may stand for latest, a version
// with a leading v or a partial version, which env does not resolve either:
// doctor gives it the advice of a version written in the version file.
func TestDoctorAdvisesOnWhatAnAliasStandsFor(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"work\"\n"), 0644))
	const asks = "The project scope asks for alpha@work, which is not installed; no version of alpha is in use. "

	for _, tc := range []struct{ target, advice string }{
		{"1", "vfox env does not resolve aliases: work is an alias for 1. vfox env does not resolve 1 to a full version: alpha@1.0.0 is installed, so the project version file must name 1.0.0."},
		{"v1.0.0", "vfox env does not resolve aliases: work is an alias for v1.0.0. vfox env does not drop the leading v: the project version file must name 1.0.0."},
		{"latest", "vfox env does not resolve aliases: work is an alias for latest. vfox env does not resolve latest: the project version file needs a concrete version of alpha."},
	} {
		f.writeUserConfig(t, "aliases:\n  alpha:\n    work: \""+tc.target+"\"\n")
		mustFindNotInstalledWithFix(t, f, "alpha", "work", asks+tc.advice, "")
	}

	// A partial version with nothing installed for it is installed.
	must(t, os.RemoveAll(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0")))
	f.writeUserConfig(t, "aliases:\n  alpha:\n    work: \"2\"\n")
	mustFindNotInstalledWithFix(t, f, "alpha", "work",
		asks+"vfox env does not resolve aliases: work is an alias for 2. vfox install may resolve 2 to another version, which the project version file then has to name.",
		"vfox install alpha@2")
}

func TestDoctorReportsUnreadableConfigFiles(t *testing.T) {
	const findingID = "config.unreadable"
	brokenTOML := "[tools]\nalpha = \"3.1.0\n"

	parseDetailDoctor := func(t *testing.T, r cliResult) []struct {
		ID       string
		Severity string
		SDK      string
		Message  string
		Detail   map[string]string
		Fix      []string
		Ignored  bool
	} {
		t.Helper()
		var report struct {
			OK       bool
			Findings []struct {
				ID       string
				Severity string
				SDK      string
				Message  string
				Detail   map[string]string
				Fix      []string
				Ignored  bool
			}
		}
		if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
			t.Fatalf("doctor --json printed %q: %v", r.stdout, err)
		}
		if len(report.Findings) > 0 && !report.Findings[0].Ignored && report.Findings[0].Severity == "error" && report.OK {
			t.Errorf("report.OK = true with active error finding: %+v", report)
		}
		return report.Findings
	}

	t.Run("each scope independently", func(t *testing.T) {
		for _, tc := range []struct {
			scope string
			file  func(f *cliFixture) string
		}{
			{"global", func(f *cliFixture) string { return filepath.Join(f.userHome, ".vfox.toml") }},
			{"session", func(f *cliFixture) string {
				return filepath.Join(f.userHome, "tmp", "test-session", ".vfox.toml")
			}},
			{"project", func(f *cliFixture) string { return filepath.Join(f.work, ".vfox.toml") }},
		} {
			t.Run(tc.scope, func(t *testing.T) {
				f := newCLIFixture(t, false)
				cfgPath := tc.file(f)
				must(t, os.MkdirAll(filepath.Dir(cfgPath), 0755))
				must(t, os.WriteFile(cfgPath, []byte(brokenTOML), 0644))

				r := f.run(t, "doctor").mustFail(t, "doctor with broken "+tc.scope+" config")
				mustContain(t, "plain doctor", r.stdout, "error  "+findingID, tc.scope, cfgPath, "strings cannot contain newlines", "fix: correct line 2 of "+cfgPath)

				findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
				if len(findings) != 1 {
					t.Fatalf("findings = %+v, want 1", findings)
				}
				got := findings[0]
				if got.ID != findingID || got.Severity != "error" || got.SDK != "" || got.Ignored {
					t.Errorf("finding = %+v, want active unscoped config.unreadable error", got)
				}
				if got.Detail["scope"] != tc.scope || got.Detail["path"] != cfgPath {
					t.Errorf("detail = %+v, want scope=%s path=%s", got.Detail, tc.scope, cfgPath)
				}
				mustContain(t, "message", got.Message, "vfox env fails until it is fixed.")
				mustNotContain(t, "message", got.Message, "vfox env, use and exec fail")

				// doctor <sdk> still reports config.unreadable.
				sdkRes := f.run(t, "doctor", "alpha").mustFail(t, "doctor alpha")
				mustContain(t, "doctor alpha", sdkRes.stdout, findingID, cfgPath)

				// Ignoring with an SDK suffix does not silence it; bare ID does.
				f.run(t, "doctor", "--ignore", findingID+":alpha").mustFail(t, "scoped ignore must not match")
				ignoredRes := f.run(t, "doctor", "--ignore", findingID, "--json").mustSucceed(t, "bare --ignore")
				ignored := parseDetailDoctor(t, ignoredRes)
				if len(ignored) != 1 || !ignored[0].Ignored {
					t.Errorf("ignored = %+v, want 1 ignored finding", ignored)
				}

				// vfox current keeps reporting no configured version as before.
				cur := f.run(t, "current", "alpha").mustFail(t, "current alpha")
				mustContain(t, "current alpha", cur.output(), "no current version of alpha")
			})
		}
	})

	t.Run("multiple broken scopes are all reported", func(t *testing.T) {
		f := newCLIFixture(t, false)
		globalCfg := filepath.Join(f.userHome, ".vfox.toml")
		sessionDir := filepath.Join(f.userHome, "tmp", "test-session")
		sessionCfg := filepath.Join(sessionDir, "vfox.toml")
		projectCfg := filepath.Join(f.work, ".vfox.toml")
		must(t, os.MkdirAll(sessionDir, 0755))
		must(t, os.WriteFile(globalCfg, []byte(brokenTOML), 0644))
		must(t, os.WriteFile(sessionCfg, []byte(brokenTOML), 0644))
		must(t, os.WriteFile(projectCfg, []byte(brokenTOML), 0644))

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 3 {
			t.Fatalf("findings = %+v, want 3 findings (one per scope)", findings)
		}
		scopes := make(map[string]string, 3)
		for _, got := range findings {
			scopes[got.Detail["scope"]] = got.Detail["path"]
		}
		if scopes["global"] != globalCfg || scopes["session"] != sessionCfg || scopes["project"] != projectCfg {
			t.Errorf("scopes = %+v", scopes)
		}

		// diagnostics.ignore with bare ID silences all of them and exits 0.
		f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - config.unreadable\n")
		ignored := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustSucceed(t, "doctor --json with diagnostics.ignore"))
		if len(ignored) != 3 {
			t.Fatalf("ignored = %+v, want 3 ignored findings", ignored)
		}
		for _, got := range ignored {
			if !got.Ignored {
				t.Errorf("finding not ignored: %+v", got)
			}
		}
	})

	t.Run("inside vfox home reports the shared file once", func(t *testing.T) {
		f := newCLIFixture(t, false)
		cfgPath := filepath.Join(f.userHome, ".vfox.toml")
		must(t, os.WriteFile(cfgPath, []byte(brokenTOML), 0644))
		f.work = f.userHome

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 {
			t.Fatalf("findings = %+v, want 1 finding when cwd is vfox home", findings)
		}
		if findings[0].Detail["path"] != cfgPath {
			t.Errorf("detail = %+v, want path=%s", findings[0].Detail, cfgPath)
		}
	})

	t.Run("unreadable .tool-versions", func(t *testing.T) {
		f := newCLIFixture(t, false)
		tvPath := filepath.Join(f.work, ".tool-versions")
		must(t, os.Mkdir(tvPath, 0755))

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		if findings[0].Detail["scope"] != "project" || findings[0].Detail["path"] != tvPath {
			t.Errorf("detail = %+v, want scope=project path=%s", findings[0].Detail, tvPath)
		}
		mustContain(t, "message", findings[0].Message, tvPath, "not a regular file")
	})

	t.Run("duplicate key drops trailing period and points to its line", func(t *testing.T) {
		f := newCLIFixture(t, false)
		cfgPath := filepath.Join(f.work, ".vfox.toml")
		must(t, os.WriteFile(cfgPath, []byte("[tools]\nalpha = \"1.0.0\"\nalpha = \"2.0.0\"\n"), 0644))

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		mustContain(t, "message", findings[0].Message, "has already been defined. vfox env fails until it is fixed.")
		mustNotContain(t, "message", findings[0].Message, "..")
		mustContain(t, "fix", strings.Join(findings[0].Fix, " "), "correct line 3 of "+cfgPath)
	})

	t.Run("wrong value type falls back to generic hint", func(t *testing.T) {
		f := newCLIFixture(t, false)
		cfgPath := filepath.Join(f.work, ".vfox.toml")
		content := "\n\n[tools]\n\n\n\n\nalpha = 3\n"
		must(t, os.WriteFile(cfgPath, []byte(content), 0644))

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		fix := strings.Join(findings[0].Fix, " ")
		mustContain(t, "fix", fix, "fix or remove "+cfgPath)
		mustNotContain(t, "fix", fix, "correct line")
	})

	t.Run("reason is capped at 200 characters", func(t *testing.T) {
		f := newCLIFixture(t, false)
		cfgPath := filepath.Join(f.work, ".vfox.toml")
		longKey := strings.Repeat("k", 240)
		content := fmt.Sprintf("[tools]\n%s = \"1.0.0\"\n%s = \"2.0.0\"\n", longKey, longKey)
		must(t, os.WriteFile(cfgPath, []byte(content), 0644))

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		msg := findings[0].Message
		const prefix = "cannot be read: "
		const suffix = " vfox env fails until it is fixed."
		_, rest, ok := strings.Cut(msg, prefix)
		if !ok {
			t.Fatalf("message %q missing %q", msg, prefix)
		}
		reason, ok := strings.CutSuffix(rest, suffix)
		if !ok {
			t.Fatalf("message %q missing %q", msg, suffix)
		}
		if got := len([]rune(reason)); got != 203 || !strings.HasSuffix(reason, "...") {
			t.Errorf("reason = %q (len=%d runes), want 200 runes plus ellipsis", reason, got)
		}
		mustNotContain(t, "message", msg, "....", longKey)
	})

	t.Run("newline-sensitive syntax errors point to the mistake line", func(t *testing.T) {
		cases := []struct {
			name     string
			content  string
			wantLine int
		}{
			{name: "table header LF", content: "[tools\nalpha = \"1\"\n", wantLine: 1},
			{name: "dotted table header LF", content: "[tools.alpha\nalpha = \"1\"\n", wantLine: 1},
			{name: "array table header LF", content: "[[tools]\nalpha = \"1\"\n", wantLine: 1},
			{name: "table header CRLF", content: "[tools\r\nalpha = \"1\"\r\n", wantLine: 1},
			{name: "table header on line 2 LF", content: "\n[tools\nalpha = \"1\"\n", wantLine: 2},
			{name: "table header trailing LF only", content: "[tools\n", wantLine: 1},
			{name: "bare plus LF", content: "[tools]\nalpha = +\nbeta = \"1\"\n", wantLine: 2},
			{name: "bare minus LF", content: "[tools]\nalpha = -\nbeta = \"1\"\n", wantLine: 2},
			{name: "bare plus CRLF", content: "[tools]\r\nalpha = +\r\nbeta = \"1\"\r\n", wantLine: 2},
			{name: "trailing backslash escape LF", content: "[tools]\nalpha = \"1\\\nbeta = \"1\"\n", wantLine: 2},
			{name: "trailing backslash escape CRLF", content: "[tools]\r\nalpha = \"1\\\r\nbeta = \"1\"\r\n", wantLine: 2},
			{name: "trailing backslash escape EOF line 1", content: "alpha = \"1\\", wantLine: 1},
			{name: "trailing backslash escape EOF line 2", content: "[tools]\nalpha = \"1\\", wantLine: 2},
			{name: "short unicode escape LF", content: "[tools]\nalpha = \"\\u12\nbeta = \"1\"\n", wantLine: 2},
			{name: "short unicode escape CRLF", content: "[tools]\r\nalpha = \"\\u12\r\nbeta = \"1\"\r\n", wantLine: 2},
			{name: "hex escape LF", content: "[tools]\nalpha = \"\\x1\nbeta = \"1\"\n", wantLine: 2},
			{name: "hex escape CRLF", content: "[tools]\r\nalpha = \"\\x1\r\nbeta = \"1\"\r\n", wantLine: 2},
			{name: "long unicode escape LF", content: "[tools]\nalpha = \"\\U1234\nbeta = \"1\"\n", wantLine: 2},
			{name: "multiline string hex escape LF", content: "[tools]\nalpha = \"\"\"\nline3\n\\x1\n\"\"\"\n", wantLine: 4},
			{name: "unclosed basic string CRLF line 1", content: "alpha = \"1\r\nbeta = \"2\"\r\n", wantLine: 1},
			{name: "unclosed basic string CRLF line 2", content: "[tools]\r\nalpha = \"1\r\nbeta = \"2\"\r\n", wantLine: 2},
			{name: "unclosed raw string CRLF line 2", content: "[tools]\r\nalpha = '1\r\nbeta = \"2\"\r\n", wantLine: 2},
			{name: "unclosed basic string BOM CRLF line 2", content: "\xef\xbb\xbf[tools]\r\nalpha = \"1\r\nbeta = \"2\"\r\n", wantLine: 2},
			{name: "incomplete hex number LF", content: "[tools]\nalpha = 0x\nbeta = \"1\"\n", wantLine: 2},
			{name: "key without equals LF", content: "[tools]\nalpha\nbeta = \"1\"\n", wantLine: 2},
			{name: "missing value LF", content: "[tools]\nalpha =\nbeta = \"1\"\n", wantLine: 2},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := newCLIFixture(t, false)
				cfgPath := filepath.Join(f.work, ".vfox.toml")
				must(t, os.WriteFile(cfgPath, []byte(tc.content), 0644))

				findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
				if len(findings) != 1 || findings[0].ID != findingID {
					t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
				}
				want := fmt.Sprintf("correct line %d of %s", tc.wantLine, cfgPath)
				mustContain(t, "fix", strings.Join(findings[0].Fix, " "), want)
			})
		}
	})

	t.Run("null byte file falls back to generic hint", func(t *testing.T) {
		f := newCLIFixture(t, false)
		cfgPath := filepath.Join(f.work, ".vfox.toml")
		must(t, os.WriteFile(cfgPath, []byte("a=\nb\x00\n"), 0644))

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		fix := strings.Join(findings[0].Fix, " ")
		mustContain(t, "fix", fix, "fix or remove "+cfgPath)
		mustNotContain(t, "fix", fix, "correct line")
	})

	t.Run("control characters in reason are stripped", func(t *testing.T) {
		f := newCLIFixture(t, false)
		cfgPath := filepath.Join(f.work, ".vfox.toml")
		content := "[tools]\n\"\\u001b[31mboom\\u0007\" = 3\n"
		must(t, os.WriteFile(cfgPath, []byte(content), 0644))

		plain := f.run(t, "doctor").mustFail(t, "doctor with control chars in reason")
		mustNotContain(t, "plain stdout", plain.stdout, "\x1b", "\x07")

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		mustNotContain(t, "message", findings[0].Message, "\x1b", "\x07")
		mustContain(t, "message", findings[0].Message, "[31mboom")
	})

	t.Run("control characters in path are stripped from display text only", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows forbids control characters in directory names")
		}
		f := newCLIFixture(t, false)
		evilDir := filepath.Join(f.root, "esc\x1b[31m\ndir")
		must(t, os.MkdirAll(evilDir, 0755))
		cfgPath := filepath.Join(evilDir, ".vfox.toml")
		must(t, os.WriteFile(cfgPath, []byte(brokenTOML), 0644))
		f.work = evilDir

		plain := f.run(t, "doctor").mustFail(t, "doctor in directory with control chars")
		mustNotContain(t, "plain stdout", plain.stdout, "\x1b")

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		if findings[0].Detail["path"] != cfgPath {
			t.Errorf("detail.path = %q, want raw path %q", findings[0].Detail["path"], cfgPath)
		}
		mustNotContain(t, "message", findings[0].Message, "\x1b", "\n")
		mustNotContain(t, "fix", strings.Join(findings[0].Fix, " "), "\x1b", "\n")
	})

	t.Run("permission denied", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("file read permission check is not enforced on Windows or as root")
		}
		f := newCLIFixture(t, false)
		cfgPath := filepath.Join(f.work, ".vfox.toml")
		must(t, os.WriteFile(cfgPath, []byte("[tools]\nalpha = \"3.1.0\"\n"), 0644))
		must(t, os.Chmod(cfgPath, 0))
		t.Cleanup(func() { _ = os.Chmod(cfgPath, 0644) })

		findings := parseDetailDoctor(t, f.run(t, "doctor", "--json").mustFail(t, "doctor --json"))
		if len(findings) != 1 || findings[0].ID != findingID {
			t.Fatalf("findings = %+v, want 1 config.unreadable finding", findings)
		}
		mustContain(t, "message", findings[0].Message, cfgPath, "permission denied")
		mustContain(t, "fix", strings.Join(findings[0].Fix, " "), "check permissions of "+cfgPath)
	})
}
