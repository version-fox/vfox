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
