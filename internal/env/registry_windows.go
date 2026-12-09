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
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const registryPathName = "Path"

// registryEnvironmentKey is the key under HKEY_CURRENT_USER that holds the
// user's environment. It is a variable so that a test can point it at a key of
// its own, which no other test writes at the same time.
var registryEnvironmentKey = `Environment`

// applyEnvsToRegistry writes the provided environment variables and PATH segments
// to HKEY_CURRENT_USER\Environment, mimicking the Windows behavior from v0.x.
func applyEnvsToRegistry(envs *Envs) error {
	if envs == nil {
		return nil
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, registryEnvironmentKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	// Closing only releases the handle: the values are already set.
	defer func() { _ = key.Close() }()

	if err := setPathValue(key, envs.Paths.Slice()); err != nil {
		return err
	}
	if err := setEnvVariables(key, envs.Variables); err != nil {
		return err
	}
	return broadcastEnvironmentChange()
}

// removeEnvsFromRegistry removes the provided env vars and PATH segments from the registry.
func removeEnvsFromRegistry(envs *Envs) error {
	if envs == nil {
		return nil
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, registryEnvironmentKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	// Closing only releases the handle: the values are already set.
	defer func() { _ = key.Close() }()

	if err := removePathValue(key, envs.Paths.Slice()); err != nil {
		return err
	}
	if err := deleteEnvVariables(key, envs.Variables); err != nil {
		return err
	}
	return broadcastEnvironmentChange()
}

func readRegistry() (RegistryState, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, registryEnvironmentKey, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer func() { _ = key.Close() }()
	return readStringValues(key)
}

func writeRegistry(state RegistryState) error {
	if state == nil {
		return nil
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, registryEnvironmentKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	// Closing only releases the handle: the values are already set.
	defer func() { _ = key.Close() }()
	current, err := readStringValues(key)
	if err != nil {
		return err
	}
	changed := false
	for name := range current {
		if _, ok := state[name]; !ok {
			if err := key.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
				return err
			}
			changed = true
		}
	}
	for name, value := range state {
		if current[name] == value {
			continue
		}
		set := key.SetStringValue
		if value.Expand {
			set = key.SetExpandStringValue
		}
		if err := set(name, value.Data); err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return broadcastEnvironmentChange()
}

// readStringValues returns the string values of key. Values of other types are
// left out: vfox never writes them.
func readStringValues(key registry.Key) (RegistryState, error) {
	names, err := key.ReadValueNames(0)
	if err != nil {
		return nil, err
	}
	state := RegistryState{}
	for _, name := range names {
		data, kind, err := key.GetStringValue(name)
		if errors.Is(err, registry.ErrUnexpectedType) {
			continue
		}
		if err != nil {
			return nil, err
		}
		state[name] = RegistryValue{Data: data, Expand: kind == registry.EXPAND_SZ}
	}
	return state, nil
}

// rewriteInstallRootInRegistry rewrites HKEY_CURRENT_USER\Environment values
// that contain oldRoot as a full path segment, then broadcasts the change.
func rewriteInstallRootInRegistry(oldRoot, newRoot string) error {
	if oldRoot == "" || newRoot == "" {
		return nil
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, registryEnvironmentKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = key.Close() }()

	names, err := key.ReadValueNames(-1)
	if err != nil {
		return err
	}
	changed := false
	for _, name := range names {
		value, typ, err := key.GetStringValue(name)
		if err != nil {
			if errors.Is(err, registry.ErrUnexpectedType) || errors.Is(err, registry.ErrNotExist) {
				continue
			}
			return err
		}
		updated := ReplaceInstallRootPrefix(value, oldRoot, newRoot)
		if updated == value {
			continue
		}
		switch typ {
		case registry.EXPAND_SZ:
			err = key.SetExpandStringValue(name, updated)
		default:
			err = key.SetStringValue(name, updated)
		}
		if err != nil {
			return err
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return broadcastEnvironmentChange()
}

func setPathValue(key registry.Key, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	current, _, err := key.GetStringValue(registryPathName)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	merged := dedupOrderedPaths(append(paths, splitSemicolonSeparated(current)...))
	if len(merged) == 0 {
		return nil
	}
	return key.SetExpandStringValue(registryPathName, strings.Join(merged, ";"))
}

func removePathValue(key registry.Key, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	current, _, err := key.GetStringValue(registryPathName)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if current == "" {
		return nil
	}
	remaining := removePaths(splitSemicolonSeparated(current), paths)
	return key.SetExpandStringValue(registryPathName, strings.Join(remaining, ";"))
}

func setEnvVariables(key registry.Key, vars Vars) error {
	for name, value := range vars {
		if value == nil {
			continue
		}
		if strings.Contains(*value, "%") {
			if err := key.SetExpandStringValue(name, *value); err != nil {
				return err
			}
		} else {
			if err := key.SetStringValue(name, *value); err != nil {
				return err
			}
		}
	}
	return nil
}

func deleteEnvVariables(key registry.Key, vars Vars) error {
	for name := range vars {
		_ = key.DeleteValue(name)
	}
	return nil
}

func broadcastEnvironmentChange() error {
	area, err := syscall.UTF16PtrFromString("Environment")
	if err != nil {
		return err
	}
	r, _, err := syscall.NewLazyDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(
		0xffff, // HWND_BROADCAST
		0x1a,   // WM_SETTINGCHANGE
		0,
		uintptr(unsafe.Pointer(area)),
		0x02, // SMTO_ABORTIFHUNG
		5000, // 5 seconds
		0,
	)
	if r == 0 {
		return err
	}
	return nil
}
