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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateAllExitStatus(t *testing.T) {
	updatedPlain := strings.Replace(plainPlugin, `version="0.0.1"`, `version="0.0.2"`, 1)
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/partial/plain.json", "/full/plain.json":
			fmt.Fprintf(w, `{"name":"plain","version":"0.0.2","downloadUrl":%q}`, "http://"+r.Host+"/plain.lua")
		case "/full/alpha.json":
			fmt.Fprint(w, `{"name":"alpha","version":"0.0.1"}`)
		case "/plain.lua":
			fmt.Fprint(w, updatedPlain)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(registry.Close)

	fixture := func(t *testing.T, registryPath string) *cliFixture {
		t.Helper()
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writeUserConfig(t, "registry:\n  address: "+registry.URL+registryPath+"\n")
		return f
	}
	checkUpdated := func(t *testing.T, f *cliFixture) {
		t.Helper()
		contents, err := os.ReadFile(filepath.Join(f.shared, "plugin", "plain", "main.lua"))
		must(t, err)
		mustContain(t, "installed plain plugin", string(contents), `version="0.0.2"`)
	}

	t.Run("all fail", func(t *testing.T) {
		f := fixture(t, "/missing")
		res := f.runProcess(t, "update", "--all").mustFail(t, "update --all")
		mustContain(t, "stderr", res.stderr,
			"Update plugin(alpha) failed: alpha plugin not support update",
			"Update plugin(plain) failed: plain plugin not support update",
			"failed to update plugins: alpha, plain")
		mustNotContain(t, "stdout", res.stdout, "Update plugin(")
	})

	t.Run("partial failure still updates later plugin", func(t *testing.T) {
		f := fixture(t, "/partial")
		res := f.runProcess(t, "update", "--all").mustFail(t, "update --all")
		mustContain(t, "stderr", res.stderr, "Update plugin(alpha) failed:", "failed to update plugin: alpha")
		mustNotContain(t, "stderr", res.stderr, "Update plugin(plain) failed:")
		mustNotContain(t, "stdout", res.stdout, "Update plugin(")
		checkUpdated(t, f)
	})

	t.Run("all succeed", func(t *testing.T) {
		f := fixture(t, "/full")
		res := f.runProcess(t, "update", "--all").mustSucceed(t, "update --all")
		if res.stderr != "" {
			t.Errorf("unexpected stderr: %q", res.stderr)
		}
		checkUpdated(t, f)
	})

	t.Run("single failure", func(t *testing.T) {
		f := fixture(t, "/missing")
		res := f.runProcess(t, "update", "alpha").mustFail(t, "update alpha")
		mustContain(t, "stderr", res.stderr, "alpha plugin not support update")
		mustNotContain(t, "stderr", res.stderr, "failed to update plugin")
	})
}
