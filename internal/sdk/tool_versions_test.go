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

package sdk

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
)

// Setting or clearing a version in a project or in the user root (--global)
// reads .tool-versions only as a source: the change goes to .vfox.toml and the
// shared asdf/mise file keeps its bytes (#992).
func TestUseAndUnuseNeverWriteToolVersions(t *testing.T) {
	for name, content := range map[string]string{
		"asdf fallback only": "python 3.12.0 3.11.0\n",
		"comment only":       "# managed by asdf\n# python 3.12.0\n",
		"empty":              "",
	} {
		for _, scope := range []env.UseScope{env.Project, env.Global} {
			t.Run(name+"/"+scope.String(), func(t *testing.T) {
				s := installedSDK(t)
				stubShellAndRegistry(t)
				capturePterm(t)
				t.Setenv(env.HookFlag, "bash")
				// The small test config has no gitignore section; project use
				// reads it the way a loaded user config provides it.
				s.envContext.UserConfig = config.DefaultConfig

				dir := s.envContext.PathMeta.Working.Directory
				if scope == env.Global {
					// The global scope reads the user root (~/.version-fox or
					// ~/.vfox), not the home directory: a .tool-versions there
					// is the project scope when vfox runs in the home directory.
					dir = s.envContext.PathMeta.User.Home
				}
				toolVersionsPath := filepath.Join(dir, ".tool-versions")
				tomlPath := filepath.Join(dir, ".vfox.toml")
				if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
				readToolVersions := func() string {
					t.Helper()
					got, err := os.ReadFile(toolVersionsPath)
					if err != nil {
						t.Fatal(err)
					}
					return string(got)
				}

				// Clearing a tool that is not set changes nothing and writes nothing.
				if _, err := s.unuse(scope); err != nil {
					t.Fatalf("unuse(%s) with no tool set: %v", scope, err)
				}
				if got := readToolVersions(); got != content {
					t.Errorf(".tool-versions after unuse = %q, want %q", got, content)
				}
				if _, err := os.Stat(tomlPath); !os.IsNotExist(err) {
					t.Errorf(".vfox.toml exists after unuse with no tool set (stat err = %v)", err)
				}

				if err := s.UseWithConfig("1.0.0", scope, false); err != nil {
					t.Fatalf("UseWithConfig(1.0.0, %s): %v", scope, err)
				}
				if got := readToolVersions(); got != content {
					t.Errorf(".tool-versions after use = %q, want %q", got, content)
				}
				if got, err := os.ReadFile(tomlPath); err != nil {
					t.Errorf("reading .vfox.toml after use: %v", err)
				} else if want := "[tools]\ntest-sdk = \"1.0.0\"\n"; string(got) != want {
					t.Errorf(".vfox.toml after use = %q, want %q", got, want)
				}
				if got := scopeVersion(t, s, scope); got != "1.0.0" {
					t.Errorf("version in %s config after use = %q, want 1.0.0", scope, got)
				}

				if _, err := s.unuse(scope); err != nil {
					t.Fatalf("unuse(%s): %v", scope, err)
				}
				if got := readToolVersions(); got != content {
					t.Errorf(".tool-versions after unuse = %q, want %q", got, content)
				}
				if got := scopeVersion(t, s, scope); got != "" {
					t.Errorf("version in %s config after unuse = %q, want none", scope, got)
				}
			})
		}
	}
}

// A normal migration still works and a later unuse changes only .vfox.toml.
func TestUnuseMigratesToolVersionsAndKeepsIt(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	t.Setenv(env.HookFlag, "bash")
	s.envContext.UserConfig = config.DefaultConfig

	dir := s.envContext.PathMeta.Working.Directory
	toolVersionsPath := filepath.Join(dir, ".tool-versions")
	tomlPath := filepath.Join(dir, ".vfox.toml")
	content := "test-sdk 1.0.0\n"
	if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	if got := scopeVersion(t, s, env.Project); got != "1.0.0" {
		t.Fatalf("version after migration = %q, want 1.0.0", got)
	}
	if got, err := os.ReadFile(tomlPath); err != nil || string(got) != "[tools]\ntest-sdk = \"1.0.0\"\n" {
		t.Errorf("migrated .vfox.toml = %q (%v)", got, err)
	}
	if _, err := s.unuse(env.Project); err != nil {
		t.Fatalf("unuse(project): %v", err)
	}
	if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
		t.Errorf(".tool-versions after unuse = %q (%v), want %q", got, err, content)
	}
	if got, err := os.ReadFile(tomlPath); err != nil {
		t.Errorf("reading .vfox.toml after unuse: %v", err)
	} else if string(got) != "[tools]\n" {
		t.Errorf(".vfox.toml after unuse = %q, want the empty %q that takes precedence over .tool-versions", got, "[tools]\n")
	}
	if got := scopeVersion(t, s, env.Project); got != "" {
		t.Errorf("version after unuse = %q, want none", got)
	}
}

// If .vfox.toml cannot be written, unuse reports the error and leaves
// .tool-versions as it was, even when the tool was the only one it listed: an
// empty .vfox.toml is still a save that has to happen to shadow it.
func TestUnuseReportsAnUnwritableTomlNextToToolVersions(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the write here")
	}
	for name, content := range map[string]string{
		"the tool is the only entry": "test-sdk 1.0.0\n",
		"other tools remain":         "test-sdk 1.0.0\nnodejs 20.0.0\n",
	} {
		t.Run(name, func(t *testing.T) {
			s := installedSDK(t)
			stubShellAndRegistry(t)
			out := capturePterm(t)
			t.Setenv(env.HookFlag, "bash")

			dir := s.envContext.PathMeta.Working.Directory
			toolVersionsPath := filepath.Join(dir, ".tool-versions")
			if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0555); err != nil {
				t.Skipf("cannot make the directory read-only: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

			err := s.Unuse(env.Project)
			if err == nil || !strings.Contains(err.Error(), "failed to save configs") {
				t.Fatalf("Unuse(project) = %v, want a failed config save", err)
			}
			if strings.Contains(out.String(), "Unset") {
				t.Errorf("Unuse(project) printed a success message: %q", out.String())
			}
			if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
				t.Errorf(".tool-versions after failed unuse = %q (%v), want %q", got, err, content)
			}
			if _, err := os.Stat(filepath.Join(dir, ".vfox.toml")); !os.IsNotExist(err) {
				t.Errorf(".vfox.toml exists after failed unuse (stat err = %v)", err)
			}
		})
	}
}
