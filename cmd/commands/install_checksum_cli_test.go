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
	"archive/tar"
	"bytes"
	"cmp"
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
	"sync/atomic"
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

// A failed install leaves nothing behind that is in the way of the next one, whatever
// PostInstall did to the local source. The only copy of a source is never deleted.
func TestInstallCanBeTriedAgainAfterPostInstallFailed(t *testing.T) {
	const inVersionDir = `ctx.sdkInfo.beta.path .. "/tool.tar"`
	tests := []struct {
		name, post string
		kept       string // where the source is, below the kept directory
		old        string // what is at the old path after the failure
	}{
		{name: "nothing", old: "old"},
		{name: "unpacked and removed the source", post: `local f = io.open(ctx.sdkInfo.beta.path .. "/tool.bin", "w"); f:write("unpacked"); f:close(); os.remove(` + inVersionDir + `)`},
		{name: "wrote the old path", post: `local f = io.open(source, "w"); f:write("new"); f:close()`, kept: "tool.tar", old: "new"},
		{name: "renamed the source", post: `os.rename(` + inVersionDir + `, ctx.sdkInfo.beta.path .. "/renamed")`, kept: "renamed"},
		{name: "renamed the source and put another file there", post: `os.rename(` + inVersionDir + `, ctx.sdkInfo.beta.path .. "/renamed"); local f = io.open(` + inVersionDir + `, "w"); f:write("new"); f:close()`, kept: "renamed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			source, failed := filepath.Join(f.root, "local", "tool.tar"), filepath.Join(f.root, "failed")
			must(t, os.MkdirAll(filepath.Dir(source), 0755))
			// PreInstall makes the file, and PostInstall fails the first time.
			f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local source, failed = %q, %q
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx)
	local f = io.open(source, "w"); f:write("old"); f:close()
	return {version=ctx.version, url=source}
end
function PLUGIN:PostInstall(ctx)
	local f = io.open(failed)
	if f then f:close() end
	if f or ctx.sdkInfo.beta.version ~= "1.0.0" then return end
	f = io.open(failed, "w"); f:close()
	%s
	error("no luck")
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(source), filepath.ToSlash(failed), tt.post))
			sdkDir := filepath.Join(f.shared, "cache", "beta")

			res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
			mustContain(t, "install", res.output(), "no luck", "failed to install beta")
			if got, _ := os.ReadFile(source); string(got) != tt.old {
				t.Errorf("%q is at the old path, want %q", got, tt.old)
			}
			for _, name := range []string{"v-1.0.0", ".v-1.0.0.installing"} {
				if exists(filepath.Join(sdkDir, name)) {
					t.Errorf("the failed install left %s", name)
				}
			}
			if out := f.run(t, "doctor").output(); strings.Contains(out, "beta@1.0.0") {
				t.Errorf("doctor reports the version that is not there:\n%s", out)
			}

			// Uninstalling the last version removes the directory of the SDK, unless
			// it holds such files.
			f.run(t, "install", "-y", "beta@2.0.0").mustSucceed(t, "install another version")
			f.run(t, "uninstall", "beta@2.0.0").mustSucceed(t, "uninstall")
			kept, err := filepath.Glob(filepath.Join(sdkDir, "kept-1.0.0-*", "v-1.0.0"))
			must(t, err)
			if tt.kept == "" {
				if len(kept) != 0 || strings.Contains(res.output(), "kept in") {
					t.Errorf("%v was kept, although there was nothing to keep:\n%s", kept, res.output())
				}
			} else if len(kept) != 1 {
				t.Errorf("%v was kept, want one directory", kept)
			} else {
				mustContain(t, "install", res.output(), "were kept in "+kept[0], filepath.Join("beta-1.0.0", tt.kept)+" was not moved back to "+filepath.ToSlash(source))
				if got, err := os.ReadFile(filepath.Join(kept[0], "beta-1.0.0", tt.kept)); err != nil || string(got) != "old" {
					t.Errorf("the source was not kept: %q, %v", got, err)
				}
			}

			f.run(t, "install", "-y", "beta@1.0.0").mustSucceed(t, "the next install")
			if !exists(filepath.Join(sdkDir, "v-1.0.0", "beta-1.0.0", "tool.tar")) {
				t.Error("the next install did not install the file")
			}
		})
	}
}

// A source that PostInstall renamed is kept, also when PostInstall changed it afterwards.
func TestInstallKeepsASourceThatPostInstallRenamedAndChanged(t *testing.T) {
	for name, source := range map[string]string{"directory": "local", "single file": "local/tool"} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			must(t, os.MkdirAll(filepath.Join(f.root, "local"), 0755))
			must(t, os.WriteFile(filepath.Join(f.root, "local", "tool"), []byte("original\n"), 0644))
			f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q} end
function PLUGIN:PostInstall(ctx)
	local p = ctx.sdkInfo.beta.path
	os.rename(p .. "/tool", p .. "/renamed")
	local f = io.open(p .. "/renamed", "a")
	f:write("patched\n")
	f:close()
	error("build failed")
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(filepath.Join(f.root, source))))

			res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
			mustContain(t, "install", res.output(), "build failed", "were kept in ")
			kept, err := filepath.Glob(filepath.Join(f.shared, "cache", "beta", "kept-1.0.0-*", "v-1.0.0", "beta-1.0.0", "renamed"))
			must(t, err)
			if len(kept) != 1 {
				t.Fatalf("%v was kept, want one file:\n%s", kept, res.output())
			}
			if got, err := os.ReadFile(kept[0]); err != nil || string(got) != "original\npatched\n" {
				t.Errorf("the source was not kept: %q, %v", got, err)
			}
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
	archiveSum := sha256.Sum256(archive.Bytes())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive.Bytes())
	}))
	defer srv.Close()

	const inside = `ctx.installPathFor(ctx.version) .. `
	additions := []struct {
		name     string
		url      string // a Lua expression; linked is a link to the main package's folder
		fields   string
		want     string // what a refused install prints
		required string // the same with security.requireChecksum on, where it differs
		receipt  string // the checksum the receipt records
	}{
		{name: "directory", url: inside + `"/extras"`},
		{name: "directory, checksum ignored", url: inside + `"/extras"`, fields: fmt.Sprintf("sha256=%q", badSha256)},
		{name: "directory through a link", url: `linked .. "/extras"`},
		{name: "file, right sha256", url: inside + `"/extras/extra.bin"`, fields: fmt.Sprintf("sha256=%q", goodSha256), receipt: "sha256:" + goodSha256},
		{name: "file, wrong sha256", url: inside + `"/extras/extra.bin"`, fields: fmt.Sprintf("sha256=%q", badSha256), want: "Checksum error: sha256 does not match."},
		{name: "file through a link, wrong sha256", url: `linked .. "/extras/extra.bin"`, fields: fmt.Sprintf("sha256=%q", badSha256), want: "Checksum error: sha256 does not match."},
		// Only the check after the unpack can tell that this is a file.
		{name: "file, no checksum", url: inside + `"/extras/extra.bin"`, required: "extra@1.0.0 comes without a checksum and security.requireChecksum is true"},
		{name: "file through a link to the cache, no checksum", url: `linkedCache .. "/v-1.0.0/beta-1.0.0/extras/extra.bin"`, required: "extra@1.0.0 comes without a checksum and security.requireChecksum is true"},
		{name: "missing", url: inside + `"/missing"`, want: "failed to move file"},
		{name: "missing, next to the version", url: inside + `"/../../v-1.0.0-other/extra.bin"`, want: "failed to move file", required: "(addition extra@1.0.0) comes without a checksum and security.requireChecksum is true: nothing was downloaded"},
	}
	type run struct {
		mainSource string
		required   bool
	}
	for _, r := range []run{{"local directory", false}, {"archive", false}, {"local directory", true}, {"archive", true}} {
		for _, tt := range additions {
			name := r.mainSource + ", addition " + tt.name
			if r.required {
				name += ", checksums required"
			}
			t.Run(name, func(t *testing.T) {
				f := newCLIFixtureWithoutRegistryGuard(t, false)
				local := filepath.Join(f.root, "local")
				tool, other := filepath.Join(local, "main", "tool.bin"), filepath.Join(local, "other.bin")
				must(t, os.MkdirAll(filepath.Join(local, "main", "extras"), 0755))
				must(t, os.WriteFile(tool, content, 0644))
				must(t, os.WriteFile(filepath.Join(local, "main", "extras", "extra.bin"), content, 0644))
				must(t, os.WriteFile(other, content, 0644))
				source, sourceFields, otherFields, checksums := srv.URL+"/main.tar.gz", "", "", 0
				if r.mainSource == "local directory" {
					source = filepath.ToSlash(filepath.Join(local, "main"))
				}
				want := tt.want
				if r.required {
					f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")
					want = cmp.Or(tt.required, tt.want)
					otherFields = fmt.Sprintf("sha256=%q", goodSha256)
					checksums++
					if r.mainSource == "archive" {
						sourceFields = fmt.Sprintf("sha256=%q,", hex.EncodeToString(archiveSum[:]))
						checksums++
					}
				}
				sdkDir := filepath.Join(f.shared, "cache", "beta")
				versionDir := filepath.Join(sdkDir, "v-1.0.0")
				linked := filepath.Join(f.root, "linked")
				linkedCache := filepath.Join(f.root, "linked-cache")
				if strings.HasPrefix(tt.url, "linkedCache") {
					must(t, os.MkdirAll(sdkDir, 0755))
					must(t, env.CreateDirSymlink(sdkDir, linkedCache))
				} else if strings.HasPrefix(tt.url, "linked") {
					// A junction is made to a directory that exists; the install makes it again.
					target := filepath.Join(versionDir, "beta-1.0.0")
					must(t, os.MkdirAll(target, 0755))
					must(t, env.CreateDirSymlink(target, linked))
					must(t, os.RemoveAll(versionDir))
				}
				f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local linked = %q
local linkedCache = %q
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, %s addition={{name="other", version="1.0.0", url=%q, %s}, {name="extra", version="1.0.0", url=%s, %s}}} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(linked), filepath.ToSlash(linkedCache), source, sourceFields, filepath.ToSlash(other), otherFields, tt.url, tt.fields))

				res := f.run(t, "install", "-y", "beta@1.0.0")
				if want != "" {
					res.mustFail(t, "install")
					mustContain(t, "install", res.output(), want, "failed to install beta")
					if r.required && tt.required != "" && !strings.Contains(tt.required, "nothing was downloaded") {
						mustNotContain(t, "install", res.output(), "nothing was downloaded")
					}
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
					checksums++
				}
				if got := strings.Count(string(receipt), `"checksum"`); got != checksums {
					t.Errorf("the receipt names %d checksums, but %d were compared:\n%s", got, checksums, receipt)
				}
			})
		}
	}
}

// #1068: security.requireChecksum refuses installs whose file sources come
// without a checksum, before any download or installation marker is written.
func TestInstallRequireChecksum(t *testing.T) {
	content := []byte("the bytes of a tool\n")
	sum := sha256.Sum256(content)
	goodSha256 := hex.EncodeToString(sum[:])

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	writeBeta := func(t *testing.T, f *cliFixture, body string) {
		t.Helper()
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) %s end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, body))
	}

	t.Run("setting off installs without checksum and warns", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version, url=%q}`, srv.URL+"/tool.bin"))

		res := f.run(t, "install", "-y", "beta@1.0.0").mustSucceed(t, "install")
		mustContain(t, "install", res.output(), "Checksum is not provided, skip verify...")
		if requests.Load() != 1 {
			t.Errorf("server saw %d requests, want 1", requests.Load())
		}
	})

	t.Run("setting on refuses remote source before download or marker", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version, url=%q}`, srv.URL+"/tool.bin"))
		sdkDir := filepath.Join(f.shared, "cache", "beta")

		res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
		mustContain(t, "install", res.output(), "beta@1.0.0", "comes without a checksum", "security.requireChecksum is true", "failed to install beta")
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
		if exists(filepath.Join(sdkDir, "v-1.0.0")) {
			t.Error("a version directory was left behind")
		}
		if exists(filepath.Join(sdkDir, ".v-1.0.0.installing")) {
			t.Error("an installation marker was left behind")
		}
		if downloads, _ := filepath.Glob(filepath.Join(sdkDir, ".download-*")); len(downloads) != 0 {
			t.Errorf("download directories were left behind: %v", downloads)
		}
	})

	t.Run("reinstall leaves existing installation intact when refused", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version == "lts" and "1.0.0" or ctx.version, url=%q}`, srv.URL+"/tool.bin"))
		f.run(t, "install", "-y", "beta@1.0.0").mustSucceed(t, "initial install")
		requests.Store(0)

		f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")
		res := f.run(t, "install", "-y", "--reinstall", "beta@1.0.0").mustFail(t, "reinstall")
		mustContain(t, "reinstall", res.output(), "comes without a checksum", "failed to install beta")
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
		sdkDir := filepath.Join(f.shared, "cache", "beta")
		if !exists(filepath.Join(sdkDir, "v-1.0.0", "beta-1.0.0", "tool.bin")) {
			t.Error("the existing installed version was removed")
		}
		if exists(filepath.Join(sdkDir, ".v-1.0.0.installing")) {
			t.Error("an installation marker was left behind")
		}

		// A plain install that PreInstall resolves to the installed version still reports it installed.
		again := f.run(t, "install", "-y", "beta@lts").mustSucceed(t, "already installed")
		mustContain(t, "already installed", again.output(), "beta@1.0.0 is already installed")
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
	})

	// The file is not there before the main package is, so this is what
	// docs/guides/configuration.md calls the exception.
	t.Run("reinstall with a file out of the main package is refused after the download", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version, url=%q, sha256=%q, addition={{name="extra", version="1.0.0", url=ctx.installPathFor(ctx.version) .. "/tool.bin"}}}`, srv.URL+"/tool.bin", goodSha256))
		f.run(t, "install", "-y", "beta@1.0.0").mustSucceed(t, "initial install")
		requests.Store(0)

		f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")
		res := f.run(t, "install", "-y", "--reinstall", "beta@1.0.0").mustFail(t, "reinstall")
		mustContain(t, "reinstall", res.output(), "extra@1.0.0 comes without a checksum and security.requireChecksum is true", "failed to install beta")
		mustNotContain(t, "reinstall", res.output(), "nothing was downloaded")
		if requests.Load() != 1 {
			t.Errorf("server saw %d requests, want 1", requests.Load())
		}
		for name, want := range map[string]bool{"v-1.0.0": true, ".v-1.0.0.installing": false, ".v-1.0.0.previous": false} {
			if exists(filepath.Join(f.shared, "cache", "beta", name)) != want {
				t.Errorf("after the refused reinstall, %s exists: %v, want %v", name, !want, want)
			}
		}
	})

	t.Run("addition without checksum refuses before downloading main", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version, url=%q, sha256=%q, addition={{name="extra", version="1.0.0", url=%q}}}`,
			srv.URL+"/main.bin", goodSha256, srv.URL+"/extra.bin"))

		res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "install")
		mustContain(t, "install", res.output(), "extra@1.0.0", "comes without a checksum", "failed to install beta")
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
		if exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0")) {
			t.Error("a version directory was left behind")
		}
	})

	t.Run("local file without checksum is refused, directory and url-less item allowed", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")

		localFile := filepath.Join(f.root, "local", "tool.bin")
		must(t, os.MkdirAll(filepath.Dir(localFile), 0755))
		must(t, os.WriteFile(localFile, content, 0644))
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version, url=%q}`, filepath.ToSlash(localFile)))

		res := f.run(t, "install", "-y", "beta@1.0.0").mustFail(t, "local file without checksum")
		mustContain(t, "install", res.output(), "comes without a checksum", "nothing was downloaded", "failed to install beta")
		if !exists(localFile) {
			t.Error("the local file was moved despite refusal")
		}

		// Local directory without checksum succeeds.
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version, url=%q}`, filepath.ToSlash(filepath.Dir(localFile))))
		f.run(t, "install", "-y", "beta@2.0.0").mustSucceed(t, "local directory")

		// Item without url succeeds.
		writeBeta(t, f, `return {version=ctx.version}`)
		f.run(t, "install", "-y", "beta@3.0.0").mustSucceed(t, "item without url")

		// Remote source with valid checksum succeeds.
		writeBeta(t, f, fmt.Sprintf(`return {version=ctx.version, url=%q, sha256=%q}`, srv.URL+"/tool.bin", goodSha256))
		f.run(t, "install", "-y", "beta@4.0.0").mustSucceed(t, "remote with checksum")
	})
}

// #1068: vfox doctor reports sdk.unverified (info) for receipt sources that have
// a url and no checksum, and stays silent for verified sources, url-less sources,
// versions without receipts, and linked versions.
func TestDoctorReportsUnverifiedInstallations(t *testing.T) {
	content := []byte("echo ok\n")
	sum := sha256.Sum256(content)
	goodSha256 := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(content)
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	binCmd := commandFile("betatool")
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local url = %q
local sha = %q
function PLUGIN:Available(ctx) return {{version="1.0.0"}, {version="2.0.0"}, {version="3.0.0"}} end
function PLUGIN:PreInstall(ctx)
	if ctx.version == "1.0.0" then return {version="1.0.0", url=url} end
	if ctx.version == "2.0.0" then return {version="2.0.0", url=url, sha256=sha} end
	return {version="3.0.0"}
end
function PLUGIN:PostInstall(ctx)
	local f = assert(io.open(ctx.sdkInfo.beta.path .. "/" .. %q, "w"))
	f:write("echo ok\n")
	f:close()
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, srv.URL+"/tool.bin", goodSha256, binCmd))

	// 1.0.0: remote url, no checksum -> sdk.unverified
	f.run(t, "install", "-y", "beta@1.0.0").mustSucceed(t, "install unverified")
	// 2.0.0: remote url, valid checksum -> clean
	f.run(t, "install", "-y", "beta@2.0.0").mustSucceed(t, "install verified")
	// 3.0.0: no url -> clean
	f.run(t, "install", "-y", "beta@3.0.0").mustSucceed(t, "install without url")
	for _, ver := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		// Lua writes the command without the executable bit doctor looks for on Unix.
		must(t, os.Chmod(filepath.Join(f.shared, "cache", "beta", "v-"+ver, "beta-"+ver, binCmd), 0755))
	}
	// 4.0.0: no receipt -> sdk.no-receipt only, no sdk.unverified
	f.installOnDisk(t, "beta", "4.0.0", "betatool")
	// linked: linked version -> clean
	external := f.external(t, "betatool")
	f.run(t, "link", "beta@linked", filepath.Join(external, "bin")).mustSucceed(t, "link")

	// Unverified version: text and --json
	r := f.run(t, "doctor", "beta@1.0.0").mustSucceed(t, "doctor unverified")
	mustContain(t, "doctor", r.stdout, "Found 0 errors, 0 warnings and 1 notice.", "info   sdk.unverified  beta@1.0.0", srv.URL+"/tool.bin")

	report := parseDoctor(t, f.run(t, "doctor", "--json", "beta@1.0.0").mustSucceed(t, "doctor --json"))
	if severity, ok := report.find("sdk.unverified"); !ok || severity != "info" || !report.OK {
		t.Errorf("report = %+v, want ok with info sdk.unverified", report)
	}

	// Clean versions: verified, url-less, and linked
	for _, spec := range []string{"beta@2.0.0", "beta@3.0.0", "beta@linked"} {
		out := f.run(t, "doctor", spec).mustSucceed(t, "doctor "+spec).stdout
		mustNotContain(t, "doctor "+spec, out, "sdk.unverified")
	}

	// Version without receipt: sdk.no-receipt, not sdk.unverified
	noReceipt := f.run(t, "doctor", "beta@4.0.0").mustSucceed(t, "doctor no-receipt").stdout
	mustContain(t, "doctor no-receipt", noReceipt, "sdk.no-receipt")
	mustNotContain(t, "doctor no-receipt", noReceipt, "sdk.unverified")

	// --ignore silences sdk.unverified
	ignored := f.run(t, "doctor", "--ignore", "sdk.unverified:beta@1.0.0", "beta@1.0.0").mustSucceed(t, "doctor --ignore")
	mustContain(t, "doctor --ignore", ignored.stdout, "No problems found.", "1 finding ignored", "(ignored)")

	// diagnostics.ignore in config.yaml silences sdk.unverified
	must(t, os.WriteFile(filepath.Join(f.userHome, "config.yaml"), []byte("diagnostics:\n  ignore:\n    - \"sdk.unverified:beta@1.0.0\"\n"), 0644))
	ignoredCfg := f.run(t, "doctor", "beta@1.0.0").mustSucceed(t, "doctor with diagnostics.ignore")
	mustContain(t, "doctor diagnostics.ignore", ignoredCfg.stdout, "No problems found.", "1 finding ignored", "(ignored)")
}
