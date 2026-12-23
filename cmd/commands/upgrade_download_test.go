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
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		archive, diff, err := generateUrls("v1", tag, "linux", "amd64", mirror)
		if err != nil {
			t.Fatal(err)
		}
		base := srv.URL + "/https://github.com/version-fox/vfox/"
		if archive != base+"releases/download/"+tag+"/vfox_1.2.3_linux_x86_64.tar.gz" || diff != base+"compare/v1..."+tag {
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

// The published archive names follow .goreleaser.yaml, not Go's GOARCH
// spellings. These expectations are independent of constructBinaryName.
func TestUpgradeReleaseArchiveNames(t *testing.T) {
	for _, tc := range []struct{ goos, goarch, want string }{
		{"linux", "386", "linux_i386.tar.gz"},
		{"linux", "amd64", "linux_x86_64.tar.gz"},
		{"linux", "arm", "linux_armv7.tar.gz"},
		{"linux", "arm64", "linux_aarch64.tar.gz"},
		{"linux", "loong64", "linux_loong64.tar.gz"},
		{"darwin", "amd64", "macos_x86_64.tar.gz"},
		{"darwin", "arm64", "macos_aarch64.tar.gz"},
		{"windows", "386", "windows_i386.zip"},
		{"windows", "amd64", "windows_x86_64.zip"},
		{"windows", "arm64", "windows_aarch64.zip"},
	} {
		t.Run(tc.goos+"/"+tc.goarch, func(t *testing.T) {
			got, err := constructBinaryName("v1.1.1", tc.goos, tc.goarch)
			if err != nil || got != "vfox_1.1.1_"+tc.want {
				t.Fatalf("archive = %q, %v; want %q", got, err, "vfox_1.1.1_"+tc.want)
			}
		})
	}
}

func TestUpgradeUnsupportedPlatforms(t *testing.T) {
	for _, tc := range []struct{ goos, goarch string }{
		{"windows", "arm"},
		{"windows", "loong64"},
		{"darwin", "loong64"},
		{"linux", "riscv64"},
		{"freebsd", "amd64"},
	} {
		t.Run(tc.goos+"/"+tc.goarch, func(t *testing.T) {
			archive, diff, err := generateUrls("v1", "v1.1.1", tc.goos, tc.goarch, nil)
			if err == nil || !strings.Contains(err.Error(), tc.goos+"/"+tc.goarch) || archive != "" || diff != "" {
				t.Fatalf("URLs = %q, %q, %v; want no URLs and a platform error", archive, diff, err)
			}
		})
	}
}
