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
	"slices"
	"strings"
	"testing"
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
	keepRegistry(t)
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")

	// The config is written through a temporary file in its directory, so both
	// have to be read-only. The cleanup runs before the one that removes the directory.
	for _, path := range []string{filepath.Join(f.userHome, ".vfox.toml"), f.userHome} {
		must(t, os.Chmod(path, 0o555))
		t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
	}

	out := f.run(t, "unuse", "-g", "alpha").mustFail(t, "unuse -g alpha with a read-only config").output()
	mustContain(t, "unuse", out, "failed to save configs")
	mustNotContain(t, "unuse", out, "Unset alpha successfully")

	mustContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `alpha = "1.0.0"`)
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
