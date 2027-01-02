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

package internal

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/sdk"
)

// legacyPlugin reads its version from a .samplerc file.
const legacyPlugin = `PLUGIN = {name="Sample", version="0.0.1", description="test", author="test", legacyFilenames={".samplerc"}}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  return {version=content:gsub("%s+", "")}
end
`

// pluginDirs lists the plugin home as the file system spells its entries.
func pluginDirs(t *testing.T, f *managerFixture) []string {
	t.Helper()
	entries, err := os.ReadDir(f.meta.Shared.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestAddStoresPluginUnderLowerCaseName(t *testing.T) {
	cases := map[string]struct{ name, alias, pluginName, want string }{
		"argument":    {name: "Demo", pluginName: "demo", want: "demo"},
		"alias":       {alias: "Sample", pluginName: "demo", want: "sample"},
		"PLUGIN.name": {pluginName: "Named", want: "named"},
	}
	for label, c := range cases {
		t.Run(label, func(t *testing.T) {
			f := newManagerFixture(t)
			source := filepath.Join(t.TempDir(), "p.lua")
			if err := os.WriteFile(source, fmt.Appendf(nil, fixturePlugin, c.pluginName, "0.0.0"), 0644); err != nil {
				t.Fatal(err)
			}
			name, err := f.Add(c.name, source, c.alias)
			if err != nil {
				t.Fatalf("Add: %v", err)
			}
			if got := pluginDirs(t, f); name != c.want || !slices.Equal(got, []string{c.want}) {
				t.Fatalf("Add returned %q and made %v, want %q", name, got, c.want)
			}
		})
	}
}

// An older vfox added a plugin as Sample: its directory keeps the capital,
// .legacy_filenames records Sample, and versions are installed under sample.
func TestPluginAddedWithCapitalLettersByAnOlderVfox(t *testing.T) {
	stubRegistryForManagerTests(t)
	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		LegacyVersionFile: &config.LegacyVersionFile{Enable: true},
	}
	pluginDir := filepath.Join(f.meta.Shared.Plugins, "Sample")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(legacyPlugin), 0644); err != nil {
		t.Fatal(err)
	}
	// The runtime directory is named after PLUGIN.name, so it keeps the capital.
	for _, version := range []string{"1.0.0", "2.0.0"} {
		runtime := filepath.Join(f.meta.Shared.Installs, "sample", "v-"+version, "Sample-"+version)
		if err := os.MkdirAll(runtime, 0755); err != nil {
			t.Fatal(err)
		}
	}
	record, err := f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	record.Record["Sample"] = "true"
	if err := record.Save(); err != nil {
		t.Fatal(err)
	}
	project, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Project)
	if err != nil {
		t.Fatal(err)
	}
	project.SetTool("sample", "2.0.0")
	if err := project.Save(); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"sample", "Sample"} {
		s, err := f.LookupSdk(name)
		if err != nil {
			t.Fatalf("LookupSdk(%q): %v", name, err)
		}
		if got := s.Metadata().Name; got != "sample" {
			t.Fatalf("LookupSdk(%q) gave the SDK the name %q, want sample", name, got)
		}
	}
	s, err := f.LookupSdk("sample")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Current(); got != "2.0.0" {
		t.Fatalf("Current() = %q, want the 2.0.0 of .vfox.toml", got)
	}

	if _, err := f.Add("sample", filepath.Join(pluginDir, "main.lua"), ""); err == nil {
		t.Fatal("Add(sample) added a second plugin beside Sample")
	}

	if err := os.WriteFile(filepath.Join(f.RuntimeEnvContext.CurrentWorkingDir, ".samplerc"), []byte("1.0.0"), 0644); err != nil {
		t.Fatal(err)
	}
	var parsed []string
	if err := f.ParseLegacyFile(f.RuntimeEnvContext.CurrentWorkingDir, func(name, version, _ string) {
		parsed = append(parsed, name+"@"+version)
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(parsed, []string{"sample@1.0.0"}) {
		t.Fatalf("ParseLegacyFile reported %v, want [sample@1.0.0]", parsed)
	}

	if finding := findFinding(f.orphanedInstallFindings(), sdk.FindingPluginMissing, "sample"); finding != nil {
		t.Fatalf("doctor says the plugin of sample is not added: %s", finding.Message)
	}

	if err := f.Remove("Sample"); err != nil {
		t.Fatalf("Remove(Sample): %v", err)
	}
	if got := pluginDirs(t, f); len(got) != 0 {
		t.Fatalf("Remove(Sample) left %v in the plugin home", got)
	}
	record, err = f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Record) != 0 {
		t.Fatalf("Remove(Sample) left %v in .legacy_filenames", record.Record)
	}
}

// The registry only has lower case names, so a name with capitals is looked
// up in lower case.
func TestAddLooksUpTheRegistryInLowerCase(t *testing.T) {
	plugins := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, fixturePlugin, "demo", "0.0.0")
	}))
	defer plugins.Close()
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/demo.json" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"name":"demo","downloadUrl":%q}`, plugins.URL+"/demo.lua")
	}))
	defer registry.Close()

	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		Proxy:    config.EmptyProxy,
		Registry: &config.Registry{Address: registry.URL},
	}
	name, err := f.Add("Demo", "", "")
	if err != nil {
		t.Fatalf("Add(Demo): %v", err)
	}
	if got := pluginDirs(t, f); name != "demo" || !slices.Equal(got, []string{"demo"}) {
		t.Fatalf("Add(Demo) returned %q and made %v, want demo", name, got)
	}
}

// An older vfox could leave both Sample and sample in the plugin home. Removing
// sample keeps Sample's legacy files working.
func TestRemoveKeepsTheLegacyFilesOfAPluginInAnotherCase(t *testing.T) {
	stubRegistryForManagerTests(t)
	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		LegacyVersionFile: &config.LegacyVersionFile{Enable: true},
	}
	for _, name := range []string{"Sample", "sample"} {
		dir := filepath.Join(f.meta.Shared.Plugins, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		lua := strings.Replace(legacyPlugin, `name="Sample"`, fmt.Sprintf("name=%q", name), 1)
		if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(lua), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if got := pluginDirs(t, f); len(got) != 2 {
		t.Skip("the file system does not tell Sample from sample")
	}
	record, err := f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	record.Record["Sample"] = "true"
	record.Record["sample"] = "true"
	if err := record.Save(); err != nil {
		t.Fatal(err)
	}

	if err := f.Remove("sample"); err != nil {
		t.Fatalf("Remove(sample): %v", err)
	}
	if got := pluginDirs(t, f); !slices.Equal(got, []string{"Sample"}) {
		t.Fatalf("Remove(sample) left %v, want [Sample]", got)
	}
	if err := os.WriteFile(filepath.Join(f.RuntimeEnvContext.CurrentWorkingDir, ".samplerc"), []byte("1.0.0"), 0644); err != nil {
		t.Fatal(err)
	}
	var parsed []string
	if err := f.ParseLegacyFile(f.RuntimeEnvContext.CurrentWorkingDir, func(name, version, _ string) {
		parsed = append(parsed, name+"@"+version)
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(parsed, []string{"sample@1.0.0"}) {
		t.Fatalf("ParseLegacyFile reported %v, want [sample@1.0.0]", parsed)
	}
}

func TestParseLegacyFileReportsFailureAndKeepsOtherVersions(t *testing.T) {
	stubRegistryForManagerTests(t)
	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = config.DefaultConfig.Clone()
	f.RuntimeEnvContext.UserConfig.LegacyVersionFile = &config.LegacyVersionFile{Enable: true}
	brokenPlugin := strings.Replace(legacyPlugin, `return {version=content:gsub("%s+", "")}`, `error("unsupported version format")`, 1)
	if brokenPlugin == legacyPlugin {
		t.Fatal("legacy fixture no longer reads the version as expected")
	}
	for name, source := range map[string]string{"Good": legacyPlugin, "Bad": brokenPlugin} {
		dir := filepath.Join(f.meta.Shared.Plugins, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.meta.User.Home, ".legacy_filenames"), []byte("Good true\nBad true\n"), 0644); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".samplerc"), []byte("2.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{}
	var failures []string
	report := func(name, version, _ string) { versions[name] = version }
	observe := func(name string, err error) {
		var fileErr *sdk.LegacyFileError
		if !errors.As(err, &fileErr) || fileErr.Filename != ".samplerc" {
			t.Errorf("parse failure = %v, want a legacy file error for .samplerc", err)
		}
		failures = append(failures, name)
	}
	if err := f.ParseLegacyFileForSDKWithErrors(project, "", report, observe); err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions["good"] != "2.0.0" || !slices.Equal(failures, []string{"bad"}) {
		t.Errorf("versions = %v, failures = %v; want good@2.0.0 and bad failure", versions, failures)
	}
	clear(versions)
	failures = nil
	if err := f.ParseLegacyFileForSDKWithErrors(project, "GOOD", report, observe); err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions["good"] != "2.0.0" || len(failures) != 0 {
		t.Errorf("filtered versions = %v, failures = %v; want only good@2.0.0", versions, failures)
	}
}

func TestAddConcurrentPluginsPreservesLegacyRecords(t *testing.T) {
	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		LegacyVersionFile: &config.LegacyVersionFile{Enable: true},
	}
	names := []string{"pa", "pb", "pc", "pd", "pe", "pf", "pg", "ph"}
	sources := make([]string, len(names))
	managers := make([]*Manager, len(names))
	for i, name := range names {
		source := filepath.Join(t.TempDir(), name+".lua")
		pluginSource := strings.Replace(legacyPlugin, `name="Sample"`, fmt.Sprintf("name=%q", name), 1)
		if err := os.WriteFile(source, []byte(pluginSource), 0644); err != nil {
			t.Fatal(err)
		}
		sources[i] = source
		managers[i] = &Manager{
			RuntimeEnvContext: &env.RuntimeEnvContext{
				UserConfig:        &config.Config{},
				CurrentWorkingDir: f.RuntimeEnvContext.CurrentWorkingDir,
				PathMeta:          f.meta,
				RuntimeVersion:    RuntimeVersion,
			},
			openSdks: make(map[string]sdk.Sdk),
		}
		t.Cleanup(managers[i].Close)
	}

	start := make(chan struct{})
	addErrs := make(chan error, len(names))
	for i, name := range names {
		go func() {
			<-start
			_, err := managers[i].Add(name, sources[i], "")
			addErrs <- err
		}()
	}
	close(start)
	for range names {
		if err := <-addErrs; err != nil {
			t.Errorf("concurrent Add: %v", err)
		}
	}

	record, err := f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if record.Record[name] != "true" {
			t.Errorf(".legacy_filenames lost %s: %v", name, record.Record)
		}
	}
	if err := os.WriteFile(filepath.Join(f.RuntimeEnvContext.CurrentWorkingDir, ".samplerc"), []byte("1.0.0"), 0644); err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{}
	if err := f.ParseLegacyFile(f.RuntimeEnvContext.CurrentWorkingDir, func(name, version, _ string) {
		versions[name] = version
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if versions[name] != "1.0.0" {
			t.Errorf("ParseLegacyFile did not read %s: %v", name, versions)
		}
	}
}

func TestAddLinkConcurrentPluginsPreservesLegacyRecords(t *testing.T) {
	f := newManagerFixture(t)
	names := []string{"pa", "pb", "pc", "pd", "pe", "pf", "pg", "ph"}
	start := make(chan struct{})
	linkErrs := make(chan error, len(names))
	for _, name := range names {
		checkout := t.TempDir()
		if err := os.WriteFile(filepath.Join(checkout, "main.lua"), []byte(legacyPlugin), 0644); err != nil {
			t.Fatal(err)
		}
		m := &Manager{
			RuntimeEnvContext: &env.RuntimeEnvContext{
				UserConfig:        &config.Config{},
				CurrentWorkingDir: f.RuntimeEnvContext.CurrentWorkingDir,
				PathMeta:          f.meta,
				RuntimeVersion:    RuntimeVersion,
			},
			openSdks: make(map[string]sdk.Sdk),
		}
		t.Cleanup(m.Close)
		go func() {
			<-start
			linkErrs <- m.AddLink(checkout, name)
		}()
	}
	close(start)
	for range names {
		if err := <-linkErrs; err != nil {
			t.Errorf("concurrent AddLink: %v", err)
		}
	}

	record, err := f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if record.Record[name] != "true" {
			t.Errorf(".legacy_filenames lost %s: %v", name, record.Record)
		}
	}
}
