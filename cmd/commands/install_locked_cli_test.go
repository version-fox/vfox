// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package commands

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func buildTarGz(t *testing.T, files map[string][]byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		must(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content))}))
		_, err := tw.Write(content)
		must(t, err)
	}
	must(t, tw.Close())
	must(t, gz.Close())
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func lockedEntry(name, version, pluginVersion string, sources ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n[[sdk]]\nname = %q\nversion = %q\n%s", name, version, lockedHere)
	if pluginVersion != "" {
		fmt.Fprintf(&b, "plugin = %q\n", name+"@"+pluginVersion)
	}
	for _, s := range sources {
		b.WriteString(s)
	}
	return b.String()
}

func lockedSourceTOML(name, rawURL, checksum string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n[[sdk.platform.source]]\nname = %q\n", name)
	if rawURL != "" {
		fmt.Fprintf(&b, "url = %q\n", rawURL)
	}
	if checksum != "" {
		fmt.Fprintf(&b, "checksum = %q\n", checksum)
	}
	return b.String()
}

// 1. Happy path: --locked --all -y, --locked <sdk>, --locked <sdk>@<version>,
// vfox.toml, mirror URL change, tool options, and vfox.lock never written.
func TestInstallLockedHappyPathAndMirrorURL(t *testing.T) {
	mainArchive, mainSum := buildTarGz(t, map[string][]byte{"pkg/bin/tool": []byte("main-v1\n")})
	extraArchive, extraSum := buildTarGz(t, map[string][]byte{"extra/lib.txt": []byte("extra-v1\n")})

	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/mirror/main.tar.gz":
			_, _ = w.Write(mainArchive)
		case "/mirror/extra.tar.gz":
			_, _ = w.Write(extraArchive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	writeLockedBeta := func(t *testing.T, f *cliFixture, optFile string) {
		t.Helper()
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.2", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.options and ctx.options.flavor then
    local f = assert(io.open(%q, "w"))
    f:write(ctx.options.flavor)
    f:close()
  end
  return {
    version = "1.0.0",
    url = %q,
    sha256 = %q,
    addition = {{name="extra", version="1.0.0", url=%q, sha256=%q}},
  }
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, filepath.ToSlash(optFile), srv.URL+"/mirror/main.tar.gz", mainSum, srv.URL+"/mirror/extra.tar.gz", extraSum))
	}

	// Note: lockfile records a different upstream URL; plugin downloads from mirror URL.
	lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1",
		lockedSourceTOML("beta", "https://upstream.example.com/main.tar.gz", "sha256:"+mainSum),
		lockedSourceTOML("extra", "https://upstream.example.com/extra.tar.gz", "sha256:"+extraSum),
	)

	t.Run("install --locked --all -y with mirror URL and tool options", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		optFile := filepath.Join(f.root, "flavor.txt")
		writeLockedBeta(t, f, optFile)
		f.writeProject(t, `Beta = { version = "1.0.0", flavor = "zts" }`)
		lockFile := filepath.Join(f.work, "vfox.lock")
		must(t, os.WriteFile(lockFile, []byte(lockContent), 0644))
		old := time.Now().Add(-time.Hour).Truncate(time.Second)
		must(t, os.Chtimes(lockFile, old, old))

		f.run(t, "install", "--locked", "--all", "-y").mustSucceed(t, "install --locked --all -y")
		if requests.Load() != 2 {
			t.Errorf("server saw %d requests, want 2", requests.Load())
		}
		if got := readFile(t, optFile); got != "zts" {
			t.Errorf("ctx.options.flavor = %q, want zts", got)
		}
		if !exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "bin", "tool")) {
			t.Error("main runtime was not unpacked")
		}
		if !exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "add-extra-1.0.0", "lib.txt")) {
			t.Error("addition was not unpacked")
		}
		// vfox.lock was never modified.
		info, err := os.Stat(lockFile)
		must(t, err)
		if !info.ModTime().Equal(old) || readFile(t, lockFile) != lockContent {
			t.Error("vfox.lock was modified by install --locked")
		}
		// lock --check passes immediately afterward.
		f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
	})

	for _, tc := range []struct {
		name string
		args []string
		file string
	}{
		{"install --locked <sdk>", []string{"install", "--locked", "beta"}, ".vfox.toml"},
		{"install --locked <sdk>@<locked-version>", []string{"install", "--locked", "beta@1.0.0"}, ".vfox.toml"},
		{"install --locked with vfox.toml", []string{"install", "--locked", "--all", "-y"}, "vfox.toml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests.Store(0)
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			writeLockedBeta(t, f, filepath.Join(f.root, "flavor.txt"))
			must(t, os.WriteFile(filepath.Join(f.work, tc.file), []byte("[tools]\nbeta = \"1.0.0\"\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

			f.run(t, tc.args...).mustSucceed(t, tc.name)
			if requests.Load() != 2 {
				t.Errorf("server saw %d requests, want 2", requests.Load())
			}
			f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
		})
	}
}

// 2. Tampered/rebuilt upstream archive where the plugin updates its checksum to
// follow the rebuilt archive: fails BEFORE unpack, BEFORE PostInstall, and
// leaves NO version directory behind.
func TestInstallLockedRejectsTamperedArchiveBeforeUnpackAndPostInstall(t *testing.T) {
	goodArchive, goodSum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("good-bytes\n")})
	tamperedArchive, tamperedSum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("tampered-bytes\n")})
	goodExtra, goodExtraSum := buildTarGz(t, map[string][]byte{"extra/extra.bin": []byte("good-extra\n")})
	tamperedExtra, tamperedExtraSum := buildTarGz(t, map[string][]byte{"extra/extra.bin": []byte("bad-extra\n")})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good-main.tar.gz":
			_, _ = w.Write(goodArchive)
		case "/tampered-main.tar.gz":
			_, _ = w.Write(tamperedArchive)
		case "/good-extra.tar.gz":
			_, _ = w.Write(goodExtra)
		case "/tampered-extra.tar.gz":
			_, _ = w.Write(tamperedExtra)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name      string
		mainURL   string
		mainSha   string
		extraURL  string
		extraSha  string
		args      []string
		wantLock  string
		wantFound string
	}{
		{
			name:      "tampered main via single arg",
			mainURL:   srv.URL + "/tampered-main.tar.gz",
			mainSha:   tamperedSum, // plugin followed the rebuilt archive
			extraURL:  srv.URL + "/good-extra.tar.gz",
			extraSha:  goodExtraSum,
			args:      []string{"install", "--locked", "beta"},
			wantLock:  goodSum,
			wantFound: tamperedSum,
		},
		{
			name:      "tampered main via --all -y",
			mainURL:   srv.URL + "/tampered-main.tar.gz",
			mainSha:   tamperedSum,
			extraURL:  srv.URL + "/good-extra.tar.gz",
			extraSha:  goodExtraSum,
			args:      []string{"install", "--locked", "--all", "-y"},
			wantLock:  goodSum,
			wantFound: tamperedSum,
		},
		{
			name:      "tampered addition does not unpack main or run PostInstall",
			mainURL:   srv.URL + "/good-main.tar.gz",
			mainSha:   goodSum,
			extraURL:  srv.URL + "/tampered-extra.tar.gz",
			extraSha:  tamperedExtraSum, // plugin followed the rebuilt addition
			args:      []string{"install", "--locked", "beta"},
			wantLock:  goodExtraSum,
			wantFound: tamperedExtraSum,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			postMarker := filepath.Join(f.root, "postinstall.ran")
			f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  return {
    version = "1.0.0",
    url = %q,
    sha256 = %q,
    addition = {{name="extra", version="1.0.0", url=%q, sha256=%q}},
  }
end
function PLUGIN:PostInstall(ctx)
  local f = assert(io.open(%q, "w"))
  f:write("ran\n")
  f:close()
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, tc.mainURL, tc.mainSha, tc.extraURL, tc.extraSha, filepath.ToSlash(postMarker)))
			f.writeProject(t, `beta = "1.0.0"`)
			lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1",
				lockedSourceTOML("beta", srv.URL+"/good-main.tar.gz", "sha256:"+goodSum),
				lockedSourceTOML("extra", srv.URL+"/good-extra.tar.gz", "sha256:"+goodExtraSum),
			)
			must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

			res := f.run(t, tc.args...).mustFail(t, tc.name)
			mustContain(t, "output", res.output(), "vfox.lock", tc.wantLock, tc.wantFound)

			if exists(postMarker) {
				t.Fatal("PostInstall ran despite locked checksum mismatch")
			}
			sdkDir := filepath.Join(f.shared, "cache", "beta")
			for _, name := range []string{"v-1.0.0", ".v-1.0.0.installing"} {
				if exists(filepath.Join(sdkDir, name)) {
					t.Errorf("failed locked install left %s behind", name)
				}
			}
			if downloads, _ := filepath.Glob(filepath.Join(sdkDir, ".download-*")); len(downloads) != 0 {
				t.Errorf("failed locked install left download dirs behind: %v", downloads)
			}
		})
	}
}

// 4 & 5. Pre-download validation failures and multi-tool upfront validation:
// ZERO HTTP requests must be made.
func TestInstallLockedPreCheckFailsBeforeAnyDownload(t *testing.T) {
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("ok\n")})
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	writeDownloadPlugin := func(t *testing.T, f *cliFixture, name string) {
		t.Helper()
		f.writePlugin(t, name, fmt.Sprintf(`PLUGIN = {name=%q, version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, sha256=%q} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, name, srv.URL+"/"+name+".tar.gz", sum))
	}

	validBeta := lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+sum))

	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *cliFixture)
		args  []string
		want  string
	}{
		{
			name: "no .vfox.toml (only .tool-versions)",
			setup: func(t *testing.T, f *cliFixture) {
				must(t, os.WriteFile(filepath.Join(f.work, ".tool-versions"), []byte("beta 1.0.0\n"), 0644))
			},
			args: []string{"install", "--locked", "--all", "-y"},
			want: "There is no .vfox.toml or vfox.toml",
		},
		{
			name: "missing vfox.lock",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`)
			},
			args: []string{"install", "--locked", "--all", "-y"},
			want: "There is no vfox.lock",
		},
		{
			name: "invalid vfox.lock",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte("<<<<<<< HEAD\n"), 0644))
			},
			args: []string{"install", "--locked", "beta"},
			want: "cannot read",
		},
		{
			name: "newer vfox.lock version",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte("version = 2\n"), 0644))
			},
			args: []string{"install", "--locked", "beta"},
			want: "upgrade vfox",
		},
		{
			name: "missing tool entry",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader), 0644))
			},
			args: []string{"install", "--locked", "beta"},
			want: "beta@1.0.0 is not in vfox.lock",
		},
		{
			name: "wrong os/arch",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`)
				other := lockHeader + "\n[[sdk]]\nname = \"beta\"\nversion = \"1.0.0\"\n" + lockedThere
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(other), 0644))
			},
			args: []string{"install", "--locked", "beta"},
			want: "not locked for " + here,
		},
		{
			name: "version mismatch vs .vfox.toml",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "2.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+validBeta), 0644))
			},
			args: []string{"install", "--locked", "beta"},
			want: "version differs from vfox.lock",
		},
		{
			name: "--all tool 2 fails pre-check so tool 1 is not downloaded",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`, `gamma = "1.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+validBeta), 0644))
			},
			args: []string{"install", "--locked", "--all", "-y"},
			want: "gamma@1.0.0 is not in vfox.lock",
		},
		{
			name: "multi-arg tool 2 fails pre-check so tool 1 is not downloaded",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`, `gamma = "1.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+validBeta), 0644))
			},
			args: []string{"install", "--locked", "beta", "gamma"},
			want: "gamma@1.0.0 is not in vfox.lock",
		},
		{
			name: "platform entry without sources",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+lockedEntry("beta", "1.0.0", "")), 0644))
			},
			args: []string{"install", "--locked", "beta"},
			want: "has no sources recorded",
		},
		{
			name: "--all tool 2 has malformed checksum (sha256:) so tool 1 is not downloaded",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`, `gamma = "1.0.0"`)
				badGamma := lockedEntry("gamma", "1.0.0", "0.0.1", lockedSourceTOML("gamma", srv.URL+"/gamma.tar.gz", "sha256:"))
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+validBeta+badGamma), 0644))
			},
			args: []string{"install", "--locked", "--all", "-y"},
			want: "invalid checksum",
		},
		{
			name: "--all tool 2 has malformed checksum without algorithm (deadbeef) so tool 1 is not downloaded",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`, `gamma = "1.0.0"`)
				badGamma := lockedEntry("gamma", "1.0.0", "0.0.1", lockedSourceTOML("gamma", srv.URL+"/gamma.tar.gz", "deadbeef"))
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+validBeta+badGamma), 0644))
			},
			args: []string{"install", "--locked", "--all", "-y"},
			want: "invalid checksum",
		},
		{
			name: "multi-arg tool 2 has unsupported checksum (blake2b:1234) so tool 1 is not downloaded",
			setup: func(t *testing.T, f *cliFixture) {
				f.writeProject(t, `beta = "1.0.0"`, `gamma = "1.0.0"`)
				badGamma := lockedEntry("gamma", "1.0.0", "0.0.1", lockedSourceTOML("gamma", srv.URL+"/gamma.tar.gz", "blake2b:1234"))
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+validBeta+badGamma), 0644))
			},
			args: []string{"install", "--locked", "beta", "gamma"},
			want: "unsupported checksum type",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests.Store(0)
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			writeDownloadPlugin(t, f, "beta")
			writeDownloadPlugin(t, f, "gamma")
			tc.setup(t, f)

			res := f.run(t, tc.args...).mustFail(t, tc.name)
			mustContain(t, "stderr", res.stderr, tc.want)
			if requests.Load() != 0 {
				t.Errorf("server saw %d requests, want 0", requests.Load())
			}
			if exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0")) {
				t.Error("beta@1.0.0 was installed despite pre-check failure")
			}
			if tc.name == "no .vfox.toml (only .tool-versions)" && exists(filepath.Join(f.work, ".vfox.toml")) {
				t.Error(".vfox.toml was created from .tool-versions")
			}
		})
	}
}

// 6. PreInstall resolution checks: wrong version, added addition, dropped
// addition, or missing url when locked checksum exists -> fails BEFORE any
// download.
func TestInstallLockedPreInstallResolutionChecks(t *testing.T) {
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("ok\n")})
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name       string
		preInstall string
		lockEntry  string
		want       string
	}{
		{
			name:       "different version returned",
			preInstall: fmt.Sprintf(`return {version="1.0.1", url=%q, sha256=%q}`, srv.URL+"/a.tar.gz", sum),
			lockEntry:  lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/a.tar.gz", "sha256:"+sum)),
			want:       "differs from the locked version 1.0.0",
		},
		{
			name:       "extra addition returned",
			preInstall: fmt.Sprintf(`return {version="1.0.0", url=%q, sha256=%q, addition={{name="newadd", version="1", url=%q, sha256=%q}}}`, srv.URL+"/a.tar.gz", sum, srv.URL+"/b.tar.gz", sum),
			lockEntry:  lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/a.tar.gz", "sha256:"+sum)),
			want:       `addition "newadd" which is not in vfox.lock`,
		},
		{
			name:       "locked addition dropped",
			preInstall: fmt.Sprintf(`return {version="1.0.0", url=%q, sha256=%q}`, srv.URL+"/a.tar.gz", sum),
			lockEntry: lockedEntry("beta", "1.0.0", "0.0.1",
				lockedSourceTOML("beta", srv.URL+"/a.tar.gz", "sha256:"+sum),
				lockedSourceTOML("extra", srv.URL+"/b.tar.gz", "sha256:"+sum),
			),
			want: "did not return locked source(s) extra",
		},
		{
			name:       "missing url when checksum is locked",
			preInstall: `return {version="1.0.0"}`,
			lockEntry:  lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/a.tar.gz", "sha256:"+sum)),
			want:       "returned no download url",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests.Store(0)
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			postMarker := filepath.Join(f.root, "post.ran")
			f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) %s end
function PLUGIN:PostInstall(ctx) local f = assert(io.open(%q, "w")); f:close() end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, tc.preInstall, filepath.ToSlash(postMarker)))
			f.writeProject(t, `beta = "1.0.0"`)
			must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+tc.lockEntry), 0644))

			res := f.run(t, "install", "--locked", "beta").mustFail(t, tc.name)
			mustContain(t, "output", res.output(), tc.want)
			if requests.Load() != 0 {
				t.Errorf("server saw %d requests, want 0", requests.Load())
			}
			if exists(postMarker) {
				t.Error("PostInstall ran")
			}
			if exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0")) {
				t.Error("version directory was created")
			}
		})
	}
}

// 7. Locked source without checksum emits notice and respects security.requireChecksum.
func TestInstallLockedSourceWithoutChecksum(t *testing.T) {
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("ok\n")})
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	writeNoSumPlugin := func(t *testing.T, f *cliFixture, pluginSha string) {
		t.Helper()
		extraField := ""
		if pluginSha != "" {
			extraField = fmt.Sprintf(", sha256=%q", pluginSha)
		}
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version="1.0.0", url=%q%s} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, srv.URL+"/beta.tar.gz", extraField))
	}

	noSumLock := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", ""))

	t.Run("requireChecksum false succeeds with notice (single arg)", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeNoSumPlugin(t, f, "")
		f.writeProject(t, `beta = "1.0.0"`)
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(noSumLock), 0644))

		res := f.run(t, "install", "--locked", "beta").mustSucceed(t, "install --locked beta")
		mustContain(t, "stderr", res.stderr, "notice:", "has no checksum in vfox.lock")
		if requests.Load() != 1 {
			t.Errorf("server saw %d requests, want 1", requests.Load())
		}
		// Running again is idempotent (already installed, no checksum in lock -> notice, succeeds).
		again := f.run(t, "install", "--locked", "beta").mustSucceed(t, "second install --locked beta")
		mustContain(t, "stderr", again.stderr, "notice:")
		if requests.Load() != 1 {
			t.Errorf("second run sent extra request: %d", requests.Load())
		}
	})

	t.Run("requireChecksum false succeeds with notice (--all -y)", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeNoSumPlugin(t, f, "")
		f.writeProject(t, `beta = "1.0.0"`)
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(noSumLock), 0644))

		res := f.run(t, "install", "--locked", "--all", "-y").mustSucceed(t, "install --locked --all -y")
		mustContain(t, "stderr", res.stderr, "notice:", "has no checksum in vfox.lock")
		if requests.Load() != 1 {
			t.Errorf("server saw %d requests, want 1", requests.Load())
		}
	})

	t.Run("requireChecksum true refuses before download when neither lock nor plugin has checksum", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")
		writeNoSumPlugin(t, f, "")
		f.writeProject(t, `beta = "1.0.0"`)
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(noSumLock), 0644))

		res := f.run(t, "install", "--locked", "beta").mustFail(t, "install --locked with requireChecksum")
		mustContain(t, "output", res.output(), "security.requireChecksum is true", "nothing was downloaded")
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
	})

	t.Run("requireChecksum true succeeds when lock pins checksum even if plugin omits it", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.run(t, "config", "security.requireChecksum", "true").mustSucceed(t, "config")
		writeNoSumPlugin(t, f, "")
		f.writeProject(t, `beta = "1.0.0"`)
		withSumLock := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+sum))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(withSumLock), 0644))

		f.run(t, "install", "--locked", "beta").mustSucceed(t, "install --locked with locked checksum")
		if requests.Load() != 1 {
			t.Errorf("server saw %d requests, want 1", requests.Load())
		}
		// Receipt records the verified locked checksum so lock --check passes.
		f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
	})
}

// 8. Already-installed version without --reinstall: matching receipt passes,
// drifted/missing/unreadable receipt fails naming `vfox install --reinstall --locked`,
// and malformed/unsupported locked checksums fail closed.
func TestInstallLockedAlreadyInstalled(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("unexpected"))
	}))
	defer srv.Close()

	writeNetAlpha := func(t *testing.T, f *cliFixture) {
		t.Helper()
		f.writePlugin(t, "alpha", fmt.Sprintf(`PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, sha256="aaa111"} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, srv.URL+"/alpha.tar.gz"))
	}
	alphaLockWithURL := func(checksum string) string {
		return lockHeader + lockedEntry("alpha", "1.0.0", "0.0.1", lockedSourceTOML("alpha", srv.URL+"/alpha.tar.gz", checksum))
	}
	lockGood := alphaLockWithURL("sha256:aaa111")
	lockUpper := alphaLockWithURL("sha256:AAA111")

	for _, tc := range []struct {
		name       string
		setup      func(t *testing.T, f *cliFixture)
		lockText   string
		wantErr    string
		wantNotice string
	}{
		{
			name: "matching receipt succeeds",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "sha256:aaa111")
			},
			lockText: lockGood,
		},
		{
			name: "matching receipt uppercase hex succeeds",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "sha256:aaa111")
			},
			lockText: lockUpper,
		},
		{
			name: "drifted checksum fails naming --reinstall --locked",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "sha256:bbb222")
			},
			lockText: lockGood,
			wantErr:  "vfox install --reinstall --locked",
		},
		{
			name: "extra source in lock fails naming --reinstall --locked",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "sha256:aaa111")
			},
			lockText: lockHeader + lockedEntry("alpha", "1.0.0", "0.0.1",
				lockedSourceTOML("alpha", srv.URL+"/alpha.tar.gz", "sha256:aaa111"),
				lockedSourceTOML("extra", srv.URL+"/extra.tar.gz", "sha256:ccc333"),
			),
			wantErr: "vfox install --reinstall --locked",
		},
		{
			name: "extra source in receipt fails naming --reinstall --locked",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				receipt := `{"schema":1,"sdk":"alpha","version":"1.0.0","origin":"installed","plugin":{"name":"alpha","version":"0.0.1"},"sources":[{"name":"alpha","checksum":"sha256:aaa111"},{"name":"extra","checksum":"sha256:ccc333"}]}`
				must(t, os.WriteFile(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", ".vfox-receipt.json"), []byte(receipt), 0644))
			},
			lockText: lockGood,
			wantErr:  "vfox install --reinstall --locked",
		},
		{
			name: "missing receipt fails naming --reinstall --locked",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
			},
			lockText: lockGood,
			wantErr:  "vfox install --reinstall --locked",
		},
		{
			name: "corrupt receipt fails naming --reinstall --locked",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				must(t, os.WriteFile(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", ".vfox-receipt.json"), []byte("{not json"), 0644))
			},
			lockText: lockGood,
			wantErr:  "vfox install --reinstall --locked",
		},
		{
			name: "adopted receipt (no sources) prints notice and exits 0 like lock --check",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "doctor --adopt")
			},
			lockText:   lockGood,
			wantNotice: "notice: alpha@1.0.0: not compared, because vfox does not know what it was installed from",
		},
		{
			name: "different checksum algorithm (sha512 in lock, sha256 in receipt) prints notice and exits 0 like lock --check",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "sha256:aaa111")
			},
			lockText:   alphaLockWithURL("sha512:bbb222"),
			wantNotice: "notice: alpha@1.0.0: checksum not compared",
		},
		{
			name: "receipt missing checksum when lock pins one prints notice and exits 0 like lock --check",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "")
			},
			lockText:   lockGood,
			wantNotice: "notice: alpha@1.0.0: checksum not compared",
		},
		{
			name: "malformed empty digest (sha256:) fails closed",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "sha256:aaa111")
			},
			lockText: alphaLockWithURL("sha256:"),
			wantErr:  "invalid checksum",
		},
		{
			name: "malformed checksum without algorithm (deadbeef) fails closed",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "sha256:aaa111")
			},
			lockText: alphaLockWithURL("deadbeef"),
			wantErr:  "invalid checksum",
		},
		{
			name: "unsupported algorithm (blake2b:1234) fails closed even when receipt matches",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.writeAlphaReceipt(t, "1.0.0", "blake2b:1234")
			},
			lockText: alphaLockWithURL("blake2b:1234"),
			wantErr:  "unsupported checksum type",
		},
		{
			name: "unsupported algorithm (blake2b:1234) fails closed even with adopted receipt",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.0.0")
				f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "doctor --adopt")
			},
			lockText: alphaLockWithURL("blake2b:1234"),
			wantErr:  "unsupported checksum type",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, args := range [][]string{{"install", "--locked", "alpha"}, {"install", "--locked", "--all", "-y"}} {
				requests.Store(0)
				f := newCLIFixtureWithoutRegistryGuard(t, false)
				writeNetAlpha(t, f)
				tc.setup(t, f)
				f.writeProject(t, `alpha = "1.0.0"`)
				must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(tc.lockText), 0644))

				res := f.run(t, args...)
				if tc.wantErr != "" {
					res.mustFail(t, tc.name)
					mustContain(t, "stderr", res.stderr, tc.wantErr)
				} else {
					res.mustSucceed(t, tc.name)
					if tc.wantNotice != "" {
						mustContain(t, "stderr", res.stderr, tc.wantNotice)
						mustNotContain(t, "output", res.output(), "differs from vfox.lock")
					}
				}
				if requests.Load() != 0 {
					t.Errorf("server saw %d requests, want 0", requests.Load())
				}
			}
		})
	}
}

// 9. --reinstall --locked: succeeds when bytes match, fails before unpack and
// PostInstall when tampered while leaving existing installation intact.
func TestInstallLockedReinstall(t *testing.T) {
	goodArchive, goodSum := buildTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("clean\n")})
	badArchive, badSum := buildTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("tampered\n")})

	var serveBad atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveBad.Load() {
			_, _ = w.Write(badArchive)
			return
		}
		_, _ = w.Write(goodArchive)
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	postMarker := filepath.Join(f.root, "post.ran")
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local sha = %q
  if os.getenv("TEST_BAD") == "1" then sha = %q end
  return {version="1.0.0", url=%q, sha256=sha}
end
function PLUGIN:PostInstall(ctx)
  local f = assert(io.open(%q, "w"))
  f:write("ran\n")
  f:close()
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, goodSum, badSum, srv.URL+"/beta.tar.gz", filepath.ToSlash(postMarker)))
	f.writeProject(t, `beta = "1.0.0"`)
	lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+goodSum))
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

	// Simulate an existing installation with a drifted receipt and local content.
	toolPath := filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "tool.txt")
	must(t, os.MkdirAll(filepath.Dir(toolPath), 0755))
	must(t, os.WriteFile(toolPath, []byte("existing\n"), 0644))
	driftedReceipt := `{"schema":1,"sdk":"beta","version":"1.0.0","origin":"installed","plugin":{"name":"beta","version":"0.0.1"},"sources":[{"name":"beta","version":"1.0.0","url":"https://example.com/beta.tar.gz","checksum":"sha256:drifted"}]}`
	must(t, os.WriteFile(filepath.Join(f.shared, "cache", "beta", "v-1.0.0", ".vfox-receipt.json"), []byte(driftedReceipt), 0644))

	// Plain --locked fails and points to --reinstall --locked.
	res := f.run(t, "install", "--locked", "beta").mustFail(t, "drifted install --locked")
	mustContain(t, "stderr", res.stderr, "vfox install --reinstall --locked")

	// --reinstall --locked with tampered archive fails before unpack/PostInstall
	// and preserves the existing installation.
	serveBad.Store(true)
	f.env["TEST_BAD"] = "1"
	res = f.run(t, "install", "--reinstall", "--locked", "beta").mustFail(t, "tampered reinstall --locked")
	mustContain(t, "output", res.output(), goodSum, badSum)
	if exists(postMarker) {
		t.Fatal("PostInstall ran during failed --reinstall --locked")
	}
	if got := readFile(t, toolPath); got != "existing\n" {
		t.Fatalf("existing installation changed on failed reinstall: %q", got)
	}

	// --reinstall --locked with valid archive succeeds and replaces the installation.
	serveBad.Store(false)
	f.env["TEST_BAD"] = "0"
	f.run(t, "install", "--reinstall", "--locked", "beta").mustSucceed(t, "valid reinstall --locked")
	if !exists(postMarker) {
		t.Fatal("PostInstall did not run on valid --reinstall --locked")
	}
	if got := readFile(t, toolPath); got != "clean\n" {
		t.Fatalf("reinstalled file = %q, want clean", got)
	}
	f.run(t, "lock", "--check").mustSucceed(t, "lock --check")

	// --reinstall --locked keeps the recorded receipt options (matching plain
	// --reinstall, docs, and AGENTS.md), and only falls back to .vfox.toml when
	// the receipt predates recorded options.
	optOut := filepath.Join(f.root, "reinstall-opt.txt")
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local flavor = (ctx.options and ctx.options.flavor) or "none"
  local f = assert(io.open(%q, "w"))
  f:write(flavor)
  f:close()
  return {version="1.0.0", url=%q, sha256=%q}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(optOut), srv.URL+"/beta.tar.gz", goodSum))
	f.run(t, "uninstall", "beta@1.0.0").mustSucceed(t, "uninstall before options install")
	f.writeProject(t, `beta = { version = "1.0.0", flavor = "full" }`)
	f.run(t, "install", "--locked", "beta").mustSucceed(t, "install --locked with flavor=full")
	if got := readFile(t, optOut); got != "full" {
		t.Fatalf("initial install passed flavor=%q, want full", got)
	}
	f.writeProject(t, `beta = { version = "1.0.0", flavor = "slim" }`)
	f.run(t, "install", "--reinstall", "--locked", "beta").mustSucceed(t, "reinstall --locked keeps recorded options")
	if got := readFile(t, optOut); got != "full" {
		t.Fatalf("reinstall --locked passed flavor=%q, want full from recorded receipt", got)
	}
	// Legacy receipt without an options field falls back to .vfox.toml.
	legacyReceipt := `{"schema":1,"sdk":"beta","version":"1.0.0","origin":"installed","plugin":{"name":"beta","version":"0.0.1"},"sources":[{"name":"beta","version":"1.0.0","url":"https://example.com/beta.tar.gz","checksum":"sha256:drifted"}]}`
	must(t, os.WriteFile(filepath.Join(f.shared, "cache", "beta", "v-1.0.0", ".vfox-receipt.json"), []byte(legacyReceipt), 0644))
	f.run(t, "install", "--reinstall", "--locked", "beta").mustSucceed(t, "reinstall --locked legacy receipt fallback")
	if got := readFile(t, optOut); got != "slim" {
		t.Fatalf("reinstall --locked with legacy receipt passed flavor=%q, want slim from .vfox.toml", got)
	}
}

// Reinstalling with --locked when the main archive matches but an addition is
// tampered must preserve the old installation completely and leave no marker.
func TestInstallLockedReinstallTamperedAdditionPreservesExisting(t *testing.T) {
	mainArchive, mainSum := buildTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("original-main\n")})
	goodExtra, goodExtraSum := buildTarGz(t, map[string][]byte{"extra/lib.txt": []byte("original-extra\n")})
	badExtra, badExtraSum := buildTarGz(t, map[string][]byte{"extra/lib.txt": []byte("tampered-extra\n")})

	var serveBadExtra atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/main.tar.gz":
			_, _ = w.Write(mainArchive)
		case "/extra.tar.gz":
			if serveBadExtra.Load() {
				_, _ = w.Write(badExtra)
				return
			}
			_, _ = w.Write(goodExtra)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	postMarker := filepath.Join(f.root, "post.ran")
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local extraSha = %q
  if os.getenv("TEST_BAD_EXTRA") == "1" then extraSha = %q end
  return {
    version = "1.0.0",
    url = %q,
    sha256 = %q,
    addition = {{name="extra", version="1.0.0", url=%q, sha256=extraSha}},
  }
end
function PLUGIN:PostInstall(ctx)
  local f = assert(io.open(%q, "w"))
  f:write("ran\n")
  f:close()
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, goodExtraSum, badExtraSum, srv.URL+"/main.tar.gz", mainSum, srv.URL+"/extra.tar.gz", filepath.ToSlash(postMarker)))
	f.writeProject(t, `beta = "1.0.0"`)
	lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1",
		lockedSourceTOML("beta", srv.URL+"/main.tar.gz", "sha256:"+mainSum),
		lockedSourceTOML("extra", srv.URL+"/extra.tar.gz", "sha256:"+goodExtraSum),
	)
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

	f.run(t, "install", "--locked", "beta").mustSucceed(t, "initial install --locked")
	must(t, os.Remove(postMarker))
	sdkDir := filepath.Join(f.shared, "cache", "beta")
	mainFile := filepath.Join(sdkDir, "v-1.0.0", "beta-1.0.0", "tool.txt")
	extraFile := filepath.Join(sdkDir, "v-1.0.0", "add-extra-1.0.0", "lib.txt")
	sentinel := filepath.Join(sdkDir, "v-1.0.0", "beta-1.0.0", "sentinel.txt")
	must(t, os.WriteFile(sentinel, []byte("old-install\n"), 0644))

	serveBadExtra.Store(true)
	f.env["TEST_BAD_EXTRA"] = "1"
	res := f.run(t, "install", "--reinstall", "--locked", "beta").mustFail(t, "reinstall --locked with tampered addition")
	mustContain(t, "output", res.output(), "vfox.lock", goodExtraSum, badExtraSum)
	if exists(postMarker) {
		t.Fatal("PostInstall ran despite tampered addition")
	}
	if exists(filepath.Join(sdkDir, ".v-1.0.0.installing")) {
		t.Fatal(".v-1.0.0.installing marker left behind")
	}
	if got := readFile(t, mainFile); got != "original-main\n" {
		t.Fatalf("main file changed: %q", got)
	}
	if got := readFile(t, extraFile); got != "original-extra\n" {
		t.Fatalf("addition file changed: %q", got)
	}
	if got := readFile(t, sentinel); got != "old-install\n" {
		t.Fatalf("sentinel file lost (existing installation was deleted): %q", got)
	}
}

// 10. system and linked versions are skipped with a notice.
func TestInstallLockedSkipsSystemAndLinked(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.run(t, "link", "alpha@1.0.0", f.external(t, "alphatool")).mustSucceed(t, "link")
	f.writeProject(t, `alpha = "1.0.0"`, `plain = "system"`)
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader), 0644))

	res := f.run(t, "install", "--locked", "--all", "-y").mustSucceed(t, "install --locked --all -y")
	mustContain(t, "stderr", res.stderr,
		"Skipped alpha@1.0.0: it is linked, so vfox did not install it.",
		"Skipped plain@system: vfox did not install it.",
	)

	res = f.run(t, "install", "--locked", "alpha", "plain").mustSucceed(t, "install --locked alpha plain")
	mustContain(t, "stderr", res.stderr,
		"Skipped alpha@1.0.0: it is linked, so vfox did not install it.",
		"Skipped plain@system: vfox did not install it.",
	)

	// Reinstall on linked version and system version are both refused.
	reinstallRes := f.run(t, "install", "--locked", "--reinstall", "alpha").mustFail(t, "reinstall linked")
	mustContain(t, "stderr", reinstallRes.stderr, "is linked to")
	reinstallSys := f.run(t, "install", "--locked", "--reinstall", "plain").mustFail(t, "reinstall system")
	mustContain(t, "stderr", reinstallSys.stderr, "vfox use plain@system")

	// If vfox.lock still locks a concrete version while .vfox.toml switched to system, fail.
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockHeader+alphaLocked("1.0.0", "sha256:here")), 0644))
	f.writeProject(t, `alpha = "system"`)
	mismatch := f.run(t, "install", "--locked", "--all", "-y").mustFail(t, "system vs locked version")
	mustContain(t, "stderr", mismatch.stderr, "version differs from vfox.lock")
}

// 11. Refused flags & argument combinations: --as, typed version != locked,
// global/session-only tools, and surplus args.
func TestInstallLockedRefusedFlagsAndArgs(t *testing.T) {
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("ok\n")})
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	availMarker := filepath.Join(f.root, "available.ran")
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) local f = assert(io.open(%q, "w")); f:close(); return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, sha256=%q} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(availMarker), srv.URL+"/beta.tar.gz", sum))
	f.writeProject(t, `beta = "1.0.0"`)
	// Global and session scopes have plain and alpha, NOT in project .vfox.toml.
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nplain = \"1.0.0\"\n"), 0644))
	sessionDir := filepath.Join(f.userHome, "tmp", "test-session")
	must(t, os.MkdirAll(sessionDir, 0755))
	must(t, os.WriteFile(filepath.Join(sessionDir, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+sum))
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"--as combined with --locked", []string{"install", "--locked", "--as", "mycopy", "beta@1.0.0"}, "--locked cannot be combined with --as"},
		{"--all combined with --reinstall", []string{"install", "--locked", "--all", "--reinstall"}, "--reinstall cannot be combined with --all"},
		{"--all combined with --use", []string{"install", "--locked", "--all", "--use"}, "--use cannot be combined with --all"},
		{"--all with extra arg", []string{"install", "--locked", "--all", "beta"}, "usage: vfox install --locked --all"},
		{"typed different version", []string{"install", "--locked", "beta@2.0.0"}, "does not match the version locked in vfox.lock"},
		{"typed v-prefixed different version", []string{"install", "--locked", "beta@v2.0.0"}, "does not match the version locked in vfox.lock"},
		{"typed prefix version", []string{"install", "--locked", "beta@1"}, "does not match the version locked in vfox.lock"},
		{"typed v-prefixed prefix version", []string{"install", "--locked", "beta@v1"}, "does not match the version locked in vfox.lock"},
		{"typed latest", []string{"install", "--locked", "beta@latest"}, "does not match the version locked in vfox.lock"},
		{"typed v-prefixed latest", []string{"install", "--locked", "beta@vlatest"}, "does not match the version locked in vfox.lock"},
		{"typed system", []string{"install", "--locked", "beta@system"}, "vfox use beta@system"},
		{"typed vsystem", []string{"install", "--locked", "beta@vsystem"}, "vfox use beta@system"},
		{"global-only tool", []string{"install", "--locked", "plain"}, "is not in .vfox.toml"},
		{"session-only tool", []string{"install", "--locked", "alpha"}, "is not in .vfox.toml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests.Store(0)
			res := f.run(t, tc.args...).mustFail(t, tc.name)
			mustContain(t, "stderr", res.stderr, tc.want)
			if requests.Load() != 0 {
				t.Errorf("server saw %d requests, want 0", requests.Load())
			}
		})
	}
	if exists(availMarker) {
		t.Error("Available hook was called for beta@latest under --locked")
	}

	// --locked --all -y installs only project tools, NOT global/session tools.
	f.run(t, "install", "--locked", "--all", "-y").mustSucceed(t, "install --locked --all -y")
	if exists(filepath.Join(f.shared, "cache", "plain", "v-1.0.0")) {
		t.Error("global-only tool plain was installed by install --locked --all")
	}
	if exists(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0")) {
		t.Error("session-only tool alpha was installed by install --locked --all")
	}
}

// 12. Without --locked (and with --locked=false), vfox.lock is completely ignored
// and normal install behavior is unchanged.
func TestInstallWithoutLockedIgnoresLockFile(t *testing.T) {
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("ok\n")})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, sha256=%q} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, srv.URL+"/beta.tar.gz", sum))
	f.writeProject(t, `beta = "1.0.0"`)
	// Even a lockfile from a newer vfox version is ignored without --locked.
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte("version = 99\n"), 0644))

	f.run(t, "install", "-y", "beta@1.0.0").mustSucceed(t, "plain install")
	f.run(t, "uninstall", "beta@1.0.0").mustSucceed(t, "uninstall")
	f.run(t, "install", "--locked=false", "--all", "-y").mustSucceed(t, "install --locked=false --all -y")
	if !exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "tool.bin")) {
		t.Error("beta@1.0.0 was not installed")
	}
}

// Verify install --locked works in a read-only project directory (never writes
// next to vfox.lock or .vfox.toml).
func TestInstallLockedReadOnlyProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory chmod does not block writes on Windows")
	}
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("ok\n")})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version="1.0.0", url=%q, sha256=%q} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, srv.URL+"/beta.tar.gz", sum))
	f.writeProject(t, `beta = "1.0.0"`)
	lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+sum))
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))
	must(t, os.Chmod(f.work, 0555))
	defer func() { must(t, os.Chmod(f.work, 0755)) }()

	f.run(t, "install", "--locked", "--all", "-y").mustSucceed(t, "install --locked in read-only dir")
}

// Mixed algorithms between plugin and vfox.lock, uppercase hex on fresh download,
// and local-file source locked checksum mismatch.
func TestInstallLockedMixedAlgorithmsUppercaseAndLocalFile(t *testing.T) {
	archive, archiveSha := buildTarGz(t, map[string][]byte{"pkg/tool.bin": []byte("mixed-ok\n")})
	md5Bytes := md5.Sum(archive)
	archiveMd5 := hex.EncodeToString(md5Bytes[:])
	sha512Bytes := sha512.Sum512(archive)
	archiveSha512 := hex.EncodeToString(sha512Bytes[:])
	badMd5 := strings.Repeat("0", 32)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	t.Run("mixed plugin md5/sha512 and locked sha256 both enforced and lock --check passes", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		postMarker := filepath.Join(f.root, "post.ran")
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local md5sum = %q
  if os.getenv("TEST_BAD_MD5") == "1" then md5sum = %q end
  return {version="1.0.0", url=%q, md5=md5sum, sha512=%q}
end
function PLUGIN:PostInstall(ctx)
  local f = assert(io.open(%q, "w"))
  f:write("ran\n")
  f:close()
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, archiveMd5, badMd5, srv.URL+"/beta.tar.gz", archiveSha512, filepath.ToSlash(postMarker)))
		f.writeProject(t, `beta = "1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+archiveSha))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

		// Plugin md5 mismatch fails even when locked sha256 matches; nothing unpacked, PostInstall never runs.
		f.env["TEST_BAD_MD5"] = "1"
		res := f.run(t, "install", "--locked", "beta").mustFail(t, "plugin md5 mismatch")
		mustContain(t, "output", res.output(), "md5 does not match")
		if exists(postMarker) || exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0")) {
			t.Fatal("failed mixed-algorithm install unpacked or ran PostInstall")
		}

		// Both match -> installs cleanly and records locked sha256 so lock --check passes.
		f.env["TEST_BAD_MD5"] = "0"
		f.run(t, "install", "--locked", "beta").mustSucceed(t, "matching mixed algorithms")
		if !exists(postMarker) {
			t.Fatal("PostInstall did not run on valid mixed-algorithm install")
		}
		f.run(t, "lock", "--check").mustSucceed(t, "lock --check after mixed-algorithm install")
	})

	t.Run("uppercase hex in vfox.lock succeeds on fresh download", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version="1.0.0", url=%q, sha256=%q} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, srv.URL+"/beta.tar.gz", archiveSha))
		f.writeProject(t, `beta = "1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+strings.ToUpper(archiveSha)))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

		f.run(t, "install", "--locked", "beta").mustSucceed(t, "uppercase hex fresh download")
		f.run(t, "lock", "--check").mustSucceed(t, "lock --check after uppercase hex install")
	})

	t.Run("local file source with locked checksum mismatch leaves file untouched and skips PostInstall", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		localFile := filepath.Join(f.root, "local", "tool.bin")
		must(t, os.MkdirAll(filepath.Dir(localFile), 0755))
		tampered := []byte("tampered-local-file\n")
		must(t, os.WriteFile(localFile, tampered, 0644))
		tamperedSumBytes := sha256.Sum256(tampered)
		tamperedSum := hex.EncodeToString(tamperedSumBytes[:])
		expectedSum := strings.Repeat("a", 64)
		postMarker := filepath.Join(f.root, "post-local.ran")

		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version="1.0.0", url=%q, sha256=%q} end
function PLUGIN:PostInstall(ctx)
  local f = assert(io.open(%q, "w"))
  f:write("ran\n")
  f:close()
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path}} end
`, filepath.ToSlash(localFile), tamperedSum, filepath.ToSlash(postMarker)))
		f.writeProject(t, `beta = "1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", "", "sha256:"+expectedSum))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

		res := f.run(t, "install", "--locked", "beta").mustFail(t, "local file locked mismatch")
		mustContain(t, "output", res.output(), "vfox.lock", expectedSum, tamperedSum)
		if exists(postMarker) {
			t.Fatal("PostInstall ran despite local file locked checksum mismatch")
		}
		if exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0")) {
			t.Fatal("version directory was created despite local file locked checksum mismatch")
		}
		if got := readFile(t, localFile); got != string(tampered) {
			t.Fatalf("local file was moved or altered: %q", got)
		}
	})
}

// Leading "v" prefix handling via StripVersionPrefix for `vfox install --locked`.
func TestInstallLockedVersionPrefix(t *testing.T) {
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/bin/tool": []byte("ok\n")})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	writeBeta := func(t *testing.T, f *cliFixture) {
		t.Helper()
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version, url=%q, sha256=%q} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, srv.URL+"/beta.tar.gz", sum))
	}

	t.Run("typed v1.0.0 matches locked 1.0.0", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeBeta(t, f)
		f.writeProject(t, `beta = "1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+sum))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

		f.run(t, "install", "--locked", "beta@v1.0.0").mustSucceed(t, "install --locked beta@v1.0.0")
		if !exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "bin", "tool")) {
			t.Fatal("beta@1.0.0 was not installed")
		}
		f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
	})

	t.Run("literal v1.0.0 in project and lock matches v1.0.0 and refuses 1.0.0", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeBeta(t, f)
		f.writeProject(t, `beta = "v1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "v1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+sum))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

		res := f.run(t, "install", "--locked", "beta@1.0.0").mustFail(t, "1.0.0 vs literal v1.0.0")
		mustContain(t, "stderr", res.stderr, "does not match the version locked in vfox.lock")

		f.run(t, "install", "--locked", "beta@v1.0.0").mustSucceed(t, "v1.0.0 vs literal v1.0.0")
		if !exists(filepath.Join(f.shared, "cache", "beta", "v-v1.0.0", "beta-v1.0.0", "bin", "tool")) {
			t.Fatal("beta@v1.0.0 was not installed")
		}
	})

	t.Run("linked version literally named v1.0.0 is not stripped to match locked 1.0.0", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeBeta(t, f)
		f.run(t, "link", "beta@v1.0.0", f.external(t, "tool")).mustSucceed(t, "link beta@v1.0.0")
		f.writeProject(t, `beta = "1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+sum))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

		res := f.run(t, "install", "--locked", "beta@v1.0.0").mustFail(t, "linked v1.0.0 vs locked 1.0.0")
		mustContain(t, "stderr", res.stderr, "does not match the version locked in vfox.lock")
	})
}

// Concurrent uninstall of the only other installed version while `install --locked`
// is downloading must not delete the SDK directory, download, or held lock.
func TestInstallLockedConcurrentUninstallDuringDownload(t *testing.T) {
	archiveV1, sumV1 := buildTarGz(t, map[string][]byte{"pkg/bin/tool": []byte("v1\n")})
	archiveV2, sumV2 := buildTarGz(t, map[string][]byte{"pkg/bin/tool": []byte("v2\n")})
	badArchive, badSum := buildTarGz(t, map[string][]byte{"pkg/bin/tool": []byte("tampered\n")})

	t.Run("uninstall alpha@1.0.0 during install --locked alpha@2.0.0 keeps SDK dir", func(t *testing.T) {
		downloading := make(chan struct{})
		release := make(chan struct{})
		var once, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1.tar.gz":
				_, _ = w.Write(archiveV1)
			case "/v2.tar.gz":
				once.Do(func() { close(downloading) })
				<-release
				_, _ = w.Write(archiveV2)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		defer unblock()

		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}, {version="2.0.0"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.version == "1.0.0" then
    return {version="1.0.0", url=%q, sha256=%q}
  end
  return {version="2.0.0", url=%q, sha256=%q}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, srv.URL+"/v1.tar.gz", sumV1, srv.URL+"/v2.tar.gz", sumV2))

		f.run(t, "install", "beta@1.0.0").mustSucceed(t, "install beta@1.0.0")
		f.writeProject(t, `beta = "2.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "2.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/v2.tar.gz", "sha256:"+sumV2))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))

		installDone := make(chan cliResult, 1)
		go func() {
			installDone <- f.runProcess(t, "install", "--locked", "beta@2.0.0")
		}()

		<-downloading

		// Uninstall the only installed version while 2.0.0 is downloading.
		f.runProcess(t, "uninstall", "beta@1.0.0").mustSucceed(t, "uninstall beta@1.0.0 during locked download")
		unblock()

		res := <-installDone
		res.mustSucceed(t, "install --locked beta@2.0.0 during uninstall of 1.0.0")
		if !exists(filepath.Join(f.shared, "cache", "beta", "v-2.0.0", "beta-2.0.0", "bin", "tool")) {
			t.Fatal("beta@2.0.0 was not installed")
		}
	})

	t.Run("uninstall during --reinstall --locked is refused and tampered checksum keeps old install", func(t *testing.T) {
		downloading := make(chan struct{})
		release := make(chan struct{})
		var serveBad atomic.Bool
		var once, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if serveBad.Load() {
				once.Do(func() { close(downloading) })
				<-release
				_, _ = w.Write(badArchive)
				return
			}
			_, _ = w.Write(archiveV1)
		}))
		defer srv.Close()
		defer unblock()

		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local sha = %q
  if os.getenv("TEST_BAD") == "1" then sha = %q end
  return {version="1.0.0", url=%q, sha256=sha}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, sumV1, badSum, srv.URL+"/v1.tar.gz"))

		f.writeProject(t, `beta = "1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/v1.tar.gz", "sha256:"+sumV1))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))
		f.run(t, "install", "--locked", "beta@1.0.0").mustSucceed(t, "initial install")
		toolFile := filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "bin", "tool")

		serveBad.Store(true)
		f.env["TEST_BAD"] = "1"
		reinstallDone := make(chan cliResult, 1)
		go func() {
			reinstallDone <- f.runProcess(t, "install", "--reinstall", "--locked", "beta@1.0.0")
		}()

		<-downloading

		// Uninstall must NOT remove beta@1.0.0 mid-reinstall, and beta@1.0.0 stays visible.
		f.runProcess(t, "uninstall", "beta@1.0.0").mustFail(t, "uninstall during --reinstall --locked")
		listRes := f.runProcess(t, "list", "beta")
		unblock()

		res := <-reinstallDone
		listRes.mustSucceed(t, "list beta during reinstall")
		mustContain(t, "list during reinstall", listRes.stdout, "1.0.0")
		res.mustFail(t, "tampered --reinstall --locked")
		if exists(filepath.Join(f.shared, "cache", "beta", ".v-1.0.0.installing")) {
			t.Fatal(".v-1.0.0.installing marker left behind after failed --reinstall --locked")
		}
		if got := readFile(t, toolFile); got != "v1\n" {
			t.Fatalf("existing installation lost or altered: %q", got)
		}
	})

	t.Run("uninstall sibling version during --reinstall --locked keeps SDK dir and in-flight download", func(t *testing.T) {
		downloading := make(chan struct{})
		release := make(chan struct{})
		var blockV1 atomic.Bool
		var once, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1.tar.gz":
				if blockV1.Load() {
					once.Do(func() { close(downloading) })
					<-release
				}
				_, _ = w.Write(archiveV1)
			case "/v2.tar.gz":
				_, _ = w.Write(archiveV2)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		defer unblock()

		f := newCLIFixtureWithoutRegistryGuard(t, false)
		f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}, {version="2.0.0"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.version == "1.0.0" then
    return {version="1.0.0", url=%q, sha256=%q}
  end
  return {version="2.0.0", url=%q, sha256=%q}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, srv.URL+"/v1.tar.gz", sumV1, srv.URL+"/v2.tar.gz", sumV2))

		f.writeProject(t, `beta = "1.0.0"`)
		lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/v1.tar.gz", "sha256:"+sumV1))
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))
		f.run(t, "install", "--locked", "beta@1.0.0").mustSucceed(t, "initial install 1.0.0")
		f.run(t, "install", "beta@2.0.0").mustSucceed(t, "initial install 2.0.0")

		blockV1.Store(true)
		reinstallDone := make(chan cliResult, 1)
		go func() {
			reinstallDone <- f.runProcess(t, "install", "--reinstall", "--locked", "beta@1.0.0")
		}()

		<-downloading

		f.runProcess(t, "uninstall", "beta@2.0.0").mustSucceed(t, "uninstall sibling beta@2.0.0 during reinstall --locked")
		unblock()

		res := <-reinstallDone
		res.mustSucceed(t, "reinstall --locked beta@1.0.0 during sibling uninstall")
		if !exists(filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "bin", "tool")) {
			t.Fatal("beta@1.0.0 was lost after sibling uninstall")
		}
	})
}

// Interrupting `vfox install --reinstall --locked` with SIGINT (or Kill on Windows)
// mid-download must leave the existing intact installation visible to `vfox list`
// and `vfox current`, and a subsequent failing `--reinstall --locked` (404 or
// tampered archive) must still preserve the old installation.
func TestInstallLockedReinstallInterruptedDuringDownload(t *testing.T) {
	goodArchive, goodSum := buildTarGz(t, map[string][]byte{"pkg/bin/tool": []byte("original-v1\n")})
	badArchive, badSum := buildTarGz(t, map[string][]byte{"pkg/bin/tool": []byte("tampered-v1\n")})

	const (
		modeGood = iota
		modeHold
		mode404
		modeTampered
	)
	var mode atomic.Int32
	downloading := make(chan struct{})
	var downloadOnce sync.Once

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case modeGood:
			_, _ = w.Write(goodArchive)
		case modeHold:
			downloadOnce.Do(func() { close(downloading) })
			<-r.Context().Done()
		case mode404:
			http.NotFound(w, r)
		case modeTampered:
			_, _ = w.Write(badArchive)
		}
	}))
	defer srv.Close()

	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "beta", fmt.Sprintf(`PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  local sha = %q
  if os.getenv("TEST_TAMPERED") == "1" then sha = %q end
  return {version="1.0.0", url=%q, sha256=sha}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, goodSum, badSum, srv.URL+"/beta.tar.gz"))

	f.writeProject(t, `beta = { version = "1.0.0", flavor = "full" }`)
	lockContent := lockHeader + lockedEntry("beta", "1.0.0", "0.0.1", lockedSourceTOML("beta", srv.URL+"/beta.tar.gz", "sha256:"+goodSum))
	must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(lockContent), 0644))
	f.run(t, "install", "--locked", "beta").mustSucceed(t, "initial install")
	toolFile := filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "bin", "tool")
	sentinelFile := filepath.Join(f.shared, "cache", "beta", "v-1.0.0", "beta-1.0.0", "sentinel.txt")
	must(t, os.WriteFile(sentinelFile, []byte("keep-intact\n"), 0644))

	// Start a real subprocess running `vfox install --reinstall --locked beta@1.0.0`
	// and interrupt it abruptly during the download (so no Go defers run).
	mode.Store(modeHold)
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := f.command(ctx, exe, "-test.run=^TestCLIProcess$", "--", "install", "--reinstall", "--locked", "beta@1.0.0")
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	must(t, cmd.Start())

	select {
	case <-downloading:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("timed out waiting for download to start; output:\n%s", outBuf.String())
	}

	if runtime.GOOS == "windows" {
		must(t, cmd.Process.Kill())
	} else {
		must(t, cmd.Process.Signal(os.Interrupt))
	}
	if waitErr := cmd.Wait(); waitErr == nil {
		t.Fatalf("expected interrupted reinstall to exit non-zero; output:\n%s", outBuf.String())
	}

	// 1. No .installing marker was left behind; list, current, and doctor still see intact 1.0.0.
	if exists(filepath.Join(f.shared, "cache", "beta", ".v-1.0.0.installing")) {
		t.Fatal(".v-1.0.0.installing marker was left on intact 1.0.0 after SIGINT during download")
	}
	mustContain(t, "list beta", f.run(t, "list", "beta").mustSucceed(t, "list beta").stdout, "1.0.0")
	mustContain(t, "current beta", f.runProcess(t, "current", "beta").mustSucceed(t, "current beta").stdout, "1.0.0")
	docOut := f.run(t, "doctor", "beta").output()
	mustNotContain(t, "doctor beta", docOut, "sdk.install-interrupted")

	// 2. Subsequent `--reinstall --locked` against 404 still preserves the old installation.
	mode.Store(mode404)
	f.run(t, "install", "--reinstall", "--locked", "beta@1.0.0").mustFail(t, "404 reinstall --locked")
	if got := readFile(t, sentinelFile); got != "keep-intact\n" {
		t.Fatalf("existing installation lost after 404 reinstall --locked: %q", got)
	}
	if got := readFile(t, toolFile); got != "original-v1\n" {
		t.Fatalf("existing tool file lost after 404 reinstall --locked: %q", got)
	}

	// 3. Subsequent `--reinstall --locked` against tampered archive still preserves the old installation.
	mode.Store(modeTampered)
	f.env["TEST_TAMPERED"] = "1"
	f.run(t, "install", "--reinstall", "--locked", "beta@1.0.0").mustFail(t, "tampered reinstall --locked")
	delete(f.env, "TEST_TAMPERED")
	if got := readFile(t, sentinelFile); got != "keep-intact\n" {
		t.Fatalf("existing installation lost after tampered reinstall --locked: %q", got)
	}

	// 4. Plain `vfox install beta@1.0.0` recognizes it as already installed and does not overwrite it.
	plainOut := f.run(t, "install", "beta@1.0.0").mustSucceed(t, "plain install beta@1.0.0").output()
	mustContain(t, "plain install", plainOut, "already installed")
	if got := readFile(t, sentinelFile); got != "keep-intact\n" {
		t.Fatalf("plain install replaced intact version: %q", got)
	}

	// 5. Subsequent `--reinstall --locked` against valid archive succeeds.
	mode.Store(modeGood)
	f.run(t, "install", "--reinstall", "--locked", "beta@1.0.0").mustSucceed(t, "valid reinstall --locked")
	if got := readFile(t, toolFile); got != "original-v1\n" {
		t.Fatalf("reinstalled tool file = %q, want original-v1", got)
	}
}

// Parity with `vfox lock --check` when vfox.lock records a platform entry without
// sources (for example after `vfox doctor --adopt` followed by `vfox lock`).
func TestInstallLockedAdoptedReceiptAndNoSourcesParityWithLockCheck(t *testing.T) {
	archive, sum := buildTarGz(t, map[string][]byte{"pkg/bin/alpha": []byte("ok\n")})
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	writeNetAlpha := func(t *testing.T, f *cliFixture) {
		t.Helper()
		f.writePlugin(t, "alpha", fmt.Sprintf(`PLUGIN = {name="alpha", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version="1.0.0", url=%q, sha256=%q} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, srv.URL+"/alpha.tar.gz", sum))
	}

	t.Run("doctor --adopt then lock then lock --check and install --locked all exit 0 with notice", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeNetAlpha(t, f)
		f.installOnDisk(t, "alpha", "1.0.0", "alpha")
		f.writeProject(t, `alpha = "1.0.0"`)

		f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "doctor --adopt")
		f.run(t, "lock").mustSucceed(t, "lock")
		checkRes := f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
		mustContain(t, "lock --check", checkRes.stdout, "notice: not compared, because vfox does not know what it was installed from")

		for _, args := range [][]string{{"install", "--locked", "--all", "-y"}, {"install", "--locked", "alpha"}} {
			res := f.run(t, args...).mustSucceed(t, strings.Join(args, " "))
			mustContain(t, "stderr", res.stderr, "notice: alpha@1.0.0: not compared, because vfox does not know what it was installed from")
		}
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}

		// --reinstall --locked still refuses because a download is required and lock has no sources.
		reinstallRes := f.run(t, "install", "--reinstall", "--locked", "alpha@1.0.0").mustFail(t, "reinstall --locked without sources")
		mustContain(t, "stderr", reinstallRes.stderr, "vfox.lock has no sources recorded for "+here)
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests after failed reinstall --locked, want 0", requests.Load())
		}
	})

	t.Run("normal receipt with lock entry without sources prints notice and exits 0 like lock --check", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeNetAlpha(t, f)
		f.installOnDisk(t, "alpha", "1.0.0", "alpha")
		f.writeAlphaReceipt(t, "1.0.0", "sha256:"+sum)
		f.writeProject(t, `alpha = "1.0.0"`)
		noSourcesLock := lockHeader + lockedEntry("alpha", "1.0.0", "")
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(noSourcesLock), 0644))

		checkRes := f.run(t, "lock", "--check").mustSucceed(t, "lock --check")
		mustContain(t, "lock --check", checkRes.stdout, "notice: not compared, because vfox.lock has no sources of it for "+here)

		for _, args := range [][]string{{"install", "--locked", "--all", "-y"}, {"install", "--locked", "alpha"}} {
			res := f.run(t, args...).mustSucceed(t, strings.Join(args, " "))
			mustContain(t, "stderr", res.stderr, "notice: alpha@1.0.0: not compared, because vfox.lock has no sources of it for "+here)
		}
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
	})

	t.Run("missing receipt with lock entry without sources still fails closed", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeNetAlpha(t, f)
		f.installOnDisk(t, "alpha", "1.0.0", "alpha")
		f.writeProject(t, `alpha = "1.0.0"`)
		noSourcesLock := lockHeader + lockedEntry("alpha", "1.0.0", "")
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(noSourcesLock), 0644))

		for _, args := range [][]string{{"install", "--locked", "--all", "-y"}, {"install", "--locked", "alpha"}} {
			res := f.run(t, args...).mustFail(t, strings.Join(args, " "))
			mustContain(t, "stderr", res.stderr, "receipt is missing or unreadable")
		}
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
	})

	t.Run("not installed with lock entry without sources still fails before download", func(t *testing.T) {
		requests.Store(0)
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		writeNetAlpha(t, f)
		f.writeProject(t, `alpha = "1.0.0"`)
		noSourcesLock := lockHeader + lockedEntry("alpha", "1.0.0", "")
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.lock"), []byte(noSourcesLock), 0644))

		for _, args := range [][]string{{"install", "--locked", "--all", "-y"}, {"install", "--locked", "alpha"}} {
			res := f.run(t, args...).mustFail(t, strings.Join(args, " "))
			mustContain(t, "stderr", res.stderr, "vfox.lock has no sources recorded for "+here)
		}
		if requests.Load() != 0 {
			t.Errorf("server saw %d requests, want 0", requests.Load())
		}
	})
}
