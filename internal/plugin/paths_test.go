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
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/util"
)

func TestPathsIsAnOptionalHook(t *testing.T) {
	hook, ok := HookFuncMap["Paths"]
	if !ok || hook.Name != "Paths" || hook.Filename != "paths" || hook.Required {
		t.Errorf("Paths registration = %+v, found = %t", hook, ok)
	}
	// A plugin that does not implement it is still a valid plugin.
	if p := newTestPlugin(t, ""); p.HasFunction("Paths") {
		t.Error("the minimal plugin must not report hooks it does not have")
	}
}

// A plugin may keep data of its own under this name, as it could before vfox had
// the hook. It still loads, the data stays its own, and it has no such hook.
func TestPathsFieldThatIsNotAFunctionIsNotTheHook(t *testing.T) {
	p := newTestPlugin(t, `
PLUGIN.Paths = {"bin", "sbin"}
function PLUGIN:EnvKeys(ctx)
  local items = {}
  for _, dir in ipairs(PLUGIN.Paths) do items[#items + 1] = {key = "PATH", value = ctx.path .. "/" .. dir} end
  return items
end`)
	if p.HasFunction("Paths") {
		t.Error("a table must not count as the Paths hook")
	}
	items, err := p.EnvKeys(&EnvKeysHookCtx{Path: "/sdk"})
	if err != nil || len(items) != 2 || items[1].Value != "/sdk/sbin" {
		t.Errorf("EnvKeys = %v, %v, want the two directories of the plugin's data", items, err)
	}

	// The same for a plugin laid out in files, with a module of its own in
	// hooks/paths.lua.
	dir := t.TempDir()
	writePluginFile(t, dir, "metadata.lua", `PLUGIN = {name = "example", version = "0.0.1", Paths = "bin"}`)
	writePluginFile(t, dir, "hooks/available.lua", `function PLUGIN:Available(ctx) return {} end`)
	writePluginFile(t, dir, "hooks/pre_install.lua", `function PLUGIN:PreInstall(ctx) return {version = ctx.version} end`)
	writePluginFile(t, dir, "hooks/env_keys.lua", `local paths = require("paths")
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = paths.join(ctx.path, PLUGIN.Paths)}} end`)
	writePluginFile(t, dir, "hooks/paths.lua", `local M = {}
function M.join(a, b) return a .. "/" .. b end
return M`)
	files, err := CreatePlugin(dir, &env.RuntimeEnvContext{UserConfig: config.DefaultConfig})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(files.Close)
	items, err = files.EnvKeys(&EnvKeysHookCtx{Path: "/sdk"})
	if files.HasFunction("Paths") || err != nil || len(items) != 1 || items[0].Value != "/sdk/bin" {
		t.Errorf("HasFunction(Paths) = %t, EnvKeys = %v, %v", files.HasFunction("Paths"), items, err)
	}
}

// filePlugin loads a plugin laid out in files: the required hooks other than
// EnvKeys, and the files given.
func filePlugin(t *testing.T, files map[string]string) *Wrapper {
	t.Helper()
	dir := t.TempDir()
	writePluginFile(t, dir, "metadata.lua", `PLUGIN = {name = "example", version = "0.0.1"}`)
	writePluginFile(t, dir, "hooks/available.lua", `function PLUGIN:Available(ctx) return {} end`)
	writePluginFile(t, dir, "hooks/pre_install.lua", `function PLUGIN:PreInstall(ctx) return {version = ctx.version} end`)
	for name, body := range files {
		writePluginFile(t, dir, name, body)
	}
	p, err := CreatePlugin(dir, &env.RuntimeEnvContext{UserConfig: config.DefaultConfig})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// hooks/paths.lua may be a module of the plugin's own, as it could be before vfox
// had the hook. vfox runs it only when the hook is asked for, so such a plugin
// loads and works as before: the module runs when the plugin requires it, after
// RUNTIME and the other globals are set, and it is no Paths hook.
func TestPathsModuleOfThePluginsOwn(t *testing.T) {
	for name, tt := range map[string]struct {
		files map[string]string
		want  string
	}{
		"takes its name from require": {
			files: map[string]string{
				"hooks/env_keys.lua": `function PLUGIN:EnvKeys(ctx) return {{key = "VALUE", value = require("paths").name}} end`,
				"hooks/paths.lua": `local name = ...
return {name = name}`,
			},
			want: "paths",
		},
		"requires a module that reads RUNTIME as it loads": {
			files: map[string]string{
				"hooks/env_keys.lua": `function PLUGIN:EnvKeys(ctx) return {{key = "VALUE", value = require("util").os}} end`,
				"hooks/paths.lua": `local util = require("util")
return {}`,
				"lib/util.lua": `return {os = RUNTIME.osType}`,
			},
			want: string(util.GetOSType()),
		},
		"requires a module that keeps a global as it loads": {
			files: map[string]string{
				"hooks/env_keys.lua": `function PLUGIN:EnvKeys(ctx) return {{key = "VALUE", value = require("util").os}} end`,
				"hooks/paths.lua": `local util = require("util")
return {}`,
				"lib/util.lua": `return {os = tostring(OS_TYPE)}`,
			},
			want: string(util.GetOSType()),
		},
		"runs only when required": {
			files: map[string]string{
				"hooks/env_keys.lua": `function PLUGIN:EnvKeys(ctx) return {{key = "VALUE", value = tostring(PATHS_RAN)}} end`,
				"hooks/paths.lua":    `PATHS_RAN = true`,
			},
			want: "nil",
		},
		"is kept in PLUGIN.Paths by the plugin": {
			files: map[string]string{
				"hooks/env_keys.lua": `function PLUGIN:EnvKeys(ctx)
  PLUGIN.Paths = PLUGIN.Paths or require("paths")
  return {{key = "VALUE", value = PLUGIN.Paths.value}}
end`,
				"hooks/paths.lua": `return {value = RUNTIME.osType}`,
			},
			want: string(util.GetOSType()),
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := filePlugin(t, tt.files)
			items, err := p.EnvKeys(&EnvKeysHookCtx{Path: "/sdk"})
			if err != nil || len(items) != 1 || items[0].Value != tt.want {
				t.Fatalf("EnvKeys = %v, %v, want the value %q", items, err, tt.want)
			}
			if p.HasFunction("Paths") {
				t.Error("a module of the plugin's own must not count as the Paths hook")
			}
		})
	}
}

// A hooks/paths.lua that is the hook runs once the hook is asked for, when
// RUNTIME is set.
func TestPathsHookFile(t *testing.T) {
	p := filePlugin(t, map[string]string{
		"hooks/env_keys.lua": `function PLUGIN:EnvKeys(ctx) return {} end`,
		"hooks/paths.lua": `local dir = RUNTIME.osType ~= "" and "include" or ""
function PLUGIN:Paths(ctx) return {paths = {include = ctx.path .. "/" .. dir}} end`,
	})
	if !p.HasFunction("Paths") {
		t.Fatal("HasFunction(Paths) = false for a plugin that has the hook in a file")
	}
	result, err := p.Paths(&PathsHookCtx{Path: "/sdk"})
	if err != nil || result.Paths["include"] != "/sdk/include" {
		t.Errorf("Paths = %v, %v, want the include directory", result, err)
	}
}

// A hook file that cannot run leaves the plugin working. The error comes up when
// the hook is called, and a hook left half defined does not run.
func TestPathsHookFileThatFails(t *testing.T) {
	envKeys := `function PLUGIN:EnvKeys(ctx) return {{key = "VALUE", value = ctx.path}} end`
	for name, paths := range map[string]string{
		"does not parse": `function PLUGIN:Paths(ctx`,
		"fails before it defines the hook": `error("needs setup")
function PLUGIN:Paths(ctx) return {paths = {include = "/wrong"}} end`,
		"fails after it defined the hook": `function PLUGIN:Paths(ctx) return {paths = {include = "/wrong"}} end
error("needs setup")`,
	} {
		t.Run(name, func(t *testing.T) {
			p := filePlugin(t, map[string]string{"hooks/env_keys.lua": envKeys, "hooks/paths.lua": paths})
			if items, err := p.EnvKeys(&EnvKeysHookCtx{Path: "/sdk"}); err != nil || len(items) != 1 {
				t.Errorf("EnvKeys = %v, %v, want the plugin to work", items, err)
			}
			// Asked twice, to show that the file does not have to be run again.
			for range 2 {
				if !p.HasFunction("Paths") {
					t.Fatal("HasFunction(Paths) = false, want the hook that reports the error")
				}
				result, err := p.Paths(&PathsHookCtx{})
				if err == nil || !strings.Contains(err.Error(), "failed to load [Paths] hook function") {
					t.Fatalf("Paths = %v, %v, want the loading error", result, err)
				}
			}
		})
	}

	// A file that fails and leaves what PLUGIN has under the name as it was is not
	// what defines it.
	t.Run("a module next to a field of the plugin's own", func(t *testing.T) {
		p := filePlugin(t, map[string]string{
			"hooks/env_keys.lua": `PLUGIN.Paths = {"bin"}
` + envKeys,
			"hooks/paths.lua": `error("needs setup")`,
		})
		if p.HasFunction("Paths") {
			t.Error("a field of the plugin's own must not count as the Paths hook")
		}
	})
	t.Run("a module next to a hook defined elsewhere", func(t *testing.T) {
		p := filePlugin(t, map[string]string{
			"hooks/env_keys.lua": `function PLUGIN:Paths(ctx) return {paths = {include = "/elsewhere"}} end
` + envKeys,
			"hooks/paths.lua": `error("needs setup")`,
		})
		if result, err := p.Paths(&PathsHookCtx{}); err != nil || result.Paths["include"] != "/elsewhere" {
			t.Errorf("Paths = %v, %v, want the hook defined elsewhere", result, err)
		}
	})
}

// vfox plugin test and run load the plugin in a VM of their own, and run the
// hook's file when a test asks for the hook.
func TestDevelopmentRunsAPathsHookFile(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "metadata.lua", `PLUGIN = {name = "example", version = "0.0.1"}`)
	writePluginFile(t, dir, "hooks/available.lua", `function PLUGIN:Available(ctx) return {} end`)
	writePluginFile(t, dir, "hooks/pre_install.lua", `function PLUGIN:PreInstall(ctx) return {version = ctx.version} end`)
	writePluginFile(t, dir, "hooks/env_keys.lua", `function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end`)
	writePluginFile(t, dir, "hooks/paths.lua", `function PLUGIN:Paths(ctx) return {paths = {include = ctx.path .. "/include"}} end`)
	file := writePluginFile(t, dir, "tests/paths_test.lua", `
local test = require("vfox.test")
local p = test.load()
assert(p:Paths({path = "/sdk"}).paths.include == "/sdk/include")
assert(p:EnvKeys({path = "/sdk"})[1].value == "/sdk")
`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
	result, err := RunDevelopmentHook(context.Background(), dir, "Paths", []byte(`{"path":"/sdk"}`), developmentOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := result.(*PathsHookResult); !ok || got.Paths["include"] != "/sdk/include" {
		t.Errorf("Paths result = %#v", result)
	}

	// A file that fails does so in the VM of the test, whose locals stay usable:
	// a failure on the test's own stack would close them (gopher-lua #448).
	writePluginFile(t, dir, "hooks/paths.lua", `error("needs setup")`)
	file = writePluginFile(t, dir, "tests/broken_test.lua", `
local test = require("vfox.test")
local p = test.load()
local count = 0
local function increment() count = count + 1 end
local ok, err = pcall(function() return p:Paths({path = "/sdk"}) end)
assert(not ok and tostring(err):find("needs setup"), tostring(err))
increment()
assert(count == 1, count)
`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
}

func TestPathsHook(t *testing.T) {
	p := newTestPlugin(t, `
function PLUGIN:Paths(ctx)
  assert(ctx.path == "/sdk/python-3.12.3" and ctx.version == "3.12.3")
  assert(ctx.sdkInfo.example.path == "/sdk/python-3.12.3")
  -- values are compared as text; keys outside paths are dropped
  return {paths = {include = ctx.path .. "/include", lib = ctx.path .. "/lib", extra = 1}, ignored = "dropped"}
end`)
	result, err := p.Paths(&PathsHookCtx{
		Path:    "/sdk/python-3.12.3",
		Version: "3.12.3",
		SdkInfo: map[string]*InstalledPackageItem{"example": {Name: "example", Version: "3.12.3", Path: "/sdk/python-3.12.3"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"include": "/sdk/python-3.12.3/include", "lib": "/sdk/python-3.12.3/lib", "extra": "1"}
	if !reflect.DeepEqual(result.Paths, want) {
		t.Errorf("paths = %v, want %v", result.Paths, want)
	}
}

func TestPathsHookWithNothingToSay(t *testing.T) {
	for name, body := range map[string]string{
		"nil":         `function PLUGIN:Paths(ctx) return nil end`,
		"no paths":    `function PLUGIN:Paths(ctx) return {} end`,
		"empty paths": `function PLUGIN:Paths(ctx) return {paths = {}} end`,
		"flat table":  `function PLUGIN:Paths(ctx) return {include = "/x"} end`, // directories must be under "paths"
	} {
		t.Run(name, func(t *testing.T) {
			p := newTestPlugin(t, body)
			result, err := p.Paths(&PathsHookCtx{})
			if !errors.Is(err, ErrNoResultProvide) || result != nil {
				t.Errorf("result = %v, err = %v, want no result", result, err)
			}
		})
	}
}

func TestPathsHookErrors(t *testing.T) {
	p := newTestPlugin(t, `function PLUGIN:Paths(ctx) error("boom") end`)
	if _, err := p.Paths(&PathsHookCtx{}); err == nil || errors.Is(err, ErrNoResultProvide) {
		t.Errorf("a failing hook must report its error, got %v", err)
	}

	p = newTestPlugin(t, `function PLUGIN:Paths(ctx) return {paths = "not a table"} end`)
	if _, err := p.Paths(&PathsHookCtx{}); err == nil || errors.Is(err, ErrNoResultProvide) {
		t.Errorf("paths that are not a table must be a conversion error, got %v", err)
	}

	p = newTestPlugin(t, `function PLUGIN:Paths(ctx) return {paths = {include = {"/x"}}} end`)
	if _, err := p.Paths(&PathsHookCtx{}); err == nil || errors.Is(err, ErrNoResultProvide) {
		t.Errorf("a directory that is a table must be a conversion error, got %v", err)
	}
}

func TestDevelopmentRunsPaths(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
function PLUGIN:Paths(ctx) return {paths = {include = ctx.path .. "/include"}} end
`)
	result, err := RunDevelopmentHook(context.Background(), dir, "Paths", []byte(`{"path":"/sdk","version":"1"}`), developmentOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := result.(*PathsHookResult); !ok || got.Paths["include"] != "/sdk/include" {
		t.Errorf("Paths result = %#v", result)
	}

	// A plugin without the hook reports that, as for every other optional hook.
	plain := t.TempDir()
	writePluginFile(t, plain, "main.lua", minimalPlugin)
	if _, err := RunDevelopmentHook(context.Background(), plain, "Paths", nil, developmentOptions()); err == nil {
		t.Error("running a hook the plugin does not implement must fail")
	}
}
