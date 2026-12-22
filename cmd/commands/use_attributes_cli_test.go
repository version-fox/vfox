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
	"testing"
)

// `use -p` changes only the version and the unlink flag of the entry of the SDK
// it selects: the user's attributes, the comment after the value and the other
// tools stay as they were written, and selecting the version that is already
// there changes nothing.
func TestUseProjectKeepsToolAttributes(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	config := filepath.Join(f.work, ".vfox.toml")
	written := "# pinned by the team\n[tools]\nalpha = { version = \"1.0.0\", vendor = \"acme\", flag = true } # vendor: see the build guide\nother = { version = \"2.0\", vendor = \"zeta\" }\n"
	must(t, os.WriteFile(config, []byte(written), 0644))

	f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p alpha@1.0.0")
	if got := readFile(t, config); got != written {
		t.Errorf(".vfox.toml after selecting the same version = %q, want %q", got, written)
	}

	f.run(t, "use", "-p", "alpha@2.0.0").mustSucceed(t, "use -p alpha@2.0.0")
	if got, want := readFile(t, config), "# pinned by the team\n[tools]\nalpha = {version = \"2.0.0\", flag = true, vendor = \"acme\"} # vendor: see the build guide\nother = { version = \"2.0\", vendor = \"zeta\" }\n"; got != want {
		t.Errorf(".vfox.toml after use -p alpha@2.0.0 = %q, want %q", got, want)
	}

	f.run(t, "use", "-p", "--unlink", "alpha@2.0.0").mustSucceed(t, "use -p --unlink alpha@2.0.0")
	if got, want := readFile(t, config), "# pinned by the team\n[tools]\nalpha = {version = \"2.0.0\", flag = true, unlink = true, vendor = \"acme\"} # vendor: see the build guide\nother = { version = \"2.0\", vendor = \"zeta\" }\n"; got != want {
		t.Errorf(".vfox.toml after use -p --unlink alpha@2.0.0 = %q, want %q", got, want)
	}

	f.run(t, "use", "-p", "alpha@2.0.0").mustSucceed(t, "use -p alpha@2.0.0 without --unlink")
	if got, want := readFile(t, config), "# pinned by the team\n[tools]\nalpha = {version = \"2.0.0\", flag = true, vendor = \"acme\"} # vendor: see the build guide\nother = { version = \"2.0\", vendor = \"zeta\" }\n"; got != want {
		t.Errorf(".vfox.toml after use -p without --unlink = %q, want %q", got, want)
	}
}

// A table without a version configures nothing, as an empty version does, so
// `current` does not report a version named unknown.
func TestCurrentTreatsATableWithoutVersionAsNotConfigured(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = { vendor = \"acme\" }\n"), 0644))

	out := f.run(t, "current", "alpha").mustFail(t, "current alpha with a table without a version").output()
	mustContain(t, "current alpha", out, "no current version of alpha")
	mustNotContain(t, "current alpha", out, "unknown", "not installed")
	mustNotContain(t, "env --json", f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout, `"alpha"`)
}
