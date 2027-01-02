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
 *
 */

package plugin

import (
	"slices"
	"testing"
)

func TestOptionalHooksMatchesHookFuncMap(t *testing.T) {
	var optional []string
	for name, hook := range HookFuncMap {
		if !hook.Required {
			optional = append(optional, name)
		}
	}
	listed := slices.Clone(OptionalHooks)
	slices.Sort(optional)
	slices.Sort(listed)
	if !slices.Equal(listed, optional) {
		t.Errorf("OptionalHooks = %v, HookFuncMap has the optional hooks %v", listed, optional)
	}
}

// gopher-lua closes the upvalues of the whole stack when an error is raised.
func TestHookKeepsClosuresAfterCaughtError(t *testing.T) {
	p := newTestPlugin(t, `
function PLUGIN:Available(ctx)
  local flag = false
  local function check() return flag end
  pcall(function() error("boom") end)
  flag = true
  return {{version = "closure-" .. tostring(check())}}
end`)
	versions, err := p.Available(&AvailableHookCtx{})
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 {
		t.Fatalf("Available returned %d versions, want 1", len(versions))
	}
	if got := versions[0].Version; got != "closure-true" {
		t.Errorf("version = %q, want closure-true", got)
	}
}
