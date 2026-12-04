//go:build windows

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
	"os"
	"reflect"
	"slices"
	"testing"
)

// The user's environment in the real registry: applying, reading, undoing a
// change with UndoRegistryChange and writing it back with writeRegistry. It
// changes HKCU\Environment, so it runs only with VFOX_TEST_WINDOWS_REGISTRY=1,
// and puts the registry back as it found it afterwards.
func TestRegistryUndoAndWrite(t *testing.T) {
	if os.Getenv("VFOX_TEST_WINDOWS_REGISTRY") != "1" {
		t.Skip("set VFOX_TEST_WINDOWS_REGISTRY=1 to change the user's environment in the registry")
	}
	original, err := readRegistry()
	if err != nil {
		t.Fatalf("readRegistry: %v", err)
	}
	t.Cleanup(func() {
		if err := writeRegistry(original); err != nil {
			t.Errorf("writeRegistry(original): %v", err)
		}
		if got, err := readRegistry(); err != nil || !reflect.DeepEqual(got, original) {
			t.Errorf("registry after the cleanup = %v (err %v), want %v", got, err, original)
		}
	})

	apply := func(paths []string, vars map[string]string) {
		t.Helper()
		envs := &Envs{Variables: Vars{}, Paths: NewPaths(EmptyPaths)}
		for _, p := range paths {
			envs.Paths.Add(p)
		}
		for name, value := range vars {
			envs.Variables[name] = &value
		}
		if err := applyEnvsToRegistry(envs); err != nil {
			t.Fatalf("applyEnvsToRegistry: %v", err)
		}
	}
	read := func() RegistryState {
		t.Helper()
		state, err := readRegistry()
		if err != nil {
			t.Fatalf("readRegistry: %v", err)
		}
		return state
	}

	apply([]string{`C:\vfox-test\sdk\bin`}, map[string]string{"VFOX_TEST_SDK_HOME": `C:\vfox-test\sdk`, "VFOX_TEST_EDITOR": "notepad"})
	before := read()
	// The release: the SDK's entries go, a fallback's come.
	if err := removeEnvsFromRegistry(&Envs{Variables: Vars{"VFOX_TEST_SDK_HOME": nil}, Paths: pathsOf(`C:\vfox-test\sdk\bin`)}); err != nil {
		t.Fatalf("removeEnvsFromRegistry: %v", err)
	}
	apply([]string{`C:\vfox-test\fallback\bin`}, map[string]string{"VFOX_TEST_FALLBACK_HOME": `%USERPROFILE%\vfox-test`})
	after := read()
	// Meanwhile: another entry, a changed variable.
	apply([]string{`C:\vfox-test\other\bin`}, map[string]string{"VFOX_TEST_EDITOR": "vim"})

	if err := writeRegistry(UndoRegistryChange(before, after, read())); err != nil {
		t.Fatalf("writeRegistry: %v", err)
	}
	got := read()
	for name, want := range map[string]*RegistryValue{
		"VFOX_TEST_SDK_HOME":      {Data: `C:\vfox-test\sdk`},
		"VFOX_TEST_EDITOR":        {Data: "vim"},
		"VFOX_TEST_FALLBACK_HOME": nil,
	} {
		value, ok := got[name]
		if want == nil && ok || want != nil && value != *want {
			t.Errorf("%s after the undo = %+v (there %v), want %+v", name, value, ok, want)
		}
	}
	path, _ := pathEntry(got)
	entries := splitSemicolonSeparated(path.Data)
	if !path.Expand {
		t.Errorf("Path after the undo is not REG_EXPAND_SZ")
	}
	if len(entries) < 2 || entries[0] != `C:\vfox-test\sdk\bin` || entries[1] != `C:\vfox-test\other\bin` || slices.Contains(entries, `C:\vfox-test\fallback\bin`) {
		t.Errorf("Path after the undo = %v, want the SDK's entry back in front of the other one and no fallback entry", entries)
	}

	// writeRegistry of a state read earlier gives that state back, types too.
	if err := writeRegistry(before); err != nil {
		t.Fatalf("writeRegistry(before): %v", err)
	}
	if got := read(); !reflect.DeepEqual(got, before) {
		t.Errorf("registry after writeRegistry(before) = %v, want %v", got, before)
	}
}

func pathsOf(paths ...string) *Paths {
	p := NewPaths(EmptyPaths)
	for _, path := range paths {
		p.Add(path)
	}
	return p
}
