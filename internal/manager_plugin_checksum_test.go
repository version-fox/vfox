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
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/sdk"
)

func zipPlugin(t *testing.T, source string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entry, err := zw.Create("main.lua")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(source)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// checksumFixture serves a registry whose demo manifest records the given
// sha256, and a GitHub mirror that answers the manifest's downloadUrl with served.
func checksumFixture(t *testing.T, sha256 string, served []byte) *managerFixture {
	t.Helper()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/files/demo.zip" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(served)
	}))
	t.Cleanup(mirror.Close)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/demo.json" {
			http.NotFound(w, r)
			return
		}
		manifest := map[string]string{
			"name":        "demo",
			"version":     "2.0.0",
			"downloadUrl": "https://github.com/files/demo.zip",
		}
		if sha256 != "" {
			manifest["sha256"] = sha256
		}
		_ = json.NewEncoder(w).Encode(manifest)
	}))
	t.Cleanup(registry.Close)

	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		GitHub:   &config.GitHub{BaseURL: mirror.URL},
		Proxy:    config.EmptyProxy,
		Registry: &config.Registry{Address: registry.URL},
	}
	return f
}

func assertChecksumMismatch(t *testing.T, err error, recorded string, served []byte) {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want a checksum mismatch")
	}
	for _, want := range []string{"checksum mismatch", "demo", recorded, sha256Hex(served)} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want it to contain %q", err, want)
		}
	}
}

func TestAddChecksManifestSha256(t *testing.T) {
	recorded := zipPlugin(t, fmt.Sprintf(updateTestPlugin, "2.0.0", ""))
	replaced := zipPlugin(t, fmt.Sprintf(updateTestPlugin, "2.0.0", `, homepage="replaced"`))
	cases := map[string]struct {
		sha256   string
		served   []byte
		mismatch bool
	}{
		"matching":            {sha256: sha256Hex(recorded), served: recorded},
		"matching upper case": {sha256: strings.ToUpper(sha256Hex(recorded)), served: recorded},
		"not recorded":        {served: replaced},
		"replaced zip":        {sha256: sha256Hex(recorded), served: replaced, mismatch: true},
		// The error is the mismatch and not a failure to unpack.
		"not a zip": {sha256: sha256Hex(recorded), served: []byte("not a zip"), mismatch: true},
	}
	adds := map[string]func(f *managerFixture) error{
		"Add": func(f *managerFixture) error {
			_, err := f.Add("demo", "", "")
			return err
		},
		// "vfox install" adds a missing plugin this way.
		"LookupSdkWithInstall": func(f *managerFixture) error {
			_, err := f.LookupSdkWithInstall("demo", true)
			return err
		},
	}
	for method, add := range adds {
		for name, c := range cases {
			t.Run(method+"/"+name, func(t *testing.T) {
				f := checksumFixture(t, c.sha256, c.served)
				err := add(f)
				if !c.mismatch {
					if err != nil {
						t.Fatalf("%s() error = %v", method, err)
					}
					if got := pluginDirs(t, f); len(got) != 1 || got[0] != "demo" {
						t.Fatalf("plugin home holds %v, want demo", got)
					}
					return
				}
				assertChecksumMismatch(t, err, c.sha256, c.served)
				if got := pluginDirs(t, f); len(got) != 0 {
					t.Fatalf("plugin home holds %v, want it empty", got)
				}
				left, err := filepath.Glob(filepath.Join(f.meta.User.Temp, "vfox-*"))
				if err != nil {
					t.Fatal(err)
				}
				if len(left) != 0 {
					t.Fatalf("%s() left %v behind", method, left)
				}
			})
		}
	}
}

func TestUpdateChecksManifestSha256(t *testing.T) {
	recorded := zipPlugin(t, fmt.Sprintf(updateTestPlugin, "2.0.0", ""))
	replaced := zipPlugin(t, fmt.Sprintf(updateTestPlugin, "2.0.0", `, homepage="replaced"`))
	cases := map[string]struct {
		sha256      string
		served      []byte
		manifestUrl bool
		mismatch    bool
	}{
		"matching":                  {sha256: sha256Hex(recorded), served: recorded},
		"not recorded":              {served: replaced},
		"replaced zip":              {sha256: sha256Hex(recorded), served: replaced, mismatch: true},
		"manifestUrl, matching":     {sha256: sha256Hex(recorded), served: recorded, manifestUrl: true},
		"manifestUrl, replaced zip": {sha256: sha256Hex(recorded), served: replaced, manifestUrl: true, mismatch: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := checksumFixture(t, c.sha256, c.served)
			var manifestUrl string
			if c.manifestUrl {
				// The registry answers 404, so the plugin's own manifest is used.
				registry := f.RuntimeEnvContext.UserConfig.Registry
				manifestUrl = fmt.Sprintf(`, manifestUrl="%s/demo.json"`, registry.Address)
				registry.Address += "/missing"
			}
			pluginDir := filepath.Join(f.meta.Shared.Plugins, "demo")
			if err := os.MkdirAll(pluginDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), fmt.Appendf(nil, updateTestPlugin, "0.0.1", manifestUrl), 0644); err != nil {
				t.Fatal(err)
			}

			err := f.Update("demo")
			want := "2.0.0"
			if c.mismatch {
				assertChecksumMismatch(t, err, c.sha256, c.served)
				want = "0.0.1"
			} else if err != nil {
				t.Fatalf("Update() error = %v", err)
			}
			if got := pluginDirs(t, f); len(got) != 1 || got[0] != "demo" {
				t.Fatalf("plugin home holds %v, want demo", got)
			}
			// Load the plugin again from the plugin home.
			f.Close()
			f.openSdks = make(map[string]sdk.Sdk)
			source, err := f.LookupSdk("demo")
			if err != nil {
				t.Fatalf("LookupSdk() error = %v", err)
			}
			if got := source.Metadata().PluginMetadata.Version; got != want {
				t.Fatalf("installed plugin version = %s, want %s", got, want)
			}
		})
	}
}

// A plugin's own updateUrl is used before the registry, so there is no manifest
// to check the download against.
func TestUpdateFromUpdateUrlIgnoresManifestSha256(t *testing.T) {
	served := zipPlugin(t, fmt.Sprintf(updateTestPlugin, "2.0.0", ""))
	f := checksumFixture(t, strings.Repeat("0", 64), served)
	pluginDir := filepath.Join(f.meta.Shared.Plugins, "demo")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	updateUrl := fmt.Sprintf(`, updateUrl="%s/files/demo.zip"`, f.RuntimeEnvContext.UserConfig.GitHub.BaseURL)
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), fmt.Appendf(nil, updateTestPlugin, "0.0.1", updateUrl), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.Update("demo"); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
}
