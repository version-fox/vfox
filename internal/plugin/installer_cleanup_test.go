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

package plugin

import "testing"

func TestCanSkipInstallerCleanupMetadata(t *testing.T) {
	for value, want := range map[string]bool{
		`true`:           true,
		`false`:          false,
		`nil`:            false,
		`"true"`:         false,
		`1`:              false,
		`{}`:             false,
		`function() end`: false,
	} {
		if p := newTestPlugin(t, "PLUGIN.canSkipInstallerCleanup = "+value); p.CanSkipInstallerCleanup != want {
			t.Errorf("canSkipInstallerCleanup = %s was read as %t, want %t", value, p.CanSkipInstallerCleanup, want)
		}
	}
}

func TestPreUninstallGetsSkipInstallerCleanup(t *testing.T) {
	p := newTestPlugin(t, `
function PLUGIN:PreUninstall(ctx)
  assert(ctx.skipInstallerCleanup == (ctx.main.version == "skipped"), "skipInstallerCleanup is " .. tostring(ctx.skipInstallerCleanup))
end`)
	for version, skip := range map[string]bool{"skipped": true, "cleaned": false} {
		ctx := &PreUninstallHookCtx{Main: &InstalledPackageItem{Version: version}, SkipInstallerCleanup: skip}
		if err := p.PreUninstall(ctx); err != nil {
			t.Errorf("PreUninstall(%s): %v", version, err)
		}
	}
}
