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

package sdk

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pterm/pterm"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
)

func newDownloadTestSDK(t *testing.T) *impl {
	t.Helper()
	return &impl{
		Name:        "test-sdk",
		InstallPath: t.TempDir(),
		envContext: &env.RuntimeEnvContext{
			UserConfig: &config.Config{Proxy: config.EmptyProxy},
			PathMeta: &pathmeta.PathMeta{
				User: pathmeta.UserPaths{Home: t.TempDir()},
			},
		},
	}
}

func TestSdk_Download_ErrorStatusIsReported(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("<html>the mirror refused the download</html>"))
			}))
			defer srv.Close()

			sdk := newDownloadTestSDK(t)
			u, err := url.Parse(srv.URL + "/repro.zip")
			if err != nil {
				t.Fatalf("parse url: %v", err)
			}

			_, err = sdk.Download("test-sdk@1.0.0", u, nil)
			if err == nil {
				t.Fatalf("Download() error = nil, want an error mentioning status %d", status)
			}
			want := fmt.Sprintf("%d %s", status, http.StatusText(status))
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("Download() error = %q, want it to mention %q", err, want)
			}

			entries, readErr := os.ReadDir(sdk.InstallPath)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatalf("read install dir: %v", readErr)
			}
			if len(entries) != 0 {
				t.Fatalf("Download() saved %d file(s) for an HTTP %d response, want none", len(entries), status)
			}
		})
	}
}

func TestSdk_Download_NotFoundKeepsMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	sdk := newDownloadTestSDK(t)
	u, err := url.Parse(srv.URL + "/missing.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}

	_, err = sdk.Download("test-sdk@1.0.0", u, nil)
	if err == nil || !strings.Contains(err.Error(), "source file not found") {
		t.Fatalf("Download() error = %v, want source file not found", err)
	}
}

// A server can label a .tar.gz with "Content-Encoding: gzip". The saved file is
// still the one the URL names, which is what a published checksum covers.
func TestSdk_Download_KeepsArchiveLabelledAsGzipEncoded(t *testing.T) {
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

	u, err := url.Parse(srv.URL + "/sdk.tar.gz")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	path, err := newDownloadTestSDK(t).Download("test-sdk@1.0.0", u, nil)
	if err != nil {
		t.Fatalf("Download() error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(got, archive.Bytes()) {
		t.Fatalf("saved %d bytes %q, want the %d bytes the server sent", len(got), got, archive.Len())
	}
}

// An Accept-Encoding among the PreInstall headers reaches the server unchanged.
func TestSdk_Download_KeepsAcceptEncodingOfThePlugin(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Accept-Encoding")
		_, _ = w.Write([]byte("the archive bytes"))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL + "/sdk.tar.gz")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	if _, err := newDownloadTestSDK(t).Download("test-sdk@1.0.0", u, map[string]string{"Accept-Encoding": "br"}); err != nil {
		t.Fatalf("Download() error = %v", err)
	}
	if got != "br" {
		t.Fatalf("Accept-Encoding = %q, want the %q the plugin set", got, "br")
	}
}

func TestSdk_Download_SavesSuccessfulResponse(t *testing.T) {
	const body = "the archive bytes"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	sdk := newDownloadTestSDK(t)
	u, err := url.Parse(srv.URL + "/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}

	path, err := sdk.Download("test-sdk@1.0.0", u, nil)
	if err != nil {
		t.Fatalf("Download() error = %v", err)
	}
	if filepath.Base(path) != "repro.zip" {
		t.Fatalf("Download() path = %q, want repro.zip", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != body {
		t.Fatalf("downloaded content = %q, want %q", got, body)
	}
}

// The bar goes to stderr: nothing of it when that is a file, unless
// VFOX_PROGRESS asks for the percentage.
func TestSdk_Download_ProgressGoesToStderr(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("the archive bytes"))
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL + "/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	stderr := os.Stderr
	defer func() { os.Stderr = stderr }()

	for _, progress := range []string{"", "1"} {
		t.Setenv("VFOX_PROGRESS", progress)
		log, err := os.Create(filepath.Join(t.TempDir(), "err.log"))
		if err != nil {
			t.Fatal(err)
		}
		os.Stderr = log
		_, err = newDownloadTestSDK(t).Download("test-sdk@1.0.0", u, nil)
		os.Stderr = stderr
		if closeErr := log.Close(); err != nil || closeErr != nil {
			t.Fatalf("Download() error = %v, close error = %v", err, closeErr)
		}
		got, err := os.ReadFile(log.Name())
		if err != nil {
			t.Fatal(err)
		}
		if progress == "" && strings.ContainsAny(string(got), "\r\x1b") {
			t.Errorf("stderr is a file and holds %q, want no bar", got)
		}
		if progress != "" && !strings.Contains(string(got), "100%") {
			t.Errorf("VFOX_PROGRESS=%s: stderr holds %q, want the percentage", progress, got)
		}
	}
}

// A file left in the SDK directory by an earlier download, for example one
// that was cut off or of another version whose archive has the same name, must
// not end up in the new download.
func TestSdk_Download_IgnoresEarlierFile(t *testing.T) {
	const body = "new archive"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	sdk := newDownloadTestSDK(t)
	stale := filepath.Join(sdk.InstallPath, "repro.zip")
	if err := os.WriteFile(stale, []byte("a longer archive of an earlier download"), 0644); err != nil {
		t.Fatalf("write earlier file: %v", err)
	}
	u, err := url.Parse(srv.URL + "/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}

	path, err := sdk.Download("test-sdk@1.0.0", u, nil)
	if err != nil {
		t.Fatalf("Download() error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != body {
		t.Fatalf("downloaded content = %q, want %q", got, body)
	}
}

// A download that breaks off returns an error and leaves nothing in the SDK
// directory.
func TestSdk_Download_RemovesPartialFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte("the first bytes"))
		w.(http.Flusher).Flush()
		// Drop the connection before the rest of the body is sent.
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()

	sdk := newDownloadTestSDK(t)
	u, err := url.Parse(srv.URL + "/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}

	if _, err := sdk.Download("test-sdk@1.0.0", u, nil); err == nil {
		t.Fatal("Download() error = nil, want an error for the broken off body")
	}
	entries, err := os.ReadDir(sdk.InstallPath)
	if err != nil {
		t.Fatalf("read SDK directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("Download() left %v in the SDK directory, want nothing", entries)
	}
}

// Installs are locked per version, so two versions whose archives have the same
// name can download at once. A download that fails must not touch the other
// one's file.
func TestSdk_Download_FailedDownloadKeepsConcurrentOne(t *testing.T) {
	const body = "the archive of one version, sent in two parts"
	started := make(chan struct{})
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write([]byte(body[:len(body)/2]))
		w.(http.Flusher).Flush()
		close(started)
		<-release
		_, _ = w.Write([]byte(body[len(body)/2:]))
	}))
	defer slow.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Send the headers, then drop the connection before any body byte.
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer broken.Close()

	sdk := newDownloadTestSDK(t)
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		u, err := url.Parse(slow.URL + "/1.0.0/repro.zip")
		if err != nil {
			done <- result{err: err}
			return
		}
		path, err := sdk.Download("test-sdk@1.0.0", u, nil)
		done <- result{path, err}
	}()
	<-started
	waitForDownloadedBytes(t, sdk.InstallPath, "repro.zip", int64(len(body)/2))

	u, err := url.Parse(broken.URL + "/2.0.0/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	if _, err := sdk.Download("test-sdk@1.0.0", u, nil); err == nil {
		t.Fatal("Download() error = nil, want an error for the dropped body")
	}

	close(release)
	res := <-done
	if res.err != nil {
		t.Fatalf("slow Download() error = %v", res.err)
	}
	got, err := os.ReadFile(res.path)
	if err != nil {
		t.Fatalf("read slow download: %v", err)
	}
	if string(got) != body {
		t.Fatalf("slow download content = %q, want %q", got, body)
	}
}

// After an install, neither the download nor the directory it was downloaded
// to is left in the SDK directory. A file that is not an archive is moved to
// the version directory, as before.
func TestSdk_moveRemoteFile_LeavesNoDownloadBehind(t *testing.T) {
	const body = "a tool that is not an archive"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	sdk := newDownloadTestSDK(t)
	target := t.TempDir()
	if err := sdk.moveRemoteFile(&plugin.PreInstallPackageItem{Path: srv.URL + "/tool.bin"}, target); err != nil {
		t.Fatalf("moveRemoteFile() error = %v", err)
	}
	got, err := os.ReadFile(filepath.Join(target, "tool.bin"))
	if err != nil {
		t.Fatalf("read moved file: %v", err)
	}
	if string(got) != body {
		t.Fatalf("moved file content = %q, want %q", got, body)
	}
	entries, err := os.ReadDir(sdk.InstallPath)
	if err != nil {
		t.Fatalf("read SDK directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("moveRemoteFile() left %v in the SDK directory, want nothing", entries)
	}
}

// A server that answers 200 with an empty body must not produce an
// installed 0-byte file reported as a success (#1051).
func TestSdk_moveRemoteFile_RejectsEmptyDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL + "/content?token=abc123")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	u.User = url.UserPassword("user", "s3cret")

	sdk := newDownloadTestSDK(t)
	target := t.TempDir()
	err = sdk.moveRemoteFile(&plugin.PreInstallPackageItem{Path: u.String()}, target)
	if err == nil {
		t.Fatal("moveRemoteFile() error = nil, want an error for the empty download")
	}
	if !strings.Contains(err.Error(), "downloaded file is empty") {
		t.Fatalf("moveRemoteFile() error = %q, want it to say the downloaded file is empty", err)
	}
	if msg := err.Error(); strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("moveRemoteFile() error = %q, want the password and the query token redacted", msg)
	}
	if msg := err.Error(); !strings.Contains(msg, "user:xxxxx@") || !strings.Contains(msg, "token=xxxxx") {
		t.Fatalf("moveRemoteFile() error = %q, want the redacted userinfo and query", msg)
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		t.Fatalf("read target directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("moveRemoteFile() left %v in the target directory, want nothing", entries)
	}
	entries, err = os.ReadDir(sdk.InstallPath)
	if err != nil {
		t.Fatalf("read SDK directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("moveRemoteFile() left %v in the SDK directory, want nothing", entries)
	}
}

// An empty download must fail the whole install and leave no version
// directory behind, and installing again once the server serves a body
// must succeed (#1051).
func TestSdk_Install_EmptyDownloadLeavesNothingInstalled(t *testing.T) {
	var serveBody atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveBody.Load() {
			_, _ = w.Write([]byte("the archive bytes"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p := (&testPlugin{
		preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{
				Name:    "test-sdk",
				Version: ctx.Version,
				Path:    srv.URL + "/content",
			}}, nil
		},
	}).withCommand(t, "tool")
	sdk := newTestSDK(t, p)
	sdk.envContext.UserConfig.Proxy = config.EmptyProxy

	err := sdk.Install("1.0.0")
	if err == nil {
		t.Fatal("Install() error = nil, want an error for the empty download")
	}
	if !strings.Contains(err.Error(), "downloaded file is empty") {
		t.Fatalf("Install() error = %q, want it to say the downloaded file is empty", err)
	}
	if sdk.CheckRuntimeExist("1.0.0") {
		t.Fatal("CheckRuntimeExist() = true after the empty download, want false")
	}
	if exists(sdk.packagePath("1.0.0")) {
		t.Fatalf("Install() left %s behind after the empty download", sdk.packagePath("1.0.0"))
	}

	serveBody.Store(true)
	if err := sdk.Install("1.0.0"); err != nil {
		t.Fatalf("Install() after the server serves a body: %v", err)
	}
	if !sdk.CheckRuntimeExist("1.0.0") {
		t.Fatal("CheckRuntimeExist() = false after a successful install, want true")
	}
}

// An unpacked SDK keeps the file times stored in its archive.
func TestSdk_moveRemoteFile_KeepsArchiveTimes(t *testing.T) {
	stored := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		zw := zip.NewWriter(w)
		_, _ = zw.CreateHeader(&zip.FileHeader{Name: "sdk/tool", Modified: stored})
		_ = zw.Close()
	}))
	defer srv.Close()

	target := t.TempDir()
	if err := newDownloadTestSDK(t).moveRemoteFile(&plugin.PreInstallPackageItem{Path: srv.URL + "/sdk.zip"}, target); err != nil {
		t.Fatalf("moveRemoteFile() error = %v", err)
	}
	info, err := os.Stat(filepath.Join(target, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(stored) {
		t.Fatalf("tool has the time %v, want the stored %v", info.ModTime(), stored)
	}
}

// A download that was stopped, for example with Ctrl+C, leaves its directory
// behind. The next download removes those older than a day and keeps newer
// ones, which may belong to a download that is still running.
func TestSdk_Download_RemovesStaleDownloadDirs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("the archive bytes"))
	}))
	defer srv.Close()

	sdk := newDownloadTestSDK(t)
	stale := filepath.Join(sdk.InstallPath, ".download-stale")
	recent := filepath.Join(sdk.InstallPath, ".download-recent")
	other := filepath.Join(sdk.InstallPath, "v-1.0.0")
	for _, dir := range []string{stale, recent, other} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("make %s: %v", dir, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "repro.zip"), []byte("partial"), 0644); err != nil {
			t.Fatalf("write into %s: %v", dir, err)
		}
	}
	old := time.Now().Add(-25 * time.Hour)
	for _, dir := range []string{stale, other} {
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatalf("age %s: %v", dir, err)
		}
	}
	u, err := url.Parse(srv.URL + "/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}

	if _, err := sdk.Download("test-sdk@1.0.0", u, nil); err != nil {
		t.Fatalf("Download() error = %v", err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Errorf("Download() kept the download directory from a day ago (Lstat error = %v)", err)
	}
	for _, dir := range []string{recent, other} {
		if _, err := os.Stat(filepath.Join(dir, "repro.zip")); err != nil {
			t.Errorf("Download() removed %s: %v", dir, err)
		}
	}
}

// waitForDownloadedBytes waits until a file of the given name under dir holds
// at least size bytes.
func waitForDownloadedBytes(t *testing.T, dir, name string, size int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		found := false
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != name {
				return nil
			}
			// os.Stat rather than d.Info: on Windows a directory listing can
			// show the size of a file that is still open as it was earlier.
			if info, err := os.Stat(path); err == nil && info.Size() >= size {
				found = true
			}
			return nil
		})
		if found {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no %s with %d bytes under %s", name, size, dir)
}

func TestSdk_Download_ErrorStatusRedactsPassword(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html>refused</html>"))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL + "/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	u.User = url.UserPassword("user", "s3cret")

	sdk := newDownloadTestSDK(t)
	_, err = sdk.Download("test-sdk@1.0.0", u, nil)
	if err == nil {
		t.Fatal("Download() error = nil, want an error")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret") {
		t.Fatalf("Download() error = %q, want the password redacted", msg)
	}
	if !strings.Contains(msg, "user:xxxxx@") {
		t.Fatalf("Download() error = %q, want the redacted userinfo", msg)
	}
	if !strings.Contains(msg, "unexpected HTTP status 403 Forbidden") {
		t.Fatalf("Download() error = %q, want it to name the status", msg)
	}
}

func TestSdk_Download_RedactsRequestBuildError(t *testing.T) {
	// A space in the host is percent-encoded by URL.String, and http.NewRequest
	// rejects the encoded escape in the host.
	u := &url.URL{Scheme: "http", User: url.UserPassword("user", "s3cret"), Host: "in valid", Path: "/repro.zip", RawQuery: "token=abc123"}

	sdk := newDownloadTestSDK(t)
	_, err := sdk.Download("test-sdk@1.0.0", u, nil)
	if err == nil {
		t.Fatal("Download() error = nil, want a request build error")
	}
	if msg := err.Error(); strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("Download() error = %q, want the credentials and the query token redacted", msg)
	}
}

func TestSdk_Download_RedactsConnectionError(t *testing.T) {
	u, err := url.Parse("http://user:s3cret@127.0.0.1:1/repro.zip?token=abc123")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}

	sdk := newDownloadTestSDK(t)
	_, err = sdk.Download("test-sdk@1.0.0", u, nil)
	if err == nil {
		t.Fatal("Download() error = nil, want a connection error")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("Download() error = %q, want the password and the query token redacted", msg)
	}
	if !strings.Contains(msg, "user:xxxxx@") || !strings.Contains(msg, "token=xxxxx") {
		t.Fatalf("Download() error = %q, want the redacted userinfo and query", msg)
	}
}

func TestSdk_MoveRemoteFileRedactsParseError(t *testing.T) {
	sdk := newDownloadTestSDK(t)
	err := sdk.moveRemoteFile(&plugin.PreInstallPackageItem{Path: "http://user:Zq9%ss@127.0.0.1/repro.zip"}, t.TempDir())
	if err == nil {
		t.Fatal("moveRemoteFile() error = nil, want a parse error")
	}
	if msg := err.Error(); strings.Contains(msg, "Zq9") || strings.Contains(msg, "%ss") {
		t.Fatalf("moveRemoteFile() error = %q, want the rejected URL credentials hidden", msg)
	}
}

func TestSdk_MoveLocalFileRedactsURL(t *testing.T) {
	sdk := newDownloadTestSDK(t)
	source := "ftp://user:s3cret@127.0.0.1:1/demo-1.0.0.zip?token=abc123"

	var out bytes.Buffer
	pterm.SetDefaultOutput(&out)
	defer pterm.SetDefaultOutput(os.Stdout)

	err := sdk.moveLocalFile(&plugin.PreInstallPackageItem{Path: source}, t.TempDir(), new(localMoves))
	if err == nil {
		t.Fatal("moveLocalFile() error = nil, want the missing source file reported")
	}
	if msg := err.Error(); strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("moveLocalFile() error = %q, want the password and the query token redacted", msg)
	}
	printed := out.String()
	if !strings.Contains(printed, "Moving") {
		t.Fatalf("moveLocalFile() printed %q, want the progress line", printed)
	}
	if strings.Contains(printed, "s3cret") || strings.Contains(printed, "abc123") {
		t.Fatalf("moveLocalFile() printed %q, want the password and the query token redacted", printed)
	}
}

func TestSdk_Download_UserAgent(t *testing.T) {
	tests := []struct {
		name    string
		plugin  *plugin.Wrapper
		headers map[string]string
		want    string
	}{
		{
			name:   "the agent of the plugin",
			plugin: &plugin.Wrapper{Metadata: &plugin.Metadata{Name: "gradle", Version: "0.0.3"}},
			want:   "vfox/1.0.13 vfox-gradle/0.0.3",
		},
		{
			name:    "an agent from PreInstall wins",
			plugin:  &plugin.Wrapper{Metadata: &plugin.Metadata{Name: "gradle", Version: "0.0.3"}},
			headers: map[string]string{"User-Agent": "custom"},
			want:    "custom",
		},
		{
			name:    "an agent from PreInstall in lower case wins",
			plugin:  &plugin.Wrapper{Metadata: &plugin.Metadata{Name: "gradle", Version: "0.0.3"}},
			headers: map[string]string{"user-agent": "custom"},
			want:    "custom",
		},
		{
			name: "no plugin",
			want: "vfox/1.0.13",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Values("User-Agent")
				_, _ = w.Write([]byte("the archive bytes"))
			}))
			defer srv.Close()

			sdk := newDownloadTestSDK(t)
			sdk.envContext.RuntimeVersion = "1.0.13"
			sdk.plugin = tt.plugin
			u, err := url.Parse(srv.URL + "/repro.zip")
			if err != nil {
				t.Fatalf("parse url: %v", err)
			}
			if _, err = sdk.Download("test-sdk@1.0.0", u, tt.headers); err != nil {
				t.Fatalf("Download() error = %v", err)
			}
			if len(got) != 1 || got[0] != tt.want {
				t.Fatalf("server saw User-Agent %q, want [%q]", got, tt.want)
			}
		})
	}
}

func TestSdk_Download_InvalidProxyURL(t *testing.T) {
	sdk := newDownloadTestSDK(t)
	sdk.envContext.UserConfig.Proxy = &config.Proxy{Enable: true, Url: "http://user:secret@proxy.example.com:80%80"}
	u, err := url.Parse("http://vfox.invalid/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	if _, err = sdk.Download("test-sdk@1.0.0", u, nil); err == nil {
		t.Fatal("Download() error = nil, want an error for the proxy URL")
	}
}

// failFirst answers the first n requests with fail and the others with body,
// and counts all of them.
func failFirst(t *testing.T, n int32, body string, fail http.HandlerFunc) (*url.URL, *atomic.Int32) {
	t.Helper()
	requests := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) <= n {
			fail(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL + "/repro.zip")
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	return u, requests
}

func answer(status int, retryAfter string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(status)
	}
}

func cutBody(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", "1000")
	_, _ = w.Write([]byte("more bytes than the whole archive has"))
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

func TestSdk_Download_Retries(t *testing.T) {
	const always = 1000
	for _, tc := range []struct {
		name     string
		retries  int
		failures int32
		fail     http.HandlerFunc
		requests int32
		want     []string // what the error says; none if the download succeeds
	}{
		{"succeeds after two 503", 3, 2, answer(503, ""), 3, nil},
		{"succeeds after a cut body", 3, 1, cutBody, 2, nil},
		{"succeeds after a closed connection", 3, 1, func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, 2, nil},
		{"uses up its retries", 3, always, answer(503, ""), 4, []string{"503 Service Unavailable"}},
		{"uses up its retries on cut bodies", 1, always, cutBody, 2, []string{"unexpected EOF"}},
		{"does not retry 404", 3, always, answer(404, ""), 1, []string{"source file not found"}},
		{"does not retry 403", 3, always, answer(403, ""), 1, []string{"403 Forbidden"}},
		{"fails at once on a long Retry-After", 3, always, answer(429, "120"), 1, []string{"429 Too Many Requests", "asked to wait 2m0s"}},
		{"makes one request by default", 0, always, answer(503, "120"), 1, []string{"503 Service Unavailable"}},
		{"makes one request by default on a cut body", 0, always, cutBody, 1, []string{"unexpected EOF"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, requests := failFirst(t, tc.failures, "the archive bytes", tc.fail)
			sdk := newDownloadTestSDK(t)
			sdk.envContext.UserConfig.Plugin.HTTP = &config.HTTP{Retries: tc.retries, RetryWait: time.Millisecond}

			path, err := sdk.Download("test-sdk@1.0.0", u, nil)
			if got := requests.Load(); got != tc.requests {
				t.Errorf("the server saw %d requests, want %d", got, tc.requests)
			}
			entries, readErr := os.ReadDir(sdk.InstallPath)
			if readErr != nil {
				t.Fatalf("read SDK directory: %v", readErr)
			}
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Download() error = %v", err)
				}
				if got, err := os.ReadFile(path); err != nil || string(got) != "the archive bytes" {
					t.Errorf("downloaded %q, %v", got, err)
				}
				if len(entries) != 1 {
					t.Errorf("Download() left %v, want one directory", entries)
				}
				return
			}
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Download() error = %v, want %q", err, want)
				}
			}
			if tc.retries == 0 && err != nil && strings.Contains(err.Error(), "asked to wait") {
				t.Errorf("Download() error = %v, want the one of a version without retries", err)
			}
			if len(entries) != 0 {
				t.Errorf("Download() left %v, want nothing", entries)
			}
		})
	}
}

// A server that does not answer in time is asked again.
func TestSdk_Download_RetriesATimeout(t *testing.T) {
	done := make(chan struct{})
	u, requests := failFirst(t, 1, "the archive bytes", func(http.ResponseWriter, *http.Request) { <-done })
	defer close(done)
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	transport := original.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 500 * time.Millisecond
	http.DefaultTransport = transport

	sdk := newDownloadTestSDK(t)
	sdk.envContext.UserConfig.Plugin.HTTP = &config.HTTP{Retries: 1, RetryWait: time.Millisecond}
	if _, err := sdk.Download("test-sdk@1.0.0", u, nil); err != nil {
		t.Errorf("Download() error = %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("the server saw %d requests, want 2", got)
	}
}

// For an https: URL the proxy answers the CONNECT.
func TestSdk_Download_RetriesTheStatusOfAProxy(t *testing.T) {
	proxy, requests := failFirst(t, 1000, "", answer(503, ""))
	u, err := url.Parse("https://vfox.invalid/repro.zip")
	if err != nil {
		t.Fatal(err)
	}
	sdk := newDownloadTestSDK(t)
	sdk.envContext.UserConfig.Proxy = &config.Proxy{Enable: true, Url: "http://" + proxy.Host}
	sdk.envContext.UserConfig.Plugin.HTTP = &config.HTTP{Retries: 2, RetryWait: time.Millisecond}
	if _, err := sdk.Download("test-sdk@1.0.0", u, nil); err == nil || !strings.Contains(err.Error(), "Service Unavailable") {
		t.Errorf("Download() error = %v", err)
	}
	if got := requests.Load(); got != 3 {
		t.Errorf("the proxy saw %d requests, want 3", got)
	}
}

func TestSdk_Download_SaysThatItRetries(t *testing.T) {
	// The first pause is the one of the setting, the second the one of the server.
	var failures atomic.Int32
	u, _ := failFirst(t, 2, "the archive bytes", func(w http.ResponseWriter, r *http.Request) {
		if failures.Add(1) == 1 {
			answer(503, "")(w, r)
			return
		}
		answer(503, "1")(w, r)
	})
	sdk := newDownloadTestSDK(t)
	sdk.envContext.UserConfig.Plugin.HTTP = &config.HTTP{Retries: 3, RetryWait: 300 * time.Millisecond}

	stderr := os.Stderr
	defer func() { os.Stderr = stderr }()
	log, err := os.Create(filepath.Join(t.TempDir(), "err.log"))
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = log
	start := time.Now()
	_, err = sdk.Download("alpha@1.0.0", u, nil)
	elapsed := time.Since(start)
	os.Stderr = stderr
	if closeErr := log.Close(); err != nil || closeErr != nil {
		t.Fatalf("Download() error = %v, close error = %v", err, closeErr)
	}
	if elapsed < 1300*time.Millisecond {
		t.Errorf("took %s, want at least both pauses", elapsed)
	}
	got, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"alpha@1.0.0: HTTP 503 Service Unavailable, trying again in 300ms (attempt 2 of 4)\n",
		"alpha@1.0.0: HTTP 503 Service Unavailable, trying again in 1s (attempt 3 of 4)\n",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("stderr = %q, want %q", got, want)
		}
	}
}

func TestSdk_Download_HostHeaderOverrideAndRejection(t *testing.T) {
	var gotHost, gotControl string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotControl = r.Header.Get("X-One")
		_, _ = w.Write([]byte("archive-bytes"))
	}))
	defer srv.Close()

	sdk := newDownloadTestSDK(t)
	u, err := url.Parse(srv.URL + "/pkg.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Host", "host"} {
		gotHost, gotControl = "", ""
		path, err := sdk.Download("pkg@1.0.0", u, map[string]string{key: "mirror.internal", "X-One": "yes"})
		if err != nil {
			t.Fatalf("Download(%s): %v", key, err)
		}
		_ = os.Remove(path)
		if gotHost != "mirror.internal" || gotControl != "yes" {
			t.Fatalf("key %s: got Host=%q X-One=%q", key, gotHost, gotControl)
		}
	}
	if _, err := sdk.Download("pkg@1.0.0", u, map[string]string{"Host": "https://user:TOKEN@mirror.corp"}); err == nil {
		t.Fatal("expected invalid Host header to fail")
	} else if strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("error leaked secret: %v", err)
	}
}

func TestSdk_Download_HostHeaderOverrideThroughProxy(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan [2]string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		tp := textproto.NewReader(bufio.NewReader(conn))
		reqLine, err := tp.ReadLine()
		if err == nil {
			if hdrs, err := tp.ReadMIMEHeader(); err == nil {
				got <- [2]string{reqLine, hdrs.Get("Host")}
			}
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 13\r\nConnection: close\r\n\r\narchive-bytes")
	}()

	sdk := newDownloadTestSDK(t)
	sdk.envContext.UserConfig.Proxy = &config.Proxy{Enable: true, Url: "http://" + ln.Addr().String()}
	u, err := url.Parse("http://10.0.0.5/pkg.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	path, err := sdk.Download("pkg@1.0.0", u, map[string]string{"Host": "mirror.internal"})
	if err != nil {
		t.Fatalf("Download via proxy: %v", err)
	}
	defer os.Remove(path)
	pair := <-got
	if pair[0] != "GET http://10.0.0.5/pkg.tar.gz HTTP/1.1" || pair[1] != "mirror.internal" {
		t.Fatalf("proxy saw line=%q host=%q", pair[0], pair[1])
	}
}

func TestSdk_FetchAndVerifyRemoteFile_GitHubMirrorDropsHostHeader(t *testing.T) {
	var gotHost, gotAuth, gotControl string
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotAuth = r.Header.Get("Authorization")
		gotControl = r.Header.Get("X-One")
		_, _ = w.Write([]byte("archive-bytes"))
	}))
	defer mirror.Close()

	mirrorURL, err := url.Parse(mirror.URL)
	if err != nil {
		t.Fatal(err)
	}

	sdk := newDownloadTestSDK(t)
	sdk.envContext.UserConfig.GitHub = &config.GitHub{BaseURL: mirror.URL}

	for _, key := range []string{"Host", "host", "HOST"} {
		gotHost, gotAuth, gotControl = "", "", ""
		info := &plugin.PreInstallPackageItem{
			Version: "1.0.0",
			Path:    "https://github.com/org/repo/archive/v1.0.0.tar.gz",
			Headers: map[string]string{
				key:             "github.com",
				"Authorization": "Bearer secret",
				"X-One":         "yes",
			},
		}
		path, err := sdk.fetchAndVerifyRemoteFile(info, nil)
		if err != nil {
			t.Fatalf("fetchAndVerifyRemoteFile(%s): %v", key, err)
		}
		removeDownload(path)
		if gotHost != mirrorURL.Host || gotAuth != "" || gotControl != "yes" {
			t.Fatalf("key %s: mirror saw Host=%q Authorization=%q X-One=%q, want Host=%q Authorization=\"\" X-One=\"yes\"",
				key, gotHost, gotAuth, gotControl, mirrorURL.Host)
		}
		if info.Headers[key] != "github.com" {
			t.Fatalf("key %s: info.Headers mutated: %v", key, info.Headers)
		}
	}

	// Non-rewritten URLs must still honor the plugin's Host override even when github.baseUrl is set.
	gotHost, gotAuth, gotControl = "", "", ""
	directInfo := &plugin.PreInstallPackageItem{
		Version: "1.0.0",
		Path:    mirror.URL + "/direct.tar.gz",
		Headers: map[string]string{
			"host":  "override.internal",
			"X-One": "yes",
		},
	}
	path, err := sdk.fetchAndVerifyRemoteFile(directInfo, nil)
	if err != nil {
		t.Fatalf("fetchAndVerifyRemoteFile(direct): %v", err)
	}
	removeDownload(path)
	if gotHost != "override.internal" || gotControl != "yes" {
		t.Fatalf("direct: server saw Host=%q X-One=%q, want Host=%q X-One=%q",
			gotHost, gotControl, "override.internal", "yes")
	}
}
