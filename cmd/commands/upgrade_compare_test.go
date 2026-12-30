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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
)

// A mirror or a stale "latest" answer can name a release older than the
// running one. The upgrade must stop before asking for permission or
// downloading, instead of installing the older tag.
func TestUpgradeRefusesOlderLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/version-fox/vfox/releases/latest" {
			t.Errorf("unexpected upgrade request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"tag_name":"v0.0.1"}`)
	}))
	defer srv.Close()
	f := newEmptyCLIFixture(t, false)
	f.writeUserConfig(t, "github:\n  baseUrl: "+srv.URL+"\n")
	for key, value := range f.environ() {
		t.Setenv(key, value)
	}
	t.Chdir(f.work)
	err := upgradeForPlatform("linux", "amd64", func() error {
		t.Fatal("upgrade must stop before requesting permission")
		return nil
	})
	exitCoder, ok := err.(cli.ExitCoder)
	if !ok || exitCoder.ExitCode() != 0 || !strings.Contains(err.Error(), "not downgrading") {
		t.Fatalf("upgrade error = %v, want exit 0 refusing a downgrade", err)
	}
}
