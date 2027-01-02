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
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/internal/config"
)

func TestDownloadFileRejectsUnexpectedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html>refused</html>"))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "vfox.zip")
	err := downloadFile(srv.Client(), path, srv.URL+"/vfox.zip")
	if err == nil || !strings.Contains(err.Error(), "unexpected HTTP status 403 Forbidden") {
		t.Fatalf("downloadFile() error = %v, want unexpected HTTP status 403 Forbidden", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("downloadFile() created %q for an HTTP 403 response", path)
	}
}

func TestDownloadFileSavesSuccessfulResponse(t *testing.T) {
	const body = "binary bytes"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "vfox.zip")
	if err := downloadFile(srv.Client(), path, srv.URL+"/vfox.zip"); err != nil {
		t.Fatalf("downloadFile() error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != body {
		t.Fatalf("downloaded content = %q, want %q", got, body)
	}
}

// The release archive is a .tar.gz, which a server can label with
// "Content-Encoding: gzip". It has to stay compressed to be extracted.
func TestDownloadFileKeepsArchiveLabelledAsGzipEncoded(t *testing.T) {
	var archive bytes.Buffer
	zw := gzip.NewWriter(&archive)
	if _, err := zw.Write([]byte("the tar inside")); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("compress: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(archive.Bytes())
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "vfox_latest.tar.gz")
	if err := downloadFile(srv.Client(), path, srv.URL+"/vfox.tar.gz"); err != nil {
		t.Fatalf("downloadFile() error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(got, archive.Bytes()) {
		t.Fatalf("saved %d bytes %q, want the %d bytes the server sent", len(got), got, archive.Len())
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fetchLatestVersion names the status of a refused response instead of
// reporting that no version was found in the error page.
func TestFetchLatestVersionNamesTheStatus(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Status:     "429 Too Many Requests",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("<html>rate limited</html>")),
		}, nil
	})}

	_, err := fetchLatestVersion(client, nil)
	if err == nil || !strings.Contains(err.Error(), "unexpected HTTP status 429 Too Many Requests") {
		t.Fatalf("fetchLatestVersion() error = %v, want unexpected HTTP status 429 Too Many Requests", err)
	}
}

func TestUpgradeWithGitHubMirror(t *testing.T) {
	for _, body := range []string{`{"tag_name":"v1.2.3"}`, "invalid", "{}"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/https://api.github.com/repos/version-fox/vfox/releases/latest" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, body)
		}))
		mirror := &config.GitHub{BaseURL: srv.URL + "/https://github.com/"}
		tag, err := fetchLatestVersion(srv.Client(), mirror)
		srv.Close()
		if body == "invalid" || body == "{}" {
			if err == nil {
				t.Fatalf("accepted release %s", body)
			}
			continue
		}
		if err != nil || tag != "v1.2.3" {
			t.Fatalf("tag = %q, err = %v", tag, err)
		}
		archive, diff, err := generateUrls("v1", tag, "linux", "386", mirror)
		if err != nil {
			t.Fatal(err)
		}
		base := srv.URL + "/https://github.com/version-fox/vfox/"
		if archive != base+"releases/download/"+tag+"/vfox_1.2.3_linux_i386.tar.gz" || diff != base+"compare/v1..."+tag {
			t.Fatalf("unexpected URLs %q, %q", archive, diff)
		}
	}
}

type endlessReleaseReader struct {
	prefix string
	read   int64
}

func (r *endlessReleaseReader) Read(p []byte) (int, error) {
	n := 0
	if int(r.read) < len(r.prefix) {
		n = copy(p, r.prefix[r.read:])
		r.read += int64(n)
	}
	for i := n; i < len(p); i++ {
		p[i] = 'a'
	}
	r.read += int64(len(p) - n)
	return len(p), nil
}

func TestFetchLatestVersionBoundsOversizedResponse(t *testing.T) {
	stream := &endlessReleaseReader{prefix: `{"tag_name":"v9.9.9","body":"`}
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(stream),
		}, nil
	})}

	mirror := &config.GitHub{BaseURL: "https://mirror.example.com"}
	if tag, err := fetchLatestVersion(client, mirror); err == nil {
		t.Fatalf("fetchLatestVersion() = %q, nil; want error for oversized response", tag)
	}
	if stream.read != maxReleaseResponseBytes {
		t.Fatalf("bytes read = %d, want %d", stream.read, maxReleaseResponseBytes)
	}
}

func TestFetchLatestVersionSendsTokenToDefaultAPIBase(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret-token")

	var gotURL, gotAuth string
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		gotAuth = req.Header.Get("Authorization")
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"tag_name":"v1.0.14"}`)),
		}, nil
	})}

	tag, err := fetchLatestVersion(client, &config.GitHub{})
	if err != nil || tag != "v1.0.14" {
		t.Fatalf("fetchLatestVersion() = %q, %v; want v1.0.14, nil", tag, err)
	}
	if gotURL != "https://api.github.com/repos/version-fox/vfox/releases/latest" {
		t.Fatalf("request URL = %q", gotURL)
	}
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer secret-token")
	}
}

func TestFetchLatestVersionOmitsTokenForMirrorBase(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret-token")

	var gotURL string
	var gotAuth []string
	client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		gotURL = req.URL.String()
		gotAuth = req.Header.Values("Authorization")
		return &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"tag_name":"v1.0.14"}`)),
		}, nil
	})}

	mirror := &config.GitHub{BaseURL: "https://gh-proxy.org/https://github.com"}
	tag, err := fetchLatestVersion(client, mirror)
	if err != nil || tag != "v1.0.14" {
		t.Fatalf("fetchLatestVersion() = %q, %v; want v1.0.14, nil", tag, err)
	}
	if gotURL != "https://gh-proxy.org/https://api.github.com/repos/version-fox/vfox/releases/latest" {
		t.Fatalf("request URL = %q", gotURL)
	}
	if len(gotAuth) != 0 {
		t.Fatalf("Authorization = %v, want none", gotAuth)
	}
}

func TestFetchLatestVersionRejectsInvalidTag(t *testing.T) {
	for _, rawTag := range []string{"1.0.14", "v", "v1.0.14-rc1", "../v1.0.14"} {
		client := &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"tag_name":"` + rawTag + `"}`)),
			}, nil
		})}
		if tag, err := fetchLatestVersion(client, nil); err == nil {
			t.Fatalf("fetchLatestVersion(%q) = %q, nil; want error", rawTag, tag)
		}
	}
}

// Compare against the actual archive names from the v1.1.1 checksums,
// independently of constructBinaryName and the GoReleaser name template.
func TestConstructBinaryNameForPlatform(t *testing.T) {
	for _, tc := range []struct {
		goos, goarch, want string
	}{
		{"linux", "386", "vfox_1.1.1_linux_i386.tar.gz"},
		{"linux", "arm", "vfox_1.1.1_linux_armv7.tar.gz"},
		{"linux", "amd64", "vfox_1.1.1_linux_x86_64.tar.gz"},
		{"linux", "arm64", "vfox_1.1.1_linux_aarch64.tar.gz"},
		{"linux", "loong64", "vfox_1.1.1_linux_loong64.tar.gz"},
		{"darwin", "amd64", "vfox_1.1.1_macos_x86_64.tar.gz"},
		{"darwin", "arm64", "vfox_1.1.1_macos_aarch64.tar.gz"},
		{"windows", "386", "vfox_1.1.1_windows_i386.zip"},
		{"windows", "amd64", "vfox_1.1.1_windows_x86_64.zip"},
		{"windows", "arm64", "vfox_1.1.1_windows_aarch64.zip"},
	} {
		t.Run(tc.goos+"/"+tc.goarch, func(t *testing.T) {
			got, err := constructBinaryNameForPlatform("v1.1.1", tc.goos, tc.goarch)
			if err != nil || got != tc.want {
				t.Fatalf("archive = %q, err = %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestConstructBinaryNameRejectsUnsupportedPlatform(t *testing.T) {
	for _, platform := range [][2]string{{"windows", "arm"}, {"windows", "loong64"}, {"darwin", "loong64"}, {"darwin", "386"}, {"linux", "riscv64"}, {"freebsd", "amd64"}} {
		name := platform[0] + "/" + platform[1]
		t.Run(name, func(t *testing.T) {
			got, err := constructBinaryNameForPlatform("v1.1.1", platform[0], platform[1])
			if got != "" || err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("archive = %q, err = %v, want error naming %s", got, err, name)
			}
		})
	}
}

func TestGenerateUpgradeURLs(t *testing.T) {
	for _, tc := range []struct {
		goos, goarch, archive string
	}{
		{"linux", "arm", "vfox_1.2.3_linux_armv7.tar.gz"},
		{"windows", "386", "vfox_1.2.3_windows_i386.zip"},
		{"darwin", "arm64", "vfox_1.2.3_macos_aarch64.tar.gz"},
		{"linux", "riscv64", ""},
	} {
		t.Run(tc.goos+"/"+tc.goarch, func(t *testing.T) {
			archive, diff, err := generateUrls("v1.0.0", "v1.2.3", tc.goos, tc.goarch, nil)
			if tc.archive == "" {
				if err == nil || !strings.Contains(err.Error(), tc.goos+"/"+tc.goarch) || archive != "" || diff != "" {
					t.Fatalf("generateUrls() = %q, %q, %v; want empty URLs and platform error", archive, diff, err)
				}
				return
			}
			const base = "https://github.com/version-fox/vfox/"
			if err != nil || archive != base+"releases/download/v1.2.3/"+tc.archive || diff != base+"compare/v1.0.0...v1.2.3" {
				t.Fatalf("generateUrls() = %q, %q, %v; want archive %s and compare URL", archive, diff, err, tc.archive)
			}
		})
	}
}

func TestUpgradeRejectsUnsupportedPlatformBeforePermission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/version-fox/vfox/releases/latest" {
			t.Errorf("unexpected upgrade request: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"tag_name":"v999.0.0"}`)
	}))
	defer srv.Close()
	f := newEmptyCLIFixture(t, false)
	f.writeUserConfig(t, "github:\n  baseUrl: "+srv.URL+"\n")
	for key, value := range f.environ() {
		t.Setenv(key, value)
	}
	t.Chdir(f.work)
	// Never request real permissions (Windows would elevate) or download or
	// replace the test executable, even if URL error handling regresses.
	err := upgradeForPlatform("linux", "riscv64", func() error {
		t.Fatal("upgrade must stop before requesting permission")
		return nil
	})
	exitCoder, ok := err.(cli.ExitCoder)
	if !ok || exitCoder.ExitCode() != 1 || !strings.Contains(err.Error(), "vfox has no prebuilt release archive for linux/riscv64") {
		t.Fatalf("upgrade error = %v, want exit 1 naming linux/riscv64", err)
	}
}

// Exercise the registered command, not just the platform-specific helper.
// Replace the helper so the test cannot request permissions or upgrade a binary.
func TestUpgradeCommandUsesRuntimePlatform(t *testing.T) {
	original := runUpgradeForPlatform
	t.Cleanup(func() { runUpgradeForPlatform = original })
	wantErr := cli.Exit("test upgrade stopped", 1)
	calls := 0
	runUpgradeForPlatform = func(goos, goarch string, _ func() error) error {
		calls++
		if goos != runtime.GOOS || goarch != runtime.GOARCH {
			t.Errorf("upgrade command platform = %s/%s, want %s/%s", goos, goarch, runtime.GOOS, runtime.GOARCH)
		}
		return wantErr
	}
	if err := Upgrade.Action(context.Background(), Upgrade); err != wantErr {
		t.Fatalf("upgrade command error = %v, want %v", err, wantErr)
	}
	if calls != 1 {
		t.Fatalf("platform helper called %d times, want 1", calls)
	}
}

// installRelease unpacks an archive only when its SHA-256 is the one that the
// release publishes for it in checksums.txt.
func TestInstallReleaseVerifiesTheArchive(t *testing.T) {
	const tag = "v9.9.9"
	name, err := constructBinaryNameForPlatform(tag, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content := []byte("new vfox")
	if err := tw.WriteHeader(&tar.Header{Name: "vfox_9.9.9/vfox", Mode: 0755, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := buf.Bytes()
	digest := fmt.Sprintf("%x", sha256.Sum256(archive))
	otherDigest := strings.Repeat("0", 64)

	tests := []struct {
		name      string
		checksums string // empty: the release has no checksums.txt
		wantErr   []string
		archive   []byte // nil: the valid archive
		noBundle  bool
	}{
		{"match", otherDigest + "  other.tar.gz\n" + digest + "  " + name + "\n", nil, nil, false},
		{"binary mode", digest + " *" + name + "\n", nil, nil, false},
		{"upper case digest", strings.ToUpper(digest) + "  " + name + "\n", nil, nil, false},
		{"CRLF line endings", otherDigest + "  other.tar.gz\r\n" + digest + "  " + name + "\r\n", nil, nil, false},
		{"mismatch", otherDigest + "  " + name + "\n", []string{name, otherDigest, digest}, nil, false},
		{"mismatch stops before unpacking", digest + "  " + name + "\n", []string{"Failed to verify file", digest}, []byte("not an archive"), false},
		{"no line for the archive", digest + "  " + name + ".sig\n", []string{"no checksum for " + name, "/checksums.txt"}, nil, false},
		{"no digest for the archive", name + "\n", []string{"no checksum for " + name, "/checksums.txt"}, nil, false},
		{"no checksums.txt", "", []string{"unexpected HTTP status 404 Not Found", "/checksums.txt"}, nil, false},
		{"no signature", digest + "  " + name + "\n", []string{"no signature for checksums.txt"}, nil, true},
	}
	t.Setenv("PATH", t.TempDir()) // no cosign
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.wantErr == nil && runtime.GOOS == "windows" {
				t.Skip("a finished upgrade starts PowerShell to delete the old executable")
			}
			served := archive
			if tt.archive != nil {
				served = tt.archive
			}
			releasePath := "/version-fox/vfox/releases/download/" + tag + "/"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == releasePath+name:
					_, _ = w.Write(served)
				case r.URL.Path == releasePath+"checksums.txt" && tt.checksums != "":
					_, _ = io.WriteString(w, tt.checksums)
				case r.URL.Path == releasePath+"checksums.txt.sigstore.json" && !tt.noBundle:
					_, _ = io.WriteString(w, "bundle")
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			dir := t.TempDir()
			exePath := filepath.Join(dir, "vfox")
			if err := os.WriteFile(exePath, []byte("old vfox"), 0755); err != nil {
				t.Fatal(err)
			}

			err := installRelease(srv.Client(), exePath, srv.URL+"/version-fox/vfox/releases/download/"+tag+"/"+name, "compare", tag)
			wantExe := "new vfox"
			if tt.wantErr != nil {
				wantExe = "old vfox"
			}
			if (err != nil) != (tt.wantErr != nil) {
				t.Errorf("installRelease() error = %v, want error: %t", err, tt.wantErr != nil)
			}
			for _, want := range tt.wantErr {
				if err != nil && !strings.Contains(err.Error(), want) {
					t.Errorf("installRelease() error = %q, want it to contain %q", err, want)
				}
			}
			got, err := os.ReadFile(exePath)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != wantExe {
				t.Errorf("executable = %q, want %q", got, wantExe)
			}
			if _, err := os.Stat(filepath.Join(dir, "vfox_upgrade")); !os.IsNotExist(err) {
				t.Errorf("vfox_upgrade was left behind: %v", err)
			}
		})
	}
}

// The signature decides after the SHA-256 matched: cosign checks it when there
// is one, and a release that must have a bundle is refused without it.
func TestVerifyArchiveChecksTheSignature(t *testing.T) {
	const archive = "archive"
	checksums := fmt.Sprintf("%x  vfox.zip\n", sha256.Sum256([]byte(archive)))

	tests := []struct {
		name       string
		tag        string
		bundle     string // empty: the release has no bundle
		cosign     string // the exit code of cosign, empty: there is no cosign
		says       string // what cosign writes to stderr
		wantOutput string
		wantErr    []string
	}{
		{"cosign accepts", "v1.0.10", "bundle", "0", "Verified OK", "cosign verified the signature", nil},
		{"cosign refuses", "v1.0.10", "bundle", "1", "invalid signature", "", []string{"could not verify the signature", "invalid signature"}},
		{"cosign is too old", "v1.0.10", "bundle", "1", "bundle does not contain cert for verification", "", []string{"could not verify the signature", "use 2.4.2 or later"}},
		{"no cosign", "v1.0.10", "bundle", "", "", "cosign is not on PATH", nil},
		{"no bundle", "v1.0.10", "", "0", "", "", []string{"no signature for checksums.txt", "404 Not Found"}},
		{"no bundle and no cosign", "v2.0.0", "", "", "", "", []string{"no signature for checksums.txt", "404 Not Found"}},
		{"release from before the bundles", "v1.0.8", "", "", "", "", []string{"v1.0.8 is not signed"}},
		{"old tag with a bundle", "v1.0.8", "bundle", "0", "", "", []string{"v1.0.8 is not signed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/checksums.txt":
					_, _ = io.WriteString(w, checksums)
				case r.URL.Path == "/checksums.txt.sigstore.json" && tt.bundle != "":
					_, _ = io.WriteString(w, tt.bundle)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			bin := t.TempDir()
			t.Setenv("PATH", bin)
			argsFile := filepath.Join(bin, "args")
			if tt.cosign != "" {
				script := "#!/bin/sh\necho \"$*\" >'" + argsFile + "'\necho '" + tt.says + "' >&2\nexit " + tt.cosign + "\n"
				if runtime.GOOS == "windows" {
					script = "@echo off\r\necho %* >\"" + argsFile + "\"\r\necho " + tt.says + " 1>&2\r\nexit /b " + tt.cosign + "\r\n"
				}
				must(t, os.WriteFile(filepath.Join(bin, commandFile("cosign")), []byte(script), 0755))
			}

			dir := t.TempDir()
			archivePath := filepath.Join(dir, "vfox_latest.zip")
			must(t, os.WriteFile(archivePath, []byte(archive), 0644))
			stdout := os.Stdout
			outFile, createErr := os.Create(filepath.Join(bin, "stdout"))
			must(t, createErr)
			os.Stdout = outFile
			err := verifyArchive(srv.Client(), archivePath, srv.URL+"/vfox.zip", tt.tag)
			os.Stdout = stdout
			must(t, outFile.Close())
			output, readOutErr := os.ReadFile(outFile.Name())
			must(t, readOutErr)

			if (err != nil) != (tt.wantErr != nil) {
				t.Fatalf("verifyArchive() error = %v, want error: %t", err, tt.wantErr != nil)
			}
			if err != nil {
				mustContain(t, "error", err.Error(), tt.wantErr...)
				if tt.name == "cosign refuses" {
					mustNotContain(t, "error", err.Error(), "2.4.2")
				}
			}
			mustContain(t, "output", string(output), tt.wantOutput)

			args, readErr := os.ReadFile(argsFile)
			if runs := tt.cosign != "" && tt.bundle != "" && tt.tag != "v1.0.8"; runs != (readErr == nil) {
				t.Fatalf("cosign ran: %t, want %t", readErr == nil, runs)
			}
			if readErr != nil {
				return
			}
			mustContain(t, "cosign arguments", string(args), "verify-blob",
				"^https://github[.]com/version-fox/vfox/[.]github/workflows/go-releaser[.]yml@refs/tags/v.+$", "https://token.actions.githubusercontent.com")
			for file, want := range map[string]string{"checksums.txt": checksums, "checksums.txt.sigstore.json": tt.bundle} {
				mustContain(t, "cosign arguments", string(args), filepath.Join(dir, file))
				got, err := os.ReadFile(filepath.Join(dir, file))
				must(t, err)
				if string(got) != want {
					t.Errorf("%s = %q, want %q", file, got, want)
				}
			}
		})
	}
}

func TestUpgradeBatchCommandQuotesAllPowerShellSingleQuotes(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{`C:\Dev's kit\.upgrade.bat`, `& 'C:\Dev''s kit\.upgrade.bat'`},
		{"C:\\Dev\u2018s kit\\.upgrade.bat", "& 'C:\\Dev\u2018\u2018s kit\\.upgrade.bat'"},
		{"C:\\Dev\u2019s kit\\.upgrade.bat", "& 'C:\\Dev\u2019\u2019s kit\\.upgrade.bat'"},
		{"C:\\Dev\u201as kit\\.upgrade.bat", "& 'C:\\Dev\u201a\u201as kit\\.upgrade.bat'"},
		{"C:\\Dev\u201bs kit\\.upgrade.bat", "& 'C:\\Dev\u201b\u201bs kit\\.upgrade.bat'"},
	}
	for _, tc := range tests {
		if got := upgradeBatchCommand(tc.path); got != tc.want {
			t.Errorf("upgradeBatchCommand(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
