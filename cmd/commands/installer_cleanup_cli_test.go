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
	"path/filepath"
	"runtime"
	"testing"
)

// The fixture selects no global version, so these uninstalls leave the registry alone.
func TestUninstallSkipInstallerCleanup(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "alpha", alphaPlugin+`
PLUGIN.canSkipInstallerCleanup = true
function PLUGIN:PreUninstall(ctx)
  if not ctx.skipInstallerCleanup then error("cleanup blocked") end
end
`)
	f.installOnDisk(t, "alpha", "1.0.0")
	f.installOnDisk(t, "alpha", "2.0.0")
	f.installOnDisk(t, "plain", "1.0.0")
	f.run(t, "alias", "set", "alpha", "work", "2.0.0").mustSucceed(t, "alias set")
	versionDir := func(sdk, version string) string { return filepath.Join(f.shared, "cache", sdk, "v-"+version) }

	refused := func(want string, args ...string) {
		t.Helper()
		args = append([]string{"uninstall", "--skip-installer-cleanup"}, args...)
		mustContain(t, "stderr", f.run(t, args...).mustFail(t, want).output(), want)
		for _, dir := range []string{versionDir("alpha", "1.0.0"), versionDir("alpha", "2.0.0"), versionDir("plain", "1.0.0")} {
			if !exists(dir) {
				t.Fatalf("vfox %v removed %s", args, dir)
			}
		}
	}
	refused("sdk name is required")
	refused("sdk version is invalid", "alpha")
	refused("exactly one", "alpha@1.0.0", "alpha@2.0.0")
	if runtime.GOOS != "windows" {
		refused("outside of Windows", "alpha@2.0.0")
		return
	}
	for _, version := range []string{"work", "2", "latest", "v2.0.0"} {
		refused("exact name", "alpha@"+version)
	}
	refused("does not support it", "plain@1.0.0")

	out := f.run(t, "uninstall", "alpha@2.0.0").mustFail(t, "uninstall without the option").output()
	mustContain(t, "uninstall without the option", out, "cleanup blocked")
	if !exists(versionDir("alpha", "2.0.0")) {
		t.Fatal("a failed cleanup removed the version")
	}

	r := f.run(t, "uninstall", "--skip-installer-cleanup", "alpha@2.0.0").mustSucceed(t, "uninstall with the option")
	mustContain(t, "stderr", r.stderr, "alpha@2.0.0", versionDir("alpha", "2.0.0"), "may be left behind")
	mustContain(t, "stdout", r.stdout, "Uninstalled alpha@2.0.0", "Removed the alias(es) work")
	if exists(versionDir("alpha", "2.0.0")) || !exists(versionDir("alpha", "1.0.0")) {
		t.Error("want only 2.0.0 removed")
	}
}
