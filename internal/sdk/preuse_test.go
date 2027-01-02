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

package sdk

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
)

func TestProjectUseWithoutPreUseMigratesAllScopes(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	s.envContext.UserConfig.Gitignore = &config.Gitignore{}
	capturePterm(t)
	stubShellAndRegistry(t)
	t.Setenv(env.HookFlag, "bash")
	mustInstall(t, s, "1.0.0")
	mustInstall(t, s, "1.0.1")
	paths := s.envContext.PathMeta
	dirs := []string{paths.User.Home, paths.Working.SessionSdkDir, paths.Working.Directory}
	const legacy = "test-sdk 1.0.0\nother 7.0.0\n"
	for _, dir := range dirs {
		if err := os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte(legacy), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Use("1.0.1", env.Project); err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		// Read the resulting TOML directly. LoadConfig would perform the migration itself.
		file := filepath.Join(dir, ".vfox.toml")
		cfg, err := pathmeta.LoadVfoxToml(file)
		if err != nil {
			t.Fatal(err)
		}
		want := "1.0.0"
		if dir == paths.Working.Directory {
			want = "1.0.1"
		}
		for tool, v := range map[string]string{"test-sdk": want, "other": "7.0.0"} {
			if got, _ := cfg.GetToolVersion(tool); got != v {
				t.Errorf("%s: %s = %q, want %q", file, tool, got, v)
			}
		}
		if data, err := os.ReadFile(filepath.Join(dir, ".tool-versions")); err != nil || string(data) != legacy {
			t.Errorf("%s: legacy file = %q, %v", dir, data, err)
		}
	}
}

func TestPreUseOverridesAnExactMatch(t *testing.T) {
	p := &testPlugin{}
	s := newTestSDK(t, p)
	s.envContext.UserConfig.Gitignore = &config.Gitignore{}
	capturePterm(t)
	stubShellAndRegistry(t)
	mustInstall(t, s, "1.0.0")
	mustInstall(t, s, "1.0.1")
	mustMakeGlobal(t, s, "1.0.1")
	calls := 0
	p.preUse = func(ctx *plugin.PreUseHookCtx) (*plugin.PreUseHookResult, error) {
		calls++
		if ctx.Version != "1.0.0" || ctx.PreviousVersion != "1.0.1" ||
			ctx.Scope != "project" || ctx.Cwd != s.envContext.PathMeta.Working.Directory {
			t.Errorf("unexpected PreUse context: %+v", ctx)
		}
		for _, v := range []string{"1.0.0", "1.0.1"} {
			if item := ctx.InstalledSdks[v]; item == nil || item.Version != v || item.Path != s.packagePath(Version(v)) {
				t.Errorf("installedSdks[%q] = %+v", v, item)
			}
		}
		return &plugin.PreUseHookResult{Version: "1.0.1"}, nil
	}
	if err := s.Use("1.0.0", env.Project); err != nil {
		t.Fatal(err)
	}
	project, err := s.envContext.LoadVfoxTomlByScope(env.Project)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := project.GetToolVersion(s.Name); got != "1.0.1" || calls != 1 {
		t.Errorf("project version = %q, PreUse calls = %d; want 1.0.1 and 1 call", got, calls)
	}
}
