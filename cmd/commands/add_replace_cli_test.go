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
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/env"
)

// alphaPluginVersion is the alpha plugin of the fixture (0.0.1) in another version.
func alphaPluginVersion(version string) string {
	return strings.Replace(alphaPlugin, `version="0.0.1"`, fmt.Sprintf("version=%q", version), 1)
}

// newReplaceFixture has alpha@1.0.0 installed and alpha@2.0.0 linked. The first
// is selected globally and in the project, and has the alias lts.
func newReplaceFixture(t *testing.T) *cliFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.run(t, "link", "alpha@2.0.0", f.external(t, "alphatool")).mustSucceed(t, "link")
	f.run(t, "alias", "set", "alpha", "lts", "1.0.0").mustSucceed(t, "alias set")
	f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g")
	f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p")
	return f
}

func (f *cliFixture) pluginFile(name string) string {
	return filepath.Join(f.shared, "plugin", name, "main.lua")
}

func (f *cliFixture) writeSource(t *testing.T, content string) string {
	t.Helper()
	zipPath := filepath.Join(t.TempDir(), "source.zip")
	writePluginZip(t, zipPath, map[string]string{"main.lua": content})
	return zipPath
}

// mustKeepAlpha checks that everything newReplaceFixture set up is still there,
// and that no backup of a plugin is left.
func (f *cliFixture) mustKeepAlpha(t *testing.T) {
	t.Helper()
	mustContain(t, "list", f.run(t, "list", "alpha").mustSucceed(t, "list").output(), "1.0.0 [alias: lts]", "2.0.0")
	for _, dir := range []string{f.userHome, f.work} {
		mustContain(t, "selection in "+dir, readFile(t, filepath.Join(dir, ".vfox.toml")), `alpha = "1.0.0"`)
	}
	mustContain(t, "current", f.run(t, "current", "alpha").mustSucceed(t, "current").output(), "1.0.0")
	if backup := filepath.Join(f.shared, "plugin", "alpha-bak"); exists(backup) {
		t.Errorf("%s is left", backup)
	}
}

func TestAddReplacesAPluginThatLoads(t *testing.T) {
	for label, version := range map[string]string{"older": "0.0.0", "equal": "0.0.1", "newer": "0.1.0"} {
		t.Run(label, func(t *testing.T) {
			f := newReplaceFixture(t)
			cache := filepath.Join(f.shared, "plugin", "alpha", ".available.cache")
			must(t, os.WriteFile(cache, []byte("stale"), 0644))
			replacement := alphaPluginVersion(version) + "-- replacement\n"

			out := pterm.RemoveColorFromString(f.run(t, "add", "--replace", "--source", f.writeSource(t, replacement), "alpha").mustSucceed(t, "add --replace").output())
			mustContain(t, "add --replace", out, "Replacing alpha plugin 0.0.1 with "+version+". Installed versions are kept.", "Add alpha plugin successfully!")

			if got := readFile(t, f.pluginFile("alpha")); got != replacement {
				t.Errorf("plugin = %q, want the replacement", got)
			}
			if exists(cache) {
				t.Error("the Available cache of the old plugin is left")
			}
			f.mustKeepAlpha(t)
		})
	}

	t.Run("name taken from the source", func(t *testing.T) {
		f := newReplaceFixture(t)
		out := pterm.RemoveColorFromString(f.run(t, "add", "--replace", "--source", f.writeSource(t, alphaPluginVersion("0.0.0"))).mustSucceed(t, "add --replace without a name").output())
		mustContain(t, "add --replace", out, "Replacing alpha plugin 0.0.1 with 0.0.0.")
		f.mustKeepAlpha(t)
	})

	t.Run("alias", func(t *testing.T) {
		f := newReplaceFixture(t)
		f.run(t, "add", "--source", f.writeSource(t, alphaPlugin), "--alias", "other").mustSucceed(t, "add --alias")
		out := pterm.RemoveColorFromString(f.run(t, "add", "--replace", "--source", f.writeSource(t, alphaPluginVersion("0.0.2")), "--alias", "Other").mustSucceed(t, "add --replace --alias").output())
		mustContain(t, "add --replace --alias", out, "Replacing other plugin 0.0.1 with 0.0.2.")
		mustContain(t, "other", readFile(t, f.pluginFile("other")), `version="0.0.2"`)
		mustContain(t, "alpha", readFile(t, f.pluginFile("alpha")), `version="0.0.1"`)
		f.mustKeepAlpha(t)
	})

	t.Run("legacy file names are recorded again", func(t *testing.T) {
		f := newReplaceFixture(t)
		record := filepath.Join(f.userHome, ".legacy_filenames")
		reads := alphaPlugin + "PLUGIN.legacyFilenames = {\".alpha-version\"}\n"
		f.run(t, "add", "--replace", "--source", f.writeSource(t, reads), "alpha").mustSucceed(t, "add --replace")
		mustContain(t, "record", readFile(t, record), "alpha")
		f.run(t, "add", "--replace", "--source", f.writeSource(t, alphaPlugin), "alpha").mustSucceed(t, "add --replace again")
		mustNotContain(t, "record", readFile(t, record), "alpha")
	})
}

func TestAddReplacesWithTheRegistryCopy(t *testing.T) {
	replacement := alphaPluginVersion("0.0.0")
	for _, tc := range []struct {
		name, sha256 string
		replaced     bool
	}{
		{name: "without a checksum", replaced: true},
		{name: "matching checksum", sha256: fmt.Sprintf("%x", sha256.Sum256([]byte(replacement))), replaced: true},
		{name: "wrong checksum", sha256: strings.Repeat("0", 64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var srv *httptest.Server
			srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/alpha.json":
					fmt.Fprintf(w, `{"name":"alpha","version":"0.0.0","downloadUrl":%q,"sha256":%q}`, srv.URL+"/alpha.lua", tc.sha256)
				case "/alpha.lua":
					fmt.Fprint(w, replacement)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			f := newReplaceFixture(t)
			f.run(t, "config", "registry.address", srv.URL).mustSucceed(t, "config")

			r := f.run(t, "add", "--replace", "alpha")
			want := alphaPlugin
			if tc.replaced {
				r.mustSucceed(t, "add --replace alpha")
				mustContain(t, "add --replace alpha", pterm.RemoveColorFromString(r.output()), "Replacing alpha plugin 0.0.1 with 0.0.0.")
				want = replacement
			} else {
				r.mustFail(t, "add --replace alpha")
				mustContain(t, "add --replace alpha", r.output(), "sha256")
			}
			if got := readFile(t, f.pluginFile("alpha")); got != want {
				t.Errorf("plugin = %q, want %q", got, want)
			}
			f.mustKeepAlpha(t)
		})
	}
}

func TestAddKeepsAPluginThatLoads(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{name: "source does not load", source: "PLUGIN = {", want: "validate wrapper failed"},
		{name: "source needs a newer vfox", source: strings.Replace(alphaPlugin, `minRuntimeVersion="0.0.0"`, `minRuntimeVersion="999.0.0"`, 1), want: "not compatible with current vfox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplaceFixture(t)
			out := pterm.RemoveColorFromString(f.run(t, "add", "--replace", "--source", f.writeSource(t, tc.source), "alpha").mustFail(t, "add --replace").output())
			mustContain(t, "add --replace", out, tc.want)
			if got := readFile(t, f.pluginFile("alpha")); got != alphaPlugin {
				t.Errorf("plugin = %q, want the one that was there", got)
			}
			f.mustKeepAlpha(t)
		})
	}

	t.Run("download fails", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()
		f := newReplaceFixture(t)
		f.run(t, "add", "--replace", "--source", srv.URL+"/alpha.zip", "alpha").mustFail(t, "add --replace")
		if got := readFile(t, f.pluginFile("alpha")); got != alphaPlugin {
			t.Errorf("plugin = %q, want the one that was there", got)
		}
		f.mustKeepAlpha(t)
	})

	t.Run("without --replace", func(t *testing.T) {
		f := newReplaceFixture(t)
		source := f.writeSource(t, alphaPluginVersion("0.0.2"))
		for _, args := range [][]string{{"add", "alpha"}, {"add", "--source", source}, {"add", "--source", source, "alpha"}} {
			out := pterm.RemoveColorFromString(f.run(t, args...).mustFail(t, strings.Join(args, " ")).output())
			mustContain(t, strings.Join(args, " "), out, "plugin named alpha already exists", "--replace")
		}
		if got := readFile(t, f.pluginFile("alpha")); got != alphaPlugin {
			t.Errorf("plugin = %q, want the one that was there", got)
		}
		f.mustKeepAlpha(t)
	})

	t.Run("several names", func(t *testing.T) {
		f := newReplaceFixture(t)
		out := pterm.RemoveColorFromString(f.run(t, "add", "--replace", "alpha", "plain").mustFail(t, "add --replace alpha plain").output())
		mustContain(t, "add --replace alpha plain", out, "--replace apply to one plugin")
		f.mustKeepAlpha(t)
	})
}

func TestAddDoesNotReplaceALink(t *testing.T) {
	for label, plugin := range map[string]string{"loads": alphaPlugin, "does not load": "PLUGIN = {"} {
		t.Run(label, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.writePlugin(t, "alpha", plugin)
			link, checkout := filepath.Join(f.shared, "plugin", "alpha"), filepath.Join(f.root, "checkout")
			must(t, os.Rename(link, checkout))
			linkDirectory(t, checkout, link)
			source := f.writeSource(t, alphaPluginVersion("0.0.2"))

			// The flag would not help here, so it is not suggested.
			out := pterm.RemoveColorFromString(f.run(t, "add", "--source", source, "alpha").mustFail(t, "add").output())
			mustContain(t, "add", out, "plugin named alpha already exists")
			mustNotContain(t, "add", out, "--replace")

			out = pterm.RemoveColorFromString(f.run(t, "add", "--replace", "--source", source, "alpha").mustFail(t, "add --replace").output())
			mustContain(t, "add --replace", out, "plugin named alpha already exists", link, "link")

			if !env.IsDirSymlink(link) {
				t.Error("add replaced the link")
			}
			if got := readFile(t, filepath.Join(checkout, "main.lua")); got != plugin {
				t.Errorf("plugin in the checkout = %q, want the one that was there", got)
			}
		})
	}
}

func TestAddReplaceWhenThereIsNothingThatLoads(t *testing.T) {
	for _, args := range [][]string{{"add"}, {"add", "--replace"}} {
		t.Run(strings.Join(args, " ")+" over a plugin that does not load", func(t *testing.T) {
			f := newReplaceFixture(t)
			f.writePlugin(t, "alpha", "PLUGIN = {")
			args := append(args, "--source", f.writeSource(t, alphaPluginVersion("0.0.2")), "alpha")
			out := pterm.RemoveColorFromString(f.run(t, args...).mustSucceed(t, strings.Join(args, " ")).output())
			mustContain(t, "add", out, "The installed alpha plugin does not load, replacing it. The installed versions are kept.")
			mustContain(t, "plugin", readFile(t, f.pluginFile("alpha")), `version="0.0.2"`)
			f.mustKeepAlpha(t)
		})
	}

	t.Run("no plugin of that name", func(t *testing.T) {
		f := newCLIFixture(t, false)
		out := pterm.RemoveColorFromString(f.run(t, "add", "--replace", "--source", f.writeSource(t, alphaPlugin), "beta").mustSucceed(t, "add --replace").output())
		mustContain(t, "add --replace", out, "Add beta plugin successfully!")
		mustNotContain(t, "add --replace", out, "Replacing", "replacing")
		if !exists(f.pluginFile("beta")) {
			t.Error("beta is not added")
		}
	})
}
