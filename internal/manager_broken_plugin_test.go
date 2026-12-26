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

package internal

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
)

// setupBrokenPlugin installs name from a plugin that calls itself pluginName,
// selects it globally, and then damages the plugin so that it no longer loads.
func setupBrokenPlugin(t *testing.T, name, pluginName string) *managerFixture {
	t.Helper()
	stubRegistryForManagerTests(t)
	f := newManagerFixture(t)
	pluginDir := filepath.Join(f.meta.Shared.Plugins, name)
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	mainLua := filepath.Join(pluginDir, "main.lua")
	if err := os.WriteFile(mainLua, fmt.Appendf(nil, fixturePlugin, pluginName, "0.0.1"), 0644); err != nil {
		t.Fatal(err)
	}
	runtimeDir := filepath.Join(f.meta.Shared.Installs, name, "v-1.0.0", pluginName+"-1.0.0")
	if err := os.MkdirAll(runtimeDir, 0755); err != nil {
		t.Fatal(err)
	}
	s, err := f.LookupSdk(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSymlinksForScope("1.0.0", env.Global); err != nil {
		t.Fatal(err)
	}
	toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatal(err)
	}
	toml.SetTool(name, "1.0.0")
	if err := toml.Save(); err != nil {
		t.Fatal(err)
	}
	record, err := f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	record.Record[name] = "true"
	if err := record.Save(); err != nil {
		t.Fatal(err)
	}

	s.Close()
	delete(f.openSdks, name)
	if err := os.WriteFile(mainLua, []byte("PLUGIN = {"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.LookupSdk(name); err == nil {
		t.Fatalf("LookupSdk(%q) loaded the damaged plugin", name)
	}
	return f
}

func assertGlobalUnset(t *testing.T, f *managerFixture, name string) {
	t.Helper()
	toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatal(err)
	}
	if version, ok := toml.GetToolVersion(name); ok {
		t.Errorf("global version of %s is still %q", name, version)
	}
	if link := filepath.Join(f.meta.Working.GlobalSdkDir, name); env.IsDirSymlink(link) {
		t.Errorf("global link %s is still there", link)
	}
}

func TestRemovePluginThatDoesNotLoad(t *testing.T) {
	// Under an alias the runtime directory is named after PLUGIN.name, which a
	// plugin that does not load cannot tell.
	for label, pluginName := range map[string]string{"own name": "sample", "alias": "demo"} {
		t.Run(label, func(t *testing.T) {
			f := setupBrokenPlugin(t, "sample", pluginName)
			f.addSDK(t, "other")
			f.install(t, "other", "1.0.0")

			if err := f.Remove("Sample"); err != nil {
				t.Fatalf("Remove: %v", err)
			}

			assertGlobalUnset(t, f, "sample")
			for _, dir := range []string{f.meta.Shared.Plugins, f.meta.Shared.Installs} {
				if _, err := os.Stat(filepath.Join(dir, "sample")); !os.IsNotExist(err) {
					t.Errorf("%s still holds sample: %v", dir, err)
				}
				if _, err := os.Stat(filepath.Join(dir, "other")); err != nil {
					t.Errorf("Remove touched another SDK: %v", err)
				}
			}
			record, err := f.loadLegacyFileRecord()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := record.Record["sample"]; ok {
				t.Errorf("legacy filename record still lists sample: %v", record.Record)
			}
		})
	}
}

func TestUnusePluginThatDoesNotLoad(t *testing.T) {
	f := setupBrokenPlugin(t, "sample", "demo")
	s, err := f.LookupRemovable("sample")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Unuse(env.Global); err != nil {
		t.Fatalf("Unuse: %v", err)
	}
	assertGlobalUnset(t, f, "sample")
	if _, err := os.Stat(filepath.Join(f.meta.Shared.Installs, "sample", "v-1.0.0")); err != nil {
		t.Errorf("Unuse removed the installed version: %v", err)
	}
}

func TestUpdatePluginThatDoesNotLoad(t *testing.T) {
	// The version is as low as versions go: with the installed one unknown,
	// nothing may be compared against it.
	fixed := fmt.Sprintf(fixturePlugin, "demo", "0.0.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/demo.json":
			fmt.Fprintf(w, `{"name":"demo","version":"0.0.0","downloadUrl":"http://%s/demo.lua"}`, r.Host)
		case "/demo.lua":
			fmt.Fprint(w, fixed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	userConfig := &config.Config{
		Proxy:    config.EmptyProxy,
		Registry: &config.Registry{Address: srv.URL},
	}

	t.Run("in the registry", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		f.RuntimeEnvContext.UserConfig = userConfig
		if err := f.Update("demo"); err != nil {
			t.Fatalf("Update: %v", err)
		}
		s, err := f.LookupSdk("demo")
		if err != nil {
			t.Fatalf("the updated plugin does not load: %v", err)
		}
		if !s.CheckRuntimeExist("1.0.0") {
			t.Error("Update lost the installed version")
		}
	})

	t.Run("not in the registry", func(t *testing.T) {
		f := setupBrokenPlugin(t, "sample", "demo")
		f.RuntimeEnvContext.UserConfig = userConfig
		_, loadErr := f.LookupSdk("sample")
		err := f.Update("sample")
		if err == nil || !strings.Contains(err.Error(), loadErr.Error()) {
			t.Fatalf("Update error = %v, want it to say why the plugin does not load: %v", err, loadErr)
		}
		if _, err := os.Stat(filepath.Join(f.meta.Shared.Plugins, "sample", "main.lua")); err != nil {
			t.Errorf("failed Update removed the plugin: %v", err)
		}
	})

	t.Run("not installed", func(t *testing.T) {
		f := newManagerFixture(t)
		if err := f.Update("demo"); err == nil || err.Error() != "demo plugin not installed" {
			t.Fatalf("Update error = %v, want demo plugin not installed", err)
		}
	})
}

func TestAddReplacesPluginThatDoesNotLoad(t *testing.T) {
	fixed := fmt.Sprintf(fixturePlugin, "demo", "0.0.0")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/demo.json":
			fmt.Fprintf(w, `{"name":"demo","version":"0.0.1","downloadUrl":"http://%s/demo.lua"}`, r.Host)
		case "/demo.lua":
			fmt.Fprint(w, fixed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	source := filepath.Join(t.TempDir(), "demo.lua")
	if err := os.WriteFile(source, []byte(fixed), 0644); err != nil {
		t.Fatal(err)
	}

	for label, c := range map[string]struct{ installed, name, source, alias string }{
		"source":            {installed: "demo", source: source},
		"source and name":   {installed: "sample", source: source, name: "sample"},
		"source and alias":  {installed: "sample", source: source, alias: "Sample"},
		"from the registry": {installed: "demo", name: "demo"},
	} {
		t.Run(label, func(t *testing.T) {
			f := setupBrokenPlugin(t, c.installed, "demo")
			f.RuntimeEnvContext.UserConfig = &config.Config{
				Proxy:    config.EmptyProxy,
				Registry: &config.Registry{Address: srv.URL},
			}
			if _, err := f.Add(c.name, c.source, c.alias); err != nil {
				t.Fatalf("Add: %v", err)
			}

			s, err := f.LookupSdk(c.installed)
			if err != nil {
				t.Fatalf("the plugin does not load after Add: %v", err)
			}
			if !s.CheckRuntimeExist("1.0.0") {
				t.Error("Add lost the installed version")
			}
			toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
			if err != nil {
				t.Fatal(err)
			}
			if version, _ := toml.GetToolVersion(c.installed); version != "1.0.0" {
				t.Errorf("global version = %q, want 1.0.0", version)
			}
			// The new plugin reads no legacy files.
			record, err := f.loadLegacyFileRecord()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := record.Record[c.installed]; ok {
				t.Errorf("legacy filename record still lists %s: %v", c.installed, record.Record)
			}
			assertOnlyPlugin(t, f, c.installed)
		})
	}
}

func TestAddKeepsThePluginItCannotReplace(t *testing.T) {
	writeSource := func(t *testing.T, content string) string {
		t.Helper()
		source := filepath.Join(t.TempDir(), "demo.lua")
		if err := os.WriteFile(source, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		return source
	}
	fixed := fmt.Sprintf(fixturePlugin, "demo", "0.0.0")

	t.Run("source does not load", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		if _, err := f.Add("demo", writeSource(t, "PLUGIN = {}"), ""); err == nil {
			t.Fatal("Add accepted a plugin that does not load")
		}
		if got := readPlugin(t, f, "demo"); got != "PLUGIN = {" {
			t.Errorf("plugin = %q, want the one that was there", got)
		}
		assertOnlyPlugin(t, f, "demo")
	})

	t.Run("record cannot be read", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		record := filepath.Join(f.meta.User.Home, ".legacy_filenames")
		if err := os.Remove(record); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(record, 0755); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Add("demo", writeSource(t, fixed), ""); err == nil {
			t.Fatal("Add succeeded without the legacy filename record")
		}
		if got := readPlugin(t, f, "demo"); got != "PLUGIN = {" {
			t.Errorf("plugin = %q, want the one that was there", got)
		}
		assertOnlyPlugin(t, f, "demo")
	})

	t.Run("plugin loads", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		installed := fixed + "-- installed\n"
		mainLua := filepath.Join(f.meta.Shared.Plugins, "demo", "main.lua")
		if err := os.WriteFile(mainLua, []byte(installed), 0644); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"demo", ""} {
			_, err := f.Add(name, writeSource(t, fixed), "")
			if err == nil || err.Error() != "plugin named demo already exists" {
				t.Errorf("Add(%q) error = %v, want plugin named demo already exists", name, err)
			}
		}
		if got := readPlugin(t, f, "demo"); got != installed {
			t.Errorf("plugin = %q, want the one that was there", got)
		}
	})

	t.Run("directory is a link", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		dir := filepath.Join(f.meta.Shared.Plugins, "demo")
		target := filepath.Join(t.TempDir(), "vfox-demo")
		if err := os.Rename(dir, target); err != nil {
			t.Fatal(err)
		}
		if err := env.CreateDirSymlink(target, dir); err != nil {
			t.Fatal(err)
		}
		_, err := f.Add("demo", writeSource(t, fixed), "")
		if err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Fatalf("Add error = %v, want it to say that the directory is a link", err)
		}
		if !env.IsDirSymlink(dir) {
			t.Error("Add replaced the link")
		}
	})

	t.Run("directory is no plugin", func(t *testing.T) {
		f := newManagerFixture(t)
		file := filepath.Join(f.meta.Shared.Plugins, "demo", "notes.txt")
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Add("demo", writeSource(t, fixed), ""); err == nil {
			t.Fatal("Add replaced a directory that is no plugin")
		}
		if _, err := os.Stat(file); err != nil {
			t.Errorf("Add removed a file that is not its own: %v", err)
		}
	})
}

func readPlugin(t *testing.T, f *managerFixture, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(f.meta.Shared.Plugins, name, "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// assertOnlyPlugin fails when anything but the plugin called name is left in
// the plugin directory, such as a backup.
func assertOnlyPlugin(t *testing.T, f *managerFixture, name string) {
	t.Helper()
	entries, err := os.ReadDir(f.meta.Shared.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Errorf("plugin directory holds %v, want only %s", entries, name)
	}
}
