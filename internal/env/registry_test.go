// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package env

import (
	"reflect"
	"testing"
)

// UndoRegistryChange takes back only what changed between before and after:
// values and PATH entries changed since after keep their current state.
func TestUndoRegistryChange(t *testing.T) {
	before := RegistryState{
		"Path":       {Data: `C:\vfox\sdk\bin;C:\Windows`, Expand: true},
		"SDK_HOME":   {Data: `C:\vfox\sdk`},
		"EDITOR":     {Data: "notepad"},
		"KEPT":       {Data: "same"},
		"CHANGED_TO": {Data: "old"},
	}
	after := RegistryState{
		"Path":       {Data: `C:\Windows;C:\vfox\fallback\bin`, Expand: true},
		"EDITOR":     {Data: "notepad"},
		"KEPT":       {Data: "same"},
		"CHANGED_TO": {Data: "new"},
		"ADDED":      {Data: "by the release"},
	}
	current := RegistryState{
		"Path":       {Data: `C:\other\bin;C:\Windows;C:\vfox\fallback\bin;C:\tools`, Expand: true},
		"EDITOR":     {Data: "vim"},
		"KEPT":       {Data: "same"},
		"CHANGED_TO": {Data: "new"},
		"ADDED":      {Data: "by the release"},
		"TOOLS_HOME": {Data: `C:\tools`},
	}
	want := RegistryState{
		"Path":       {Data: `C:\vfox\sdk\bin;C:\other\bin;C:\Windows;C:\tools`, Expand: true},
		"SDK_HOME":   {Data: `C:\vfox\sdk`},
		"EDITOR":     {Data: "vim"},
		"KEPT":       {Data: "same"},
		"CHANGED_TO": {Data: "old"},
		"TOOLS_HOME": {Data: `C:\tools`},
	}
	if got := UndoRegistryChange(before, after, current); !reflect.DeepEqual(got, want) {
		t.Errorf("UndoRegistryChange() = %v, want %v", got, want)
	}
}

// The Path value keeps its name and type as current has them, and a Path the
// release emptied comes back.
func TestUndoRegistryChangeOfPath(t *testing.T) {
	before := RegistryState{"PATH": {Data: `C:\vfox\sdk\bin`}}
	after := RegistryState{}
	if got, want := UndoRegistryChange(before, after, RegistryState{}), (RegistryState{"Path": {Data: `C:\vfox\sdk\bin`}}); !reflect.DeepEqual(got, want) {
		t.Errorf("UndoRegistryChange() with no Path now = %v, want %v", got, want)
	}
	current := RegistryState{"PATH": {Data: `C:\tools`, Expand: true}}
	if got, want := UndoRegistryChange(before, after, current), (RegistryState{"PATH": {Data: `C:\vfox\sdk\bin;C:\tools`, Expand: true}}); !reflect.DeepEqual(got, want) {
		t.Errorf("UndoRegistryChange() = %v, want %v", got, want)
	}
	if got := UndoRegistryChange(nil, after, current); got != nil {
		t.Errorf("UndoRegistryChange() without a reading before = %v, want nil", got)
	}
}
