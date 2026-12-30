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
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// talkativePlugin writes to stdout in each of the ways Lua offers: as it loads, in
// EnvKeys and, for a project with a .noisy-version file, in ParseLegacyFile.
const talkativePlugin = `print("noise: loading, don't panic")
PLUGIN = {name="noisy", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0",
          legacyFilenames={".noisy-version"}}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx)
  print("noise: print in EnvKeys")
  io.write("noise: io.write in EnvKeys\n")
  io.stdout:write("noise: io.stdout in EnvKeys\n")
  os.execute("echo noise: os.execute in EnvKeys")
  return {{key="PATH", value=ctx.path .. "/bin"}}
end
function PLUGIN:ParseLegacyFile(ctx)
  print("noise: ParseLegacyFile")
  return {version="1.0.0"}
end
`

// The shell evaluates what env and activate print, and editors parse the JSON,
// so what a plugin prints must not get in between.
func TestPluginOutputStaysOutOfShellCode(t *testing.T) {
	newFixture := func(t *testing.T) *cliFixture {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "noisy", talkativePlugin)
		f.installOnDisk(t, "noisy", "1.0.0", "noisytool")
		must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("noisy true\n"), 0644))
		must(t, os.WriteFile(filepath.Join(f.work, ".noisy-version"), []byte("1.0.0\n"), 0644))
		return f
	}
	loadNoise := []string{"noise: loading, don't panic", "noise: ParseLegacyFile"}
	hookNoise := append([]string{
		"noise: print in EnvKeys", "noise: io.write in EnvKeys",
		"noise: io.stdout in EnvKeys", "noise: os.execute in EnvKeys",
	}, loadNoise...)

	t.Run("env", func(t *testing.T) {
		f := newFixture(t)
		first := f.run(t, "env", "-s", "bash").mustSucceed(t, "env")
		mustContain(t, "env stdout", first.stdout, "export PATH=", "noisy")
		mustNotContain(t, "env stdout", first.stdout, "noise:")
		mustContain(t, "env stderr", first.stderr, hookNoise...)

		// The cached output is printed without calling EnvKeys, but the plugin
		// is still loaded to read the legacy file.
		cached := f.run(t, "env", "-s", "bash").mustSucceed(t, "cached env")
		if cached.stdout != first.stdout {
			t.Errorf("cached env stdout = %q, want %q", cached.stdout, first.stdout)
		}
		mustContain(t, "cached env stderr", cached.stderr, loadNoise...)
		mustNotContain(t, "cached env stderr", cached.stderr, "EnvKeys")
	})

	t.Run("env --json", func(t *testing.T) {
		f := newFixture(t)
		result := f.run(t, "env", "--json").mustSucceed(t, "env --json")
		var data struct {
			Paths []string       `json:"paths"`
			SDKs  map[string]any `json:"sdks"`
		}
		if err := json.Unmarshal([]byte(result.stdout), &data); err != nil {
			t.Fatalf("env --json stdout is not JSON: %v\n%s", err, result.stdout)
		}
		if _, ok := data.SDKs["noisy"]; !ok || len(data.Paths) != 1 {
			t.Errorf("env --json = %s, want the noisy SDK with one path", result.stdout)
		}
		mustContain(t, "env --json stderr", result.stderr, hookNoise...)
	})

	for _, args := range [][]string{
		{"current", "--json"},
		{"current", "--json", "noisy"},
		{"list", "--json"},
		{"list", "--json", "noisy"},
		{"search", "--json", "noisy"},
		{"info", "--json", "noisy"},
		{"info", "--json", "noisy@1.0.0"},
		{"doctor", "--json"},
	} {
		name := strings.Join(args, " ")
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			// doctor may report findings with exit code 1
			result := f.run(t, args...)
			if !json.Valid([]byte(result.stdout)) {
				t.Errorf("%s stdout is not JSON:\n%s", name, result.stdout)
			}
			mustContain(t, name+" stderr", result.stderr, "noise: loading, don't panic")
		})
	}

	t.Run("activate", func(t *testing.T) {
		f := newFixture(t)
		result := f.run(t, "activate", "bash").mustSucceed(t, "activate")
		mustContain(t, "activate stdout", result.stdout, "export PATH=", "_vfox_hook")
		mustNotContain(t, "activate stdout", result.stdout, "noise:")
		mustContain(t, "activate stderr", result.stderr, hookNoise...)
	})
}
