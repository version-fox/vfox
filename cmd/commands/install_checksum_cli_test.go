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
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #1068: every checksum that PreInstall returns is compared, for a local file too,
// and a mismatch shows both digests.
func TestInstallVerifiesEveryChecksum(t *testing.T) {
	content := []byte("the bytes of a tool\n")
	sha256Sum, sha512Sum, md5Sum := sha256.Sum256(content), sha512.Sum512(content), md5.Sum(content)
	goodSha256 := hex.EncodeToString(sha256Sum[:])
	goodSha512 := hex.EncodeToString(sha512Sum[:])
	goodMd5 := hex.EncodeToString(md5Sum[:])
	badSha256, badSha512 := strings.Repeat("0", 64), strings.Repeat("0", 128)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	const (
		remote = iota
		localFile
		localDir
	)
	tests := []struct {
		name     string
		source   int
		addition bool
		fields   string // of the PreInstall result, next to url
		// What a mismatch prints. Empty when the install succeeds.
		algorithm, expected, actual string
		receipt                     string // the checksum the receipt records
	}{
		{name: "remote, all match", fields: fmt.Sprintf("sha256=%q, sha512=%q, md5=%q", goodSha256, goodSha512, goodMd5), receipt: "sha256:" + goodSha256},
		{name: "remote, wrong sha256", fields: fmt.Sprintf("sha256=%q", badSha256), algorithm: "sha256", expected: badSha256, actual: goodSha256},
		{name: "remote, right md5 and wrong sha512", fields: fmt.Sprintf("md5=%q, sha512=%q", goodMd5, badSha512), algorithm: "sha512", expected: badSha512, actual: goodSha512},
		{name: "local file, right sha256", source: localFile, fields: fmt.Sprintf("sha256=%q", goodSha256), receipt: "sha256:" + goodSha256},
		{name: "local file, no checksum", source: localFile},
		{name: "local file, wrong sha256", source: localFile, fields: fmt.Sprintf("sha256=%q", badSha256), algorithm: "sha256", expected: badSha256, actual: goodSha256},
		{name: "local file, right sha256 and wrong sha512", source: localFile, fields: fmt.Sprintf("sha256=%q, sha512=%q", goodSha256, badSha512), algorithm: "sha512", expected: badSha512, actual: goodSha512},
		{name: "local file as an addition, wrong sha256", source: localFile, addition: true, fields: fmt.Sprintf("sha256=%q", badSha256), algorithm: "sha256", expected: badSha256, actual: goodSha256},
		// Nothing was compared, so the receipt does not name a digest.
		{name: "local directory, checksum ignored", source: localDir, fields: fmt.Sprintf("sha256=%q", badSha256)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			local := filepath.Join(f.root, "local", "tool.bin")
			must(t, os.MkdirAll(filepath.Dir(local), 0755))
			must(t, os.WriteFile(local, content, 0644))
			source := srv.URL + "/tool.bin"
			switch tt.source {
			case localFile:
				source = local
			case localDir:
				source = filepath.Dir(local)
			}
			item := fmt.Sprintf("url=%q, %s", filepath.ToSlash(source), tt.fields)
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
			if tt.algorithm == "" {
				res.mustSucceed(t, "install")
				if !exists(filepath.Join(versionDir, "beta-1.0.0", "tool.bin")) {
					t.Error("the tool was not installed")
				}
				receipt, err := os.ReadFile(filepath.Join(versionDir, ".vfox-receipt.json"))
				must(t, err)
				if tt.receipt != "" {
					mustContain(t, "receipt", string(receipt), fmt.Sprintf("%q: %q", "checksum", tt.receipt))
				} else if strings.Contains(string(receipt), `"checksum"`) {
					t.Errorf("the receipt names a checksum that was not compared:\n%s", receipt)
				}
				return
			}

			res.mustFail(t, "install")
			mustContain(t, "install", res.output(),
				"Checksum error: "+tt.algorithm+" does not match.",
				"expected: "+tt.expected, "actual:   "+tt.actual,
				"checksum error", "failed to install beta")
			if exists(versionDir) {
				t.Error("a version directory was left behind")
			}
			if tt.source == localFile && !exists(local) {
				t.Error("the local file is gone after it was refused")
			}
		})
	}
}

// Local sources are moved, and a failed install removes what was moved. So an addition
// that is refused must not cost the main package's local source.
func TestInstallKeepsLocalSourcesWhenAnAdditionIsRefused(t *testing.T) {
	content := []byte("the bytes of a tool\n")
	sum := sha256.Sum256(content)
	goodSha256 := hex.EncodeToString(sum[:])
	badSha256, badSha512 := strings.Repeat("0", 64), strings.Repeat("0", 128)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	additions := []struct {
		name   string
		url    string // relative to the directory of the local sources, unless remote
		fields string
		want   string
	}{
		{name: "local, wrong sha256", url: "extra.bin", fields: fmt.Sprintf("sha256=%q", badSha256), want: "Checksum error: sha256 does not match."},
		{name: "local, missing", url: "missing.bin", want: "failed to move file"},
		{name: "remote, right sha256 and wrong sha512", url: srv.URL + "/extra.bin", fields: fmt.Sprintf("sha256=%q, sha512=%q", goodSha256, badSha512), want: "Checksum error: sha512 does not match."},
	}
	for _, mainSource := range []string{"main/tool.bin", "main"} {
		for _, tt := range additions {
			t.Run(mainSource+", addition "+tt.name, func(t *testing.T) {
				f := newCLIFixtureWithoutRegistryGuard(t, false)
				local := filepath.Join(f.root, "local")
				tool, extra := filepath.Join(local, "main", "tool.bin"), filepath.Join(local, "extra.bin")
				must(t, os.MkdirAll(filepath.Dir(tool), 0755))
				must(t, os.WriteFile(tool, content, 0644))
				must(t, os.WriteFile(extra, content, 0644))
				url := tt.url
				if !strings.HasPrefix(url, "http://") {
					url = filepath.ToSlash(filepath.Join(local, url))
				}
				f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, addition={{name="extra", version="1.0.0", url=%q, %s}}} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(filepath.Join(local, mainSource)), url, tt.fields))

				res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
				mustContain(t, "install", res.output(), tt.want, "failed to install beta")
				if exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0")) {
					t.Error("a version directory was left behind")
				}
				for _, path := range []string{tool, extra} {
					if !exists(path) {
						t.Errorf("the failed install removed %s", path)
					}
				}
			})
		}
	}
}
