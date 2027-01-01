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

package commands

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// A plugin author keeps the plugin in a checkout and links it into the plugin
// directory (#351).
func TestALinkedPluginDirectoryIsAPlugin(t *testing.T) {
	for _, name := range []string{"alpha", "Alpha"} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use")

			plugins := filepath.Join(f.shared, "plugin")
			checkout := filepath.Join(f.root, "checkout")
			must(t, os.Rename(filepath.Join(plugins, "alpha"), checkout))
			linkDirectory(t, checkout, filepath.Join(plugins, name))

			mustContain(t, "list", f.run(t, "list").mustSucceed(t, "list").stdout, "1.0.0")
			mustContain(t, "current", f.run(t, "current").mustSucceed(t, "current").stdout, "alpha ->")
			f.run(t, "current", "alpha").mustSucceed(t, "current alpha")

			must(t, os.RemoveAll(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0", "bin")))
			mustContain(t, "doctor", f.run(t, "doctor").output(), "alpha@1.0.0")
		})
	}
}

func TestUpdateAllSkipsALinkedPluginDirectory(t *testing.T) {
	f := newCLIFixture(t, false)
	plugins := filepath.Join(f.shared, "plugin")
	for _, name := range []string{"alpha", "beta"} {
		source := strings.Replace(alphaPlugin, `name="alpha"`, `name="`+name+`"`, 1)
		newer := filepath.Join(f.root, name+".lua")
		must(t, os.WriteFile(newer, []byte(strings.Replace(source, "0.0.1", "0.0.2", 1)), 0644))
		f.writePlugin(t, name, source+"\nPLUGIN.updateUrl = \""+filepath.ToSlash(newer)+"\"\n")
	}
	checkout := filepath.Join(f.root, "checkout")
	link := filepath.Join(plugins, "alpha")
	must(t, os.Rename(link, checkout))
	linkDirectory(t, checkout, link)

	out := f.run(t, "update", "--all").mustSucceed(t, "update --all").output()
	mustContain(t, "update --all", out, "plugin, its directory is a link")
	if !env.IsDirSymlink(link) {
		t.Error("update --all replaced the link to the checkout")
	}
	mustContain(t, "checkout", readFile(t, filepath.Join(checkout, "main.lua")), "0.0.1")
	mustContain(t, "beta", readFile(t, filepath.Join(plugins, "beta", "main.lua")), "0.0.2")
}

func TestUpdateRefusesALinkedPluginDirectory(t *testing.T) {
	newerSource := strings.Replace(alphaPlugin, "0.0.1", "0.0.2", 1)

	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *cliFixture) (pluginSource string, requests *atomic.Int32)
	}{
		{
			name: "updateUrl",
			setup: func(t *testing.T, f *cliFixture) (string, *atomic.Int32) {
				newer := filepath.Join(f.root, "alpha.lua")
				must(t, os.WriteFile(newer, []byte(newerSource), 0644))
				return alphaPlugin + "\nPLUGIN.updateUrl = \"" + filepath.ToSlash(newer) + "\"\n", nil
			},
		},
		{
			name: "registry",
			setup: func(t *testing.T, f *cliFixture) (string, *atomic.Int32) {
				var requests atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					switch r.URL.Path {
					case "/alpha.json":
						_, _ = fmt.Fprintf(w, `{"name":"alpha","version":"0.0.2","downloadUrl":"http://%s/alpha.lua"}`, r.Host)
					case "/alpha.lua":
						_, _ = fmt.Fprint(w, newerSource)
					default:
						http.NotFound(w, r)
					}
				}))
				t.Cleanup(srv.Close)
				f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
				return alphaPlugin, &requests
			},
		},
		{
			name: "manifestUrl",
			setup: func(t *testing.T, f *cliFixture) (string, *atomic.Int32) {
				var requests atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					switch r.URL.Path {
					case "/manifest.json":
						_, _ = fmt.Fprintf(w, `{"name":"alpha","version":"0.0.2","downloadUrl":"http://%s/alpha.lua"}`, r.Host)
					case "/alpha.lua":
						_, _ = fmt.Fprint(w, newerSource)
					default:
						http.NotFound(w, r)
					}
				}))
				t.Cleanup(srv.Close)
				f.writeUserConfig(t, "registry:\n  address: "+srv.URL+"\n")
				return alphaPlugin + "\nPLUGIN.manifestUrl = \"" + srv.URL + "/manifest.json\"\n", &requests
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			source, requests := tc.setup(t, f)
			f.writePlugin(t, "alpha", source)

			checkout := filepath.Join(f.root, "checkout")
			link := filepath.Join(f.shared, "plugin", "alpha")
			must(t, os.Rename(link, checkout))
			linkDirectory(t, checkout, link)

			out := f.run(t, "update", "alpha").mustFail(t, "update alpha").output()
			mustContain(t, "update alpha", out, "alpha plugin not updated", link, "is a link")
			if !env.IsDirSymlink(link) {
				t.Error("update alpha replaced the link to the checkout")
			}
			if requests != nil && requests.Load() != 0 {
				t.Errorf("update alpha made %d request(s) for a linked plugin", requests.Load())
			}
			mustContain(t, "checkout", readFile(t, filepath.Join(checkout, "main.lua")), "0.0.1")

			edited := strings.Replace(source, `version="1.0.0"`, `version="1.0.1-dev"`, 1)
			must(t, os.WriteFile(filepath.Join(checkout, "main.lua"), []byte(edited), 0644))
			mustContain(t, "linked checkout", readFile(t, filepath.Join(link, "main.lua")), "1.0.1-dev")
		})
	}
}
