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
	"testing"
)

// On a project that only has a .tool-versions, `use -p` and `unuse -p` write
// .vfox.toml and leave the shared asdf/mise file byte-for-byte unchanged (#992).
func TestProjectUseAndUnuseNeverWriteToolVersions(t *testing.T) {
	for name, content := range map[string]string{
		"asdf fallback only": "python 3.12.0 3.11.0\n",
		"comment only":       "# managed by asdf\n# python 3.12.0\n",
		"empty":              "",
	} {
		t.Run(name, func(t *testing.T) {
			// These commands only use the project scope, so they do not touch
			// global machine state such as the Windows registry.
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			toolVersionsPath := filepath.Join(f.work, ".tool-versions")
			tomlPath := filepath.Join(f.work, ".vfox.toml")
			must(t, os.WriteFile(toolVersionsPath, []byte(content), 0644))

			f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse -p alpha with no alpha set")
			if got := readFile(t, toolVersionsPath); got != content {
				t.Errorf(".tool-versions after unuse -p = %q, want %q", got, content)
			}
			if _, err := os.Stat(tomlPath); !os.IsNotExist(err) {
				t.Errorf(".vfox.toml exists after unuse -p with nothing set (stat err = %v)", err)
			}

			f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p alpha@1.0.0")
			if got := readFile(t, toolVersionsPath); got != content {
				t.Errorf(".tool-versions after use -p = %q, want %q", got, content)
			}
			if got, want := readFile(t, tomlPath), "[tools]\nalpha = \"1.0.0\"\n"; got != want {
				t.Errorf(".vfox.toml after use -p = %q, want %q", got, want)
			}

			f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse -p alpha")
			if got := readFile(t, toolVersionsPath); got != content {
				t.Errorf(".tool-versions after unuse -p = %q, want %q", got, content)
			}
			if got := readFile(t, tomlPath); got != "[tools]\n" {
				t.Errorf(".vfox.toml after unuse -p = %q, want the empty %q that takes precedence over .tool-versions", got, "[tools]\n")
			}
		})
	}
}

// A read-only project whose alpha selection comes only from .tool-versions
// must not report `unuse -p alpha` as done while alpha stays selected (#992).
func TestProjectUnuseReadOnlyToolVersionsFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the write here")
	}
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	toolVersionsPath := filepath.Join(f.work, ".tool-versions")
	content := "alpha 1.0.0\n"
	must(t, os.WriteFile(toolVersionsPath, []byte(content), 0644))
	must(t, os.Chmod(f.work, 0555))
	t.Cleanup(func() { _ = os.Chmod(f.work, 0755) })

	out := f.run(t, "unuse", "-p", "alpha").mustFail(t, "unuse -p alpha in a read-only project")
	mustContain(t, "unuse -p alpha", out.output(), "failed to save configs", "failed to write vfox.toml")
	mustNotContain(t, "unuse -p alpha", out.output(), "Unset alpha successfully")
	if got := readFile(t, toolVersionsPath); got != content {
		t.Errorf(".tool-versions after failed unuse -p = %q, want %q", got, content)
	}
	if _, err := os.Stat(filepath.Join(f.work, ".vfox.toml")); !os.IsNotExist(err) {
		t.Errorf(".vfox.toml exists after failed unuse -p (stat err = %v)", err)
	}
}
