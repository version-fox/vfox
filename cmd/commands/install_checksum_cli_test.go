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
	"archive/tar"
	"bytes"
	"compress/gzip"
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

	"github.com/version-fox/vfox/internal/env"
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

// Local sources are moved, and a failed install removes the version directory. So it
// has to put them back first.
func TestInstallPutsLocalSourcesBackWhenItFails(t *testing.T) {
	content := []byte("the bytes of a tool\n")
	sum := sha256.Sum256(content)
	goodSha256 := hex.EncodeToString(sum[:])
	badSha256, badSha512 := strings.Repeat("0", 64), strings.Repeat("0", 128)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	badSum := fmt.Sprintf("sha256=%q", badSha256)
	const addition = `{name="extra", version="1.0.0", url=%s, %s}`
	tests := []struct {
		name      string
		additions string // Lua; dir is the directory of the local sources, path that of the main package
		post      string // the body of PostInstall
		want      string
	}{
		{name: "local addition, wrong sha256", additions: fmt.Sprintf(addition, `dir .. "/add/extra.bin"`, badSum), want: "Checksum error: sha256 does not match."},
		{name: "local addition, missing", additions: fmt.Sprintf(addition, `dir .. "/missing.bin"`, ""), want: "failed to move file"},
		{name: "remote addition, right sha256 and wrong sha512", additions: fmt.Sprintf(addition, fmt.Sprintf("%q", srv.URL+"/extra.bin"), fmt.Sprintf("sha256=%q, sha512=%q", goodSha256, badSha512)), want: "Checksum error: sha512 does not match."},
		{name: "a main file as the addition, wrong sha256", additions: fmt.Sprintf(addition, `path .. "/tool.bin"`, badSum), want: "Checksum error: sha256 does not match."},
		{name: "addition out of another one, wrong sha256", additions: `{name="a", version="1.0.0", url=dir .. "/add"}, ` + fmt.Sprintf(addition, `path .. "/../add-a-1.0.0/extra.bin"`, badSum), want: "Checksum error: sha256 does not match."},
		{name: "third addition missing", additions: `{name="a", version="1.0.0", url=dir .. "/add"}, {name="b", version="1.0.0", url=path .. "/../add-a-1.0.0/extra.bin"}, ` + fmt.Sprintf(addition, `path .. "/missing"`, ""), want: "failed to move file"},
		{name: "PostInstall fails", additions: `{name="a", version="1.0.0", url=dir .. "/add"}, ` + fmt.Sprintf(addition, `path .. "/tool.bin"`, ""), post: `error("no luck")`, want: "no luck"},
	}
	for _, mainSource := range []string{"main/tool.bin", "main"} {
		for _, tt := range tests {
			t.Run(mainSource+", "+tt.name, func(t *testing.T) {
				f := newCLIFixtureWithoutRegistryGuard(t, false)
				local := filepath.Join(f.root, "local")
				tool, extra := filepath.Join(local, "main", "tool.bin"), filepath.Join(local, "add", "extra.bin")
				for _, path := range []string{tool, extra} {
					must(t, os.MkdirAll(filepath.Dir(path), 0755))
					must(t, os.WriteFile(path, content, 0644))
				}
				f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local dir = %q
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx)
	local path = ctx.installPathFor(ctx.version)
	return {version=ctx.version, url=dir .. "/%s", addition={%s}}
end
function PLUGIN:PostInstall(ctx) %s end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(local), mainSource, tt.additions, tt.post))

				res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
				mustContain(t, "install", res.output(), tt.want, "failed to install beta")
				if exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0")) {
					t.Error("a version directory was left behind")
				}
				for _, path := range []string{tool, extra} {
					if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, content) {
						t.Errorf("the failed install did not leave %s as it was: %q, %v", path, got, err)
					}
				}
			})
		}
	}
}

// What cannot be put back is kept in the version directory, by the next install too.
func TestInstallKeepsALocalSourceItCannotPutBack(t *testing.T) {
	tests := []struct {
		name, post string
		kept       string // where the source is, below the version directory
		replaced   bool   // there is another file at its old path
	}{
		{name: "another file at the old path", post: `local f = io.open(tool, "w"); f:write("new"); f:close()`, kept: "beta-1.0.0/tool.bin", replaced: true},
		{name: "renamed by PostInstall", post: `os.rename(ctx.sdkInfo.beta.path .. "/tool.bin", ctx.sdkInfo.beta.path .. "/renamed")`, kept: "beta-1.0.0/renamed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			tool := filepath.Join(f.root, "local", "tool.bin")
			must(t, os.MkdirAll(filepath.Dir(tool), 0755))
			must(t, os.WriteFile(tool, []byte("old"), 0644))
			f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local tool = %q
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=tool} end
function PLUGIN:PostInstall(ctx) %s; error("no luck") end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(tool), tt.post))
			versionDir := filepath.Join(f.shared, "cache", "beta", "v-1.0.0")

			for _, want := range []string{"no luck", "still holds local files"} {
				res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
				mustContain(t, "install", res.output(), want, "could not move", filepath.Join(versionDir, "beta-1.0.0", "tool.bin"))
				if got, err := os.ReadFile(filepath.Join(versionDir, tt.kept)); err != nil || string(got) != "old" {
					t.Errorf("the source was not kept: %q, %v", got, err)
				}
				if got, _ := os.ReadFile(tool); tt.replaced && string(got) != "new" {
					t.Errorf("the file at the old path was replaced: %q", got)
				}
			}

			// With the directory out of the way the version can be tried again.
			must(t, os.RemoveAll(versionDir))
			must(t, os.WriteFile(tool, []byte("old"), 0644))
			res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
			mustContain(t, "install", res.output(), "no luck")
		})
	}
}

// An addition can be taken out of the main package. It is moved like any other local
// source and its checksums hold.
func TestInstallTakesAnAdditionOutOfTheMainPackage(t *testing.T) {
	content := []byte("the bytes of a tool\n")
	sum := sha256.Sum256(content)
	goodSha256, badSha256 := hex.EncodeToString(sum[:]), strings.Repeat("0", 64)

	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"main/tool.bin", "main/extras/extra.bin"} {
		must(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content))}))
		_, err := tw.Write(content)
		must(t, err)
	}
	must(t, tw.Close())
	must(t, gz.Close())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive.Bytes())
	}))
	defer srv.Close()

	const inside = `ctx.installPathFor(ctx.version) .. `
	additions := []struct {
		name    string
		url     string // a Lua expression; linked is a link to the main package's folder
		fields  string
		want    string // what a refused install prints
		receipt string // the checksum the receipt records
	}{
		{name: "directory", url: inside + `"/extras"`},
		{name: "directory, checksum ignored", url: inside + `"/extras"`, fields: fmt.Sprintf("sha256=%q", badSha256)},
		{name: "directory through a link", url: `linked .. "/extras"`},
		{name: "file, right sha256", url: inside + `"/extras/extra.bin"`, fields: fmt.Sprintf("sha256=%q", goodSha256), receipt: "sha256:" + goodSha256},
		{name: "file, wrong sha256", url: inside + `"/extras/extra.bin"`, fields: fmt.Sprintf("sha256=%q", badSha256), want: "Checksum error: sha256 does not match."},
		{name: "file through a link, wrong sha256", url: `linked .. "/extras/extra.bin"`, fields: fmt.Sprintf("sha256=%q", badSha256), want: "Checksum error: sha256 does not match."},
		{name: "missing", url: inside + `"/missing"`, want: "failed to move file"},
	}
	for _, mainSource := range []string{"local directory", "archive"} {
		for _, tt := range additions {
			t.Run(mainSource+", addition "+tt.name, func(t *testing.T) {
				f := newCLIFixtureWithoutRegistryGuard(t, false)
				local := filepath.Join(f.root, "local")
				tool, other := filepath.Join(local, "main", "tool.bin"), filepath.Join(local, "other.bin")
				must(t, os.MkdirAll(filepath.Join(local, "main", "extras"), 0755))
				must(t, os.WriteFile(tool, content, 0644))
				must(t, os.WriteFile(filepath.Join(local, "main", "extras", "extra.bin"), content, 0644))
				must(t, os.WriteFile(other, content, 0644))
				source := srv.URL + "/main.tar.gz"
				if mainSource == "local directory" {
					source = filepath.ToSlash(filepath.Join(local, "main"))
				}
				versionDir := filepath.Join(f.shared, "cache", "beta", "v-1.0.0")
				linked := filepath.Join(f.root, "linked")
				if strings.HasPrefix(tt.url, "linked") {
					// A junction is made to a directory that exists; the install makes it again.
					target := filepath.Join(versionDir, "beta-1.0.0")
					must(t, os.MkdirAll(target, 0755))
					must(t, env.CreateDirSymlink(target, linked))
					must(t, os.RemoveAll(versionDir))
				}
				f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local linked = %q
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, addition={{name="other", version="1.0.0", url=%q}, {name="extra", version="1.0.0", url=%s, %s}}} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(linked), source, filepath.ToSlash(other), tt.url, tt.fields))

				res := f.run(t, "install", "-y", "beta@1.0.0")
				if tt.want != "" {
					res.mustFail(t, "install")
					mustContain(t, "install", res.output(), tt.want, "failed to install beta")
					if exists(versionDir) {
						t.Error("a version directory was left behind")
					}
					for _, path := range []string{tool, filepath.Join(local, "main", "extras", "extra.bin"), other} {
						if !exists(path) {
							t.Errorf("the failed install removed %s", path)
						}
					}
					return
				}
				res.mustSucceed(t, "install")
				for _, path := range []string{"beta-1.0.0/tool.bin", "add-other-1.0.0/other.bin", "add-extra-1.0.0/extra.bin"} {
					if !exists(filepath.Join(versionDir, path)) {
						t.Errorf("%s was not installed", path)
					}
				}
				if exists(filepath.Join(versionDir, "beta-1.0.0", "extras", "extra.bin")) {
					t.Error("the addition was not moved out of the main package")
				}
				receipt, err := os.ReadFile(filepath.Join(versionDir, ".vfox-receipt.json"))
				must(t, err)
				if tt.receipt != "" {
					mustContain(t, "receipt", string(receipt), fmt.Sprintf("%q: %q", "checksum", tt.receipt))
				} else if strings.Contains(string(receipt), `"checksum"`) {
					t.Errorf("the receipt names a checksum that was not compared:\n%s", receipt)
				}
			})
		}
	}
}
