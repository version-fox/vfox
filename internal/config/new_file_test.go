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

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// A section the user's file declares replaces the shared one, so the file vfox
// creates on its first run must not declare the sections that are only the
// user's when they set them. Otherwise the first run would write the defaults
// of `path`, `diagnostics`, `proxy`, `gitignore`, `legacyVersionFile` and
// `cache` into the file, and from the second run on they would override what a
// shared VFOX_HOME says.
func TestANewConfigFileLeavesOutTheSectionsThatAreSetOnDemand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	created, err := NewConfigWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if created.Path.EffectiveMode() != PathModeBaseline || !created.Diagnostics.OnUse {
		t.Errorf("the first run works with the defaults: %+v %+v", created.Path, created.Diagnostics)
	}

	want := []string{"plugin", "registry", "storage"}
	if got := topLevelKeys(t, path); !reflect.DeepEqual(got, want) {
		t.Errorf("sections of the new file = %v, want %v", got, want)
	}

	// The file still loads into the same defaults.
	loaded, err := NewConfigWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Path.EffectiveMode() != PathModeBaseline || !loaded.Diagnostics.OnUse || loaded.Aliases != nil {
		t.Errorf("the second run: path %+v, diagnostics %+v, aliases %v", loaded.Path, loaded.Diagnostics, loaded.Aliases)
	}
	if loaded.LegacyVersionFile.Enable != DefaultConfig.LegacyVersionFile.Enable || loaded.Cache.AvailableHookDuration != DefaultConfig.Cache.AvailableHookDuration {
		t.Errorf("the second run does not work with the defaults: %+v %+v", loaded.LegacyVersionFile, loaded.Cache)
	}
}

// The user of a shared VFOX_HOME: the administrator's settings must still apply
// after any number of runs.
func TestSharedSettingsApplyOverANewUserConfigFile(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared.yaml")
	// Settings that differ from the defaults, so that losing them shows.
	if err := os.WriteFile(shared, []byte("path:\n  mode: legacy\ndiagnostics:\n  onUse: false\n"), 0644); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(dir, "config.yaml") // does not exist yet

	for run := 1; run <= 3; run++ {
		c, err := LoadConfigWithFallback(shared, user)
		if err != nil {
			t.Fatal(err)
		}
		if mode := c.Path.EffectiveMode(); mode != PathModeLegacy {
			t.Errorf("run %d: path.mode = %q, want the shared legacy", run, mode)
		}
		if c.Diagnostics.OnUse {
			t.Errorf("run %d: diagnostics.onUse is on, but the shared config switched it off", run)
		}
	}

	// What the user sets in their own file still wins.
	if err := os.WriteFile(user, []byte("path:\n  mode: aggressive\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfigWithFallback(shared, user)
	if err != nil {
		t.Fatal(err)
	}
	if mode := c.Path.EffectiveMode(); mode != PathModeAggressive {
		t.Errorf("path.mode = %q, want the user's own setting to win", mode)
	}
}

// The proxy, gitignore and legacyVersionFile of a shared VFOX_HOME reach a user
// whose file vfox created, on every run, and a section the user declares in
// their own file still wins, even when it only switches something off.
func TestSharedProxyGitignoreAndLegacyVersionFileApplyOverANewUserConfigFile(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared.yaml")
	// Settings that differ from the defaults, so that losing them shows.
	sharedContent := "proxy:\n  enable: true\n  url: http://proxy.company.example:8080\n" +
		"gitignore:\n  enable: false\n" +
		"legacyVersionFile:\n  enable: false\n  strategy: latest_installed\n"
	if err := os.WriteFile(shared, []byte(sharedContent), 0644); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(dir, "config.yaml") // does not exist yet

	for run := 1; run <= 3; run++ {
		c, err := LoadConfigWithFallback(shared, user)
		if err != nil {
			t.Fatal(err)
		}
		if !c.Proxy.Enable || c.Proxy.Url != "http://proxy.company.example:8080" {
			t.Errorf("run %d: proxy = %+v, want the shared proxy", run, c.Proxy)
		}
		if c.Gitignore.Enable {
			t.Errorf("run %d: gitignore.enable is on, but the shared config switched it off", run)
		}
		if c.LegacyVersionFile.Enable || c.LegacyVersionFile.Strategy != LatestInstalledStrategy {
			t.Errorf("run %d: legacyVersionFile = %+v, want the shared one", run, c.LegacyVersionFile)
		}
	}

	// What the user sets in their own file still wins.
	userContent := "proxy:\n  enable: false\n" +
		"gitignore:\n  enable: true\n" +
		"legacyVersionFile:\n  strategy: latest_available\n"
	if err := os.WriteFile(user, []byte(userContent), 0644); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfigWithFallback(shared, user)
	if err != nil {
		t.Fatal(err)
	}
	if c.Proxy.Enable || c.Proxy.Url != "" {
		t.Errorf("proxy = %+v, want the user's own disabled proxy", c.Proxy)
	}
	if !c.Gitignore.Enable {
		t.Errorf("gitignore.enable is off, want the user's own setting to win")
	}
	// The user's section replaces the shared one as a whole; the key the user
	// did not write keeps its default.
	if !c.LegacyVersionFile.Enable || c.LegacyVersionFile.Strategy != LatestAvailableStrategy {
		t.Errorf("legacyVersionFile = %+v, want the user's own section", c.LegacyVersionFile)
	}
}

// A cache duration in the user's file wins over the shared one, also when it
// equals the default. Without one, the shared duration applies.
func TestUserCacheDurationOverTheSharedOne(t *testing.T) {
	tests := []struct {
		name         string
		shared, user string
		want         time.Duration
	}{
		{"the default", "24h", "12h", 12 * time.Hour},
		{"the default in minutes", "24h", "720m", 12 * time.Hour},
		{"longer than the default", "24h", "13h", 13 * time.Hour},
		{"no cache", "24h", "0", 0},
		{"never expires", "24h", "-1", -1},
		{"the default over a shorter shared one", "1h", "12h", 12 * time.Hour},
		{"no shared file", "", "12h", 12 * time.Hour},
		{"no user setting", "24h", "", 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			shared := filepath.Join(dir, "shared.yaml")
			if tt.shared != "" {
				if err := os.WriteFile(shared, []byte("cache:\n  availableHookDuration: "+tt.shared+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			user := filepath.Join(dir, "config.yaml")
			// The first run creates the user's file.
			if _, err := LoadConfigWithFallback(shared, user); err != nil {
				t.Fatal(err)
			}
			if tt.user != "" {
				setKey(t, user, "cache.availableHookDuration", tt.user)
			}
			c, err := LoadConfigWithFallback(shared, user)
			if err != nil {
				t.Fatal(err)
			}
			if got := time.Duration(c.Cache.AvailableHookDuration); got != tt.want {
				t.Errorf("cache.availableHookDuration = %v, want %v", got, tt.want)
			}
		})
	}
}
