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
	"errors"
	"os"
	"reflect"
	"slices"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// testEnvironmentKey is the key TestRegistryUndoAndWrite uses in place of
// HKCU\Environment, so that the tests of other packages that go test runs at
// the same time, such as use -g in cmd/commands, do not change it under the
// test, and the test does not change the user's environment.
const testEnvironmentKey = `Software\vfox-registry-test`

// The environment in the real registry: applying, reading, undoing a change
// with UndoRegistryChange and writing it back with writeRegistry. It works on
// a key of its own under HKCU (testEnvironmentKey), which it deletes
// afterwards, and runs only with VFOX_TEST_WINDOWS_REGISTRY=1.
func TestRegistryUndoAndWrite(t *testing.T) {
	if os.Getenv("VFOX_TEST_WINDOWS_REGISTRY") != "1" {
		t.Skip("set VFOX_TEST_WINDOWS_REGISTRY=1 to write a test key of its own under HKCU in the registry")
	}
	useTestEnvironmentKey(t)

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

// useTestEnvironmentKey points the registry functions at testEnvironmentKey,
// with a Path and a variable in it like a user's environment, and deletes the
// key and points them back afterwards.
func useTestEnvironmentKey(t *testing.T) {
	t.Helper()
	if err := registry.DeleteKey(registry.CURRENT_USER, testEnvironmentKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("deleting a %s left by an earlier run: %v", testEnvironmentKey, err)
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, testEnvironmentKey, registry.SET_VALUE)
	if err != nil {
		t.Fatalf("creating %s: %v", testEnvironmentKey, err)
	}
	defer func() { _ = key.Close() }()
	old := registryEnvironmentKey
	registryEnvironmentKey = testEnvironmentKey
	t.Cleanup(func() {
		registryEnvironmentKey = old
		if err := registry.DeleteKey(registry.CURRENT_USER, testEnvironmentKey); err != nil {
			t.Errorf("deleting %s: %v", testEnvironmentKey, err)
		}
	})
	if err := key.SetExpandStringValue(registryPathName, `%SystemRoot%\system32;C:\vfox-test\tools`); err != nil {
		t.Fatal(err)
	}
	if err := key.SetStringValue("VFOX_TEST_LANG", "en"); err != nil {
		t.Fatal(err)
	}
}

func pathsOf(paths ...string) *Paths {
	p := NewPaths(EmptyPaths)
	for _, path := range paths {
		p.Add(path)
	}
	return p
}
