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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// A broken project config must not hide a valid session selection or turn
// unuse -g into an error. Without a hook, the session is not in effect.
func TestUnuseHintSkipsUnreadableAndInactiveScopes(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	out := capturePterm(t)
	setScopeVersion(t, s, env.Session, "1.0.0")
	project := filepath.Join(s.envContext.PathMeta.Working.Directory, ".vfox.toml")
	if err := os.WriteFile(project, []byte("[tools"), 0644); err != nil {
		t.Fatal(err)
	}

	for _, hook := range []string{"bash", ""} {
		t.Setenv(env.HookFlag, hook)
		out.Reset()
		if err := s.Unuse(env.Global); err != nil {
			t.Fatal(err)
		}
		want := "global scope."
		if hook != "" {
			want = "global scope (currently set in session)."
		}
		if !strings.Contains(out.String(), want) {
			t.Errorf("with hook %q, got %q, want %q", hook, out, want)
		}
	}
}

// A failed global config save during unuse must leave both the config entry and
// the global link in place: otherwise `vfox current` still reports the version
// while `vfox env` puts a link directory that no longer exists on PATH.
func TestUnuseKeepsGlobalLinkWhenConfigSaveFails(t *testing.T) {
	// On Windows os.Geteuid() is -1, so this root-only skip does not suppress
	// the test there; read-only config files do block the save on Windows.
	if os.Geteuid() == 0 {
		t.Skip("root can write to a read-only file")
	}
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "1.0.0")
	mustMakeGlobal(t, s, "1.0.0")

	home := s.envContext.PathMeta.User.Home
	config := filepath.Join(home, ".vfox.toml")
	for _, path := range []string{config, home} {
		if err := os.Chmod(path, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
	}

	if err := s.Unuse(env.Global); err == nil {
		t.Fatal("Unuse(global) succeeded, want an error from the config save")
	}

	if got := s.globalVersion(); got != "1.0.0" {
		t.Errorf("global version = %q, want 1.0.0 unchanged after failed save", got)
	}
	globalLink := filepath.Join(s.envContext.PathMeta.Working.GlobalSdkDir, "test-sdk")
	target, err := os.Readlink(globalLink)
	if err != nil {
		t.Fatalf("global link %q is gone after failed config save: %v", globalLink, err)
	}
	if !strings.Contains(target, "1.0.0") {
		t.Errorf("global link points at %s, want 1.0.0", target)
	}
}

// Only the plugin knows what it put in the registry, so without it the user is
// told that the entries are still there.
func TestUnuseOfAnUnloadedSdkWarnsAboutTheRegistry(t *testing.T) {
	for _, tt := range []struct {
		scope env.UseScope
		warns bool
	}{
		{env.Global, true},
		// Only the global scope writes the registry.
		{env.Project, false},
	} {
		t.Run(tt.scope.String(), func(t *testing.T) {
			s := installedSDK(t)
			removedFromRegistry(t)
			out := capturePterm(t)
			setScopeVersion(t, s, tt.scope, "1.0.0")

			unloaded := NewUnloadedSdk(s.envContext, filepath.Join(t.TempDir(), s.Name))
			if err := unloaded.Unuse(tt.scope); err != nil {
				t.Fatal(err)
			}
			if got := scopeVersion(t, s, tt.scope); got != "" {
				t.Errorf("the %s scope still asks for %q after unuse", tt.scope, got)
			}
			if got := strings.Contains(out.String(), "were left there"); got != tt.warns {
				t.Errorf("mentions the registry entries left behind = %v, want %v, in output %q", got, tt.warns, out)
			}
		})
	}
}
