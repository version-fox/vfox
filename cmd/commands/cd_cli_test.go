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
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/sdk"
)

// runCd runs `vfox cd <args>` from /bin/sh, since cd opens the shell it is
// started from, and has the shell it opens print its directory.
func runCd(t *testing.T, f *cliFixture, args ...string) cliResult {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// The exit keeps the shell from replacing itself with vfox.
	cmd := f.command(ctx, "/bin/sh", append([]string{"-c", `"$0" "$@"; exit $?`, exe, "-test.run=^TestCLIProcess$", "--", "cd"}, args...)...)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	cmd.Stdin = strings.NewReader("pwd -P\n")
	return runCommand(t, cmd)
}

func mustOpenIn(t *testing.T, what string, r cliResult, want string) {
	t.Helper()
	want, err := filepath.EvalSymlinks(want)
	must(t, err)
	if got := strings.TrimSpace(r.mustSucceed(t, what).stdout); got != want {
		t.Errorf("%s opened a shell in %q, want %q", what, got, want)
	}
}

func skipWithoutSh(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("runs vfox from /bin/sh")
	}
}

func TestCdWithoutAnSDKOpensVfoxHome(t *testing.T) {
	skipWithoutSh(t)
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	for name, tt := range map[string]struct {
		splitShared bool
		vfoxHome    string // replaces the VFOX_HOME of the fixture; "-" leaves it unset
		wantError   string
	}{
		"VFOX_HOME names a shared root":       {splitShared: true},
		"VFOX_HOME is not set":                {vfoxHome: "-"},
		"VFOX_HOME names a missing directory": {vfoxHome: missing, wantError: "chdir " + missing + ": no such file or directory"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, tt.splitShared)
			if tt.vfoxHome != "" {
				f.env["VFOX_HOME"] = tt.vfoxHome
			}
			r := runCd(t, f)
			if tt.wantError != "" {
				mustContain(t, "cd stderr", r.mustFail(t, "cd").stderr, tt.wantError)
				return
			}
			mustOpenIn(t, "cd", r, f.shared) // the user's directory unless splitShared
		})
	}
}

// cd opens the version `vfox current` reports, so a legacy version file wins over
// the global version, and .vfox.toml over the legacy file.
func TestCdOpensTheVersionOfALegacyFile(t *testing.T) {
	skipWithoutSh(t)
	f := newLegacyCurrentFixture(t, "2.0.0")
	first := f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	second := f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	mustOpenIn(t, "cd with the global version", runCd(t, f, "legacy"), second)

	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
	mustOpenIn(t, "cd with a legacy file", runCd(t, f, "legacy"), first)
	mustOpenIn(t, "cd --plugin", runCd(t, f, "--plugin", "legacy"), filepath.Join(f.shared, "plugin", "legacy"))

	must(t, os.Remove(filepath.Join(f.userHome, ".vfox.toml")))
	mustOpenIn(t, "cd with only a legacy file", runCd(t, f, "legacy"), first)

	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"2.0.0\"\n"), 0644))
	mustOpenIn(t, "cd with .vfox.toml", runCd(t, f, "legacy"), second)
}

// A legacy file often asks for a version that is not installed under that name,
// such as 20 or lts/*. cd still opens the global version then, which is the one
// on PATH. A version from .vfox.toml is not replaced.
func TestCdFallsBackOnlyForALegacyVersionThatIsNotInstalled(t *testing.T) {
	skipWithoutSh(t)
	f := newLegacyCurrentFixture(t, "2.0.0")
	global := f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))
	r := runCd(t, f, "legacy")
	mustOpenIn(t, "cd with a legacy version that is not installed", r, global)
	mustContain(t, "cd stderr", r.stderr, "SDK legacy@3.0.0 from a legacy version file is not installed, using 2.0.0 instead")

	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))
	mustContain(t, "cd with .vfox.toml", runCd(t, f, "legacy").mustFail(t, "cd with .vfox.toml").output(), "no current version of legacy")

	must(t, os.Remove(filepath.Join(f.work, ".vfox.toml")))
	must(t, os.Remove(filepath.Join(f.userHome, ".vfox.toml")))
	mustContain(t, "cd without a fallback", runCd(t, f, "legacy").mustFail(t, "cd without a fallback").output(), "no current version of legacy")
}

// `vfox env` skips a session version that is not installed as well, and cd opens
// the global version it falls back to.
func TestCdFallsBackPastASessionVersionThatIsNotInstalled(t *testing.T) {
	skipWithoutSh(t)
	f := newLegacyCurrentFixture(t, "1.0.0")
	global := f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	session := filepath.Join(f.userHome, "tmp", "test-session")
	must(t, os.MkdirAll(session, 0755))
	must(t, os.WriteFile(filepath.Join(session, ".vfox.toml"), []byte("[tools]\nlegacy = \"9.9.9\"\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))
	r := runCd(t, f, "legacy")
	mustOpenIn(t, "cd with a session version that is not installed", r, global)
	mustContain(t, "cd stderr", r.stderr, "SDK legacy@3.0.0 from a legacy version file is not installed, using 1.0.0 instead")
}

// system in a legacy file leaves the SDK to PATH and has no directory, so cd opens
// the version the .vfox.toml files select. system in .vfox.toml has none below it.
func TestCdOpensTheSelectedVersionForSystemInALegacyFile(t *testing.T) {
	skipWithoutSh(t)
	f := newLegacyCurrentFixture(t, "2.0.0")
	global := f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("system\n"), 0644))
	r := runCd(t, f, "legacy")
	mustOpenIn(t, "cd with system in a legacy file", r, global)
	mustContain(t, "cd stderr", r.stderr, "SDK legacy@system from a legacy version file is not installed, using 2.0.0 instead")

	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"system\"\n"), 0644))
	mustContain(t, "cd with system in .vfox.toml", runCd(t, f, "legacy").mustFail(t, "cd with system in .vfox.toml").output(), "no current version of legacy")
}

// The fallback reads the legacy file of the SDK it opens, not those of the others.
func TestCdFallbackLoadsOnlyTheRequestedPlugin(t *testing.T) {
	skipWithoutSh(t)
	f := newLegacyCurrentFixture(t, "2.0.0")
	global := f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	marker := filepath.Join(f.work, "other-loaded")
	f.writePlugin(t, "other", plainPlugin+`assert(io.open("other-loaded", "w")):close()`)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\nother true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))
	mustOpenIn(t, "cd with a legacy version that is not installed", runCd(t, f, "legacy"), global)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("unrelated plugin should not have loaded: stat error = %v", err)
	}
}

// installedBlank is an SDK with an installed version whose name is blank, selected
// in .vfox.toml. Windows drops the trailing space of such a directory.
type installedBlank struct{ sdk.Sdk }

func (installedBlank) CheckRuntimeExist(version sdk.Version) bool { return version == " " }

func (installedBlank) Current() sdk.Version { return " " }

// The fallback is not a blank version, which configures nothing, also when a
// version with that name is installed.
func TestCdDoesNotFallBackToABlankVersion(t *testing.T) {
	f := newLegacyCurrentFixture(t, " ")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))
	manager := f.manager(t)
	legacy, err := manager.LookupSdk("legacy")
	must(t, err)
	if got := cdVersion(manager, "legacy", installedBlank{legacy}); got != "" {
		t.Errorf("cdVersion() = %q, want none", got)
	}
}

func TestCdSkipsABlankVersionForTheOneBelow(t *testing.T) {
	skipWithoutSh(t)
	for name, blank := range map[string]string{"empty": `""`, "whitespace": `" "`} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			alpha := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = "+blank+"\n"), 0644))
			mustOpenIn(t, "cd alpha", runCd(t, f, "alpha"), alpha)
		})
	}
}
