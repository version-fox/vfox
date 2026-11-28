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

// brokenPlugin cannot install any version.
const brokenPlugin = `PLUGIN = {name="broken", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) error("broken-preinstall-failure") end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

// #842: install --all reports the SDKs it failed to install on standard error
// and exits non-zero, after installing the others.
func TestInstallAllFailsWhenAnSdkFails(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "broken", brokenPlugin)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nbroken = \"1.0.0\"\n"), 0644))

	r := f.run(t, "install", "--all", "--yes").mustFail(t, "install --all with a failing SDK")
	mustContain(t, "install --all stderr", r.stderr, "failed to install broken@1.0.0", "broken-preinstall-failure")
	mustNotContain(t, "install --all stderr", r.stderr, "alpha")
	mustNotContain(t, "install --all stdout", r.stdout, "broken-preinstall-failure")

	// alpha was installed regardless, so only broken is left.
	again := f.run(t, "install", "--all", "--yes").mustFail(t, "second install --all")
	mustNotContain(t, "second install --all stdout", again.stdout, "alpha@1.0.0")
	mustContain(t, "second install --all stdout", again.stdout, "broken@1.0.0")
}

// #842: install reports settings it cannot load instead of exiting 0.
func TestInstallFailsOnABrokenConfig(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeUserConfig(t, "registry: [broken\n")

	for _, args := range [][]string{{"install", "--all", "--yes"}, {"install", "alpha@1.0.0"}} {
		r := f.run(t, args...).mustFail(t, args[0]+" "+args[1]+" with a broken config.yaml")
		mustContain(t, args[1]+" stderr", r.stderr, "config.yaml")
	}
}
