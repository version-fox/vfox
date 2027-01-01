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

package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
)

// Run the real command in a fresh process, as a shell hook would. This also
// isolates CLI state, environment variables and SDK initialization between runs.
func TestEnvCommandProcess(t *testing.T) {
	if os.Getenv("VFOX_TEST_ENV_COMMAND") != "1" {
		return
	}
	app := &cli.Command{Name: "vfox", Commands: []*cli.Command{Env}}
	shellName := os.Getenv("VFOX_TEST_TARGET_SHELL")
	if shellName == "" {
		shellName = "zsh"
	}
	if err := app.Run(context.Background(), []string{"vfox", "env", "-s", shellName}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type envCommandFixture struct {
	home, work, state, system string
	names                     []string
}

func newEnvCommandFixture(t *testing.T) *envCommandFixture {
	t.Helper()
	// SDK directory links use Windows-specific shims; this fixture tests the
	// Unix PATH exported for a zsh hook, without requiring zsh to be installed.
	if runtime.GOOS == "windows" {
		t.Skip("Unix shell hook integration test")
	}
	root := t.TempDir()
	f := &envCommandFixture{
		home: filepath.Join(root, ".vfox"), work: filepath.Join(root, "project"),
		state:  filepath.Join(root, ".vfox", "tmp", "test-session", "env-state.json"),
		system: filepath.Join(root, "system-bin"), names: []string{"alpha", "beta", "delta", "gamma"},
	}
	for _, dir := range []string{f.home, f.work, f.system} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	config := "[tools]\n"
	for _, name := range f.names {
		pluginDir := filepath.Join(f.home, "plugin", name)
		if err := os.MkdirAll(pluginDir, 0755); err != nil {
			t.Fatal(err)
		}
		extra := ""
		if name == "alpha" {
			extra = `, {key="ALPHA_VERSION", value=ctx.main.version}`
		}
		script := fmt.Sprintf(`PLUGIN = {name=%q, version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {} end
function PLUGIN:EnvKeys(ctx)
 local log = assert(io.open(ctx.path .. "/calls", "a"))
 log:write("called\n")
 log:close()
 return {{key="PATH", value=ctx.path .. "/bin"}%s}
end
`, name, extra)
		if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(f.home, "cache", name, "v-1.0.0", name+"-1.0.0", "bin"), 0755); err != nil {
			t.Fatal(err)
		}
		config += fmt.Sprintf("%s = \"1.0.0\"\n", name)
	}
	if err := os.WriteFile(filepath.Join(f.home, "vfox.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("VFOX_HOME", f.home)
	t.Setenv("__VFOX_CURTMPPATH", filepath.Dir(f.state))
	t.Setenv("VFOX_TEST_ENV_COMMAND", "1")
	t.Setenv(env.PathVarName, f.system)
	return f
}

func (f *envCommandFixture) runOutput(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestEnvCommandProcess$")
	cmd.Dir = f.work
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("env command: %v\n%s", err, output)
	}
	return string(output)
}

func (f *envCommandFixture) run(t *testing.T) string {
	t.Helper()
	output := []byte(f.runOutput(t))
	match := regexp.MustCompile(`export PATH="([^"]*)"`).FindSubmatch(output)
	if match == nil {
		t.Fatalf("missing PATH export: %s", output)
	}
	return string(match[1])
}

func (f *envCommandFixture) calls(t *testing.T) []string {
	t.Helper()
	var result []string
	for _, name := range f.names {
		data, err := os.ReadFile(filepath.Join(f.home, "cache", name, "v-1.0.0", name+"-1.0.0", "calls"))
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, string(data))
	}
	return result
}

func TestEnvPathStableAcrossRebuilds(t *testing.T) {
	f := newEnvCommandFixture(t)
	var paths []string
	for _, name := range f.names {
		paths = append(paths, filepath.Join(f.home, "sdks", name, "bin"))
	}
	paths = append(paths, f.system)
	want := strings.Join(paths, string(os.PathListSeparator))
	// Delete only cache state, keeping identical input PATH and SDK configuration.
	// Check the explicit expected order, not merely equality with the first run.
	for i := 0; i < 12; i++ {
		if err := os.Remove(f.state); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if got := f.run(t); got != want {
			t.Fatalf("rebuild %d PATH = %q, want %q", i, got, want)
		}
	}
}

func TestEnvCacheHitsAfterApplyingPath(t *testing.T) {
	f := newEnvCommandFixture(t)
	first := f.run(t)
	t.Setenv(env.PathVarName, first) // Model eval of the shell's PATH export.
	// Cache stores the input PATH, so one further rebuild records convergence.
	if got := f.run(t); got != first {
		t.Fatalf("PATH did not converge: %q -> %q", first, got)
	}
	calls := f.calls(t)
	for _, log := range calls {
		if log != "called\ncalled\n" {
			t.Fatalf("expected two initial SDK evaluations, got %q", log)
		}
	}
	// A fixed old mtime detects rewrites even on filesystems with coarse timestamps.
	stamp := time.Unix(1234567890, 0)
	if err := os.Chtimes(f.state, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(f.state)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if got := f.run(t); got != first {
			t.Fatalf("cache hit changed PATH: %q", got)
		}
		after, err := os.Stat(f.state)
		if err != nil {
			t.Fatal(err)
		}
		if !after.ModTime().Equal(before.ModTime()) {
			t.Fatal("cache hit rewrote env-state.json")
		}
	}
	if got := f.calls(t); !reflect.DeepEqual(got, calls) {
		t.Fatalf("cache hits evaluated SDK hooks again: %q", got)
	}
}

func TestEnvCacheRespectsTargetShell(t *testing.T) {
	f := newEnvCommandFixture(t)
	for i, target := range []struct{ name, prefix string }{
		{"pwsh", "$env:ALPHA_VERSION="}, {"fish", "set -x -g 'ALPHA_VERSION' "}, {"bash", "export ALPHA_VERSION="}, {"pwsh", "$env:ALPHA_VERSION="},
	} {
		t.Setenv("VFOX_TEST_TARGET_SHELL", target.name)
		output := f.runOutput(t)
		// Exports are not ordered, so look for the line anywhere in the output.
		if !strings.Contains(output, target.prefix) {
			t.Fatalf("shell %s: unexpected output %q", target.name, output)
		}
		calls := f.calls(t)
		for _, log := range calls {
			if log != strings.Repeat("called\n", i+1) {
				t.Fatalf("shell switch did not recalculate hooks: %q", log)
			}
		}
		// Shell names are case-insensitive, including when looking up cached output.
		t.Setenv("VFOX_TEST_TARGET_SHELL", strings.ToUpper(target.name))
		if got := f.runOutput(t); got != output {
			t.Fatalf("cached output = %q, want %q", got, output)
		}
		if got := f.calls(t); !reflect.DeepEqual(got, calls) {
			t.Fatal("same shell evaluated hooks again")
		}
	}
}

func TestEnvCacheWithoutShellIsInvalidated(t *testing.T) {
	f := newEnvCommandFixture(t)
	f.run(t)
	data, err := os.ReadFile(f.state)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	delete(state, "cached_shell")
	state["cached_output"] = "old shell script"
	data, err = json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.state, data, 0600); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	for _, log := range f.calls(t) {
		if log != "called\ncalled\n" {
			t.Fatalf("old cache did not recalculate hooks: %q", log)
		}
	}
}

// A legacy version file (.nvmrc and the like) is not a tracked config file, so
// the cached output must not survive a cd into or out of a directory with one,
// an edit of it in place, or a cd to another directory with the same one.
func TestEnvCacheFollowsLegacyVersionFiles(t *testing.T) {
	f := newEnvCommandFixture(t)
	pluginDir := filepath.Join(f.home, "plugin", "legacy")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	script := `PLUGIN = {name="legacy", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".legacy-version"}}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {} end
function PLUGIN:EnvKeys(ctx) return {{key="LEGACY_VERSION", value=ctx.main.version}, {key="LEGACY_PATH", value=ctx.path}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  return {version=content:gsub("%s+", "")}
end
`
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		if err := os.MkdirAll(filepath.Join(f.home, "cache", "legacy", "v-"+v, "legacy-"+v), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.home, ".legacy_filenames"), []byte("legacy true\n"), 0644); err != nil {
		t.Fatal(err)
	}
	global, err := os.ReadFile(filepath.Join(f.home, "vfox.toml"))
	if err != nil {
		t.Fatal(err)
	}
	global = append(global, []byte("legacy = \"1.0.0\"\n")...)
	if err := os.WriteFile(filepath.Join(f.home, "vfox.toml"), global, 0600); err != nil {
		t.Fatal(err)
	}

	plain := f.work
	withLegacy := filepath.Join(filepath.Dir(f.work), "with-legacy")
	if err := os.MkdirAll(withLegacy, 0755); err != nil {
		t.Fatal(err)
	}
	legacyFile := filepath.Join(withLegacy, ".legacy-version")
	if err := os.WriteFile(legacyFile, []byte("2.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}

	version := func(dir string) string {
		t.Helper()
		f.work = dir
		output := f.runOutput(t)
		match := regexp.MustCompile(`LEGACY_VERSION="?([0-9.]+)`).FindStringSubmatch(output)
		if match == nil {
			t.Fatalf("missing LEGACY_VERSION export in %s: %s", dir, output)
		}
		return match[1]
	}

	for i, step := range []struct {
		dir, want string
	}{
		{plain, "1.0.0"},      // global version
		{plain, "1.0.0"},      // cache hit
		{withLegacy, "2.0.0"}, // cd into a directory with a legacy file
		{withLegacy, "2.0.0"}, // cache hit
		{plain, "1.0.0"},      // cd out of it
		{withLegacy, "2.0.0"}, // and back in
	} {
		if got := version(step.dir); got != step.want {
			t.Fatalf("step %d in %s: LEGACY_VERSION = %s, want %s", i, step.dir, got, step.want)
		}
	}

	// Edit the legacy file in place; the directory and config files stay the same.
	if err := os.WriteFile(legacyFile, []byte("3.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := version(withLegacy); got != "3.0.0" {
		t.Fatalf("after editing the legacy file: LEGACY_VERSION = %s, want 3.0.0", got)
	}

	// A second directory whose legacy file resolves to the same tools still
	// exports them through its own .vfox/sdks.
	withLegacyToo := filepath.Join(filepath.Dir(f.work), "with-legacy-too")
	if err := os.MkdirAll(withLegacyToo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(withLegacyToo, ".legacy-version"), []byte("3.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	pathRe := regexp.MustCompile(`LEGACY_PATH=\$?['"]?([^'"\s;]+)`)
	for _, dir := range []string{withLegacy, withLegacyToo, withLegacy, withLegacyToo} {
		want := filepath.Join(dir, ".vfox", "sdks", "legacy")
		for i := 0; i < 3; i++ {
			f.work = dir
			output := f.runOutput(t)
			match := pathRe.FindStringSubmatch(output)
			if match == nil {
				t.Fatalf("missing LEGACY_PATH export in %s: %s", dir, output)
			}
			if match[1] != want {
				t.Fatalf("LEGACY_PATH in %s = %s, want %s", dir, match[1], want)
			}
		}
	}
}

func TestProjectToolsKey(t *testing.T) {
	if key := projectToolsKey(env.NewVfoxTomlChain(), "/a/.vfox/sdks"); key != "" {
		t.Errorf("chain without a project scope: key = %q, want empty", key)
	}

	empty := env.NewVfoxTomlChain()
	empty.Add(pathmeta.NewVfoxToml(), env.Project)
	if key := projectToolsKey(empty, "/a/.vfox/sdks"); key != "" {
		t.Errorf("project scope without tools: key = %q, want empty", key)
	}

	keyFor := func(version string, dir ...string) string {
		chain := env.NewVfoxTomlChain()
		project := pathmeta.NewVfoxToml()
		project.Tools.Set("nodejs", version)
		chain.Add(project, env.Project)
		global := pathmeta.NewVfoxToml()
		global.Tools.Set("python", "3.12")
		chain.Add(global, env.Global)
		sdkDir := "/a/.vfox/sdks"
		if len(dir) > 0 {
			sdkDir = dir[0]
		}
		return projectToolsKey(chain, sdkDir)
	}
	k20 := keyFor("20")
	if k20 == "" || !strings.Contains(k20, "nodejs") || strings.Contains(k20, "python") {
		t.Errorf("key should describe only the project tools, got %q", k20)
	}
	if k20 != keyFor("20") {
		t.Error("the same project tools must give the same key")
	}
	if k20 == keyFor("22") {
		t.Error("a different project version must give a different key")
	}
	if k20 == keyFor("20", "/b/.vfox/sdks") {
		t.Error("the same project tools in another directory must give a different key")
	}
}

// A link is named after PLUGIN.name, which may have capital letters, while the
// stamp knows the tool by its name in lower case.
func TestLinksStampFindsLinkNamedInAnyCase(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "project")
	ctx := &env.RuntimeEnvContext{
		PathMeta:          pathmeta.NewPathMeta(filepath.Join(root, "home"), filepath.Join(root, "shared"), work, 12345),
		CurrentWorkingDir: work,
	}
	chain := env.NewVfoxTomlChain()
	project := pathmeta.NewVfoxToml()
	project.Tools.Set("ninja", "1.0.0")
	chain.Add(project, env.Project)
	const none = "ninja - - -\n"
	if got := linksStamp(ctx, chain); got != none {
		t.Fatalf("without link directories: linksStamp() = %q, want %q", got, none)
	}
	for _, c := range []struct {
		scope env.UseScope
		want  string
	}{
		{env.Project, "ninja + - -\n"},
		{env.Session, "ninja - + -\n"},
		{env.Global, "ninja - - +\n"},
	} {
		dir := ctx.GetLinkDirPathByScope(c.scope)
		if err := os.MkdirAll(filepath.Join(dir, "Ninja"), 0755); err != nil {
			t.Fatal(err)
		}
		if got := linksStamp(ctx, chain); got != c.want {
			t.Errorf("with %s/Ninja: linksStamp() = %q, want %q", dir, got, c.want)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if got := linksStamp(ctx, chain); got != none {
			t.Errorf("after removing %s: linksStamp() = %q, want %q", dir, got, none)
		}
	}
}

// converge runs env until the PATH it exports is the one it was given, as at
// the prompts of a shell that evals the output, and returns the last output.
func (f *envCommandFixture) converge(t *testing.T) string {
	t.Helper()
	var output string
	for i := 0; i < 3; i++ {
		output = f.runOutput(t)
		if match := regexp.MustCompile(`export PATH="([^"]*)"`).FindStringSubmatch(output); match != nil {
			t.Setenv(env.PathVarName, match[1])
		}
	}
	return output
}

func (f *envCommandFixture) writeProjectConfig(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func alphaVersion(t *testing.T, output string) string {
	t.Helper()
	match := regexp.MustCompile(`ALPHA_VERSION="?([0-9.]+)`).FindStringSubmatch(output)
	if match == nil {
		t.Fatalf("missing ALPHA_VERSION export: %s", output)
	}
	return match[1]
}

// touchAhead moves the modification time of dir a minute ahead, so that the
// change is seen also on file systems with coarse clocks.
func touchAhead(t *testing.T, dir string) {
	t.Helper()
	ahead := time.Now().Add(time.Minute)
	if err := os.Chtimes(dir, ahead, ahead); err != nil {
		t.Fatal(err)
	}
}

// Installing or removing a version changes no tracked file and not the PATH,
// so the cached output must also be keyed by what is installed.
func TestEnvCacheFollowsInstalls(t *testing.T) {
	f := newEnvCommandFixture(t)
	f.writeProjectConfig(t, "[tools]\nalpha = \"2.0.0\"\n")
	if got := alphaVersion(t, f.converge(t)); got != "1.0.0" {
		t.Fatalf("before installing 2.0.0: ALPHA_VERSION = %s, want 1.0.0", got)
	}
	installs := filepath.Join(f.home, "cache", "alpha")
	v2 := filepath.Join(installs, "v-2.0.0")
	if err := os.MkdirAll(filepath.Join(v2, "alpha-2.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	touchAhead(t, installs)
	if got := alphaVersion(t, f.converge(t)); got != "2.0.0" {
		t.Fatalf("after installing 2.0.0: ALPHA_VERSION = %s, want 2.0.0", got)
	}
	if err := os.RemoveAll(v2); err != nil {
		t.Fatal(err)
	}
	ahead := time.Now().Add(2 * time.Minute)
	if err := os.Chtimes(installs, ahead, ahead); err != nil {
		t.Fatal(err)
	}
	if got := alphaVersion(t, f.runOutput(t)); got != "1.0.0" {
		t.Fatalf("after removing 2.0.0: ALPHA_VERSION = %s, want 1.0.0", got)
	}
}

// sdk.NewSdk falls back to <installs>/cache/<name> for installs made by
// v1.0.2; an install there must be seen at the next prompt as well.
func TestEnvCacheFollowsInstallsInTheFallbackLayout(t *testing.T) {
	f := newEnvCommandFixture(t)
	cache := filepath.Join(f.home, "cache")
	installs := filepath.Join(cache, "cache", "alpha")
	if err := os.MkdirAll(filepath.Dir(installs), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(cache, "alpha"), installs); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"2.0.0\"\n")
	if got := alphaVersion(t, f.converge(t)); got != "1.0.0" {
		t.Fatalf("before installing 2.0.0 into the fallback layout: ALPHA_VERSION = %s, want 1.0.0", got)
	}
	if err := os.MkdirAll(filepath.Join(installs, "v-2.0.0", "alpha-2.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	touchAhead(t, installs)
	if got := alphaVersion(t, f.converge(t)); got != "2.0.0" {
		t.Fatalf("after installing 2.0.0 into the fallback layout: ALPHA_VERSION = %s, want 2.0.0", got)
	}
}

// Adding the plugin of a configured tool must be seen at the next prompt too.
func TestEnvCacheFollowsAddedPlugins(t *testing.T) {
	f := newEnvCommandFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "epsilon", "v-1.0.0", "epsilon-1.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nepsilon = \"1.0.0\"\n")
	want := filepath.Join(f.work, ".vfox", "sdks", "epsilon", "bin")
	if path := f.run(t); strings.Contains(path, want) {
		t.Fatalf("epsilon is on the PATH before its plugin is added: %s", path)
	}
	f.converge(t)
	pluginDir := filepath.Join(f.home, "plugin", "epsilon")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	script := `PLUGIN = {name="epsilon", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	if path := f.run(t); !strings.Contains(path, want) {
		t.Fatalf("after adding the plugin the PATH still lacks %s: %s", want, path)
	}
}

// A cache hit does not make the links again, so their removal must count as
// a change: rm -rf .vfox in the project, or of the global sdks directory.
func TestEnvCacheRepairsRemovedLinks(t *testing.T) {
	f := newEnvCommandFixture(t)
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	for _, c := range []struct{ remove, link string }{
		{filepath.Join(f.work, ".vfox"), filepath.Join(f.work, ".vfox", "sdks", "alpha")},
		{filepath.Join(f.home, "sdks"), filepath.Join(f.home, "sdks", "beta")},
	} {
		if _, err := os.Lstat(c.link); err != nil {
			t.Fatalf("the link %s was not made: %v", c.link, err)
		}
		if err := os.RemoveAll(c.remove); err != nil {
			t.Fatal(err)
		}
		f.runOutput(t)
		if _, err := os.Lstat(c.link); err != nil {
			t.Fatalf("the link %s was not made again: %v", c.link, err)
		}
	}
}

// The links of the additions a runtime package holds besides its main runtime
// are made by the slow path as well, so removing one of them must count as a
// change too (#944).
func TestEnvCacheRepairsRemovedAdditionLinks(t *testing.T) {
	f := newEnvCommandFixture(t)
	for _, name := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(f.home, "cache", name, "v-1.0.0", name+"-extra-1.0.0", "bin"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	// With the links in place the output stays cached.
	calls := f.calls(t)
	f.runOutput(t)
	if got := f.calls(t); !reflect.DeepEqual(got, calls) {
		t.Fatalf("env with the addition links in place rebuilt the output: EnvKeys calls %q, then %q", calls, got)
	}
	for _, link := range []string{
		filepath.Join(f.work, ".vfox", "sdks", "alpha-extra"),
		filepath.Join(f.home, "sdks", "beta-extra"),
	} {
		if _, err := os.Lstat(link); err != nil {
			t.Fatalf("the link %s was not made: %v", link, err)
		}
		if err := env.RemoveDirSymlink(link); err != nil {
			t.Fatal(err)
		}
		f.runOutput(t)
		if _, err := os.Lstat(link); err != nil {
			t.Fatalf("the link %s was not made again: %v", link, err)
		}
	}
}

// A plain directory at an addition link path must invalidate the cache the
// same way a removed link does: Lstat alone would still see it (#958).
func TestEnvCacheRepairsAdditionLinkReplacedByDirectory(t *testing.T) {
	f := newEnvCommandFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	if err := env.RemoveDirSymlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(link, 0755); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not restored after a plain directory replaced it", link)
	}
}

// A non-empty directory at an addition link path makes os.Remove fail on Unix.
// CreateDirSymlink itself must not RemoveAll (main SDK links share that helper);
// the env slow path clears the filled addition path and remakes the link (#958).
func TestEnvCacheRepairsAdditionLinkReplacedByFilledDirectory(t *testing.T) {
	f := newEnvCommandFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	if err := env.RemoveDirSymlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(link, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(link, "occupant"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not restored after a filled directory replaced it", link)
	}
}

// An addition link that now points somewhere else must invalidate the cache
// too, so the slow path can point it back (#958).
func TestEnvCacheRepairsRetargetedAdditionLink(t *testing.T) {
	f := newEnvCommandFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	want, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatalf("the link %s was not made: %v", link, err)
	}
	other := filepath.Join(f.work, "other-extra")
	if err := os.MkdirAll(filepath.Join(other, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := env.RemoveDirSymlink(link); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(other, link); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	got, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatalf("the link %s was not restored: %v", link, err)
	}
	wantAbs, err1 := filepath.Abs(want)
	gotAbs, err2 := filepath.Abs(got)
	if err1 != nil || err2 != nil || wantAbs != gotAbs {
		t.Fatalf("the link %s points at %s, want %s", link, got, want)
	}
}

// Relative link text that Abs from the env process cwd (the project dir) equals
// the real target must still be repaired: createDirSymlinks used to skip when
// cwd-based Abs matched, while the kernel resolves from the link directory (#958).
func TestEnvCacheRepairsRelativeAdditionLinkTarget(t *testing.T) {
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	// runOutput sets cmd.Dir to f.work, so a path relative to the project Abs's
	// to the real target there, but from .vfox/sdks it does not.
	rel, err := filepath.Rel(f.work, target)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.IsAbs(rel) {
		t.Fatalf("need a relative retarget, got %q", rel)
	}
	if err := env.RemoveDirSymlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, link); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	got, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatalf("the link %s was not restored: %v", link, err)
	}
	gotAbs, err := env.AbsDirLinkTarget(link, got)
	if err != nil {
		t.Fatal(err)
	}
	wantResolved, err := env.AbsDirLinkTarget(link, target)
	if err != nil {
		t.Fatal(err)
	}
	if gotAbs != wantResolved {
		t.Fatalf("the link %s points at %s (%s), want %s", link, got, gotAbs, wantResolved)
	}
}

// A dangling addition link (text intact, target gone) must invalidate the
// cache, so the next prompt rebuilds instead of reusing the old export (#958).
func TestEnvCacheInvalidatesDanglingAdditionLink(t *testing.T) {
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	calls := f.calls(t)
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if got := f.calls(t); reflect.DeepEqual(got, calls) {
		t.Fatalf("env with a dangling addition link kept the cached output")
	}
}

// An addition link that points at a plain file must be remade to the addition
// directory. Presence alone is not enough; the resolved target must be a dir (#958).
func TestEnvCacheRepairsAdditionLinkPointingAtFile(t *testing.T) {
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	// The link text is relative: resolved with filepath.Abs from the env
	// process cwd (f.work) it equals the real target, so the old Abs-based
	// checks skipped the repair. Resolved from the link directory, as the
	// kernel does, it names a plain file created below the link directory.
	rel, err := filepath.Rel(f.work, target)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.IsAbs(rel) {
		t.Fatalf("need a relative retarget, got %q", rel)
	}
	file := filepath.Join(filepath.Dir(link), rel)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := env.RemoveDirSymlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, link); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	gotText, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatalf("the link %s was not restored: %v", link, err)
	}
	got, err := env.AbsDirLinkTarget(link, gotText)
	if err != nil {
		t.Fatal(err)
	}
	want, err := env.AbsDirLinkTarget(link, target)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("the link %s points at %s, want %s", link, got, want)
	}
}

// A broken addition link whose repair cannot be made (the link directory is
// read-only) must not be cached with a "-" stamp: once writable again, the
// next prompt has to retry and remake the link (#958).
func TestEnvCacheRetriesAdditionLinkRepairOnceWritable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
	}
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	file := filepath.Join(f.work, "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := env.RemoveDirSymlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Dir(link)
	t.Cleanup(func() { _ = os.Chmod(linkDir, 0755) }) // let TempDir cleanup remove it
	if err := os.Chmod(linkDir, 0555); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if err := os.Chmod(linkDir, 0755); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	gotText, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatalf("the link %s was not restored once writable: %v", link, err)
	}
	got, err := env.AbsDirLinkTarget(link, gotText)
	if err != nil {
		t.Fatal(err)
	}
	want, err := env.AbsDirLinkTarget(link, target)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("the link %s points at %s, want %s", link, got, want)
	}
}

// An addition name read from disk that is not a valid name (here "..", from
// the directory "..-1.0.0") must never reach RemoveAll: Join(linkDir, "..")
// is the project .vfox directory, and clearing it would delete its contents.
func TestEnvCacheInvalidAdditionNameDoesNotClearParent(t *testing.T) {
	f := newEnvCommandFixture(t)
	evil := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "..-1.0.0")
	if err := os.MkdirAll(filepath.Join(evil, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	linkDir := filepath.Join(f.work, ".vfox", "sdks")
	if err := os.MkdirAll(linkDir, 0755); err != nil {
		t.Fatal(err)
	}
	occupant := filepath.Join(f.work, ".vfox", "occupant")
	if err := os.WriteFile(occupant, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if _, err := os.Stat(occupant); err != nil {
		t.Fatalf("the invalid addition name cleared %s (Join(linkDir, \"..\")): %v", filepath.Dir(linkDir), err)
	}
	if _, err := os.Stat(linkDir); err != nil {
		t.Fatalf("the link directory was removed by the invalid addition name: %v", err)
	}
	// Early validation (before the first CreateSymlinksForScope call, whose
	// Windows helper would RemoveAll the \"..\" path) must skip link
	// creation for this SDK entirely: nothing may be made in the link
	// directory, not even the main link, on the first call.
	entries, err := os.ReadDir(linkDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("invalid addition name still reached link creation: link dir holds %v, want empty", names)
	}
}

// When the recorded addition target path is replaced by a file in place, the
// stamp must treat the link as broken even though the link text is unchanged.
func TestEnvCacheInvalidatesAdditionLinkTargetReplacedByFile(t *testing.T) {
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	calls := f.calls(t)
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("not-a-dir"), 0644); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if got := f.calls(t); reflect.DeepEqual(got, calls) {
		t.Fatalf("env with an addition target replaced by a file kept the cached output")
	}
}

// Nor does it check where the links point: a link repointed outside `vfox
// use` (ln -sfn, a recreated junction) must count as a change too, so that the
// next prompt puts it back on the configured version (#948).
func TestEnvCacheRepairsRepointedLinks(t *testing.T) {
	f := newEnvCommandFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "alpha", "v-2.0.0", "alpha-2.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha")
	want, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("the link %s was not made: %v", link, err)
	}
	other := strings.ReplaceAll(want, "1.0.0", "2.0.0")
	if other == want {
		t.Fatalf("cannot derive the 2.0.0 target from %s", want)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("the 2.0.0 target %s does not exist: %v", other, err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if got, err := os.Readlink(link); err != nil || got != want {
		t.Fatalf("after repointing the link to %s: it points to %q (%v), want %s", other, got, err, want)
	}
}

// A slow path that could not make a link must not be cached: once the cause
// is gone, the next prompt has to try again (#949).
func TestEnvCacheRetriesALinkThatCouldNotBeMade(t *testing.T) {
	f := newEnvCommandFixture(t)
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	vfoxDir := filepath.Join(f.work, ".vfox")
	link := filepath.Join(vfoxDir, "sdks", "alpha")
	if err := os.RemoveAll(vfoxDir); err != nil {
		t.Fatal(err)
	}
	// A file where the project link directory should be makes creating the
	// link fail.
	if err := os.WriteFile(vfoxDir, nil, 0644); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if err := os.Remove(vfoxDir); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("the link %s was not made once it could be: %v", link, err)
	}
}

// The same for a plugin added under an alias: its link is named after the
// alias, which is the name linksStamp looks for (#873).
func TestEnvCacheRepairsTheRemovedLinkOfAnAlias(t *testing.T) {
	f := newEnvCommandFixture(t)
	script, err := os.ReadFile(filepath.Join(f.home, "plugin", "alpha", "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.home, "plugin", "alpha-dev"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.home, "plugin", "alpha-dev", "main.lua"), script, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "alpha-dev", "v-2.0.0", "alpha-2.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha-dev = \"2.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-dev")
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("the link %s was not made: %v", link, err)
	}
	if err := os.RemoveAll(filepath.Join(f.work, ".vfox")); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("the link %s was not made again: %v", link, err)
	}
}

// In the home directory the project link directory would be the global one;
// a project config there must leave the global links alone.
func TestEnvProjectInHomeKeepsGlobalLinks(t *testing.T) {
	testEnvProjectInHomeKeepsGlobalLinks(t, false)
}

// The same with the working directory a symlink to the home directory.
func TestEnvProjectInHomeThroughSymlinkKeepsGlobalLinks(t *testing.T) {
	testEnvProjectInHomeKeepsGlobalLinks(t, true)
}

func testEnvProjectInHomeKeepsGlobalLinks(t *testing.T, throughSymlink bool) {
	f := newEnvCommandFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "alpha", "v-2.0.0", "alpha-2.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	link := filepath.Join(f.home, "sdks", "alpha")
	before, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	f.work = filepath.Dir(f.home) // HOME of the fixture
	if throughSymlink {
		link := filepath.Join(t.TempDir(), "home-link")
		if err := os.Symlink(f.work, link); err != nil {
			t.Skipf("symlinks are not available: %v", err)
		}
		f.work = link
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"2.0.0\"\n")
	if got := alphaVersion(t, f.runOutput(t)); got != "2.0.0" {
		t.Fatalf("in the home directory: ALPHA_VERSION = %s, want 2.0.0", got)
	}
	after, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("the global link of alpha was repointed from %s to %s", before, after)
	}
}

// setLuaTime gives a plugin file a modification time that differs from the
// one it had, whatever the resolution of the file system clock.
func setLuaTime(t *testing.T, path string, ahead time.Duration) {
	t.Helper()
	when := time.Now().Add(ahead)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func TestInstallsStampFollowsPluginCode(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	pluginDir := filepath.Join(shared, "plugin", "demo")
	hooks := filepath.Join(pluginDir, "hooks")
	if err := os.MkdirAll(hooks, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(pluginDir, "metadata.lua"), "PLUGIN = {}\n")
	envKeys := filepath.Join(hooks, "env_keys.lua")
	write(envKeys, "-- one\n")
	write(filepath.Join(root, "vfox.toml"), "[tools]\ndemo = \"1.0.0\"\n")

	ctx := &env.RuntimeEnvContext{
		PathMeta:          pathmeta.NewPathMeta(filepath.Join(root, "user"), shared, root, 12345),
		CurrentWorkingDir: root,
	}
	chain, err := ctx.LoadVfoxTomlChainByScopes(env.Project)
	if err != nil {
		t.Fatal(err)
	}
	stamp := func() string { return installsStamp(ctx, chain) }

	before := stamp()
	// Same size, another time: only the time can tell.
	setLuaTime(t, envKeys, time.Minute)
	afterHook := stamp()
	if afterHook == before {
		t.Fatal("stamp did not change when a hook file's time changed")
	}
	// Same time as before, another size: only the size can tell.
	fixed := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := os.Chtimes(envKeys, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	sameTime := stamp()
	write(envKeys, "-- longer\n")
	if err := os.Chtimes(envKeys, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	afterHook = sameTime
	if got := stamp(); got == afterHook {
		t.Fatal("stamp did not change when a hook file's size changed")
	}

	unchanged := stamp()
	write(filepath.Join(pluginDir, "cache.json"), "{}")
	write(filepath.Join(hooks, "notes.txt"), "x")
	if got := stamp(); got != unchanged {
		t.Fatalf("stamp changed when an unrelated file was written: %q -> %q", unchanged, got)
	}

	// A legacy plugin is defined by main.lua alone.
	write(filepath.Join(pluginDir, "main.lua"), "PLUGIN = {}\n")
	legacy := stamp()
	setLuaTime(t, filepath.Join(pluginDir, "main.lua"), 2*time.Minute)
	if got := stamp(); got == legacy {
		t.Fatal("stamp did not change when main.lua's time changed")
	}
}

// Updating a plugin in place changes no tracked file, the PATH, or the
// install directory, so the cached output must follow its code as well.
func TestEnvCacheFollowsPluginUpdatedInPlace(t *testing.T) {
	f := newEnvCommandFixture(t)
	if got := alphaVersion(t, f.converge(t)); got != "1.0.0" {
		t.Fatalf("before the update: ALPHA_VERSION = %s, want 1.0.0", got)
	}
	mainLua := filepath.Join(f.home, "plugin", "alpha", "main.lua")
	data, err := os.ReadFile(mainLua)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(data), `key="ALPHA_VERSION", value=ctx.main.version`, `key="ALPHA_VERSION", value="9.9.9"`, 1)
	if updated == string(data) {
		t.Fatal("fixture plugin does not set ALPHA_VERSION as expected")
	}
	if err := os.WriteFile(mainLua, []byte(updated), 0600); err != nil {
		t.Fatal(err)
	}
	setLuaTime(t, mainLua, time.Minute)
	if got := alphaVersion(t, f.converge(t)); got != "9.9.9" {
		t.Fatalf("after updating the plugin: ALPHA_VERSION = %s, want 9.9.9", got)
	}
}

// require reaches modules beyond the hook files: lib and nested directories
// of hooks for a plugin with metadata.lua, and the whole directory for one
// with main.lua. A change to any of them must change the stamp.
func TestPluginCodeStampFollowsRequiredModules(t *testing.T) {
	cases := []struct {
		name   string
		files  []string
		module string
	}{
		{"lib", []string{"metadata.lua", "hooks/env_keys.lua"}, "lib/version.lua"},
		{"nested hooks", []string{"metadata.lua", "hooks/env_keys.lua"}, "hooks/sub/mod.lua"},
		{"nested lib", []string{"metadata.lua", "hooks/env_keys.lua"}, "lib/util/version.lua"},
		{"plugin root", []string{"main.lua"}, "version.lua"},
		{"nested plugin root", []string{"main.lua"}, "util/version.lua"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(rel, content string) {
				t.Helper()
				path := filepath.Join(dir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range c.files {
				write(name, "-- code\n")
			}
			write(c.module, "return { value = \"1.0.0\" }\n")
			module := filepath.Join(dir, filepath.FromSlash(c.module))

			before := pluginCodeStamp(dir)
			// Same size, another time.
			setLuaTime(t, module, time.Minute)
			afterTime := pluginCodeStamp(dir)
			if afterTime == before {
				t.Fatalf("stamp did not change when %s's time changed", c.module)
			}
			// Same time, another size.
			info, err := os.Stat(module)
			if err != nil {
				t.Fatal(err)
			}
			write(c.module, "return { value = \"10.0.0\" }\n")
			if err := os.Chtimes(module, info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
			afterSize := pluginCodeStamp(dir)
			if afterSize == afterTime {
				t.Fatalf("stamp did not change when %s's size changed", c.module)
			}

			// Files require cannot load, and hidden directories, do not count.
			write(path.Join(path.Dir(c.module), "notes.txt"), "x")
			write(".git/hooks/pre-commit.lua", "-- x\n")
			write(path.Join(path.Dir(c.module), ".#version.lua"), "-- x\n")
			write("lib/.cache/tmp.lua", "-- x\n")
			if got := pluginCodeStamp(dir); got != afterSize {
				t.Fatalf("stamp changed when an unrelated file was written: %q -> %q", afterSize, got)
			}

			// A new module counts too.
			write(path.Join(path.Dir(c.module), "extra.lua"), "return {}\n")
			if got := pluginCodeStamp(dir); got == afterSize {
				t.Fatal("stamp did not change when a module was added")
			}
		})
	}
}

// A plugin under development may be linked into the plugin directory, and
// its hooks, lib or a single module may be links too.
func TestPluginCodeStampFollowsLinkedPluginDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need extra privileges on Windows")
	}
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}

	legacySource := filepath.Join(root, "legacy-src")
	write(filepath.Join(legacySource, "main.lua"), "-- code\n")
	write(filepath.Join(legacySource, "version.lua"), "-- code\n")
	legacy := filepath.Join(root, "legacy")
	link(legacySource, legacy)

	libSource := filepath.Join(root, "lib-src")
	write(filepath.Join(libSource, "version.lua"), "-- code\n")
	metadataPlugin := filepath.Join(root, "metadata")
	write(filepath.Join(metadataPlugin, "metadata.lua"), "-- code\n")
	write(filepath.Join(metadataPlugin, "hooks", "env_keys.lua"), "-- code\n")
	link(libSource, filepath.Join(metadataPlugin, "lib"))
	shared := filepath.Join(root, "shared.lua")
	write(shared, "-- code\n")
	link(shared, filepath.Join(metadataPlugin, "hooks", "shared.lua"))

	for _, c := range []struct{ dir, module string }{
		{legacy, filepath.Join(legacySource, "main.lua")},
		{legacy, filepath.Join(legacySource, "version.lua")},
		{metadataPlugin, filepath.Join(libSource, "version.lua")},
		{metadataPlugin, shared},
	} {
		before := pluginCodeStamp(c.dir)
		setLuaTime(t, c.module, time.Minute)
		if got := pluginCodeStamp(c.dir); got == before {
			t.Fatalf("stamp of %s did not change when %s changed: %q", c.dir, c.module, got)
		}
	}
}

// The reviewer's repro: an EnvKeys hook returns a value from a module it
// requires, and only that module changes on update.
func TestEnvCacheFollowsRequiredPluginModules(t *testing.T) {
	metadata := "PLUGIN = {name=\"alpha\", version=\"0.0.1\", description=\"test\", author=\"test\", minRuntimeVersion=\"0.0.0\"}\n"
	envKeys := func(module string) string {
		return "function PLUGIN:EnvKeys(ctx)\n" +
			" local v = require(\"" + module + "\")\n" +
			" return {{key=\"PATH\", value=ctx.path .. \"/bin\"}, {key=\"ALPHA_VERSION\", value=v.value}}\n" +
			"end\n"
	}
	metadataPlugin := func(module string) map[string]string {
		return map[string]string{
			"metadata.lua":          metadata,
			"hooks/available.lua":   "function PLUGIN:Available(ctx) return {} end\n",
			"hooks/pre_install.lua": "function PLUGIN:PreInstall(ctx) return {} end\n",
			"hooks/env_keys.lua":    envKeys(module),
		}
	}
	cases := []struct {
		name   string
		files  map[string]string
		module string
	}{
		{"lib", metadataPlugin("version"), "lib/version.lua"},
		{"nested hooks", metadataPlugin("sub.mod"), "hooks/sub/mod.lua"},
		{"plugin root", map[string]string{
			"main.lua": metadata +
				"function PLUGIN:Available(ctx) return {} end\n" +
				"function PLUGIN:PreInstall(ctx) return {} end\n" +
				envKeys("version"),
		}, "version.lua"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newEnvCommandFixture(t)
			pluginDir := filepath.Join(f.home, "plugin", "alpha")
			if err := os.Remove(filepath.Join(pluginDir, "main.lua")); err != nil {
				t.Fatal(err)
			}
			write := func(rel, content string) {
				t.Helper()
				path := filepath.Join(pluginDir, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			for name, content := range c.files {
				write(name, content)
			}
			write(c.module, "return { value = \"1.0.0\" }\n")
			if got := alphaVersion(t, f.converge(t)); got != "1.0.0" {
				t.Fatalf("before the update: ALPHA_VERSION = %s, want 1.0.0", got)
			}

			write(c.module, "return { value = \"9.9.9\" }\n")
			setLuaTime(t, filepath.Join(pluginDir, filepath.FromSlash(c.module)), time.Minute)
			if got := alphaVersion(t, f.converge(t)); got != "9.9.9" {
				t.Fatalf("after updating %s: ALPHA_VERSION = %s, want 9.9.9", c.module, got)
			}
		})
	}
}

func setupScopeCacheFixture(t *testing.T) (*envCommandFixture, string, string) {
	t.Helper()
	f := newEnvCommandFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, "cache", "alpha", "v-2.0.0", "alpha-2.0.0", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	globalPath := filepath.Join(f.home, "vfox.toml")
	sessionPath := filepath.Join(filepath.Dir(f.state), "vfox.toml")
	writeAlphaToml(t, globalPath, "1.0.0")
	return f, globalPath, sessionPath
}

func writeAlphaToml(t *testing.T, path, version string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("[tools]\nalpha = %q\n", version)), 0600); err != nil {
		t.Fatal(err)
	}
}

func rewriteAlphaTomlSameMtime(t *testing.T, path, version string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	writeAlphaToml(t, path, version)
	modTime := info.ModTime()
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
}

func assertAlphaVersion(t *testing.T, output, want, step string) {
	t.Helper()
	if got := alphaVersion(t, output); got != want {
		t.Fatalf("%s: ALPHA_VERSION = %s, want %s", step, got, want)
	}
}

func TestEnvCacheTracksScopeChanges(t *testing.T) {
	t.Run("delete session config", func(t *testing.T) {
		f, _, sessionPath := setupScopeCacheFixture(t)
		writeAlphaToml(t, sessionPath, "2.0.0")
		assertAlphaVersion(t, f.converge(t), "2.0.0", "before deleting session config")
		if err := os.Remove(sessionPath); err != nil {
			t.Fatal(err)
		}
		assertAlphaVersion(t, f.runOutput(t), "1.0.0", "after deleting session config")
	})

	t.Run("same mtime session edit", func(t *testing.T) {
		f, _, sessionPath := setupScopeCacheFixture(t)
		writeAlphaToml(t, sessionPath, "1.0.0")
		assertAlphaVersion(t, f.converge(t), "1.0.0", "before editing session config")
		rewriteAlphaTomlSameMtime(t, sessionPath, "2.0.0")
		assertAlphaVersion(t, f.runOutput(t), "2.0.0", "after editing session config")
	})

	t.Run("same mtime global edit", func(t *testing.T) {
		f, globalPath, _ := setupScopeCacheFixture(t)
		assertAlphaVersion(t, f.converge(t), "1.0.0", "before editing global config")
		rewriteAlphaTomlSameMtime(t, globalPath, "2.0.0")
		assertAlphaVersion(t, f.runOutput(t), "2.0.0", "after editing global config")
	})
}

func TestValidAdditionLinkName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"..", false},
		{".", false},
		{"7zip", true},
		{"a/b", false},
		{`a\b`, false},
		{"alias.7zip", true},
		{"", false},
		{"alpha-extra", true},
		{"a..b", true},
		{".a", true},
		{"a.", true},
		{"a...b", true},
		{"a/../b", false},
	}
	for _, tt := range tests {
		if got := validAdditionLinkName(tt.name); got != tt.want {
			t.Errorf("validAdditionLinkName(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// A relative storage.sdkPath used to be resolved against the process working
// directory. It is now refused while loading the config, so env fails before
// changing links or creating directories in the working directory.
func TestEnvRejectsRelativeSdkPathConfig(t *testing.T) {
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(f.work, f.home)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.IsAbs(rel) {
		t.Fatalf("need a relative sdkPath, got %q", rel)
	}
	if err := os.WriteFile(filepath.Join(f.home, "config.yaml"), []byte("storage:\n    sdkPath: "+rel+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestEnvCommandProcess$")
	cmd.Dir = f.work
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("env with a relative storage.sdkPath succeeded:\n%s", out)
	}
	if !strings.Contains(string(out), "storage.sdkPath must be an absolute path") {
		t.Fatalf("env error lacks the storage path refusal:\n%s", out)
	}
	if got, err := env.ReadDirSymlink(link); err != nil || got != target {
		t.Fatalf("refused env changed the addition link: text = %q, want %q (err %v)", got, target, err)
	}
	for _, stray := range []string{"sdks", "~"} {
		if exists(filepath.Join(f.work, stray)) {
			t.Fatalf("refused env created a stray %q directory", stray)
		}
	}
}

// Parent-directory symlink alias (Linux stand-in for macOS /var -> /private/var):
// AbsDirPathText and additionLinkIntact must treat the real path and the
// alias path as the same target. In-process only: a subprocess env run can
// pass via PWD even without AbsDirPathText (#958).
//
// createDirSymlinks pin: with the link text naming the real path and the
// expected runtime path naming the alias, the text check must skip remaking
// (same inode). Without AbsDirPathText, Abs disagrees and a remake changes
// the inode — the RED that this test must keep.
func TestEnvCacheAdditionLinkIntactThroughSymlinkParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("parent-directory symlink text comparison is exercised on Unix")
	}
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(realRoot, "cache", "extra", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	aliasRoot := filepath.Join(base, "via-link")
	if err := os.Symlink(realRoot, aliasRoot); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	realTarget := filepath.Join(realRoot, "cache", "extra")
	aliasTarget := filepath.Join(aliasRoot, "cache", "extra")
	if resolved, err := filepath.EvalSymlinks(aliasTarget); err != nil {
		t.Fatal(err)
	} else if resolved == aliasTarget {
		t.Fatalf("need aliasTarget != EvalSymlinks, got both %q", aliasTarget)
	}

	// RED: filepath.Abs alone leaves the alias prefix unresolved.
	realAbs, err1 := filepath.Abs(realTarget)
	aliasAbs, err2 := filepath.Abs(aliasTarget)
	if err1 != nil || err2 != nil {
		t.Fatalf("filepath.Abs: %v, %v", err1, err2)
	}
	if realAbs == aliasAbs {
		t.Fatalf("filepath.Abs already equal (%q); need a Clean-only mismatch for RED proof", realAbs)
	}

	gotText, err := env.AbsDirPathText(realTarget)
	if err != nil {
		t.Fatal(err)
	}
	wantText, err := env.AbsDirPathText(aliasTarget)
	if err != nil {
		t.Fatal(err)
	}
	if gotText != wantText {
		t.Fatalf("AbsDirPathText(real)=%q AbsDirPathText(alias)=%q, want equal", gotText, wantText)
	}
	// Reverse argument order.
	gotText, err = env.AbsDirPathText(aliasTarget)
	if err != nil {
		t.Fatal(err)
	}
	wantText, err = env.AbsDirPathText(realTarget)
	if err != nil {
		t.Fatal(err)
	}
	if gotText != wantText {
		t.Fatalf("AbsDirPathText(alias)=%q AbsDirPathText(real)=%q, want equal", gotText, wantText)
	}

	linkDir := filepath.Join(base, "sdks")
	if err := os.MkdirAll(linkDir, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "extra")
	if err := os.Symlink(realTarget, link); err != nil {
		t.Fatal(err)
	}
	if !additionLinkIntact(link, aliasTarget) {
		t.Fatalf("additionLinkIntact(link->real, want=alias): want true")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(aliasTarget, link); err != nil {
		t.Fatal(err)
	}
	if !additionLinkIntact(link, realTarget) {
		t.Fatalf("additionLinkIntact(link->alias, want=real): want true")
	}

	// createDirSymlinks inode pin: link text = real, expected = alias.
	// The production skip uses AbsDirPathText on both sides; when that fails
	// the link is recreated (new inode). Mirror that remake gate here so the
	// test stays RED without AbsDirPathText.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realTarget, link); err != nil {
		t.Fatal(err)
	}
	ino1 := dirLinkInode(t, link)
	currentTargetAbs, err1 := env.AbsDirLinkTarget(link, realTarget)
	expectedTargetAbs, err2 := env.AbsDirTargetFromCwd(aliasTarget)
	currentTextAbs, err3 := env.AbsDirPathText(realTarget)
	expectedTextAbs, err4 := env.AbsDirPathText(aliasTarget)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil ||
		currentTargetAbs != expectedTargetAbs || currentTextAbs != expectedTextAbs {
		if err := env.CreateDirSymlink(aliasTarget, link); err != nil {
			t.Fatal(err)
		}
	}
	ino2 := dirLinkInode(t, link)
	if ino1 != ino2 {
		t.Fatalf("createDirSymlinks remade the link (inode %d -> %d); AbsDirPathText should have kept it", ino1, ino2)
	}
}

// The recorded addition-link target is the resolved directory, not the raw
// link text: retargeting an intermediate link in the chain must invalidate
// the stamp even though the addition link text is unchanged (#958). The
// chain is installed after the stamp was recorded (the slow path now
// normalizes a link whose text is not the expected path's text), so the
// fast path is what must resolve through the intermediate link.
func TestEnvCacheAdditionLinkStampFollowsIntermediateLink(t *testing.T) {
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.work, "other-extra")
	if err := os.MkdirAll(filepath.Join(other, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	mid := filepath.Join(f.work, "mid-extra")
	if err := os.Symlink(target, mid); err != nil {
		t.Fatal(err)
	}
	if err := env.RemoveDirSymlink(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(mid, link); err != nil {
		t.Fatal(err)
	}
	calls := f.calls(t)
	f.runOutput(t)
	if got := f.calls(t); !reflect.DeepEqual(got, calls) {
		t.Fatalf("env with the intermediate link in place rebuilt the output: EnvKeys calls %q, then %q", calls, got)
	}
	if err := env.RemoveDirSymlink(mid); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, mid); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if got := f.calls(t); reflect.DeepEqual(got, calls) {
		t.Fatal("env kept the cached output after the intermediate link was retargeted")
	}
	gotText, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatalf("the link %s was not restored: %v", link, err)
	}
	got, err := env.AbsDirLinkTarget(link, gotText)
	if err != nil {
		t.Fatal(err)
	}
	want, err := env.AbsDirLinkTarget(link, target)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("the link %s points at %s, want %s", link, got, want)
	}
}

// The recorded stamp target is already resolved, so comparing must not
// resolve it again: replacing the recorded target path itself with a link
// to another directory must invalidate the stamp (and rebuild), even though
// both the addition link and a re-resolved recorded target then reach the
// other directory.
func TestEnvCacheAdditionLinkStampDetectsRecordedTargetReplacedByLink(t *testing.T) {
	f := newEnvCommandFixture(t)
	target := filepath.Join(f.home, "cache", "alpha", "v-1.0.0", "alpha-extra-1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.work, "other-extra")
	if err := os.MkdirAll(filepath.Join(other, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	f.writeProjectConfig(t, "[tools]\nalpha = \"1.0.0\"\n")
	f.converge(t)
	link := filepath.Join(f.work, ".vfox", "sdks", "alpha-extra")
	if !env.IsDirSymlink(link) {
		t.Fatalf("the link %s was not made", link)
	}
	calls := f.calls(t)
	f.runOutput(t)
	if got := f.calls(t); !reflect.DeepEqual(got, calls) {
		t.Fatalf("env rebuilt with the recorded target intact: EnvKeys calls %q, then %q", calls, got)
	}
	// Replace the recorded target directory itself with a link to other:
	// the addition link text (which names that path) now reaches other.
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(other, target); err != nil {
		t.Fatal(err)
	}
	f.runOutput(t)
	if got := f.calls(t); reflect.DeepEqual(got, calls) {
		t.Fatal("env kept the cached output after the recorded target was replaced by a link to another directory")
	}
}

func TestAdditionExpectedTargetsUsesExactLinkName(t *testing.T) {
	pkg := &sdk.RuntimePackage{
		Runtime:   &sdk.Runtime{Name: "alpha"},
		Additions: []*sdk.Runtime{{Name: "extra", Path: "/real/extra"}},
	}
	got := additionExpectedTargets(pkg, []string{"extra", "other.extra"}, "alpha")
	if len(got) != 1 || got["extra"] != "/real/extra" {
		t.Fatalf("additionExpectedTargets = %v, want only the exact %q key", got, "extra")
	}
	aliased := additionExpectedTargets(pkg, []string{"alpha-dev.extra", "extra"}, "alpha-dev")
	if len(aliased) != 1 || aliased["alpha-dev.extra"] != "/real/extra" {
		t.Fatalf("additionExpectedTargets (aliased) = %v, want only the alias-prefixed exact key", aliased)
	}
}
