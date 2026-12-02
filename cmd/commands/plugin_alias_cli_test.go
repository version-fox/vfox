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
	"testing"
)

// A plugin added a second time under an alias (here the alpha plugin as
// alpha-dev) links its version under the alias. With both selected globally,
// every env run exports both directories, and each link leads to its own
// version, whichever of env's goroutines ran last (#873).
func TestEnvLinksAnAliasUnderItsOwnName(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha-dev", alphaPlugin)
	alpha := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	// The runtime directory is named after PLUGIN.name, the install directory
	// after the alias.
	dev := filepath.Join(f.shared, "cache", "alpha-dev", "v-2.0.0", "alpha-2.0.0")
	must(t, os.MkdirAll(filepath.Join(dev, "bin"), 0755))
	writeCommand(t, filepath.Join(dev, "bin"), "alphatool")

	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g alpha@1.0.0")
	f.run(t, "use", "-g", "alpha-dev@2.0.0").mustSucceed(t, "use -g alpha-dev@2.0.0")

	for range 5 {
		exported := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash"))
		for _, sdk := range []struct{ name, target string }{{"alpha", alpha}, {"alpha-dev", dev}} {
			link := filepath.Join(f.userHome, "sdks", sdk.name)
			linked, err := os.Stat(link)
			must(t, err)
			target, err := os.Stat(sdk.target)
			must(t, err)
			if !os.SameFile(linked, target) {
				t.Errorf("%s does not lead to %s", link, sdk.target)
			}
			if want := shellPath(filepath.Join(link, "bin")); !slices.Contains(exported, want) {
				t.Errorf("env -s bash PATH = %v, want %s in it", exported, want)
			}
		}
	}
}
