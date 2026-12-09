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

// An entry the change took out goes back after the entry that preceded it
// before, so a release followed by a version that takes over, and keeps some of
// the same entries, leaves the PATH in its old order.
func TestUndoRegistryChangeKeepsTheOrderOfPath(t *testing.T) {
	bin, sbin, native, tools := `C:\vfox\sdks\test-sdk\bin`, `C:\vfox\sdks\test-sdk\sbin`, `C:\vfox\sdks\add-native\bin`, `C:\tools\bin`
	other := `C:\vfox\sdks\other\bin`
	for _, tt := range []struct {
		name          string
		before, after string
	}{
		{"an entry only the released version adds", bin + ";" + sbin + ";" + tools, bin + ";" + tools},
		{"an addition only the released version has", bin + ";" + native + ";" + tools, bin + ";" + tools},
		{"two entries in a row", bin + ";" + sbin + ";" + native + ";" + tools, bin + ";" + tools},
		{"the first entry", sbin + ";" + bin + ";" + tools, bin + ";" + tools},
		// The version that takes over moves the entries both versions have to
		// the front, past the entry of another SDK.
		{"a shared entry moved past another", other + ";" + bin + ";" + tools, bin + ";" + other + ";" + tools},
		{"a shared entry moved, one before it taken out", other + ";" + sbin + ";" + bin + ";" + tools, bin + ";" + other + ";" + tools},
		{"a shared entry moved, one after it taken out", other + ";" + bin + ";" + sbin + ";" + tools, bin + ";" + other + ";" + tools},
		{"two shared entries moved", other + ";" + bin + ";" + native + ";" + tools, bin + ";" + native + ";" + other + ";" + tools},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := RegistryState{"Path": {Data: tt.before, Expand: true}}
			after := RegistryState{"Path": {Data: tt.after, Expand: true}}
			if got, want := UndoRegistryChange(before, after, after), before; !reflect.DeepEqual(got, want) {
				t.Errorf("UndoRegistryChange() = %v, want %v", got, want)
			}
		})
	}
	// When the entry that preceded it has gone since, it goes after the
	// nearest earlier entry that is still there.
	before := RegistryState{"Path": {Data: `C:\a;C:\b;C:\c;C:\d`}}
	after := RegistryState{"Path": {Data: `C:\a;C:\b;C:\d`}}
	current := RegistryState{"Path": {Data: `C:\a;C:\d;C:\e`}}
	if got, want := UndoRegistryChange(before, after, current), (RegistryState{"Path": {Data: `C:\a;C:\c;C:\d;C:\e`}}); !reflect.DeepEqual(got, want) {
		t.Errorf("UndoRegistryChange() with the preceding entry gone = %v, want %v", got, want)
	}
}

// When an entry is in the PATH from before the release twice and the second
// copy is in front of the SDK's entry, the restored PATH is the old PATH minus
// the later copy: the SDK's entry goes back behind the entry that preceded it
// in the first reading, not in front of the later copy.
func TestUndoRegistryChangeWithARepeatedEntry(t *testing.T) {
	tools, other, bin, newBin := `C:\tools\bin`, `C:\other\bin`, `C:\vfox\sdks\test-sdk\bin`, `C:\vfox\sdks\test-sdk\1.0.0\bin`
	for _, tt := range []struct {
		name                string
		before, after, want string
	}{
		{
			name:   "no version to take over",
			before: tools + ";" + other + ";" + tools + ";" + bin,
			after:  tools + ";" + other + ";" + tools,
			want:   tools + ";" + other + ";" + bin,
		},
		{
			name:   "a version takes over",
			before: tools + ";" + other + ";" + tools + ";" + bin,
			after:  newBin + ";" + tools + ";" + other + ";" + tools,
			want:   tools + ";" + other + ";" + bin,
		},
		{
			name:   "the repeated entry is compared without regard to case",
			before: `C:\Tools\bin;` + other + `;c:\tools\bin;` + bin,
			after:  `C:\Tools\bin;` + other + `;c:\tools\bin`,
			want:   `C:\Tools\bin;` + other + ";" + bin,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := RegistryState{"Path": {Data: tt.before, Expand: true}}
			after := RegistryState{"Path": {Data: tt.after, Expand: true}}
			want := RegistryState{"Path": {Data: tt.want, Expand: true}}
			if got := UndoRegistryChange(before, after, after); !reflect.DeepEqual(got, want) {
				t.Errorf("UndoRegistryChange() = %v, want %v", got, want)
			}
		})
	}
}
