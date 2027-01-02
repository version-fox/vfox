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

package cmd

import (
	"path/filepath"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// TestClinkOffersEveryCommand compares the commands clink_vfox.lua offers after
// "vfox " with the ones the CLI registers. The other shells ask vfox for its
// commands; the Clink script lists them by hand, so a new command has to be added
// there too. What Clink offers after each command is tested in internal/shell.
func TestClinkOffersEveryCommand(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	// Nothing may run or be written: io.popen and io.open fail, os.execute does nothing.
	if err := L.DoString(`
io.popen = function() return nil end
io.open = function() return nil end
os.execute = function() end
os.setenv = function() end
os.getpid = function() return 1 end
os.getenv = function() return "" end
`); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "internal", "shell")
	for _, script := range []string{filepath.Join(dir, "testdata", "clink", "fake_clink.lua"), filepath.Join(dir, "clink_vfox.lua")} {
		if err := L.DoFile(script); err != nil {
			t.Fatal(err)
		}
	}
	if err := L.DoString(`return fakeclink.complete("vfox ")`); err != nil {
		t.Fatal(err)
	}
	offered := map[string]bool{}
	L.CheckTable(-1).ForEach(func(_, name lua.LValue) { offered[name.String()] = true })

	for _, command := range newCmd().app.Commands {
		if command.Hidden {
			continue
		}
		for _, name := range command.Names() {
			if !offered[name] {
				t.Errorf("clink_vfox.lua does not offer %q; add it to the list in internal/shell/clink_vfox.lua", name)
			}
		}
	}
}
