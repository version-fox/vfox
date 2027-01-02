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
	"os"
	"path/filepath"
	"testing"
)

// TestPluginsLoadWithoutStandardStreams closes the standard streams in Bash, so
// that vfox starts without a handle for them, and loads a plugin while its output
// is redirected. vfox cannot write its result and says so, but must not panic,
// which exits with 2.
func TestPluginsLoadWithoutStandardStreams(t *testing.T) {
	bash := msysShell("bash")
	if bash == "" {
		t.Skip("no bash of Git for Windows or MSYS2")
	}
	exe, err := os.Executable()
	must(t, err)
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "noisy", noisyPlugin)
	f.installOnDisk(t, "noisy", "1.0.0")

	for _, closed := range []string{">&-", "<&- >&- 2>&-"} {
		for _, args := range [][]string{
			{"info", "noisy@1.0.0"},
			{"info", "--format", "{{.Home}}", "noisy@1.0.0"},
			{"info", "--json", "noisy@1.0.0"},
			{"include-path", "noisy@1.0.0"},
		} {
			cmd := f.command(t.Context(), bash, append([]string{
				"-c", `exec "$@" ` + closed, "bash", filepath.ToSlash(exe), "-test.run=^TestCLIProcess$", "--",
			}, args...)...)
			cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
			if r := runCommand(t, cmd); r.code != 1 {
				t.Errorf("vfox %q %s exited with %d, want 1:\n%s", args, closed, r.code, r.stderr)
			}
		}
	}
}
