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

import "testing"

func TestMissingSearchPluginSuggestsAddingItFirst(t *testing.T) {
	f := newCLIFixture(t, false)
	const name = "fixture-missing-sdk"

	search := f.runProcess(t, "search", name).mustFail(t, "search without a local plugin").output()
	mustContain(t, "missing search plugin", search, "Plugin "+name+" is not installed", "Run 'vfox add <plugin-name>' first")
	mustNotContain(t, "missing search plugin", search, "Use the -y flag")

	install := f.runProcess(t, "install", name+"@1.0.0").mustFail(t, "install without a local plugin").output()
	mustContain(t, "missing install plugin", install, "Plugin "+name+" is not installed", "Use the -y flag")
}
