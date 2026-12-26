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

	f.run(t, "unuse", "-g", "alpha").mustSucceed(t, "unuse -g alpha")

	mustNotContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), "alpha")
	if _, err := os.Lstat(filepath.Join(f.userHome, "sdks", "alpha")); !os.IsNotExist(err) {
		t.Errorf("the global link of alpha is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.userHome, "sdks", "plain")); err != nil {
		t.Errorf("unuse -g alpha removed the global link of plain: %v", err)
	}
}

func TestResolveUnuseScopeWithoutHook(t *testing.T) {
	var buf bytes.Buffer
	origOut := pterm.DefaultBasicText.Writer
	pterm.SetDefaultOutput(&buf)
	t.Cleanup(func() { pterm.SetDefaultOutput(origOut) })

	scope, err := resolveUnuseScope(env.Session, false, "windows")
	if err != nil {
		t.Fatalf("resolveUnuseScope(session, false, windows) error = %v", err)
	}
	if scope != env.Global {
		t.Errorf("resolveUnuseScope(session, false, windows) = %v, want global", scope)
	}
	mustContain(t, "windows warning", buf.String(), "Switching to global scope automatically")

	if _, err := resolveUnuseScope(env.Session, false, "linux"); err == nil || !strings.Contains(err.Error(), "vfox requires hook support") {
		t.Errorf("resolveUnuseScope(session, false, linux) = %v, want hook-support error", err)
	}

	for _, s := range []env.UseScope{env.Global, env.Project} {
		got, err := resolveUnuseScope(s, false, "linux")
		if err != nil || got != s {
			t.Errorf("resolveUnuseScope(%v, false, linux) = (%v, %v), want (%v, nil)", s, got, err, s)
		}
	}
}

func TestUnuseWithoutHookRefusesSessionScopeButAllowsGlobalAndProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix non-hook refusal test; Windows switches session scope to global")
	}
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")

	f.env["__VFOX_SHELL"] = "-"
	f.env["__VFOX_CURTMPPATH"] = "-"

	out := f.run(t, "unuse", "alpha").mustFail(t, "unuse alpha without hook").output()
	mustContain(t, "unuse without hook", out, "vfox requires hook support")
	mustNotContain(t, "unuse without hook", out, "Unset alpha successfully")

	cur := colorSequence.ReplaceAllString(f.run(t, "current", "alpha").mustSucceed(t, "current alpha").output(), "")
	mustContain(t, "current alpha", cur, "-> 1.0.0")

	// Explicit -g and -p scopes do not require the shell hook.
	out = colorSequence.ReplaceAllString(f.run(t, "unuse", "-g", "alpha").mustSucceed(t, "unuse -g alpha without hook").output(), "")
	mustContain(t, "unuse -g without hook", out, "Unset alpha successfully")
}

func TestUnuseReportsWhenScopeHasNoEntry(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")

	// Session scope is empty while global holds alpha@1.0.0.
	out := colorSequence.ReplaceAllString(f.run(t, "unuse", "alpha").mustSucceed(t, "unuse alpha with empty session scope").output(), "")
	mustNotContain(t, "unuse empty session", out, "Unset alpha successfully")
	mustContain(t, "unuse empty session", out, "alpha is not set in the session scope (currently set in global).")

	cur := colorSequence.ReplaceAllString(f.run(t, "current", "alpha").mustSucceed(t, "current alpha").output(), "")
	mustContain(t, "current alpha still global", cur, "-> 1.0.0")

	// After clearing global, unuse -p reports project scope has no entry and no other scope hint.
	f.run(t, "unuse", "-g", "alpha").mustSucceed(t, "unuse -g alpha")
	out = colorSequence.ReplaceAllString(f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse -p alpha when unset").output(), "")
	mustNotContain(t, "unuse empty project", out, "Unset alpha successfully")
	mustContain(t, "unuse empty project", out, "alpha is not set in the project scope.")
}
