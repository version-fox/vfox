/*
 *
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
 *
 */

package sdk

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
)

func TestToolOptions(t *testing.T) {
	attr := pathmeta.Attr{UnLinkAttrFlag: BoolYes, "vendor": "acme"}
	if got, want := ToolOptions(attr), map[string]string{"vendor": "acme"}; !maps.Equal(got, want) {
		t.Errorf("ToolOptions() = %v, want %v", got, want)
	}
	if !IsUseUnLink(attr) {
		t.Error("ToolOptions() changed the attributes it was given")
	}
}

// The registry entries of a global version are found by asking the plugin for its
// environment again, which takes the options they were made with.
func TestRegistryEntriesAreRemovedWithTheToolOptions(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(s *impl) error
	}{
		{"use another version", func(s *impl) error { _, err := s.apply("2.0.0", env.Global, nil, false); return err }},
		{"unuse", func(s *impl) error { return s.Unuse(env.Global) }},
		{"uninstall", func(s *impl) error { return s.Uninstall("1.0.0") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			removed := removedFromRegistry(t)
			s := installedSDK(t)
			capturePterm(t)
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "1.0.0")
			vfoxToml, err := s.envContext.LoadVfoxTomlByScope(env.Global)
			if err != nil {
				t.Fatal(err)
			}
			vfoxToml.SetToolWithAttr(s.Name, "1.0.0", pathmeta.Attr{"flavor": "zts"})
			if err := vfoxToml.Save(); err != nil {
				t.Fatal(err)
			}
			s.plugin.Plugin.(*testPlugin).envKeys = func(ctx *plugin.EnvKeysHookCtx) ([]*plugin.EnvKeysHookResultItem, error) {
				return []*plugin.EnvKeysHookResultItem{{Key: "PATH", Value: filepath.Join(ctx.Path, ctx.Options["flavor"])}}, nil
			}

			if err := tc.run(s); err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(s.envContext.GetLinkDirPathByScope(env.Global), "test-sdk", "zts"); !slices.Contains(*removed, want) {
				t.Errorf("registry entries removed = %v, want %s", *removed, want)
			}
		})
	}
}
