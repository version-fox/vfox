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
)

const comesFirst = "scope comes first"

// newScopeFixture installs alpha 1.0.0 and 2.0.0 and pins project in the
// project's .vfox.toml, unless it is empty.
func newScopeFixture(t *testing.T, project string) *cliFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	if project != "" {
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \""+project+"\"\n"), 0644))
	}
	return f
}

// printedProjectConfig is the project's .vfox.toml as vfox prints it: with the
// symlinks resolved, because macOS keeps its temporary directory behind one.
func printedProjectConfig(t *testing.T, f *cliFixture) string {
	t.Helper()
	work, err := filepath.EvalSymlinks(f.work)
	must(t, err)
	return filepath.Join(work, ".vfox.toml")
}

// useOutput runs `vfox use <args>`, which must succeed, and returns what it
// prints as one line without colors.
func useOutput(t *testing.T, f *cliFixture, args ...string) string {
	t.Helper()
	out := f.run(t, append([]string{"use"}, args...)...).mustSucceed(t, "use "+strings.Join(args, " ")).output()
	return strings.Join(strings.Fields(colorSequence.ReplaceAllString(out, "")), " ")
}

func TestUseSaysWhenACloserScopeWins(t *testing.T) {
	t.Run("session under a project", func(t *testing.T) {
		f := newScopeFixture(t, "1.0.0")
		mustContain(t, "use -s", useOutput(t, f, "-s", "alpha@2.0.0"),
			"Now using alpha@2.0.0.",
			"alpha@2.0.0 is selected for this shell session, but "+printedProjectConfig(t, f)+
				" selects alpha@1.0.0 and the project scope comes first, so vfox picks alpha@1.0.0 in this directory.",
			"Fix: vfox use -p alpha@2.0.0")
		mustNotContain(t, "doctor", f.run(t, "doctor").stdout, "scope.shadowed")
		// The advice works.
		mustNotContain(t, "use -p", useOutput(t, f, "-p", "alpha@2.0.0"), comesFirst)
		mustNotContain(t, "use -s", useOutput(t, f, "-s", "alpha@2.0.0"), comesFirst)
	})
	t.Run("global under a project and a session", func(t *testing.T) {
		f := newScopeFixture(t, "1.0.0")
		useOutput(t, f, "-s", "alpha@1.0.0")
		mustContain(t, "use -g", useOutput(t, f, "-g", "alpha@2.0.0"),
			"alpha@2.0.0 is selected globally, but "+printedProjectConfig(t, f), "the project scope comes first")
	})
	t.Run("global under a session", func(t *testing.T) {
		f := newScopeFixture(t, "")
		useOutput(t, f, "-s", "alpha@1.0.0")
		mustContain(t, "use -g", useOutput(t, f, "-g", "alpha@2.0.0"),
			"alpha@2.0.0 is selected globally, but this shell session selects alpha@1.0.0 and the session scope comes first",
			"Fix: vfox use -s alpha@2.0.0")
	})
	t.Run("a project that selects system", func(t *testing.T) {
		f := newScopeFixture(t, "system")
		mustContain(t, "use -s", useOutput(t, f, "-s", "alpha@2.0.0"),
			"selects alpha@system and the project scope comes first, so vfox leaves alpha to PATH in this directory")
	})
	t.Run("use of system", func(t *testing.T) {
		f := newScopeFixture(t, "1.0.0")
		mustContain(t, "use -s", useOutput(t, f, "-s", "alpha@system"),
			"alpha@system is selected for this shell session", "so vfox picks alpha@1.0.0", "Fix: vfox use -p alpha@system")
	})
	t.Run("a legacy version file", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
		mustContain(t, "use -s", useOutput(t, f, "-s", "legacy@2.0.0"),
			"but a legacy version file selects legacy@1.0.0 and the project scope comes first")
	})
	t.Run("a .tool-versions vfox cannot migrate", func(t *testing.T) {
		f := newScopeFixture(t, "")
		must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))
		// A link into a missing directory blocks the write on every system, for root too.
		if err := os.Symlink(filepath.Join("missing", "vfox.toml"), filepath.Join(f.work, ".vfox.toml")); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks not available: %v", err)
			}
			t.Fatal(err)
		}
		mustContain(t, "use -s", useOutput(t, f, "-s", "alpha@2.0.0"),
			filepath.Join(filepath.Dir(printedProjectConfig(t, f)), ".tool-versions")+" selects alpha@1.0.0 and the project scope comes first")
	})
	t.Run("install --use", func(t *testing.T) {
		f := newScopeFixture(t, "1.0.0")
		mustContain(t, "install --use", f.runProcess(t, "install", "--use", "alpha@2.0.0").mustSucceed(t, "install --use").output(), comesFirst)
	})
}

func TestUseStaysQuietWhenTheSelectionRuns(t *testing.T) {
	for name, tc := range map[string]struct {
		project string
		args    []string
	}{
		"project scope":                        {"1.0.0", []string{"-p", "alpha@2.0.0"}},
		"no closer scope":                      {"", []string{"-s", "alpha@2.0.0"}},
		"the same version":                     {"2.0.0", []string{"-s", "alpha@2.0.0"}},
		"a closer version is not installed":    {"3.0.0", []string{"-s", "alpha@2.0.0"}},
		"global, closer one is not installed":  {"3.0.0", []string{"-g", "alpha@2.0.0"}},
		"system under a project set to system": {"system", []string{"-g", "alpha@system"}},
	} {
		t.Run(name, func(t *testing.T) {
			out := useOutput(t, newScopeFixture(t, tc.project), tc.args...)
			mustContain(t, "use", out, "Now using")
			mustNotContain(t, "use", out, comesFirst)
		})
	}
}

// Without the hook, Windows applies the version globally whatever was asked for,
// and no scope takes precedence. Elsewhere `use` refuses to run without it.
func TestUseWithoutTheHookSaysNothingAboutScopes(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("use needs the hook on this system")
	}
	f := newScopeFixture(t, "1.0.0")
	f.env["__VFOX_SHELL"] = ""
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// Without the hook, use opens the shell it was started from: here cmd, which
	// has no input and ends at once.
	cmd := f.command(ctx, "cmd", "/c", exe, "-test.run=TestCLIProcess", "--", "use", "alpha@2.0.0")
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	out := runCommand(t, cmd).mustSucceed(t, "use alpha@2.0.0").output()
	mustContain(t, "use", out, "Switching to global scope", "Now using")
	mustNotContain(t, "use", out, comesFirst)
}

func TestUseScopeWarningCanBeSwitchedOffOrIgnored(t *testing.T) {
	for config, quiet := range map[string]bool{
		"diagnostics:\n  onUse: false\n":                        true,
		"diagnostics:\n  ignore:\n    - scope.shadowed:alpha\n": true,
		"diagnostics:\n  ignore:\n    - scope.shadowed:plain\n": false,
	} {
		f := newScopeFixture(t, "1.0.0")
		f.writeUserConfig(t, config)
		out := useOutput(t, f, "-s", "alpha@2.0.0")
		if strings.Contains(out, comesFirst) == quiet {
			t.Errorf("with %q, use printed %q", config, out)
		}
	}
}
