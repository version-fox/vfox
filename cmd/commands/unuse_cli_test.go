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
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/env"
)

// When `unuse -g` cannot save the global config, the SDK has to stay as it was
// for every command that reads it: the config still names the version, and the
// link that `vfox env` puts on PATH still exists.
func TestUnuseGlobalKeepsTheVersionWorkingWhenTheConfigCannotBeSaved(t *testing.T) {
	// A root user can write to a read-only file.
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only file")
	}
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")

	// VfoxToml.SaveToPath writes the global config in place with os.WriteFile,
	// so a read-only file is enough to make the save fail.
	globalConfig := filepath.Join(f.userHome, ".vfox.toml")
	must(t, os.Chmod(globalConfig, 0o444))
	t.Cleanup(func() { _ = os.Chmod(globalConfig, 0o644) })

	out := f.run(t, "unuse", "-g", "alpha").mustFail(t, "unuse -g alpha with a read-only config").output()
	mustContain(t, "unuse", out, "failed to save configs")
	mustNotContain(t, "unuse", out, "Unset alpha successfully")

	mustContain(t, "global config", readFile(t, globalConfig), `alpha = "1.0.0"`)
	link := filepath.Join(f.userHome, "sdks", "alpha")
	if _, err := os.Stat(link); err != nil {
		t.Fatalf("the link of alpha is gone after the failed unuse: %v", err)
	}

	out = colorSequence.ReplaceAllString(f.run(t, "current", "alpha").mustSucceed(t, "current alpha").output(), "")
	mustContain(t, "current alpha", out, "-> 1.0.0")
	path := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash"))
	if want := shellPath(filepath.Join(link, "bin")); !slices.Contains(path, want) {
		t.Errorf("env -s bash puts %v on PATH, want %s", strings.Join(path, ":"), want)
	}
}

// `use` and `unuse` change only the line of the tool they set or remove in a
// .vfox.toml: the other lines keep their order, comments and formatting.
func TestUseAndUnuseKeepTheRestOfTheProjectConfigAsWritten(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	config := filepath.Join(f.work, ".vfox.toml")
	written := "[tools]\n# the API server\nnodejs = \"20.0.0\"\nerlang = \"26.2\" # pinned\n\njava = { version = \"21\", vendor = \"openjdk\" }\n"
	must(t, os.WriteFile(config, []byte(written), 0644))

	f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p alpha@1.0.0")
	if got, want := readFile(t, config), written+"alpha = \"1.0.0\"\n"; got != want {
		t.Errorf(".vfox.toml after use -p alpha@1.0.0 = %q, want %q", got, want)
	}
	f.run(t, "use", "-p", "alpha@2.0.0").mustSucceed(t, "use -p alpha@2.0.0")
	if got, want := readFile(t, config), written+"alpha = \"2.0.0\"\n"; got != want {
		t.Errorf(".vfox.toml after use -p alpha@2.0.0 = %q, want %q", got, want)
	}
	f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse -p alpha")
	if got := readFile(t, config); got != written {
		t.Errorf(".vfox.toml after unuse -p alpha = %q, want %q", got, written)
	}
}

// Unsetting a version calls no hook, so a plugin that no longer loads does not
// keep its version selected. The other SDKs of the scope keep their links.
func TestUnuseOfAPluginThatDoesNotLoad(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	f.installOnDisk(t, "plain", "1.0.0", "plaintool")
	f.run(t, "use", "-g", "plain@1.0.0").mustSucceed(t, "use -g plain@1.0.0")
	f.writePlugin(t, "alpha", "PLUGIN = {")

	out := f.run(t, "unuse", "-g", "alpha").mustSucceed(t, "unuse -g alpha").output()
	mustContain(t, "unuse -g alpha", out, "Unset")
	mustNotContain(t, "unuse -g alpha", out, "is not set")

	mustNotContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), "alpha")
	if _, err := os.Lstat(filepath.Join(f.userHome, "sdks", "alpha")); !os.IsNotExist(err) {
		t.Errorf("the global link of alpha is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.userHome, "sdks", "plain")); err != nil {
		t.Errorf("unuse -g alpha removed the global link of plain: %v", err)
	}
}

func TestResolveUnuseScopeWithoutHook(t *testing.T) {
	for _, tc := range []struct {
		goos  string
		scope env.UseScope
		want  env.UseScope
	}{
		{"linux", env.Session, env.Session},
		{"linux", env.Global, env.Global},
		{"linux", env.Project, env.Project},
		{"windows", env.Session, env.Global},
		{"windows", env.Global, env.Global},
		{"windows", env.Project, env.Project},
	} {
		t.Run(tc.goos+"/"+tc.scope.String(), func(t *testing.T) {
			var out bytes.Buffer
			pterm.SetDefaultOutput(&out)
			t.Cleanup(func() { pterm.SetDefaultOutput(os.Stdout) })

			got, err := resolveUnuseScope(tc.scope, false, tc.goos)
			if tc.goos == "linux" && tc.scope == env.Session {
				if err == nil || !strings.Contains(err.Error(), "vfox requires hook support") {
					t.Errorf("got %v, want hook-support error", err)
				}
			} else if err != nil || got != tc.want {
				t.Errorf("got (%v, %v), want (%v, nil)", got, err, tc.want)
			}
			if tc.want != tc.scope {
				mustContain(t, "unuse", out.String(), "Switching to global scope automatically")
			} else if out.Len() != 0 {
				t.Errorf("unexpected warning: %q", out.String())
			}
		})
	}
}

// Without the hook there is no session scope. `unuse` then does what `use` does:
// it refuses, and on Windows it goes to the global scope with a warning.
func TestUnuseWithoutAHook(t *testing.T) {
	for _, args := range [][]string{{"unuse", "alpha"}, {"unuse", "-s", "alpha"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
			globalConfig := filepath.Join(f.userHome, ".vfox.toml")
			f.env["__VFOX_SHELL"] = "-"

			res := f.run(t, args...)
			if runtime.GOOS == "windows" {
				res.mustSucceed(t, "unuse without a hook")
				mustContain(t, "unuse", res.output(), "Switching to global scope", "Unset")
				mustNotContain(t, "global config", readFile(t, globalConfig), "alpha")
				return
			}
			res.mustFail(t, "unuse without a hook")
			mustContain(t, "unuse", res.output(), "vfox requires hook support")
			mustNotContain(t, "unuse", res.output(), "Unset")
			mustContain(t, "global config", readFile(t, globalConfig), `alpha = "1.0.0"`)
		})
	}
}

// The global and the project scope are files, so they need no hook.
func TestUnuseOfAFileScopeNeedsNoHook(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	for flag, config := range map[string]string{
		"-g": filepath.Join(f.userHome, ".vfox.toml"),
		"-p": filepath.Join(f.work, ".vfox.toml"),
	} {
		delete(f.env, "__VFOX_SHELL")
		f.run(t, "use", flag, "alpha@1.0.0").mustSucceed(t, "use "+flag)
		f.env["__VFOX_SHELL"] = "-"
		out := f.run(t, "unuse", flag, "alpha").mustSucceed(t, "unuse "+flag+" without a hook").output()
		mustContain(t, "unuse "+flag, out, "Unset", "successfully")
		mustNotContain(t, "unuse "+flag, out, "Switching to global scope")
		mustNotContain(t, "config of "+flag, readFile(t, config), "alpha")
	}
}

// `unuse` does not claim a change it did not make.
func TestUnuseSaysWhenTheScopeHasNoVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")

	for scope, args := range map[string][]string{
		"session": {"unuse", "alpha"},
		"project": {"unuse", "-p", "alpha"},
	} {
		out := f.run(t, args...).mustSucceed(t, strings.Join(args, " ")).output()
		mustContain(t, "unuse", out, "alpha is not set in the .vfox.toml of the "+scope+" scope (currently set in global).")
		mustNotContain(t, "unuse", out, "Unset")
	}
	mustContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `alpha = "1.0.0"`)

	out := f.run(t, "unuse", "-g", "alpha").mustSucceed(t, "unuse -g alpha").output()
	mustContain(t, "unuse -g", out, "Unset", "successfully")
	out = f.run(t, "unuse", "-g", "alpha").mustSucceed(t, "unuse -g alpha again").output()
	mustContain(t, "unuse -g again", out, "alpha is not set in the .vfox.toml of the global scope.")
	mustNotContain(t, "unuse -g again", out, "currently set in")
}

func TestUnuseHintLeavesToolVersionsAlone(t *testing.T) {
	f := newCLIFixture(t, false)
	f.env["__VFOX_SHELL"] = "-"
	f.env["__VFOX_CURTMPPATH"] = "-"
	file := filepath.Join(f.work, ".tool-versions")
	const versions = "alpha 1.0.0\n"
	must(t, os.WriteFile(file, []byte(versions), 0644))

	out := f.run(t, "unuse", "-g", "alpha").mustSucceed(t, "unuse -g alpha").output()
	mustContain(t, "unuse -g", out, "global scope (currently set in project).")
	if got := readFile(t, file); got != versions {
		t.Errorf("unuse -g changed .tool-versions to %q", got)
	}
	if _, err := os.Lstat(filepath.Join(f.work, ".vfox.toml")); !os.IsNotExist(err) {
		t.Errorf("unuse -g should not create a project .vfox.toml: %v", err)
	}
}

func TestUnuseWithEmptySessionNamesBothFileScopes(t *testing.T) {
	f := newCLIFixture(t, false)
	const config = "[tools]\nalpha = \"9.9.9\"\n"
	for _, dir := range []string{f.work, f.userHome} {
		must(t, os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte(config), 0644))
	}

	out := f.run(t, "unuse", "alpha").mustSucceed(t, "unuse alpha").output()
	mustContain(t, "unuse", out, "session scope (currently set in project, global).")
	mustNotContain(t, "unuse", out, "Unset")
	for _, dir := range []string{f.work, f.userHome} {
		if got := readFile(t, filepath.Join(dir, ".vfox.toml")); got != config {
			t.Errorf("unuse changed the config in %s to %q", dir, got)
		}
	}
}

func TestUnuseRemovesUninstalledProjectVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	config := filepath.Join(f.work, ".vfox.toml")
	must(t, os.WriteFile(config, []byte("[tools]\nalpha = \"9.9.9\"\n"), 0644))

	out := f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse -p alpha").output()
	mustContain(t, "unuse -p", colorSequence.ReplaceAllString(out, ""), "Unset alpha successfully.")
	mustNotContain(t, "unuse -p", out, "is not set")
	mustNotContain(t, "project config", readFile(t, config), "alpha")
}

// A version that a file selects is set, whether or not `use` ever linked it. In
// a fresh clone the version is not even installed.
func TestUnuseOfAVersionThatWasNeverUsed(t *testing.T) {
	for file, content := range map[string]string{
		".vfox.toml":     "[tools]\nalpha = \"1.0.0\"\n",
		".tool-versions": "alpha 1.0.0\n",
	} {
		for _, installed := range []string{"1.0.0", "2.0.0"} {
			t.Run(file+" with "+installed+" installed", func(t *testing.T) {
				f := newCLIFixture(t, false)
				f.installOnDisk(t, "alpha", installed, "alphatool")
				must(t, os.WriteFile(filepath.Join(f.work, file), []byte(content), 0644))
				out := f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse -p alpha").output()
				mustContain(t, "unuse -p", out, "Unset", "successfully")
				mustNotContain(t, "unuse -p", out, "is not set", "legacy version file")
			})
		}
	}

	// unuse leaves a legacy version file alone, so the project still selects the
	// version in it, also when the .vfox.toml named another one.
	for tools, want := range map[string]string{
		"":                     "legacy is not set in the .vfox.toml of the project scope (currently set in global).",
		"legacy = \"2.0.0\"\n": "Unset",
	} {
		t.Run("legacy file with .vfox.toml "+strings.TrimSpace(tools), func(t *testing.T) {
			f := newLegacyCurrentFixture(t, "2.0.0")
			f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
			must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
			if tools != "" {
				must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\n"+tools), 0644))
			}
			for _, name := range []string{"legacy", "LEGACY"} {
				out := f.run(t, "unuse", "-p", name).mustSucceed(t, "unuse -p "+name).output()
				if name == "legacy" {
					mustContain(t, "unuse -p", out, want)
				}
				mustContain(t, "unuse -p "+name, out, "A legacy version file still selects legacy@1.0.0 in the project scope.")
			}
			out := colorSequence.ReplaceAllString(f.run(t, "current", "legacy").mustSucceed(t, "current legacy").output(), "")
			mustContain(t, "current legacy", out, "-> 1.0.0")

			// The other scopes do not read the file.
			out = f.run(t, "unuse", "-g", "legacy").mustSucceed(t, "unuse -g legacy").output()
			mustNotContain(t, "unuse -g", out, "legacy version file")
		})
	}
}
