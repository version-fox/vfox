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

package plugin

import (
	"slices"
	"testing"
)

func TestDependsMetadata(t *testing.T) {
	for _, tt := range []struct {
		depends string
		want    []string
	}{
		{`{"erlang", "Java"}`, []string{"erlang", "java"}},
		{`{"erlang", "ERLANG"}`, []string{"erlang"}},
		{`{"erlang", 1, true, {"java"}, "", "../x", "a b", "maven"}`, []string{"erlang", "maven"}},
		{`{erlang = "27"}`, nil},
		{`{}`, nil},
		{`"erlang"`, nil},
		{`42`, nil},
		{`function() end`, nil},
		{`nil`, nil},
	} {
		if p := newTestPlugin(t, "PLUGIN.depends = "+tt.depends); !slices.Equal(p.Depends, tt.want) {
			t.Errorf("depends = %s was read as %q, want %q", tt.depends, p.Depends, tt.want)
		}
	}
	name := newTestPlugin(t, "").Name
	if p := newTestPlugin(t, `PLUGIN.depends = {PLUGIN.name, PLUGIN.name:upper(), "erlang"}`); !slices.Equal(p.Depends, []string{"erlang"}) {
		t.Errorf("%s depends on %q, want it to leave out itself", name, p.Depends)
	}
}
