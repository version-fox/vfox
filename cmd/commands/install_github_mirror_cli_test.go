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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// #1070: vfox fetches the archives of plugins on github.com through github.baseUrl.
func TestInstallFetchesGitHubArchivesFromMirror(t *testing.T) {
	const (
		asset       = "/acme/tool/releases/download/v1/tool.bin"
		githubAsset = "https://github.com" + asset
		secretQuery = "?X-Amz-Signature=SECRETSIG&token=SECRETTOKEN"
		credentials = `headers={authorization="Bearer secret-token", ["Proxy-Authorization"]="Basic secret-proxy", Cookie="session=secret-cookie", ["X-Plugin"]="beta"}`
	)
	content := []byte("the bytes of a tool\n")
	sum := sha256.Sum256(content)
	goodSum, badSum := hex.EncodeToString(sum[:]), strings.Repeat("0", 64)
	checksum := func(sum string) string { return fmt.Sprintf("sha256=%q", sum) }

	tests := []struct {
		name string
		// The mirror is at this path of the test server. Without one github.baseUrl is
		// unset, and the server is the proxy, so it sees what goes to github.com.
		base     string
		url      string // a leading "/" stands for the test server
		fields   string // of the PreInstall result, next to url
		addition bool
		requests []string // "METHOD target" of everything that reached the server
		// Whether the credentials of the plugin reached the server.
		credentials bool
		want        []string // what the failure prints. Empty when the install succeeds.
	}{
		{name: "path proxy", base: "/https://github.com", url: githubAsset, fields: checksum(goodSum), requests: []string{"GET /https://github.com" + asset}},
		{name: "host mirror with a trailing slash", base: "/", url: githubAsset, fields: checksum(goodSum), requests: []string{"GET " + asset}},
		{name: "addition", base: "/ok", url: githubAsset, fields: checksum(goodSum), addition: true, requests: []string{"GET /ok" + asset}},
		{name: "other bytes", base: "/ok", url: githubAsset, fields: checksum(badSum), requests: []string{"GET /ok" + asset}, want: []string{"Checksum error: sha256 does not match.", "actual:   " + goodSum}},
		{name: "not on the mirror", base: "/missing", url: githubAsset, fields: checksum(goodSum), requests: []string{"GET /missing" + asset}, want: []string{"source file not found: ", "/missing" + asset}},
		{name: "secrets in the query", base: "/missing", url: githubAsset + secretQuery, fields: checksum(goodSum), requests: []string{"GET /missing" + asset + secretQuery}, want: []string{"source file not found: ", "/missing" + asset}},
		{name: "another host", base: "/ok", url: "/files/tool.bin", fields: checksum(goodSum), requests: []string{"GET /files/tool.bin"}, credentials: true},
		{name: "a mirror of the plugin", base: "/ok", url: "/own/" + githubAsset, fields: checksum(goodSum), requests: []string{"GET /own/" + githubAsset}, credentials: true},
		{name: "no mirror", url: githubAsset, fields: checksum(goodSum), requests: []string{"CONNECT github.com:443"}, want: []string{"failed to download"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var requests []string
			var headers []http.Header
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requests = append(requests, r.Method+" "+r.RequestURI)
				headers = append(headers, r.Header.Clone())
				mu.Unlock()
				switch {
				case r.Method == http.MethodConnect:
					w.WriteHeader(http.StatusBadGateway)
				case strings.HasPrefix(r.URL.Path, "/missing/"):
					http.NotFound(w, r)
				default:
					_, _ = w.Write(content)
				}
			}))
			defer srv.Close()

			f := newCLIFixtureWithoutRegistryGuard(t, false)
			if tt.base != "" {
				f.writeUserConfig(t, fmt.Sprintf("github:\n  baseUrl: %q\n", srv.URL+tt.base))
			} else {
				f.writeUserConfig(t, fmt.Sprintf("proxy:\n  enable: true\n  url: %q\n", srv.URL))
			}
			source := tt.url
			if strings.HasPrefix(source, "/") {
				source = srv.URL + source
			}
			item := fmt.Sprintf("url=%q, %s, %s", source, tt.fields, credentials)
			if tt.addition {
				item = fmt.Sprintf("addition={{name=\"extra\", version=\"1.0.0\", %s}}", item)
			}
			f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, %s} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, item))
			versionDir := filepath.Join(f.shared, "cache", "beta", "v-1.0.0")

			res := f.run(t, "install", "-y", "beta@1.0.0")

			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(requests, tt.requests) {
				t.Errorf("requests = %q, want %q\n%s", requests, tt.requests, res.output())
			}
			for _, header := range headers {
				if tt.base == "" {
					continue // a CONNECT carries no headers of the plugin
				}
				if got := header.Get("X-Plugin"); got != "beta" {
					t.Errorf("X-Plugin = %q, want the header of the plugin", got)
				}
				for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie"} {
					if got := header.Get(name) != ""; got != tt.credentials {
						t.Errorf("%s was sent = %v, want %v", name, got, tt.credentials)
					}
				}
			}
			if len(tt.want) > 0 {
				res.mustFail(t, "install")
				mustContain(t, "install", res.output(), tt.want...)
				mustNotContain(t, "install", res.output(), "SECRETSIG", "SECRETTOKEN")
				if exists(versionDir) {
					t.Error("a version directory was left behind")
				}
				return
			}
			res.mustSucceed(t, "install")
			receipt, err := os.ReadFile(filepath.Join(versionDir, ".vfox-receipt.json"))
			must(t, err)
			mustContain(t, "receipt", string(receipt), fmt.Sprintf("%q: %q", "url", source), fmt.Sprintf("%q: %q", "checksum", "sha256:"+goodSum))
		})
	}
}
