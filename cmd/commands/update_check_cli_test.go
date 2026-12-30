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
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// updateCheckRegistry has a newer alpha, the same plain, a gamma, and answers
// for broken with an error, and has a needsnew for a later vfox. A request for
// anything but a manifest fails the test, a check downloads no plugin, and so
// does one for dev, the linked plugin.
func updateCheckRegistry(t *testing.T) *httptest.Server {
	t.Helper()
	versions := map[string]string{
		"/alpha.json":          "0.0.2",
		"/plain.json":          "0.0.1",
		"/gamma.json":          "0.3.0",
		"/elsewhere/away.json": "0.0.3",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, ".json") {
			t.Errorf("update --check requested %s", r.URL.Path)
		}
		if r.URL.Path == "/dev.json" {
			t.Error("update --check looked up the linked plugin dev")
		}
		if r.URL.Path == "/needsnew.json" {
			_, _ = fmt.Fprint(w, `{"name":"needsnew","version":"1.1.0","minRuntimeVersion":"99.0.0"}`)
			return
		}
		if r.URL.Path == "/broken.json" {
			http.Error(w, "broken", http.StatusInternalServerError)
			return
		}
		version, ok := versions[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimSuffix(filepath.Base(r.URL.Path), ".json")
		_, _ = fmt.Fprintf(w, `{"name":%q,"version":%q,"downloadUrl":"http://%s/%s.zip"}`, name, version, r.Host, name)
	}))
	t.Cleanup(server.Close)
	return server
}

func pluginNamed(name, extra string) string {
	return strings.Replace(plainPlugin, `name="plain"`, `name="`+name+`"`, 1) + extra + "\n"
}

// snapshot is every file below dir with its content.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	must(t, filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files[path] = readFile(t, path)
		}
		return err
	}))
	return files
}

// mustHaveRow checks for a line made of these columns.
func mustHaveRow(t *testing.T, output string, columns ...string) {
	t.Helper()
	for i, column := range columns {
		columns[i] = regexp.QuoteMeta(column)
	}
	if row := `(?m)^` + strings.Join(columns, ` {4,}`) + `\r?$`; !regexp.MustCompile(row).MatchString(output) {
		t.Errorf("no row %s in:\n%s", row, output)
	}
}

func TestUpdateCheckAllShowsEachPluginAndChangesNothing(t *testing.T) {
	registry := updateCheckRegistry(t)
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeUserConfig(t, "registry:\n  address: "+registry.URL+"\n")
	f.writePlugin(t, "away", pluginNamed("away", `PLUGIN.manifestUrl = "`+registry.URL+`/elsewhere/away.json"`))
	f.writePlugin(t, "direct", pluginNamed("direct", `PLUGIN.updateUrl = "`+registry.URL+`/direct.zip"`))
	f.writePlugin(t, "gamma", "PLUGIN = {")
	f.writePlugin(t, "lost", "PLUGIN = {")
	f.writePlugin(t, "nowhere", pluginNamed("nowhere", ""))
	checkout := filepath.Join(f.root, "checkout")
	must(t, os.MkdirAll(checkout, 0755))
	must(t, os.WriteFile(filepath.Join(checkout, "main.lua"), []byte(pluginNamed("dev", "")), 0644))
	link := filepath.Join(f.shared, "plugin", "dev")
	linkDirectory(t, checkout, link)
	plugins := filepath.Join(f.shared, "plugin")
	before := snapshot(t, plugins)

	out := f.run(t, "update", "--check", "--all").mustSucceed(t, "update --check --all").stdout

	mustHaveRow(t, out, "alpha", "0.0.1", "-> 0.0.2")
	mustHaveRow(t, out, "plain", "0.0.1", "latest")
	mustHaveRow(t, out, "away", "0.0.1", "-> 0.0.3")
	mustHaveRow(t, out, "direct", "0.0.1", "cannot check: no manifest (updateUrl)")
	mustHaveRow(t, out, "dev", "0.0.1", "skipped: its directory is a link")
	mustHaveRow(t, out, "gamma", "unknown", "-> 0.3.0")
	mustHaveRow(t, out, "lost", "unknown", "cannot check: not in the registry and no manifestUrl")
	mustHaveRow(t, out, "nowhere", "0.0.1", "cannot check: not in the registry and no manifestUrl")

	after := snapshot(t, plugins)
	if len(after) != len(before) {
		t.Errorf("update --check left %d plugin files, want %d", len(after), len(before))
	}
	for path, content := range before {
		if after[path] != content {
			t.Errorf("update --check changed %s", path)
		}
	}
	if !env.IsDirSymlink(link) {
		t.Error("update --check replaced the link to the checkout")
	}
}

func TestUpdateCheckOnePlugin(t *testing.T) {
	registry := updateCheckRegistry(t)
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeUserConfig(t, "registry:\n  address: "+registry.URL+"\n")

	out := f.run(t, "update", "--check", "alpha").mustSucceed(t, "update --check alpha").stdout
	mustHaveRow(t, out, "alpha", "0.0.1", "-> 0.0.2")
	mustNotContain(t, "update --check alpha", out, "plain")
	mustContain(t, "alpha", readFile(t, filepath.Join(f.shared, "plugin", "alpha", "main.lua")), "0.0.1")

	r := f.run(t, "update", "--check", "nosuchplugin").mustFail(t, "update --check nosuchplugin")
	mustContain(t, "stderr", r.stderr, "nosuchplugin plugin not installed")
	r = f.run(t, "update", "--check").mustFail(t, "update --check")
	mustContain(t, "stderr", r.stderr, "invalid arguments")
	r = f.run(t, "update", "--check", "--all", "alpha").mustFail(t, "update --check --all alpha")
	mustContain(t, "stderr", r.stderr, "usage: vfox update")
}

func TestUpdateCheckGoesOnAfterAFailedLookup(t *testing.T) {
	registry := updateCheckRegistry(t)
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeUserConfig(t, "registry:\n  address: "+registry.URL+"\n")
	f.writePlugin(t, "broken", pluginNamed("broken", ""))

	r := f.run(t, "update", "--check", "--all").mustFail(t, "update --check --all")

	if r.code != 1 {
		t.Errorf("exit status = %d, want 1", r.code)
	}
	mustHaveRow(t, r.stdout, "alpha", "0.0.1", "-> 0.0.2")
	mustHaveRow(t, r.stdout, "broken", "0.0.1", "check failed: fetch manifest error, status code: 500")
	mustHaveRow(t, r.stdout, "plain", "0.0.1", "latest")
}

func TestUpdateCheckShowsAnIncompatiblePluginInPlainText(t *testing.T) {
	registry := updateCheckRegistry(t)
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeUserConfig(t, "registry:\n  address: "+registry.URL+"\n")
	f.writePlugin(t, "needsnew", pluginNamed("needsnew", ""))

	r := f.run(t, "update", "--check", "needsnew").mustFail(t, "update --check needsnew")

	mustHaveRow(t, r.stdout, "needsnew", "0.0.1", "check failed: this plugin is not compatible with current vfox (>= 99.0.0), please upgrade vfox version to latest")
}
