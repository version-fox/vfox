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

package sdk

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/shared/cache"
)

func TestAvailableCacheIncludesEnvReadByHook(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "elixir")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	countFile := filepath.Join(root, "calls")
	source := `PLUGIN = {name = "elixir", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(os.getenv("VFOX_COUNT_FILE"), "a"))
  f:write("x")
  f:close()
  local mirror = os.getenv("VFOX_ELIXIR_MIRROR") or "release"
  return {{version = mirror}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	sdk, err := NewSdk(&env.RuntimeEnvContext{
		UserConfig: config.DefaultConfig.Clone(),
		PathMeta:   &pathmeta.PathMeta{Shared: pathmeta.SharedPaths{Installs: filepath.Join(root, "installs")}},
	}, pluginDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sdk.Close)

	t.Setenv("VFOX_COUNT_FILE", countFile)
	t.Setenv("VFOX_ELIXIR_MIRROR", "release")
	first, err := sdk.Available(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || string(first[0].Version) != "release" {
		t.Fatalf("first = %+v", first)
	}

	t.Setenv("VFOX_ELIXIR_MIRROR", "hex")
	second, err := sdk.Available(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || string(second[0].Version) != "hex" {
		t.Fatalf("cached the release list for hex: %+v", second)
	}

	third, err := sdk.Available(nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(third[0].Version) != "hex" {
		t.Fatalf("third = %s", third[0].Version)
	}
	calls, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "xx" {
		t.Fatalf("hook calls = %q, want two (the third search is cached)", calls)
	}
}

func TestAvailableEnvSuffixDistinguishesUnset(t *testing.T) {
	const name = "VFOX_SUFFIX_UNSET"
	restoreEnv(t, name)
	os.Unsetenv(name)
	unset := availableEnvSuffix([]string{name})
	os.Setenv(name, "")
	empty := availableEnvSuffix([]string{name})
	if unset == empty {
		t.Fatalf("unset and empty share a key %q", unset)
	}
	if strings.Contains(unset, "=") {
		t.Fatalf("unset key %q encodes a value", unset)
	}
}

func TestAvailableCacheSeparatesUnsetFromEmpty(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	countFile := filepath.Join(root, "calls")
	// gopher-lua's os.getenv returns nil for an empty variable as for an unset
	// one, so the plugin cannot tell them apart. The cache still keeps a result
	// for each, because the hook may read the variable some other way.
	writePlugin(t, pluginDir, fmt.Sprintf(`
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(%q, "a"))
  f:write("x")
  f:close()
  return {{version = os.getenv("VFOX_MODE") or "default"}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`, countFile))
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	restoreEnv(t, "VFOX_MODE")
	os.Unsetenv("VFOX_MODE")
	if got := mustAvailableVersion(t, sdk); got != "default" {
		t.Fatalf("unset = %s", got)
	}
	os.Setenv("VFOX_MODE", "")
	if got := mustAvailableVersion(t, sdk); got != "default" {
		t.Fatalf("empty = %s", got)
	}
	os.Unsetenv("VFOX_MODE")
	if got := mustAvailableVersion(t, sdk); got != "default" {
		t.Fatalf("unset again = %s", got)
	}
	calls, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "xx" {
		t.Fatalf("hook calls = %q, want two (unset and empty are separate entries, the third search is cached)", calls)
	}
}

// os.getenv is not replaced for the plugin: an empty variable reads as nil, as
// it does on main, so a plugin's result does not change with the cache.
func TestLuaGetenvKeepsGopherLuaSemantics(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  return {{version = os.getenv("VFOX_PROBE_MIRROR") or "default"}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
	restoreEnv(t, "VFOX_PROBE_MIRROR")
	for _, duration := range []cache.Duration{0, cache.Duration(time.Hour)} {
		sdk := openAvailableSDK(t, pluginDir, duration)
		os.Unsetenv("VFOX_PROBE_MIRROR")
		if got := mustAvailableVersion(t, sdk); got != "default" {
			t.Fatalf("cache %v, unset = %s", duration, got)
		}
		os.Setenv("VFOX_PROBE_MIRROR", "")
		if got := mustAvailableVersion(t, sdk); got != "default" {
			t.Fatalf("cache %v, empty = %q, want the nil gopher-lua returns", duration, got)
		}
		os.Setenv("VFOX_PROBE_MIRROR", "hex")
		if got := mustAvailableVersion(t, sdk); got != "hex" {
			t.Fatalf("cache %v, set = %s", duration, got)
		}
	}
}

// The key is written to the cache file, so it must hold a digest of a value,
// never the value: a token the hook reads, or a password inside a proxy URL
// that the plugin never reads at all.
func TestAvailableCacheFileHoldsNoEnvValues(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  return {{version = "v" .. (os.getenv("VFOX_PROBE_TOKEN") and "1" or "0")}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
	const token = "tok-3f9a1c7e-do-not-store"
	const proxy = "http://user:hunter2-proxy-secret@proxy.example:8080"
	t.Setenv("VFOX_PROBE_TOKEN", token)
	t.Setenv("HTTP_PROXY", proxy)
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	if got := mustAvailableVersion(t, sdk); got != "v1" {
		t.Fatal(got)
	}
	data, err := os.ReadFile(filepath.Join(pluginDir, ".available.cache"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{token, "hunter2-proxy-secret", "proxy.example"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("cache file contains %q", secret)
		}
	}
	// The digest is still what separates two values of the same variable.
	t.Setenv("VFOX_PROBE_TOKEN", token+"-other")
	fc, err := cache.NewFileCache(filepath.Join(pluginDir, ".available.cache"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cachedAvailable(fc, availableArgsKey(nil)); ok {
		t.Fatal("a result stored for one token was found for another")
	}
}

func TestAvailableCacheFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file modes")
	}
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx) return {{version = "1"}} end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	mustAvailableVersion(t, sdk)
	info, err := os.Stat(filepath.Join(pluginDir, ".available.cache"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("cache file mode = %v, want no access for group or others", info.Mode().Perm())
	}
}

// Two environments that read different variables must not hide each other's
// entry. MODE=narrow reads only VFOX_PROBE_MODE; MODE=wide also reads
// VFOX_PROBE_EXTRA.
func TestAvailableCacheKeepsEntriesOfDifferentVariableSets(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	countFile := filepath.Join(root, "calls")
	writePlugin(t, pluginDir, fmt.Sprintf(`
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(%q, "a"))
  f:write("x")
  f:close()
  local mode = os.getenv("VFOX_PROBE_MODE") or "none"
  if mode == "wide" then
    return {{version = mode .. ":" .. (os.getenv("VFOX_PROBE_EXTRA") or "none")}}
  end
  return {{version = mode}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`, countFile))
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	restoreEnv(t, "VFOX_PROBE_MODE")
	restoreEnv(t, "VFOX_PROBE_EXTRA")
	search := func(mode, extra, want string) {
		t.Helper()
		os.Setenv("VFOX_PROBE_MODE", mode)
		if extra == "" {
			os.Unsetenv("VFOX_PROBE_EXTRA")
		} else {
			os.Setenv("VFOX_PROBE_EXTRA", extra)
		}
		if got := mustAvailableVersion(t, sdk); got != want {
			t.Fatalf("mode %q extra %q = %s, want %s", mode, extra, got, want)
		}
	}
	calls := func() int {
		data, err := os.ReadFile(countFile)
		if err != nil {
			t.Fatal(err)
		}
		return len(data)
	}
	search("narrow", "", "narrow") // runs the hook
	search("wide", "x", "wide:x")  // runs the hook
	search("narrow", "", "narrow") // the first entry is still there
	if got := calls(); got != 2 {
		t.Fatalf("hook calls = %d, want 2 (narrow entry lost after the wide one was stored)", got)
	}
	// Alternating between them stays cached, in both directions.
	search("wide", "x", "wide:x")
	search("narrow", "", "narrow")
	search("wide", "x", "wide:x")
	if got := calls(); got != 2 {
		t.Fatalf("hook calls = %d after alternating, want 2", got)
	}
	// A different value of a variable only one of them reads misses only that one.
	search("wide", "y", "wide:y")
	search("narrow", "", "narrow")
	if got := calls(); got != 3 {
		t.Fatalf("hook calls = %d, want 3", got)
	}
}

func TestAvailableKeyEnvNamesRoundTrip(t *testing.T) {
	restoreEnv(t, "VFOX_KEY_SET")
	restoreEnv(t, "VFOX_KEY_UNSET")
	os.Setenv("VFOX_KEY_SET", "v")
	os.Unsetenv("VFOX_KEY_UNSET")
	names := []string{"VFOX_KEY_SET", "VFOX_KEY_UNSET", "=VFOX_ODD"}
	argsKey := availableArgsKey(nil)
	key := argsKey + availableEnvSuffix(names)
	got, ok := availableKeyEnvNames(argsKey, key)
	if !ok {
		t.Fatal("key not recognized")
	}
	want := append([]string(nil), names...)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("names = %q, want %q", got, want)
	}
	if _, ok := availableKeyEnvNames(availableArgsKey([]string{"a"}), key); ok {
		t.Fatal("key matched another argument list")
	}
}

func TestAvailableCacheTracksReadsOutsideTheCall(t *testing.T) {
	// Load-time read: the value is captured when the chunk runs, so each
	// search is a new plugin. A later search must not be served the first list.
	t.Run("load time", func(t *testing.T) {
		root := t.TempDir()
		pluginDir := filepath.Join(root, "p")
		writePlugin(t, pluginDir, `
local mirror = os.getenv("VFOX_MIRROR") or "release"
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  return {{version = mirror}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
		restoreEnv(t, "VFOX_MIRROR")
		os.Setenv("VFOX_MIRROR", "a")
		first := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
		if got := mustAvailableVersion(t, first); got != "a" {
			t.Fatalf("first = %s", got)
		}
		os.Setenv("VFOX_MIRROR", "b")
		second := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
		if got := mustAvailableVersion(t, second); got != "b" {
			t.Fatalf("load-time read reused the list from VFOX_MIRROR=a: %s", got)
		}
	})

	// Captured reference and a module required on the first call keep the
	// wrapper. The third search asks for "a" again and must not return "b".
	for _, tc := range []struct {
		name   string
		main   string
		module string
	}{
		{
			name: "captured reference",
			main: `
local getenv = os.getenv
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(getenv("VFOX_COUNT_FILE"), "a"))
  f:write("x")
  f:close()
  return {{version = getenv("VFOX_MIRROR")}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`,
		},
		{
			name: "lazy require",
			main: `
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(os.getenv("VFOX_COUNT_FILE"), "a"))
  f:write("x")
  f:close()
  return {{version = require("mirror").version()}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`,
			module: `
local getenv = os.getenv
return { version = function() return getenv("VFOX_MIRROR") end }
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			pluginDir := filepath.Join(root, "p")
			countFile := filepath.Join(root, "calls")
			writePlugin(t, pluginDir, tc.main)
			if tc.module != "" {
				if err := os.WriteFile(filepath.Join(pluginDir, "mirror.lua"), []byte(tc.module), 0644); err != nil {
					t.Fatal(err)
				}
			}
			sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
			restoreEnv(t, "VFOX_MIRROR")
			t.Setenv("VFOX_COUNT_FILE", countFile)
			for _, value := range []string{"a", "b", "a"} {
				t.Setenv("VFOX_MIRROR", value)
				if got := mustAvailableVersion(t, sdk); got != value {
					t.Fatalf("VFOX_MIRROR=%s returned %s", value, got)
				}
			}
			calls, err := os.ReadFile(countFile)
			if err != nil {
				t.Fatal(err)
			}
			if string(calls) != "xx" {
				t.Fatalf("hook calls = %q, want two (the third search is cached)", calls)
			}
		})
	}
}

func TestAvailableCacheIncludesProxyEnv(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	countFile := filepath.Join(root, "calls")
	writePlugin(t, pluginDir, fmt.Sprintf(`
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(%q, "a"))
  f:write("x")
  f:close()
  return {{version = "list"}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`, countFile))
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	t.Setenv("HTTP_PROXY", "http://a.example")
	if got := mustAvailableVersion(t, sdk); got != "list" {
		t.Fatal(got)
	}
	t.Setenv("HTTP_PROXY", "http://b.example")
	if got := mustAvailableVersion(t, sdk); got != "list" {
		t.Fatal(got)
	}
	calls, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "xx" {
		t.Fatalf("hook calls = %q, want two (proxy value is part of the key)", calls)
	}
}

// Two channels can list the same versions but disagree on which are releases.
// Switching back must reuse the first channel's marks, not just its names.
func TestLatestAvailableKeepsCachedPreReleaseMarksByChannel(t *testing.T) {
	pluginDir := filepath.Join(t.TempDir(), "p")
	writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
local seen = {}
function PLUGIN:Available(ctx)
  local channel = os.getenv("VFOX_TEST_CHANNEL")
  assert(not seen[channel], "unexpected cache miss for " .. channel)
  seen[channel] = true
  if channel == "empty" then return {} end
  return {
    {version = "21.0.9", prerelease = true},
    {version = "21.0.8+9-tem", prerelease = channel == "preview"}
  }
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`)
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	for _, tc := range []struct {
		channel string
		want    Version
		ok      bool
	}{
		{"empty", "", false},
		{"stable", "21.0.8+9-tem", true},
		{"preview", "21.0.9", true},
		{"stable", "21.0.8+9-tem", true},
	} {
		t.Setenv("VFOX_TEST_CHANNEL", tc.channel)
		versions, err := sdk.Available(nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := LatestAvailable(versions); got != tc.want || ok != tc.ok {
			t.Fatalf("%s: latest = %q, %t; want %q, %t", tc.channel, got, ok, tc.want, tc.ok)
		}
	}
}

func TestAvailableCacheDoesNotStoreEmptyList(t *testing.T) {
	pluginDir := filepath.Join(t.TempDir(), "p")
	writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
local calls = 0
function PLUGIN:Available(ctx)
  calls = calls + 1
  if calls == 1 then return {} end
  return {{version = tostring(calls)}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	result, err := sdk.Available(nil)
	if err != nil || len(result) != 0 {
		t.Fatalf("first Available = %v, %v; want empty success", result, err)
	}
	if _, err := os.Stat(filepath.Join(pluginDir, ".available.cache")); !os.IsNotExist(err) {
		t.Errorf("stat after the empty result = %v; want no cache file", err)
	}
	if got := mustAvailableVersion(t, sdk); got != "2" {
		t.Fatalf("second Available = %s, want fresh result 2", got)
	}
	if got := mustAvailableVersion(t, sdk); got != "2" {
		t.Fatalf("third Available = %s, want cached result 2", got)
	}
}

func TestAvailableCacheIgnoresOldEmptyList(t *testing.T) {
	for _, tc := range []struct {
		name string
		list []*AvailableRuntimePackage
	}{
		{name: "empty", list: []*AvailableRuntimePackage{}},
		{name: "nil"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pluginDir := filepath.Join(t.TempDir(), "p")
			writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
local calls = 0
function PLUGIN:Available(ctx)
  calls = calls + 1
  return {{version = tostring(calls)}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
			path := filepath.Join(pluginDir, ".available.cache")
			fc := cache.EmptyFileCache(path)
			key := availableArgsKey(nil) + availableEnvSuffix(httpProxyEnvNames)
			value, err := cache.NewValue(tc.list)
			if err != nil {
				t.Fatal(err)
			}
			fc.Set(key, value, cache.ExpireTime(cache.Duration(time.Hour)))
			if err := fc.Close(); err != nil {
				t.Fatal(err)
			}
			sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
			if got := mustAvailableVersion(t, sdk); got != "1" {
				t.Fatalf("Available = %s, want fresh result 1", got)
			}
			if got := mustAvailableVersion(t, sdk); got != "1" {
				t.Fatalf("Available again = %s, want cached result 1", got)
			}
		})
	}
}

func TestAvailableCacheReplacesTruncatedFile(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	countFile := filepath.Join(root, "calls")
	writePlugin(t, pluginDir, fmt.Sprintf(`
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(%q, "a"))
  f:write("x")
  f:close()
  return {{version = "ok"}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`, countFile))
	cachePath := filepath.Join(pluginDir, ".available.cache")
	if err := os.WriteFile(cachePath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	if got := mustAvailableVersion(t, sdk); got != "ok" {
		t.Fatalf("truncated cache: %s", got)
	}
	if got := mustAvailableVersion(t, sdk); got != "ok" {
		t.Fatal(got)
	}
	calls, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "x" {
		t.Fatalf("hook calls = %q, want one (the replaced file served the second search)", calls)
	}
}

func TestAvailableCacheIgnoresUndecodableEntry(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	countFile := filepath.Join(root, "calls")
	writePlugin(t, pluginDir, fmt.Sprintf(`
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  local f = assert(io.open(%q, "a"))
  f:write("x")
  f:close()
  return {{version = "ok"}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`, countFile))
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Hour))
	if got := mustAvailableVersion(t, sdk); got != "ok" {
		t.Fatal(got)
	}
	cachePath := filepath.Join(pluginDir, ".available.cache")
	fc, err := cache.NewFileCache(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range fc.Keys() {
		if strings.HasPrefix(key, "v4:") {
			fc.Set(key, cache.Value("not-json"), cache.NeverExpired)
		}
	}
	if err := fc.Close(); err != nil {
		t.Fatal(err)
	}
	if got := mustAvailableVersion(t, sdk); got != "ok" {
		t.Fatalf("corrupt entry: %s", got)
	}
	calls, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(calls) != "xx" {
		t.Fatalf("hook calls = %q, want two (the corrupt entry was not returned)", calls)
	}
}

func TestAvailableCacheCapsEnvVariants(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  return {{version = os.getenv("VFOX_MIRROR")}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(-1))
	restoreEnv(t, "VFOX_MIRROR")
	for i := 0; i < 30; i++ {
		os.Setenv("VFOX_MIRROR", fmt.Sprintf("m%d", i))
		if got := mustAvailableVersion(t, sdk); got != fmt.Sprintf("m%d", i) {
			t.Fatalf("value %d returned %s", i, got)
		}
	}
	fc, err := cache.NewFileCache(filepath.Join(pluginDir, ".available.cache"))
	if err != nil {
		t.Fatal(err)
	}
	if fc.Len() > maxAvailableEnvVariants {
		t.Fatalf("cache entries = %d, want at most %d variants", fc.Len(), maxAvailableEnvVariants)
	}
}

func TestAvailableCacheDropsExpiredVariants(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "p")
	writePlugin(t, pluginDir, `
PLUGIN = {name = "p", version = "0.0.1"}
function PLUGIN:Available(ctx)
  return {{version = os.getenv("VFOX_MIRROR")}}
end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key = "PATH", value = ctx.path}} end
`)
	sdk := openAvailableSDK(t, pluginDir, cache.Duration(time.Millisecond))
	restoreEnv(t, "VFOX_MIRROR")
	for i := 0; i < 200; i++ {
		os.Setenv("VFOX_MIRROR", fmt.Sprintf("m%d", i))
		if _, err := sdk.Available(nil); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(filepath.Join(pluginDir, ".available.cache"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 4096 {
		t.Fatalf("cache file grew to %d bytes", info.Size())
	}
}

func TestAvailableCacheKeysNonLuaPlugin(t *testing.T) {
	var calls int
	p := &testPlugin{
		envNames: []string{"VFOX_FROM_PLUGIN"},
		available: func(*plugin.AvailableHookCtx) ([]*plugin.AvailableHookResultItem, error) {
			calls++
			return []*plugin.AvailableHookResultItem{{Version: os.Getenv("VFOX_FROM_PLUGIN")}}, nil
		},
	}
	s := newTestSDK(t, p)
	s.plugin.InstalledPath = t.TempDir()
	s.envContext.UserConfig.Cache = &config.Cache{AvailableHookDuration: cache.Duration(time.Hour)}
	restoreEnv(t, "VFOX_FROM_PLUGIN")
	os.Setenv("VFOX_FROM_PLUGIN", "one")
	first, err := s.Available(nil)
	if err != nil {
		t.Fatal(err)
	}
	os.Setenv("VFOX_FROM_PLUGIN", "two")
	second, err := s.Available(nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(first[0].Version) != "one" || string(second[0].Version) != "two" || calls != 2 {
		t.Fatalf("versions %s then %s after %d calls", first[0].Version, second[0].Version, calls)
	}
}

func writePlugin(t *testing.T, dir, source string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
}

func openAvailableSDK(t *testing.T, pluginDir string, duration cache.Duration) Sdk {
	t.Helper()
	cfg := config.DefaultConfig.Clone()
	copied := *cfg.Cache
	copied.AvailableHookDuration = duration
	cfg.Cache = &copied
	sdk, err := NewSdk(&env.RuntimeEnvContext{
		UserConfig: cfg,
		PathMeta:   &pathmeta.PathMeta{Shared: pathmeta.SharedPaths{Installs: filepath.Join(pluginDir, "installs")}},
	}, pluginDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sdk.Close)
	return sdk
}

func mustAvailableVersion(t *testing.T, sdk Sdk) string {
	t.Helper()
	got, err := sdk.Available(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("available = %+v", got)
	}
	return string(got[0].Version)
}

func restoreEnv(t *testing.T, key string) {
	t.Helper()
	prev, had := os.LookupEnv(key)
	t.Cleanup(func() {
		if had {
			os.Setenv(key, prev)
		} else {
			os.Unsetenv(key)
		}
	})
}

func TestCachedAvailableVersionsLeavesOutAnExpiredResult(t *testing.T) {
	meta := &pathmeta.PathMeta{}
	meta.Shared.Plugins = t.TempDir()
	runtimeEnvContext := &env.RuntimeEnvContext{UserConfig: &config.Config{Cache: &config.Cache{AvailableHookDuration: cache.Duration(time.Hour)}}, PathMeta: meta}
	pluginDir := filepath.Join(meta.Shared.Plugins, "p")
	if err := os.Mkdir(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	value, err := cache.NewValue([]*AvailableRuntimePackage{{AvailableRuntime: &AvailableRuntime{Version: "1.0.0"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		expire cache.ExpireTime
		want   []Version
	}{
		{expire: cache.ExpireTime(time.Hour), want: []Version{"1.0.0"}},
		{expire: cache.NeverExpired, want: []Version{"1.0.0"}},
		{expire: cache.ExpireTime(-time.Hour)},
	} {
		fc := cache.EmptyFileCache(availableCachePath(pluginDir))
		fc.Set(availableArgsKey(nil), value, tt.expire)
		if err := fc.Close(); err != nil {
			t.Fatal(err)
		}
		if got := CachedAvailableVersions(runtimeEnvContext, "p"); !slices.Equal(got, tt.want) {
			t.Errorf("expiring in %v: got %q, want %q", time.Duration(tt.expire), got, tt.want)
		}
	}
}

// Available does not read a cache file that is left in the checkout of a linked plugin.
func TestCachedAvailableVersionsOfALinkedPlugin(t *testing.T) {
	meta := &pathmeta.PathMeta{}
	meta.Shared.Plugins = t.TempDir()
	runtimeEnvContext := &env.RuntimeEnvContext{UserConfig: &config.Config{Cache: &config.Cache{AvailableHookDuration: cache.Duration(time.Hour)}}, PathMeta: meta}
	checkout := t.TempDir()
	value, err := cache.NewValue([]*AvailableRuntimePackage{{AvailableRuntime: &AvailableRuntime{Version: "1.0.0"}}})
	if err != nil {
		t.Fatal(err)
	}
	fc := cache.EmptyFileCache(availableCachePath(checkout))
	fc.Set(availableArgsKey(nil), value, cache.NeverExpired)
	if err := fc.Close(); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(checkout, filepath.Join(meta.Shared.Plugins, "p")); err != nil {
		t.Fatal(err)
	}
	if got := CachedAvailableVersions(runtimeEnvContext, "p"); len(got) != 0 {
		t.Errorf("got %q from the checkout of a linked plugin, want nothing", got)
	}
}
