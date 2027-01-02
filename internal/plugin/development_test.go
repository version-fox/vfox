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

package plugin

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
)

func developmentOptions() DevelopmentOptions {
	return DevelopmentOptions{RuntimeVersion: "1.0.12", Output: io.Discard}
}

func TestDevelopmentAllHooks(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", `
local http = require("http")
local json = require("json")
local html = require("html")
local initial_env = os.getenv("MIRROR")
local hidden = os.getenv("VFOX_PLUGIN_TEST_SECRET")
local boot = assert(http.get({url="https://example.com/boot"}))
assert(boot.body == "boot")
assert(RUNTIME == nil)
RUNTIME = {osType="overwritten"}
OS_TYPE, ARCH_TYPE = "overwritten", "overwritten"
PLUGIN = {name="example", version="0.1.0"}
function PLUGIN:Available(ctx)
  assert(initial_env == "fixture" and hidden == nil)
  assert(RUNTIME.osType == "windows" and RUNTIME.archType == "amd64")
  assert(OS_TYPE == "windows" and ARCH_TYPE == "amd64")
  assert(ctx.args[1] == "stable")
  local resp = assert(http.get({url="https://example.com/releases", headers={Accept="application/json"}}))
  local document = html.parse(json.decode(resp.body).html)
  return {{version=document:find("b"):text(), ignored="not in the typed result"}}
end
function PLUGIN:PreInstall(ctx)
  local resp = assert(http.head({url="https://example.com/archive", headers={["User-Agent"]="custom"}}))
  assert(resp.headers["X-Fixture"] == "yes")
  return {version=ctx.version, url="sdk.zip", sha256="main-hash", headers={Token="value"},
    addition={{name="extra", version="2.0", url="extra.zip", sha512="extra-hash"}}}
end
function PLUGIN:EnvKeys(ctx)
  assert(ctx.main.version == "1.2.3" and ctx.sdkInfo.extra.path == "extra-dir")
  return {{key="PATH", value=ctx.path.."/bin"}}
end
function PLUGIN:PreUse(ctx)
  if ctx.version == "none" then return nil end
  assert(ctx.cwd == "project-dir" and ctx.scope == "project" and ctx.previousVersion == "1.0")
  return {version=ctx.installedSdks["1.2.3"].version}
end
function PLUGIN:ParseLegacyFile(ctx)
  assert(ctx.filename == ".example-version" and ctx.filepath == "fixture-path" and ctx.strategy == "latest_installed")
  assert(type(ctx.getInstalledVersions) == "function")
  return {version=ctx.getInstalledVersions()[1]}
end
function PLUGIN:PostInstall(ctx)
  assert(ctx.sdkInfo.example.version == "1.2.3")
  assert(http.download_file({url="https://example.com/archive"}, ctx.rootPath.."/payload") == nil)
end
function PLUGIN:PostMigrate(ctx)
  assert(ctx.rootPath == "new-root" and ctx.oldRootPath == "old-root")
  assert(ctx.sdkInfo.example.version == "1.2.3" and ctx.sdkInfo.extra.path == "extra-dir")
end
function PLUGIN:PreUninstall(ctx)
  assert(ctx.main.version == "1.2.3" and ctx.sdkInfo.extra.path == "extra-dir")
end
`)
	t.Setenv("VFOX_PLUGIN_TEST_SECRET", "host-secret")
	script := `
local test = require("vfox.test")
local requests = 0
local p = test.load({os="windows", arch="amd64", env={MIRROR="fixture", VFOX_PLUGIN_TEST_SECRET=false}, http=function(req)
  requests = requests + 1
  if req.url == "https://example.com/boot" then return {status_code=200, body="boot"} end
  if req.url == "https://example.com/releases" then
    assert(req.method == "GET" and req.headers.Accept == "application/json")
    assert(req.headers["User-Agent"]:find("vfox/1.0.12", 1, true))
    return {status_code=200, body='{"html":"<b>1.2.3</b>"}'}
  end
  assert(req.url == "https://example.com/archive")
  if req.method == "HEAD" then
    assert(req.headers["User-Agent"] == "custom")
    return {status_code=200, headers={["X-Fixture"]="yes"}}
  end
  assert(req.method == "GET")
  return {status_code=200, body="payload"}
end})
local versions = p:Available({args={"stable"}})
assert(versions[1].version == "1.2.3" and versions[1].ignored == nil)
local archive = p:PreInstall({version="1.2.3"})
assert(archive.url == "sdk.zip" and archive.sha256 == "main-hash" and archive.headers.Token == "value")
assert(archive.addition[1].name == "extra" and archive.addition[1].sha512 == "extra-hash")
local installed = {version="1.2.3", name="example", path="sdk-dir"}
local sdkInfo = {example=installed, extra={path="extra-dir"}}
assert(p:EnvKeys({path="sdk-dir", main=installed, sdkInfo=sdkInfo})[1].value == "sdk-dir/bin")
assert(p:PreUse({cwd="project-dir", scope="project", version="1.2", previousVersion="1.0", installedSdks={["1.2.3"]=installed}}).version == "1.2.3")
assert(p:PreUse({version="none"}) == nil)
assert(p:ParseLegacyFile({filename=".example-version", filepath="fixture-path", strategy="latest_installed", installedVersions={"1.2.3"}}).version == "1.2.3")
assert(p:PostInstall({rootPath=RUNTIME.pluginDirPath, sdkInfo=sdkInfo}) == nil)
assert(p:PostMigrate({rootPath="new-root", oldRootPath="old-root", sdkInfo=sdkInfo}) == nil)
assert(p:PreUninstall({main=installed, sdkInfo=sdkInfo}) == nil)
assert(requests == 4)
`
	file := writePluginFile(t, dir, "tests/all_test.lua", script)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(filepath.Join(dir, "payload"))
	if err != nil || string(payload) != "payload" {
		t.Fatalf("download = %q, %v", payload, err)
	}
	if os.Getenv("VFOX_PLUGIN_TEST_SECRET") != "host-secret" {
		t.Fatal("host environment changed")
	}
}

func TestDevelopmentPreInstallPaths(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
function PLUGIN:PreInstall(ctx)
  if ctx.version == "old" then
    assert(ctx.installPathFor == nil)
  else
    assert(ctx.installPathFor("1.2.3") == "my sdks/example")
    local path, err = ctx.installPathFor("unknown")
    assert(path == nil and type(err) == "string")
  end
  return {version=ctx.version}
end
`)
	file := writePluginFile(t, dir, "tests/path_test.lua", `
local plugin = require("vfox.test").load()
plugin:PreInstall({version="old"})
plugin:PreInstall({version="1", installPaths={["1.2.3"]="my sdks/example"}})
`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{`{"version":"old"}`, `{"version":"1","installPaths":{"1.2.3":"my sdks/example"}}`} {
		if _, err := RunDevelopmentHook(context.Background(), dir, "PreInstall", []byte(input), developmentOptions()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDevelopmentToolOptions(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local function flavor(ctx) return ctx.options.flavor or "none" end
function PLUGIN:PreInstall(ctx) return {version=ctx.version .. "-" .. flavor(ctx)} end
function PLUGIN:PostInstall(ctx) assert(flavor(ctx) == ctx.rootPath) end
function PLUGIN:PreUse(ctx) assert(flavor(ctx) == ctx.version) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) assert(flavor(ctx) == ctx.path) return {{key="A", value="b"}} end
`)
	file := writePluginFile(t, dir, "tests/options_test.lua", `
local plugin = require("vfox.test").load()
assert(plugin:PreInstall({version="1"}).version == "1-none")
assert(plugin:PreInstall({version="1", options={flavor="zts"}}).version == "1-zts")
plugin:PostInstall({rootPath="none"})
plugin:PostInstall({rootPath="zts", options={flavor="zts"}})
plugin:PreUse({version="none"})
plugin:PreUse({version="zts", options={flavor="zts"}})
plugin:EnvKeys({path="none"})
plugin:EnvKeys({path="zts", options={flavor="zts"}})
`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
	for hook, input := range map[string]string{
		"PreInstall":  `{"version":"1","options":{"flavor":"zts"}}`,
		"PostInstall": `{"rootPath":"zts","options":{"flavor":"zts"}}`,
		"PreUse":      `{"version":"zts","options":{"flavor":"zts"}}`,
		"EnvKeys":     `{"path":"zts","options":{"flavor":"zts"}}`,
	} {
		if _, err := RunDevelopmentHook(context.Background(), dir, hook, []byte(input), developmentOptions()); err != nil {
			t.Errorf("%s: %v", hook, err)
		}
	}
}

func TestDevelopmentLayouts(t *testing.T) {
	for _, layout := range []string{"main", "metadata"} {
		t.Run(layout, func(t *testing.T) {
			dir := t.TempDir()
			available := `local util = require("util")
function PLUGIN:Available(ctx) return {{version=util.value}} end`
			if layout == "main" {
				writePluginFile(t, dir, "main.lua", minimalPlugin+available)
				writePluginFile(t, dir, "metadata.lua", `error("main.lua must take precedence")`)
				writePluginFile(t, dir, "util.lua", `return {value="main"}`)
			} else {
				writePluginFile(t, dir, "metadata.lua", `PLUGIN={name="example"}`)
				writePluginFile(t, dir, "hooks/available.lua", available)
				writePluginFile(t, dir, "hooks/pre_install.lua", `function PLUGIN:PreInstall(ctx) return {version=ctx.version} end`)
				writePluginFile(t, dir, "hooks/env_keys.lua", `function PLUGIN:EnvKeys(ctx) return {} end`)
				writePluginFile(t, dir, "hooks/pre_use.lua", `function PLUGIN:PreUse(ctx) return {version="optional"} end`)
				writePluginFile(t, dir, "hooks/util.lua", `return {value="metadata"}`)
				writePluginFile(t, dir, "lib/util.lua", `error("hooks must take precedence")`)
			}
			// Both development and normal loading use the same module paths.
			p, err := CreatePlugin(dir, &env.RuntimeEnvContext{UserConfig: config.DefaultConfig})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			versions, err := p.Available(&AvailableHookCtx{})
			if err != nil || versions[0].Version != layout {
				t.Fatalf("normal loading = %v, %v", versions, err)
			}
			result, err := RunDevelopmentHook(context.Background(), dir, "Available", nil, developmentOptions())
			if err != nil || result.([]*AvailableHookResultItem)[0].Version != layout {
				t.Fatalf("development loading = %v, %v", result, err)
			}
			if layout == "metadata" {
				result, err := RunDevelopmentHook(context.Background(), dir, "PreUse", nil, developmentOptions())
				if err != nil || result.(*PreUseHookResult).Version != "optional" {
					t.Fatalf("optional hook = %v, %v", result, err)
				}
			}
		})
	}
}

// RUNTIME gives plugins the GitHub bases that github.baseUrl selects, and the
// defaults where no user configuration is read, so that
// `RUNTIME.githubApiBaseUrl or "https://api.github.com"` never keeps an empty string.
func TestRuntimeGitHubBaseURLs(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", `PLUGIN = {name = "example", version = "0.0.1"}
function PLUGIN:Available(ctx) return {{version = RUNTIME.githubBaseUrl, note = RUNTIME.githubApiBaseUrl}} end
function PLUGIN:PreInstall(ctx) return {version = ctx.version, url = "example.zip"} end
function PLUGIN:EnvKeys(ctx) return {} end
`)
	tests := []struct {
		name, baseURL, web, api string
	}{
		{"unset", "", "https://github.com", "https://api.github.com"},
		{"path proxy", "https://gh-proxy.org/https://github.com/", "https://gh-proxy.org/https://github.com", "https://gh-proxy.org/https://api.github.com"},
		{"host only", "https://kkgithub.com", "https://kkgithub.com", "https://kkgithub.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			userConfig := *config.DefaultConfig
			userConfig.GitHub = &config.GitHub{BaseURL: tt.baseURL}
			p, err := CreatePlugin(dir, &env.RuntimeEnvContext{UserConfig: &userConfig})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			versions, err := p.Available(&AvailableHookCtx{})
			if err != nil {
				t.Fatal(err)
			}
			if got := versions[0]; got.Version != tt.web || got.Note != tt.api {
				t.Errorf("RUNTIME.githubBaseUrl, githubApiBaseUrl = %q, %q, want %q, %q", got.Version, got.Note, tt.web, tt.api)
			}
		})
	}

	result, err := RunDevelopmentHook(context.Background(), dir, "Available", nil, developmentOptions())
	if err != nil {
		t.Fatal(err)
	}
	if got := result.([]*AvailableHookResultItem)[0]; got.Version != "https://github.com" || got.Note != "https://api.github.com" {
		t.Errorf("vfox plugin run: RUNTIME.githubBaseUrl, githubApiBaseUrl = %q, %q, want the defaults", got.Version, got.Note)
	}
}

// A test must not depend on the token of whoever runs it, nor see it.
func TestDevelopmentGitHubToken(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "token-of-the-host")
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local http = require("http")
function PLUGIN:Available(ctx) return {{version = http.get({url = "https://api.github.com/x"}).body}} end
`)
	for _, tc := range []struct{ name, options, want string }{
		{"not set in the test", "", "none"},
		{"absent", `env = {GITHUB_TOKEN = false},`, "none"},
		{"set in the test", `env = {GITHUB_TOKEN = "token-of-the-test"},`, "Bearer token-of-the-test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := writePluginFile(t, dir, "tests/token_test.lua", fmt.Sprintf(`
local plugin = require("vfox.test").load({ %s
  http = function(request) return {status_code = 200, body = request.headers.Authorization or "none"} end,
})
local got = plugin:Available({})[1].version
assert(got == %q, got)
`, tc.options, tc.want))
			if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDevelopmentErrors(t *testing.T) {
	for _, tc := range []struct{ name, source, script, want string }{
		{"assert location", "", `local p=require("vfox.test").load()` + "\n" + `assert(false, "first failure")`, "case_test.lua:2: first failure"},
		{"exit", "", `require("vfox.test").load(); os.exit(0)`, "os.exit(0)"},
		{"execute", "", `require("vfox.test").load(); os.execute("echo forbidden")`, "os.execute is disabled"},
		{"popen", "", `require("vfox.test").load(); io.popen("echo forbidden")`, "io.popen is disabled"},
		{"process.run", "", `require("vfox.test").load(); require("vfox.process").run({program="echo"})`, "process.run is disabled in plugin tests"},
		{"second instance", "", `local t=require("vfox.test"); t.load(); t.load()`, "once per test file"},
		{"missing load", "", `assert(true)`, "did not load"},
		{"missing optional", "", `require("vfox.test").load():PreUse({})`, "PreUse"},
		{"bad input", "", `require("vfox.test").load():PreInstall({version={}})`, "version"},
		{"bad output", `function PLUGIN:Available(ctx) return "wrong" end`, `require("vfox.test").load():Available({})`, "cannot unmarshal string"},
		{"bad nested output", `function PLUGIN:PreInstall(ctx) return {addition={{headers="wrong"}}} end`, `require("vfox.test").load():PreInstall({})`, "headers"},
		{"bad option", "", `require("vfox.test").load({network=true})`, "unknown test.load option"},
		{"bad env", "", `require("vfox.test").load({env={TOKEN=true}})`, "string or false"},
		{"offline", `local http=require("http"); function PLUGIN:Available(ctx) local r,e=http.get({url="https://example.com"}); assert(r,e) end`, `require("vfox.test").load():Available({})`, "HTTP is disabled offline"},
		{"handler assertion", `local http=require("http"); function PLUGIN:Available(ctx) http.get({url="https://example.com"}); return {} end`, `require("vfox.test").load({http=function() assert(false,"wrong request") end}):Available({})`, "wrong request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePluginFile(t, dir, "main.lua", minimalPlugin+tc.source)
			file := writePluginFile(t, dir, "tests/case_test.lua", tc.script)
			err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDevelopmentHTTPFailures(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local http = require("http")
function PLUGIN:Available(ctx)
  local response, err = http.get({url="https://example.com/releases"})
  if err then error(err) end
  assert(response.status_code == 200, "HTTP "..response.status_code)
  return {{version=response.body}}
end
`)
	file := writePluginFile(t, dir, "tests/http_test.lua", `
local mode = "status"
local p = require("vfox.test").load({http=function()
  if mode == "status" then return {status_code=503,body="unavailable"} end
  if mode == "transport" then return nil, "connection reset" end
  return {status_code=200,body="1.2.3"}
end})
local ok, err = pcall(function() p:Available({}) end)
assert(not ok and tostring(err):find("HTTP 503", 1, true), tostring(err))
mode = "transport"
ok, err = pcall(function() p:Available({}) end)
assert(not ok and tostring(err):find("connection reset", 1, true), tostring(err))
mode = "success"
assert(p:Available({})[1].version == "1.2.3")
`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
}

func TestDevelopmentOfflineRedactsURL(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local http = require("http")
function PLUGIN:Available(ctx)
  local response, err = http.get({url="http://user:s3cret@127.0.0.1:1/releases?token=abc123"})
  assert(response, err)
  return {}
end
`)
	file := writePluginFile(t, dir, "tests/case_test.lua", `require("vfox.test").load():Available({})`)
	err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions())
	if err == nil || !strings.Contains(err.Error(), "HTTP is disabled offline") {
		t.Fatalf("error = %v, want the offline message", err)
	}
	if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "abc123") {
		t.Fatalf("error = %v, want the password and the query token redacted", err)
	}
}

func TestDevelopmentVMIsolationAndStubs(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VFOX_PLUGIN_TEST_SECRET", "host")
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local http = require("http")
local counter = 0
function PLUGIN:Available(ctx)
  counter = counter + 1
  return {{version=tostring(counter)}}
end
function PLUGIN:PostInstall(ctx) assert(os.execute("pretend-install") == 0) end
`)
	first := writePluginFile(t, dir, "tests/first_test.lua", `
local calls = 0
os.execute = function(command) assert(command == "pretend-install"); calls=calls+1; return 0 end
local p=require("vfox.test").load({env={VFOX_PLUGIN_TEST_SECRET="override"}, http=function() return {status_code=200} end})
assert(os.getenv("VFOX_PLUGIN_TEST_SECRET") == "override")
assert(p:Available({})[1].version == "1")
assert(p:Available({})[1].version == "2")
p:PostInstall({})
assert(calls == 1)
GLOBAL_MARKER = true
package.loaded["marker"] = true
`)
	second := writePluginFile(t, dir, "tests/second_test.lua", `
assert(GLOBAL_MARKER == nil and package.loaded["marker"] == nil and PLUGIN == nil and RUNTIME == nil)
assert(os.getenv("VFOX_PLUGIN_TEST_SECRET") == nil)
local p=require("vfox.test").load()
assert(p:Available({})[1].version == "1")
local r,e=require("http").get({url="https://example.com"})
assert(r == nil and e:find("offline"))
local ok,err=pcall(function() p:PostInstall({}) end)
assert(not ok and tostring(err):find("disabled"))
`)
	for _, file := range []string{first, second} {
		if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
			t.Fatal(err)
		}
	}
	if os.Getenv("VFOX_PLUGIN_TEST_SECRET") != "host" {
		t.Fatal("host environment changed")
	}
}

func TestDevelopmentCoroutine(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`local http=require("http")
function PLUGIN:Available(ctx) return {{version=assert(http.get({url="https://example.com"})).body}} end`)
	file := writePluginFile(t, dir, "tests/coroutine_test.lua", `
local p=require("vfox.test").load({http=function() return {status_code=200,body="1.2.3"} end})
local thread=coroutine.create(function() assert(p:Available({})[1].version == "1.2.3") end)
local ok,err=coroutine.resume(thread)
assert(ok,err)
`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
}

func TestDevelopmentLuaTimeouts(t *testing.T) {
	for _, tc := range []struct{ name, source, script string }{
		{"test", "", `require("vfox.test").load(); while true do end`},
		{"load", `while true do end`, `require("vfox.test").load()`},
		{"hook", `function PLUGIN:Available(ctx) while true do end end`, `require("vfox.test").load():Available({})`},
		{"handler", `local http=require("http"); function PLUGIN:Available(ctx) http.get({url="https://example.com"}) end`, `require("vfox.test").load({http=function() while true do end end}):Available({})`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePluginFile(t, dir, "main.lua", minimalPlugin+tc.source)
			file := writePluginFile(t, dir, "tests/timeout_test.lua", tc.script)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := TestDevelopmentFile(ctx, dir, file, developmentOptions())
			if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
				t.Fatalf("timeout error = %v", err)
			}
		})
	}
}

// os.sleep needs no stub in a plugin test, stops at the deadline of both
// commands, and can be replaced as os.execute can.
func TestDevelopmentSleep(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
function PLUGIN:PostInstall(ctx) os.sleep(tonumber(ctx.rootPath)) end`)
	short := writePluginFile(t, dir, "tests/short_test.lua", `require("vfox.test").load():PostInstall({rootPath="0.01"})`)
	long := writePluginFile(t, dir, "tests/long_test.lua", `require("vfox.test").load():PostInstall({rootPath="60"})`)
	stub := writePluginFile(t, dir, "tests/stub_test.lua", `
local waits = {}
os.sleep = function(seconds) waits[#waits+1] = seconds end
require("vfox.test").load():PostInstall({rootPath="60"})
assert(#waits == 1 and waits[1] == 60)`)
	testFile := func(file string) func(context.Context) error {
		return func(ctx context.Context) error {
			return TestDevelopmentFile(ctx, dir, file, developmentOptions())
		}
	}
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		run     func(context.Context) error
		want    string
	}{
		{"short", 30 * time.Second, testFile(short), ""},
		{"stub", 30 * time.Second, testFile(stub), ""},
		{"test deadline", 100 * time.Millisecond, testFile(long), "deadline exceeded"},
		{"run deadline", 100 * time.Millisecond, func(ctx context.Context) error {
			_, err := RunDevelopmentHook(ctx, dir, "PostInstall", []byte(`{"rootPath":"60"}`), developmentOptions())
			return err
		}, "deadline exceeded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			defer cancel()
			start := time.Now()
			err := tc.run(ctx)
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if elapsed := time.Since(start); elapsed > 20*time.Second {
				t.Fatalf("took %s, so os.sleep(60) was not cut short", elapsed)
			}
		})
	}
}

// Plugins find vfox.version in a plugin test too, in the hook and in the test.
func TestDevelopmentVersionModule(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local version = require("vfox.version")
function PLUGIN:Available(ctx)
  local items = {{version="3.9.4"}, {version="3.14.0"}, {version="3.9.12"}}
  table.sort(items, function(a, b) return version.compare(a.version, b.version) > 0 end)
  return items
end`)
	file := writePluginFile(t, dir, "tests/version_test.lua", `
local version = require("vfox.version")
local versions = require("vfox.test").load():Available({})
assert(#versions == 3 and versions[1].version == "3.14.0")
assert(versions[2].version == "3.9.12" and versions[3].version == "3.9.4")
assert(version.has_prefix(versions[1].version, "3.14"))`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
}

// A plugin test gives vfox.managers its variables too, and none of the host's.
func TestDevelopmentManagersModule(t *testing.T) {
	host := t.TempDir()
	t.Setenv("ASDF_DATA_DIR", host)
	fake := t.TempDir()
	for _, path := range []string{filepath.Join(host, "installs", "alpha", "1.0.0"), filepath.Join(fake, "installs", "alpha", "2.0.0")} {
		if err := os.MkdirAll(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
function PLUGIN:Available(ctx)
  local items = {}
  for _, i in ipairs(require("vfox.managers").installs({ asdf = { "alpha" } })) do
    table.insert(items, { version = i.name })
  end
  return items
end`)
	for name, tc := range map[string]struct{ options, want string }{
		"variable of the test": {fmt.Sprintf("{ env = { ASDF_DATA_DIR = %q } }", fake), `#versions == 1 and versions[1].version == "2.0.0"`},
		"no variable":          {"", "#versions == 0"},
	} {
		t.Run(name, func(t *testing.T) {
			file := writePluginFile(t, dir, "tests/managers_test.lua", `
local versions = require("vfox.test").load(`+tc.options+`):Available({})
assert(`+tc.want+`)`)
			if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDevelopmentHTTPDeadline(t *testing.T) {
	for _, method := range []string{"get", "head", "download_file"} {
		for _, stallBody := range []bool{false, true} {
			if method == "head" && stallBody {
				continue
			}
			t.Run(fmt.Sprintf("%s/body=%t", method, stallBody), func(t *testing.T) {
				release := make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if stallBody {
						w.WriteHeader(200)
						w.(http.Flusher).Flush()
					}
					<-release
				}))
				defer server.Close()
				defer close(release)
				dir := t.TempDir()
				writePluginFile(t, dir, "main.lua", minimalPlugin+fmt.Sprintf(`
local http=require("http")
function PLUGIN:Available(ctx)
  local r,e=http.%s({url=%q}, RUNTIME.pluginDirPath.."/download")
  error(e or r or "unexpected success")
end`, method, server.URL))
				ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
				defer cancel()
				options := developmentOptions()
				options.Online = true
				start := time.Now()
				_, err := RunDevelopmentHook(ctx, dir, "Available", nil, options)
				if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
					t.Fatalf("timeout error = %v", err)
				}
				if time.Since(start) > 3*time.Second {
					t.Fatal("HTTP did not respect Lua deadline")
				}
			})
		}
	}
}

// A handler sees every attempt, and the nil, error it returns is a failure to
// try again, as a refused connection is. A pause ends at the deadline.
func TestDevelopmentHTTPRetries(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
function PLUGIN:PreUse(ctx)
    local resp = assert(require("http").get({url="https://example.com", retries=3, retry_wait=tonumber(ctx.cwd)}))
    return {version=resp.body .. resp.attempts}
end`)
	const script = `
local calls = 0
local plugin = require("vfox.test").load({http=function(request)
    calls = calls + 1
    if calls == 1 then return nil, "connection refused" end
    if calls == 2 then return {status_code=503} end
    return {status_code=200, body="ok"}
end})
assert(plugin:PreUse({cwd="%s"}).version == "ok3")`
	run := func(timeout time.Duration, wait string) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		file := writePluginFile(t, dir, "tests/retry_test.lua", fmt.Sprintf(script, wait))
		return TestDevelopmentFile(ctx, dir, file, developmentOptions())
	}
	if err := run(30*time.Second, "0"); err != nil {
		t.Error(err)
	}
	start := time.Now()
	if err := run(200*time.Millisecond, "60"); err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Errorf("error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("took %s, so the pause was not cut short", elapsed)
	}
}

func TestDevelopmentRunOutputAndEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("VFOX_PLUGIN_TEST_SECRET", "host")
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
print("load-output")
function PLUGIN:PostInstall(ctx)
  assert(os.getenv("VFOX_PLUGIN_TEST_SECRET") == "host")
  print("print-output")
  io.write("write-output\\n")
  io.stdout:write("stdout-output\\n")
  io.stderr:write("stderr-output\\n")
  io.output(io.stdout)
  io.output():write("default-output\\n")
  assert(io.type(io.output()) == "file")
  assert(io.flush())
  assert(io.stdout:setvbuf("no"))
  assert(os.execute("echo child-output") == 0)
  local old = io.output()
  io.output(RUNTIME.pluginDirPath.."/file-output")
  io.write("file-content")
  assert(io.flush())
  assert(io.close())
  io.output(old)
end`)
	var output bytes.Buffer
	options := developmentOptions()
	options.Output = &output
	result, err := RunDevelopmentHook(context.Background(), dir, "PostInstall", []byte(`{}`), options)
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		t.Fatalf("void hook = %v", result)
	}
	for _, want := range []string{"load-output", "print-output", "write-output", "stdout-output", "stderr-output", "default-output", "child-output"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("diagnostics missing %q: %s", want, &output)
		}
	}
	content, err := os.ReadFile(filepath.Join(dir, "file-output"))
	if err != nil || string(content) != "file-content" {
		t.Fatalf("normal file IO = %q, %v", content, err)
	}
}

// childProgram returns the options of process.run for a program of the system: one
// that prints child-output, or one that waits for a minute.
func childProgram(waits bool) string {
	switch {
	case runtime.GOOS == "windows" && waits:
		return `program="ping", args={"-n", "60", "127.0.0.1"}`
	case runtime.GOOS == "windows":
		return `program="cmd", args={"/d", "/c", "echo child-output& echo child-error 1>&2"}`
	case waits:
		return `program="sleep", args={"60"}`
	default:
		return `program="sh", args={"-c", "echo child-output; echo child-error >&2"}`
	}
}

func TestDevelopmentProcess(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local process = require("vfox.process")
function PLUGIN:PostInstall(ctx)
  if ctx.rootPath == "wait" then process.run({`+childProgram(true)+`}) end
  if ctx.rootPath == "wait in a group" then process.run({`+childProgram(true)+`, timeout=50}) end
  local r = assert(process.run({`+childProgram(false)+`, stdout="inherit", stderr="inherit"}))
  assert(r.ok and r.stdout == nil and r.stderr == nil)
end`)

	t.Run("test", func(t *testing.T) {
		file := writePluginFile(t, dir, "tests/process_test.lua", `
local process = require("vfox.process")
local calls = {}
process.run = function(options) calls[#calls+1] = options; return {ok=true, code=0} end
assert(process.which("`+map[bool]string{true: "cmd", false: "sh"}[runtime.GOOS == "windows"]+`"))
assert(process.which("vfox-no-such-tool") == nil)
require("vfox.test").load():PostInstall({rootPath="x"})
assert(#calls == 1 and calls[1].stdout == "inherit")`)
		if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("run", func(t *testing.T) {
		var output bytes.Buffer
		options := developmentOptions()
		options.Output = &output
		if _, err := RunDevelopmentHook(context.Background(), dir, "PostInstall", []byte(`{}`), options); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"child-output", "child-error"} {
			if !strings.Contains(output.String(), want) {
				t.Errorf("diagnostics missing %q: %s", want, &output)
			}
		}
	})
	for _, input := range []string{"wait", "wait in a group"} {
		t.Run("deadline: "+input, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			start := time.Now()
			_, err := RunDevelopmentHook(ctx, dir, "PostInstall", []byte(`{"rootPath":"`+input+`"}`), developmentOptions())
			if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
				t.Errorf("error = %v, want deadline exceeded", err)
			}
			if elapsed := time.Since(start); elapsed > 20*time.Second {
				t.Errorf("the hook returned after %s", elapsed)
			}
		})
	}
}

func TestDevelopmentHTTPPassesHostHeader(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`
local http = require("http")
function PLUGIN:Available(ctx)
  local override, err = http.get({url="https://origin.example/releases", headers={Host="example.test", ["X-One"]="1"}})
  assert(err == nil, tostring(err))
  assert(override.status_code == 200)
  local fallback, err = http.get({url="https://origin.example/default"})
  assert(err == nil, tostring(err))
  assert(fallback.status_code == 200)
  local bad, err = http.get({url="https://origin.example/bad", headers={Host="a.test\r\nX-Evil: 1"}})
  assert(bad == nil and err ~= nil and string.find(err, "invalid Host header", 1, true) ~= nil, tostring(err))
  return {{version="1.0.0"}}
end`)
	script := `
local test = require("vfox.test")
local seen = {}
local p = test.load({http=function(req)
  seen[req.url] = req.headers
  return {status_code=200, body="ok"}
end})
local versions = p:Available({})
assert(versions[1].version == "1.0.0")
assert(seen["https://origin.example/releases"]["Host"] == "example.test")
assert(seen["https://origin.example/releases"]["X-One"] == "1")
assert(seen["https://origin.example/default"]["Host"] == "origin.example")
assert(seen["https://origin.example/bad"] == nil)
`
	file := writePluginFile(t, dir, "tests/host_test.lua", script)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Fatal(err)
	}
}
