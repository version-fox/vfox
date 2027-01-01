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
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pterm/pterm"
	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/shared/util"
)

// setupBrokenPlugin installs name from a plugin that calls itself pluginName,
// selects it globally, and then damages the plugin so that it no longer loads.
// A name with capital letters is how an older vfox kept it: the plugin directory
// and the legacy filename record have it, the SDK is lower case.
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
	sdkName := strings.ToLower(name)
	runtimeDir := filepath.Join(f.meta.Shared.Installs, sdkName, "v-1.0.0", pluginName+"-1.0.0")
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
	toml.SetTool(sdkName, "1.0.0")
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
	delete(f.openSdks, sdkName)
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

func TestUninstallPluginThatDoesNotLoad(t *testing.T) {
	// Under an alias the runtime directory is named after PLUGIN.name, which a
	// plugin that does not load cannot tell.
	for label, pluginName := range map[string]string{"own name": "sample", "alias": "demo"} {
		t.Run(label, func(t *testing.T) {
			f := setupBrokenPlugin(t, "sample", pluginName)
			f.addSDK(t, "other")
			f.install(t, "other", "1.0.0")

			s, err := f.LookupRemovable("Sample")
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if err := s.Uninstall("1.0.0"); err != nil {
				t.Fatalf("Uninstall: %v", err)
			}
			assertGlobalUnset(t, f, "sample")
			if _, err := os.Stat(filepath.Join(f.meta.Shared.Installs, "sample", "v-1.0.0")); !os.IsNotExist(err) {
				t.Errorf("v-1.0.0 is still present: %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.meta.Shared.Installs, "other", "v-1.0.0")); err != nil {
				t.Errorf("Uninstall touched another SDK: %v", err)
			}
		})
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
		case "/legacy.json":
			fmt.Fprintf(w, `{"name":"legacy","version":"0.0.0","downloadUrl":"http://%s/legacy.lua"}`, r.Host)
		case "/legacy.lua":
			fmt.Fprint(w, fixed+"PLUGIN.legacyFilenames = {\".demo-version\"}\n")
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
		err := f.Update("Sample")
		if err == nil || !strings.Contains(err.Error(), loadErr.Error()) {
			t.Fatalf("Update error = %v, want it to say why the plugin does not load: %v", err, loadErr)
		}
		dir := filepath.Join(f.meta.Shared.Plugins, "sample")
		if want := "correct the plugin in " + dir + ", or add it again with `vfox add --source <url-or-path> sample`"; !strings.Contains(err.Error(), want) {
			t.Errorf("Update error = %v, want it to say %s", err, want)
		}
		if _, err := os.Stat(filepath.Join(dir, "main.lua")); err != nil {
			t.Errorf("failed Update removed the plugin: %v", err)
		}
	})

	t.Run("not in the registry and a link", func(t *testing.T) {
		f := setupBrokenPlugin(t, "sample", "demo")
		f.RuntimeEnvContext.UserConfig = userConfig
		dir := linkPluginDir(t, f, "sample")
		err := f.Update("sample")
		if err == nil || !strings.Contains(err.Error(), "the link "+dir+" leads to") || strings.Contains(err.Error(), "vfox add") {
			t.Errorf("Update error = %v, want it to name the link and not vfox add, which refuses it", err)
		}
	})

	t.Run("in the registry and a link", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		f.RuntimeEnvContext.UserConfig = userConfig
		dir := linkPluginDir(t, f, "demo")
		_, loadErr := f.LookupSdk("demo")
		err := f.Update("demo")
		if err == nil || !strings.Contains(err.Error(), "the link "+dir+" leads to") || strings.Contains(err.Error(), "vfox add") {
			t.Errorf("Update error = %v, want it to name the link and not vfox add, which refuses it", err)
		}
		if err == nil || !strings.Contains(err.Error(), loadErr.Error()) {
			t.Errorf("Update error = %v, want it to say why the plugin does not load: %v", err, loadErr)
		}
		if !env.IsDirSymlink(dir) {
			t.Error("Update replaced the link")
		}
	})

	t.Run("record cannot be read", func(t *testing.T) {
		f := setupBrokenPlugin(t, "legacy", "demo")
		f.RuntimeEnvContext.UserConfig = userConfig
		breakLegacyRecord(t, f)
		if err := f.Update("legacy"); err == nil {
			t.Fatal("Update succeeded without the legacy filename record")
		}
		if got := readPlugin(t, f, "legacy"); got != "PLUGIN = {" {
			t.Errorf("plugin = %q, want the one that was there", got)
		}
		assertOnlyPlugin(t, f, "legacy")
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
	legacySource := filepath.Join(t.TempDir(), "legacy.lua")
	if err := os.WriteFile(legacySource, []byte(fixed+"PLUGIN.legacyFilenames = {\".demo-version\"}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	for label, c := range map[string]struct {
		installed, name, source, alias string
		record                         map[string]string // the legacy filename record afterwards
	}{
		"source":            {installed: "demo", source: source},
		"source and name":   {installed: "sample", source: source, name: "sample"},
		"source and alias":  {installed: "sample", source: source, alias: "Sample"},
		"from the registry": {installed: "demo", name: "demo"},
		// An older vfox kept the spelling it was given.
		"mixed case":         {installed: "Sample", source: source, name: "sample"},
		"reads legacy files": {installed: "Sample", source: legacySource, name: "sample", record: map[string]string{"sample": "true"}},
	} {
		t.Run(label, func(t *testing.T) {
			var out bytes.Buffer
			pterm.SetDefaultOutput(&out)
			defer pterm.SetDefaultOutput(os.Stdout)
			f := setupBrokenPlugin(t, c.installed, "demo")
			f.RuntimeEnvContext.UserConfig = &config.Config{
				Proxy:    config.EmptyProxy,
				Registry: &config.Registry{Address: srv.URL},
			}
			if _, err := f.Add(c.name, c.source, c.alias); err != nil {
				t.Fatalf("Add: %v", err)
			}
			want := "The installed " + strings.ToLower(c.installed) + " plugin does not load, replacing it."
			if got := pterm.RemoveColorFromString(out.String()); !strings.Contains(got, want) {
				t.Errorf("Add printed\n%s\nwant it to say %q", got, want)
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
			if version, _ := toml.GetToolVersion(strings.ToLower(c.installed)); version != "1.0.0" {
				t.Errorf("global version = %q, want 1.0.0", version)
			}
			// The plugin that does not load is in the record, see setupBrokenPlugin.
			record, err := f.loadLegacyFileRecord()
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(record.Record, c.record) {
				t.Errorf("legacy filename record = %v, want %v", record.Record, c.record)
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
		breakLegacyRecord(t, f)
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
			if err == nil || !strings.HasPrefix(err.Error(), "plugin named demo already exists, use --replace") {
				t.Errorf("Add(%q) error = %v, want it to say that demo exists and to name --replace", name, err)
			}
		}
		if got := readPlugin(t, f, "demo"); got != installed {
			t.Errorf("plugin = %q, want the one that was there", got)
		}
	})

	t.Run("directory is a link", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		dir := linkPluginDir(t, f, "demo")
		_, loadErr := f.LookupSdk("demo")
		_, err := f.Add("demo", writeSource(t, fixed), "")
		if err == nil || !strings.Contains(err.Error(), "the link "+dir+" leads to") {
			t.Fatalf("Add error = %v, want it to say that the directory is a link", err)
		}
		if !strings.Contains(err.Error(), loadErr.Error()) {
			t.Errorf("Add error = %v, want it to say why the plugin does not load: %v", err, loadErr)
		}
		if !env.IsDirSymlink(dir) {
			t.Error("Add replaced the link")
		}
	})

	t.Run("an old backup is in the way", func(t *testing.T) {
		f := setupBrokenPlugin(t, "demo", "demo")
		backup := filepath.Join(f.meta.Shared.Plugins, "demo-bak")
		if err := os.MkdirAll(filepath.Join(backup, "hooks"), 0755); err != nil {
			t.Fatal(err)
		}
		_, err := f.Add("demo", writeSource(t, fixed), "")
		if err == nil || !strings.Contains(err.Error(), backup+" is in the way") {
			t.Fatalf("Add error = %v, want it to name %s", err, backup)
		}
		if renameErr := (*os.LinkError)(nil); !errors.As(err, &renameErr) {
			t.Errorf("Add error = %v, want it to hold the error of the rename", err)
		}
		if got := readPlugin(t, f, "demo"); got != "PLUGIN = {" {
			t.Errorf("plugin = %q, want the one that was there", got)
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

// TestBackupPluginDirReportsWhatIsLeft makes the last step of a replacement
// fail: the user has to learn which directory to delete or to move back.
func TestBackupPluginDirReportsWhatIsLeft(t *testing.T) {
	removeTree := util.RemoveTree
	defer func() { util.RemoveTree = removeTree }()
	deny := func(string) error { return errors.New("permission denied") }

	for label, c := range map[string]struct {
		success    bool
		removeTree func(string) error
		backupGone bool
		want       string
	}{
		"old plugin cannot be deleted":    {success: true, removeTree: deny, want: "Failed to delete the old plugin, delete %[1]s-bak by hand: permission denied"},
		"new plugin cannot be deleted":    {removeTree: deny, want: "Failed to put the old plugin back, move %[1]s-bak to %[1]s by hand: permission denied"},
		"old plugin cannot be moved back": {removeTree: removeTree, backupGone: true, want: "Failed to put the old plugin back, move %[1]s-bak to %[1]s by hand: "},
	} {
		t.Run(label, func(t *testing.T) {
			util.RemoveTree = c.removeTree
			var out bytes.Buffer
			pterm.SetDefaultOutput(&out)
			defer pterm.SetDefaultOutput(os.Stdout)
			dir := filepath.Join(t.TempDir(), "demo")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			finish, err := backupPluginDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if c.backupGone {
				if err := os.Remove(dir + "-bak"); err != nil {
					t.Fatal(err)
				}
			}
			finish(c.success)
			want := fmt.Sprintf(c.want, dir)
			if got := pterm.RemoveColorFromString(out.String()); !strings.Contains(got, want) {
				t.Errorf("printed %q, want %q", got, want)
			}
		})
	}

	t.Run("no backup is in the way", func(t *testing.T) {
		_, err := backupPluginDir(filepath.Join(t.TempDir(), "demo"))
		if !errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "is in the way") {
			t.Errorf("error for a plugin that is not there = %v", err)
		}
	})
}

// breakLegacyRecord makes the last step that can fail in Add and Update fail,
// after the new plugin is in place.
func breakLegacyRecord(t *testing.T, f *managerFixture) {
	t.Helper()
	record := filepath.Join(f.meta.User.Home, ".legacy_filenames")
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(record, 0755); err != nil {
		t.Fatal(err)
	}
}

// linkPluginDir moves the plugin called name elsewhere and leaves a link to it.
func linkPluginDir(t *testing.T, f *managerFixture, name string) string {
	t.Helper()
	dir := filepath.Join(f.meta.Shared.Plugins, name)
	target := filepath.Join(t.TempDir(), "vfox-"+name)
	if err := os.Rename(dir, target); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(target, dir); err != nil {
		t.Fatal(err)
	}
	return dir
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
// The name is compared in any case: a volume that ignores case finds Sample
// under the name sample, so the plugin that replaces it is stored as sample.
func assertOnlyPlugin(t *testing.T, f *managerFixture, name string) {
	t.Helper()
	entries, err := os.ReadDir(f.meta.Shared.Plugins)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.EqualFold(entries[0].Name(), name) {
		t.Errorf("plugin directory holds %v, want only %s", entries, name)
	}
}
