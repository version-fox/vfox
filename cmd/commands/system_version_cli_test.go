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
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// mustNotPutAlphaOnPath checks that neither `vfox env -s bash` nor `vfox env --json`
// puts a directory of alpha on PATH.
func mustNotPutAlphaOnPath(t *testing.T, f *cliFixture, what string) {
	t.Helper()
	for _, dir := range pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash")) {
		if strings.Contains(dir, "alpha") {
			t.Errorf("%s: env -s bash puts %s on PATH, want nothing of alpha", what, dir)
		}
	}
	mustNotContain(t, what+": env --json", f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout, "alpha")
}

// `use -s alpha@system` keeps alpha off PATH in the session, although a version
// is selected globally, and `unuse -s` lets the global version apply again.
func TestUseSystemInTheSessionKeepsTheGlobalVersionOffPath(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	globalBin := shellPath(filepath.Join(f.userHome, "sdks", "alpha", "bin"))

	out := colorSequence.ReplaceAllString(f.run(t, "use", "-s", "alpha@system").mustSucceed(t, "use -s alpha@system").output(), "")
	mustContain(t, "use -s alpha@system", out, "Now using alpha@system.")
	mustNotPutAlphaOnPath(t, f, "after use -s alpha@system")

	out = colorSequence.ReplaceAllString(f.run(t, "current", "alpha").mustSucceed(t, "current alpha").output(), "")
	mustContain(t, "current alpha", out, "-> system")
	out = colorSequence.ReplaceAllString(f.run(t, "current").mustSucceed(t, "current").output(), "")
	mustContain(t, "current", out, "alpha -> system")
	entries, code := currentJSON(t, f, "alpha")
	if code != 0 {
		t.Errorf("current alpha --json exited with %d, want 0", code)
	}
	mustReport(t, "current alpha --json", entries["alpha"], currentVersion{
		SDK: "alpha", Required: stringPointer("system"), Scope: stringPointer("session"),
		Source: stringPointer(filepath.Join(f.userHome, "tmp", "test-session", ".vfox.toml")),
	})

	out = f.run(t, "unuse", "-s", "alpha").mustSucceed(t, "unuse -s alpha").output()
	mustContain(t, "unuse -s alpha", out, "Unset")
	mustNotContain(t, "unuse -s alpha", out, "is not set")
	mustNotContain(t, "session config", readFile(t, filepath.Join(f.userHome, "tmp", "test-session", ".vfox.toml")), "alpha")
	if path := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash")); !slices.Contains(path, globalBin) {
		t.Errorf("after unuse -s alpha, env -s bash puts %v on PATH, want %s", strings.Join(path, ":"), globalBin)
	}
}

// `use -p` and `use -g` write system to their scope without asking for an
// installed version and make no link, and the link of the version the scope
// selected before goes, as with unuse.
func TestUseSystemWritesTheScopeAndMakesNoLink(t *testing.T) {
	f := newCLIFixture(t, false)

	f.run(t, "use", "-p", "alpha@system").mustSucceed(t, "use -p alpha@system with nothing installed")
	mustContain(t, "project .vfox.toml", readFile(t, filepath.Join(f.work, ".vfox.toml")), `alpha = "system"`)
	if link := filepath.Join(f.work, ".vfox", "sdks", "alpha"); exists(link) {
		t.Errorf("use -p alpha@system made the link %s", link)
	}

	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	globalLink := filepath.Join(f.userHome, "sdks", "alpha")
	if !exists(globalLink) {
		t.Fatalf("use -g alpha@1.0.0 made no link at %s", globalLink)
	}
	f.run(t, "use", "-g", "alpha@system").mustSucceed(t, "use -g alpha@system")
	mustContain(t, "global .vfox.toml", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `alpha = "system"`)
	if exists(globalLink) {
		t.Errorf("use -g alpha@system left the link %s of alpha@1.0.0", globalLink)
	}

	must(t, os.Remove(filepath.Join(f.work, ".vfox.toml")))
	mustNotPutAlphaOnPath(t, f, "with system selected globally")
}

// A .tool-versions line `alpha system` means the same as in asdf: alpha is not
// taken from vfox, and the global version does not apply either. doctor does
// not report system as a version that is not installed, and install --all does
// not try to install it.
func TestSystemInAToolVersionsFileYieldsToPath(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("alpha system\n"), 0644))

	mustNotPutAlphaOnPath(t, f, "with alpha system in .tool-versions")
	out := colorSequence.ReplaceAllString(f.run(t, "current", "alpha").mustSucceed(t, "current alpha").output(), "")
	mustContain(t, "current alpha", out, "-> system")
	mustNotContain(t, "doctor", f.run(t, "doctor").stdout, "sdk.not-installed")
	mustContain(t, "install --all", f.run(t, "install", "--all", "--yes").mustSucceed(t, "install --all --yes").output(),
		"All plugins and SDKs are already installed")
}

// writePathPrinter puts a command that prints its PATH into the system directory.
func writePathPrinter(t *testing.T, f *cliFixture) string {
	t.Helper()
	path := writeCommand(t, f.system, "printpath")
	script := "#!/bin/sh\nprintf '%s\\n' \"$PATH\"\n"
	if runtime.GOOS == "windows" {
		script = "@echo off\r\necho %PATH%\r\n"
	}
	must(t, os.WriteFile(path, []byte(script), 0755))
	return path
}

// exec reads system from the version files like env does: the command runs
// with nothing of alpha on PATH although a global version is selected.
func TestExecWithSystemConfiguredLeavesTheSDKOffPath(t *testing.T) {
	for _, tt := range []struct{ file, content string }{
		{".vfox.toml", "[tools]\nalpha = \"system\"\n"},
		{".tool-versions", "alpha system\n"},
	} {
		t.Run(tt.file, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			// Written by hand: `use -g` would change the registry on Windows.
			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, tt.file), []byte(tt.content), 0644))
			printer := writePathPrinter(t, f)

			r := f.run(t, "exec", "alpha", "--", printer).mustSucceed(t, "exec with system in "+tt.file)
			for _, dir := range filepath.SplitList(strings.TrimSpace(r.stdout)) {
				if strings.Contains(dir, "alpha") {
					t.Errorf("%s: exec puts %s on PATH, want nothing of alpha", tt.file, dir)
				}
			}
		})
	}
}

// A legacy version file that holds system means the same for exec as it does for
// env: the command runs with nothing of the SDK on PATH.
func TestExecWithSystemInALegacyFileLeavesTheSDKOffPath(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "legacyrange", legacyRangePlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacyrange true\n"), 0644))
	f.installOnDisk(t, "legacyrange", "2.0.0", "legacytool")
	writeGlobalVersion(t, f, "legacyrange", "2.0.0")
	writeLegacyVersion(t, f, "system")
	printer := writePathPrinter(t, f)

	r := f.run(t, "exec", "legacyrange", "--", printer).mustSucceed(t, "exec with system in a legacy file")
	for _, dir := range filepath.SplitList(strings.TrimSpace(r.stdout)) {
		if strings.Contains(dir, "legacyrange") {
			t.Errorf("exec puts %s on PATH, want nothing of legacyrange", dir)
		}
	}
}

// system is refused before exec or install creates anything: typed, typed with a
// leading v, and for install also when it is read from the project file.
func TestExecAndInstallRefuseATypedSystemVersion(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	vSystem := filepath.Join(f.shared, "cache", "alpha", "v-system")

	mustRefuse := func(verb string, args ...string) {
		t.Helper()
		what := strings.Join(args, " ")
		r := f.run(t, args...).mustFail(t, what)
		mustContain(t, what, r.output(),
			`cannot `+verb+` alpha@system: "system" is reserved and leaves the SDK to PATH; select it with 'vfox use alpha@system'`)
		if exists(vSystem) {
			t.Errorf("%s left %s", what, vSystem)
		}
	}
	for _, version := range []string{"system", "vsystem"} {
		mustRefuse("exec", "exec", "alpha@"+version, "--", "alphatool")
		mustRefuse("install", "install", "-y", "alpha@"+version)
	}

	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"system\"\n"), 0644))
	mustRefuse("install", "install", "-y", "alpha")
}

// The refusal comes before the lookup that adds a missing plugin.
func TestInstallRefusesATypedSystemVersionBeforeAddingThePlugin(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)

	r := f.run(t, "install", "-y", "nosuchsdk@system").mustFail(t, "install -y nosuchsdk@system")
	mustContain(t, "install -y nosuchsdk@system", r.output(), `cannot install nosuchsdk@system: "system" is reserved`)
	if strings.Contains(r.output(), "not added yet") {
		t.Errorf("install -y nosuchsdk@system went on to add the plugin:\n%s", r.output())
	}
}

// include-path without a version follows what exec selected; system leaves no
// version in effect.
func TestIncludePathUnderExecWithSystemHasNoVersionInEffect(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.MkdirAll(filepath.Join(home, "include"), 0755))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"system\"\n"), 0644))

	r := f.run(t, "exec", "alpha", "--", f.vfoxCommand(t), "include-path", "alpha").mustFail(t, "include-path under exec with system")
	mustContain(t, "include-path under exec with system", r.stderr, "no installed version of alpha is set here")
}

// system is a reserved name like latest: no link, copy or alias may take it.
func TestSystemIsNotAVersionName(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")

	out := f.run(t, "link", "alpha@system", f.external(t, "alphatool")).mustFail(t, "link alpha@system").output()
	mustContain(t, "link alpha@system", out, "not a usable version name")
	out = f.run(t, "alias", "set", "alpha", "system", "1.0.0").mustFail(t, "alias set alpha system 1.0.0").output()
	mustContain(t, "alias set alpha system 1.0.0", out, "not a usable alias")
	out = f.run(t, "install", "--as", "system", "alpha@1.0.0").mustFail(t, "install --as system alpha@1.0.0").output()
	mustContain(t, "install --as system alpha@1.0.0", out, "not a usable name")
}
