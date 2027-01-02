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

package http

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/plugin/luai/codec"
	"github.com/version-fox/vfox/internal/shared/util"

	"github.com/version-fox/vfox/internal/config"
	lua "github.com/yuin/gopher-lua"
)

const jsonUrl = `https://version-fox.github.io/vfox-plugins/index.json`

func TestWithConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skip on windows, the proxy won't error on windows.")
	}

	const str = `
	local http = require("http")
	assert(type(http) == "table")
	assert(type(http.get) == "function")
	local resp, err = http.get({
        url = jsonUrl
    })
	print(err)
	assert(err == 'Get "'.. jsonUrl .. '": proxyconnect tcp: dial tcp 127.0.0.1:80: connect: connection refused')
	`
	s := lua.NewState()
	defer s.Close()

	s.SetGlobal("jsonUrl", lua.LString(jsonUrl))

	Preload(s, &config.Proxy{
		Enable: true,
		Url:    "http://127.0.0.1",
	}, nil)

	if err := s.DoString(str); err != nil {
		t.Error(err)
	}
}
func TestGetRequest(t *testing.T) {
	const str = `
	local http = require("http")
	assert(type(http) == "table")
	assert(type(http.get) == "function")
	local resp, err = http.get({
        url = jsonUrl
    })
	assert(err == nil)
	assert(resp.status_code == 200)
	assert(resp.headers['Content-Type'] == 'application/json; charset=utf-8')
	`
	eval(str, t)
}

func TestHeadRequest(t *testing.T) {
	const str = `
	local http = require("http")
	assert(type(http) == "table")
	assert(type(http.get) == "function")
	local resp, err = http.head({
        url = jsonUrl
    })
	assert(err == nil)
	assert(resp.status_code == 200)
	assert(resp.content_length ~= 0)
	`
	eval(str, t)
}

func TestDownloadFile(t *testing.T) {
	const body = "index bytes"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/index.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	indexPath := filepath.ToSlash(filepath.Join(t.TempDir(), "index.json"))
	missingPath := filepath.ToSlash(filepath.Join(t.TempDir(), "xxx.json"))
	str := fmt.Sprintf(`
	local http = require("http")
	assert(type(http) == "table")
	assert(type(http.get) == "function")
	local err = http.download_file({ url = %q }, %q)
	assert(err == nil, tostring(err))
	local err = http.download_file({ url = %q }, %q)
	assert(err == "file not found", tostring(err))
	`, srv.URL+"/index.json", indexPath, srv.URL+"/xxx.json", missingPath)
	eval(str, t)
	data, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(data) != body {
		t.Fatalf("downloaded content = %q, want %q", data, body)
	}
	if util.FileExists(missingPath) {
		t.Error("a 404 must not create the target file")
	}
}

func TestGzipEncodedResponse(t *testing.T) {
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

	// download_file saves the file as the server has it; get still decodes text.
	target := filepath.ToSlash(filepath.Join(t.TempDir(), "sdk.tar.gz"))
	eval(fmt.Sprintf(`
	local http = require("http")
	local err = http.download_file({ url = %q }, %q)
	assert(err == nil, tostring(err))
	local resp, err = http.get({ url = %q })
	assert(err == nil, tostring(err))
	assert(resp.body == "the tar inside", resp.body)
	`, srv.URL+"/sdk.tar.gz", target, srv.URL+"/sdk.tar.gz"), t)
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if !bytes.Equal(got, archive.Bytes()) {
		t.Fatalf("saved %d bytes %q, want the %d bytes the server sent", len(got), got, archive.Len())
	}
}

func TestDownloadFileKeepsAcceptEncodingOfThePlugin(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Accept-Encoding")
		_, _ = w.Write([]byte("the archive bytes"))
	}))
	defer srv.Close()

	target := filepath.ToSlash(filepath.Join(t.TempDir(), "sdk.tar.gz"))
	eval(fmt.Sprintf(`
	local http = require("http")
	local err = http.download_file({ url = %q, headers = { ["Accept-Encoding"] = "br" } }, %q)
	assert(err == nil, tostring(err))
	`, srv.URL+"/sdk.tar.gz", target), t)
	if got != "br" {
		t.Fatalf("Accept-Encoding = %q, want the %q the plugin set", got, "br")
	}
}

func TestDownloadFileRejectsUnexpectedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html>refused</html>"))
	}))
	defer srv.Close()

	refusedPath := filepath.ToSlash(filepath.Join(t.TempDir(), "refused.zip"))
	str := fmt.Sprintf(`
	local http = require("http")
	local err = http.download_file({ url = %q }, %q)
	assert(err ~= nil, "must return an error")
	assert(string.find(err, "unexpected HTTP status 403 Forbidden", 1, true) ~= nil, tostring(err))
	assert(io.open(%q) == nil, "no file must be created")
	`, srv.URL+"/refused.zip", refusedPath, refusedPath)
	eval(str, t)
	if util.FileExists(refusedPath) {
		t.Error("a refused download must not create the target file")
	}
}

func eval(str string, t *testing.T) {
	s := lua.NewState()
	defer s.Close()

	s.SetGlobal("jsonUrl", lua.LString(jsonUrl))
	Preload(s, config.EmptyProxy, nil)

	if err := s.DoString(str); err != nil {
		t.Error(err)
	}
}

// The errors returned to a plugin must not echo the credentials or the query
// tokens of its URL, whether the request fails to parse or to connect.
func TestURLErrorsAreRedacted(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		secrets []string
	}{
		{"connection refused", "http://user:s3cret@127.0.0.1:1/file.zip?token=abc123", []string{"s3cret", "abc123"}},
		{"rejected by url.Parse", `http://user:Zq9%ss@127.0.0.1/file.zip`, []string{"Zq9", "%ss"}},
	}
	for _, tc := range cases {
		for _, method := range []string{"get", "head", "download_file"} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				s := lua.NewState()
				defer s.Close()
				Preload(s, config.EmptyProxy, nil)
				s.SetGlobal("url", lua.LString(tc.url))
				s.SetGlobal("dest", lua.LString(filepath.Join(t.TempDir(), "out")))
				script := fmt.Sprintf(`local http = require("http")
local resp, err = http.%s({url = url})
assert(resp == nil)
assert(err ~= nil)
errMsg = err`, method)
				if method == "download_file" {
					script = `local http = require("http")
local err = http.download_file({url = url}, dest)
assert(err ~= nil)
errMsg = err`
				}
				if err := s.DoString(script); err != nil {
					t.Fatal(err)
				}
				msg := s.GetGlobal("errMsg").String()
				for _, secret := range tc.secrets {
					if strings.Contains(msg, secret) {
						t.Errorf("error = %q, want %q redacted", msg, secret)
					}
				}
			})
		}
	}
}

// The progress bar label is the base of the URL path, so a query token is not
// printed while a download runs.
func TestDownloadFileLabelUsesURLPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("archive bytes"))
	}))
	defer srv.Close()

	var out bytes.Buffer
	s := lua.NewState()
	defer s.Close()
	PreloadWithOptions(s, config.EmptyProxy, nil, Options{Output: &out})
	s.SetGlobal("url", lua.LString(srv.URL+"/file.zip?token=abc123"))
	s.SetGlobal("dest", lua.LString(filepath.Join(t.TempDir(), "file.zip")))
	if err := s.DoString(`local http = require("http"); assert(http.download_file({url = url}, dest) == nil)`); err != nil {
		t.Fatal(err)
	}
	printed := out.String()
	if !strings.Contains(printed, "file.zip") {
		t.Fatalf("progress output = %q, want the file name as the label", printed)
	}
	if strings.Contains(printed, "abc123") {
		t.Fatalf("progress output = %q, want the query token redacted", printed)
	}
}

func setUserAgent(L *lua.LState, ua string) {
	L.SetGlobal(codec.NavigatorObjKey, codec.MustMarshal(L, codec.Navigator{UserAgent: ua}))
}

func TestUserAgentDefault(t *testing.T) {
	uaCh := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uaCh <- r.UserAgent()
		_, _ = w.Write([]byte(`ok`))
	}))
	defer server.Close()

	ls := lua.NewState()
	ua := "vfox/0.7.0 vfox-nodejs/0.3.0"
	setUserAgent(ls, ua)
	defer ls.Close()
	Preload(ls, config.EmptyProxy, nil)

	script := fmt.Sprintf(`
	local http = require("http")
	local resp, err = http.get({
	    url = "%s"
	})
	assert(err == nil)
	assert(resp.status_code == 200)
	`, server.URL)
	if err := ls.DoString(script); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	select {
	case ua := <-uaCh:
		expected := "vfox/0.7.0 vfox-nodejs/0.3.0"
		if ua != expected {
			t.Fatalf("expected user-agent %q, got %q", expected, ua)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for request")
	}
}

func TestUserAgentAppend(t *testing.T) {
	uaCh := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uaCh <- r.UserAgent()
		_, _ = w.Write([]byte(`ok`))
	}))
	defer server.Close()

	ls := lua.NewState()
	ua := "vfox/0.7.0 vfox-nodejs/0.3.0"
	setUserAgent(ls, ua)
	defer ls.Close()

	Preload(ls, config.EmptyProxy, nil)

	script := fmt.Sprintf(`
	local http = require("http")
	local resp, err = http.get({
	    url = "%s",
	    headers = {
	        ["User-Agent"] = "custom-agent"
	    }
	})
	assert(err == nil)
	assert(resp.status_code == 200)
	`, server.URL)
	if err := ls.DoString(script); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	select {
	case ua := <-uaCh:
		expected := "custom-agent"
		if ua != expected {
			t.Fatalf("expected user-agent %q, got %q", expected, ua)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for request")
	}
}

// Exercise the same clients used by Lua, with short deadlines for local tests.
func TestRequestTimeouts(t *testing.T) {
	for _, proxyEnabled := range []bool{false, true} {
		for _, method := range []string{"get", "head", "download_file"} {
			for _, stallBody := range []bool{false, true} {
				if method == "head" && stallBody {
					continue
				}
				t.Run(fmt.Sprintf("proxy=%t/%s/body=%t", proxyEnabled, method, stallBody), func(t *testing.T) {
					t.Parallel()
					release := make(chan struct{})
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if stallBody {
							w.Header().Set("Content-Length", "100")
							w.WriteHeader(http.StatusOK)
							w.(http.Flusher).Flush()
						}
						select {
						case <-r.Context().Done():
						case <-release:
						case <-time.After(2 * time.Second):
						}
					}))
					defer server.Close()
					defer close(release)
					m := newModule(&config.Proxy{Enable: proxyEnabled, Url: server.URL}, nil)
					if m.client.Timeout != 30*time.Second || m.downloadClient.Timeout != 30*time.Minute {
						t.Fatal("unexpected default request/download deadlines")
					}
					m.client.Timeout = 100 * time.Millisecond
					m.downloadClient.Timeout = 100 * time.Millisecond
					ls := lua.NewState()
					defer ls.Close()
					ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
					url := server.URL
					if proxyEnabled {
						url = "http://vfox-timeout.invalid/manifest"
					}
					ls.SetGlobal("url", lua.LString(url))
					ls.SetGlobal("destination", lua.LString(filepath.Join(t.TempDir(), "download")))
					script := fmt.Sprintf(`local resp, err = http.%s({url = url}); assert(resp == nil); assert(string.find(err, "deadline exceeded") or string.find(err, "timeout"), err)`, method)
					if method == "download_file" {
						script = `local err = http.download_file({url = url}, destination); assert(string.find(err, "deadline exceeded") or string.find(err, "timeout"), err)`
					}
					if err := ls.DoString(script); err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

func TestDownloadUsesSeparateDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		_, _ = w.Write([]byte("complete download"))
	}))
	defer server.Close()
	m := newModule(config.EmptyProxy, nil)
	m.client.Timeout = time.Millisecond
	m.downloadClient.Timeout = time.Second
	ls := lua.NewState()
	defer ls.Close()
	ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
	ls.SetGlobal("url", lua.LString(server.URL))
	destination := filepath.Join(t.TempDir(), "download")
	ls.SetGlobal("destination", lua.LString(destination))
	if err := ls.DoString(`assert(http.download_file({url = url}, destination) == nil)`); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(destination)
	if err != nil || string(body) != "complete download" {
		t.Fatalf("download = %q, err = %v", body, err)
	}
}

// retryServer answers by the path: /STATUS/N fails the first N requests with
// STATUS, /cut/N breaks off their body, and the ones after that get "body".
// The returned function tells how many requests a path has had.
func retryServer(t *testing.T) (string, func(path string) int) {
	t.Helper()
	var mu sync.Mutex
	seen := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path]++
		count := seen[r.URL.Path]
		mu.Unlock()
		var kind string
		var failures int
		if _, err := fmt.Sscanf(strings.ReplaceAll(r.URL.Path, "/", " "), "%s %d", &kind, &failures); err != nil {
			t.Errorf("path %q: %v", r.URL.Path, err)
		}
		w.Header().Set("X-Request", fmt.Sprint(count))
		if after := r.URL.Query().Get("after"); after != "" {
			w.Header().Set("Retry-After", after)
		}
		var status int
		switch {
		case count > failures:
			_, _ = w.Write([]byte("body"))
		case kind == "cut":
			w.Header().Set("Content-Length", "1000")
			_, _ = w.Write([]byte("longer than the body"))
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		default:
			_, _ = fmt.Sscan(kind, &status)
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return seen[path]
	}
}

func TestRetries(t *testing.T) {
	url, seen := retryServer(t)
	target := filepath.ToSlash(filepath.Join(t.TempDir(), "file"))
	for _, tc := range []struct {
		name, path, script string
		requests           int
	}{
		{"get", "/503/2", `
			local resp, err = http.get({url = url, retries = 3, retry_wait = 0})
			assert(err == nil and resp.status_code == 200 and resp.body == "body", tostring(err))
			assert(resp.attempts == 3 and resp.headers["X-Request"] == "3")`, 3},
		{"get used up", "/503/99", `
			local resp, err = http.get({url = url, retries = 2, retry_wait = 0})
			assert(err == nil and resp.status_code == 503 and resp.body == "", tostring(err))
			assert(resp.attempts == 3 and resp.headers["X-Request"] == "3")`, 3},
		{"get cut", "/cut/1", `
			local resp, err = http.get({url = url, retries = 1, retry_wait = 0})
			assert(err == nil and resp.body == "body" and resp.attempts == 2, tostring(err))`, 2},
		{"get cut without retries", "/cut/98", `
			local resp, err = http.get({url = url})
			assert(resp == nil and err == "unexpected EOF", tostring(err))`, 1},
		{"get 404", "/404/99", `
			local resp, err = http.get({url = url, retries = 3, retry_wait = 0})
			assert(err == nil and resp.status_code == 404 and resp.attempts == 1, tostring(err))`, 1},
		{"get without retries", "/503/98", `
			local resp, err = http.get({url = url})
			assert(err == nil and resp.status_code == 503 and resp.attempts == 1, tostring(err))`, 1},
		{"get with a long Retry-After", "/429/99", `
			local resp, err = http.get({url = url .. "?after=120", retries = 3, retry_wait = 0})
			assert(err == nil and resp.status_code == 429 and resp.attempts == 1, tostring(err))
			assert(resp.headers["Retry-After"] == "120")`, 1},
		{"head", "/502/1", `
			local resp, err = http.head({url = url, retries = 1, retry_wait = 0})
			assert(err == nil and resp.status_code == 200 and resp.attempts == 2, tostring(err))
			assert(resp.body == nil and resp.content_length == 4)`, 2},
		{"download", "/500/1", `
			local err = http.download_file({url = url, retries = 1, retry_wait = 0}, target)
			assert(err == nil, tostring(err))
			local f = assert(io.open(target))
			local body = f:read("*a")
			f:close()
			assert(body == "body")`, 2},
		{"download cut", "/cut/2", `
			local err = http.download_file({url = url, retries = 2, retry_wait = 0}, target)
			assert(err == nil, tostring(err))
			local f = assert(io.open(target))
			local body = f:read("*a")
			f:close()
			assert(body == "body")`, 3},
		{"download used up", "/504/99", `
			local err = http.download_file({url = url, retries = 1, retry_wait = 0}, target)
			assert(string.find(err, "504 Gateway Timeout", 1, true), tostring(err))`, 2},
		{"download without retries", "/503/97", `
			local err = http.download_file({url = url}, target)
			assert(string.find(err, "503 Service Unavailable", 1, true), tostring(err))`, 1},
		{"download with a long Retry-After", "/429/98", `
			local err = http.download_file({url = url .. "?after=120", retries = 3}, target)
			assert(string.find(err, "429 Too Many Requests", 1, true), tostring(err))
			assert(string.find(err, "asked to wait 2m0s", 1, true), tostring(err))`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eval(fmt.Sprintf("local http, url, target = require('http'), %q, %q\n", url+tc.path, target)+tc.script, t)
			if got := seen(tc.path); got != tc.requests {
				t.Errorf("the server saw %d requests, want %d", got, tc.requests)
			}
		})
	}
}

// For an https: URL the proxy answers the CONNECT.
func TestRetriesOfTheStatusOfAProxy(t *testing.T) {
	var requests atomic.Int32
	var after atomic.Value
	after.Store("")
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", after.Load().(string))
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	s := lua.NewState()
	defer s.Close()
	Preload(s, &config.Proxy{Enable: true, Url: proxy.URL}, nil)
	for _, tc := range []struct {
		after, want string
		requests    int32
	}{
		{"", "Bad Gateway", 2},
		{"120", "asked to wait 2m0s", 1},
	} {
		after.Store(tc.after)
		for _, call := range []string{"local _, err = http.get(request)", "local err = http.download_file(request, 'unused')"} {
			requests.Store(0)
			if err := s.DoString(fmt.Sprintf(`
				local http = require("http")
				local request = {url = "https://vfox.invalid/", retries = 1, retry_wait = 0}
				%s
				assert(string.find(err, %q, 1, true), tostring(err))`, call, tc.want)); err != nil {
				t.Error(err)
			}
			if got := requests.Load(); got != tc.requests {
				t.Errorf("%s: the proxy saw %d requests, want %d", call, got, tc.requests)
			}
		}
	}
}

func TestRetriesRejectBadValues(t *testing.T) {
	url, seen := retryServer(t)
	for _, field := range []string{
		"retries = -1", "retries = 2147483648", "retries = 1.5", "retries = 0/0", "retries = math.huge", "retries = '3'", "retries = true",
		"retry_wait = -1", "retry_wait = 0/0", "retry_wait = '3'", "retry_wait = {}",
	} {
		name, _, _ := strings.Cut(field, " ")
		eval(fmt.Sprintf(`
			local http = require("http")
			local request = {url = %q, %s}
			for _, call in ipairs({http.get, http.head}) do
				local resp, err = call(request)
				assert(resp == nil and string.find(err, "%s must be", 1, true), tostring(err))
			end
			local err = http.download_file(request, "unused")
			assert(string.find(err, "%s must be", 1, true), tostring(err))
		`, url+"/200/0", field, name, name), t)
	}
	if got := seen("/200/0"); got != 0 {
		t.Errorf("the server saw %d requests, want none", got)
	}
}

// The setting gives the wait of a call that asks for retries, but its number of
// retries is for the archives that vfox downloads.
func TestRetriesAndTheSettings(t *testing.T) {
	url, seen := retryServer(t)
	s := lua.NewState()
	defer s.Close()
	Preload(s, config.EmptyProxy, &config.HTTP{Retries: 5, RetryWait: 300 * time.Millisecond})
	run := func(path, fields string) time.Duration {
		t.Helper()
		start := time.Now()
		if err := s.DoString(fmt.Sprintf(`assert(require("http").get({url = %q%s}))`, url+path, fields)); err != nil {
			t.Fatal(err)
		}
		return time.Since(start)
	}
	run("/503/99", "")
	if got := seen("/503/99"); got != 1 {
		t.Errorf("a call without retries made %d requests, want 1", got)
	}
	if took := run("/503/1", ", retries = 1"); took < 300*time.Millisecond || seen("/503/1") != 2 {
		t.Errorf("a call with retries made %d requests in %s, want 2 and the wait of the setting", seen("/503/1"), took)
	}
}

// sentRequest is a request as it leaves the module.
type sentRequest struct{ method, url, authorization string }

// fakeTransport records each request and answers it with the status and the
// Location that answer returns, so that no test reaches GitHub.
type fakeTransport struct {
	sent   []sentRequest
	answer func(req *http.Request) (status int, location string)
}

func (f *fakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	f.sent = append(f.sent, sentRequest{req.Method, req.URL.String(), strings.Join(req.Header.Values("Authorization"), ",")})
	status, location := http.StatusOK, ""
	if f.answer != nil {
		status, location = f.answer(req)
	}
	header := http.Header{}
	if location != "" {
		header.Set("Location", location)
	}
	return &http.Response{StatusCode: status, Header: header, Body: http.NoBody, Request: req}, nil
}

// runWithTransport runs script with http, and target, a file to download to.
func runWithTransport(t *testing.T, transport *fakeTransport, script string) {
	t.Helper()
	s := lua.NewState()
	defer s.Close()
	PreloadWithOptions(s, config.EmptyProxy, nil, Options{
		Output:        &bytes.Buffer{},
		WrapTransport: func(http.RoundTripper) http.RoundTripper { return transport },
	})
	s.SetGlobal("target", lua.LString(filepath.Join(t.TempDir(), "file")))
	if err := s.DoString("local http = require('http')\n" + script); err != nil {
		t.Fatal(err)
	}
}

func TestGitHubTokenIsForTheGitHubAPIOnly(t *testing.T) {
	const api = "https://api.github.com/repos/acme/tool/releases"
	for _, tc := range []struct{ name, token, url, headers, want string }{
		{"api", "secret", api, "", "Bearer secret"},
		{"api with its port", "secret", "https://api.github.com:443/x", "", "Bearer secret"},
		{"token with spaces around it", " secret\n", api, "", "Bearer secret"},
		{"no token", "", api, "", ""},
		{"blank token", " \n", api, "", ""},
		{"header of the plugin", "secret", api, `["authorization"] = "token mine"`, "token mine"},
		{"empty header of the plugin", "secret", api, `Authorization = ""`, ""},
		{"host override", "secret", api, `Host = "mirror.example"`, ""},
		{"host override with port", "secret", api, `Host = "api.github.com:443"`, ""},
		{"not encrypted", "secret", "http://api.github.com/x", "", ""},
		{"another port", "secret", "https://api.github.com:8443/x", "", ""},
		{"longer host", "secret", "https://api.github.com.example/x", "", ""},
		{"subdomain", "secret", "https://x.api.github.com/x", "", ""},
		{"download from github.com", "secret", "https://github.com/acme/tool/releases/download/v1/tool.zip", "", ""},
		{"mirror with the API in its path", "secret", "https://mirror.example/https://api.github.com/x", "", ""},
		{"API as the user of another host", "secret", "https://api.github.com@mirror.example/x", "", "Basic YXBpLmdpdGh1Yi5jb206"},
		{"user in the URL", "secret", "https://me:pw@api.github.com/x", "", "Basic bWU6cHc="},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", tc.token)
			transport := &fakeTransport{}
			runWithTransport(t, transport, fmt.Sprintf(`
				local request = {url = %q, headers = {%s}}
				assert(http.get(request))
				assert(http.head(request))
				assert(http.download_file(request, target) == nil)`, tc.url, tc.headers))
			if len(transport.sent) != 3 {
				t.Fatalf("sent %v, want one request for each function", transport.sent)
			}
			for _, sent := range transport.sent {
				if sent.authorization != tc.want {
					t.Errorf("%s %s: Authorization = %q, want %q", sent.method, sent.url, sent.authorization, tc.want)
				}
			}
		})
	}
}

func TestGitHubTokenThatIsRefused(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret")
	const url = "https://api.github.com/x"
	refuse := func(req *http.Request) (int, string) {
		if req.Header.Get("Authorization") != "" {
			return http.StatusUnauthorized, ""
		}
		return http.StatusOK, ""
	}
	alwaysRefuse := func(*http.Request) (int, string) { return http.StatusUnauthorized, "" }
	repeated := func(method string) []sentRequest {
		return []sentRequest{{method, url, "Bearer secret"}, {method, url, ""}}
	}
	for _, tc := range []struct {
		name, script string
		answer       func(*http.Request) (int, string)
		want         []sentRequest
	}{
		{"get", `local r = http.get({url = url}); assert(r.status_code == 200 and r.attempts == 1)`, refuse, repeated("GET")},
		{"head", `assert(http.head({url = url}).status_code == 200)`, refuse, repeated("HEAD")},
		{"download", `assert(http.download_file({url = url}, target) == nil)`, refuse, repeated("GET")},
		{"without the token too", `assert(http.get({url = url}).status_code == 401)`, alwaysRefuse, repeated("GET")},
		{"header of the plugin", `assert(http.get({url = url, headers = {Authorization = "mine"}}).status_code == 401)`,
			alwaysRefuse, []sentRequest{{"GET", url, "mine"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &fakeTransport{answer: tc.answer}
			runWithTransport(t, transport, fmt.Sprintf("local url = %q\n", url)+tc.script)
			if !slices.Equal(transport.sent, tc.want) {
				t.Errorf("sent %v, want %v", transport.sent, tc.want)
			}
		})
	}
}

// GitHub redirects the download of a release asset to another host.
func TestGitHubTokenIsNotSentAfterARedirect(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret")
	const asset, storage = "https://api.github.com/repos/acme/tool/releases/assets/1", "https://storage.example/tool.zip"
	transport := &fakeTransport{answer: func(req *http.Request) (int, string) {
		if req.URL.Host == "api.github.com" {
			return http.StatusFound, storage
		}
		return http.StatusUnauthorized, ""
	}}
	runWithTransport(t, transport, fmt.Sprintf(`assert(http.get({url = %q}).status_code == 401)`, asset))
	want := []sentRequest{{"GET", asset, "Bearer secret"}, {"GET", storage, ""}}
	if !slices.Equal(transport.sent, want) {
		t.Errorf("sent %v, want %v", transport.sent, want)
	}
}

type customRoundTripper struct {
	base http.RoundTripper
}

func (c customRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return c.base.RoundTrip(req)
}

func TestHostHeaderOverride(t *testing.T) {
	var gotHost, gotControl string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotControl = r.Header.Get("X-One")
		_, _ = io.WriteString(w, "ok")
	}))
	defer srv.Close()

	for _, key := range []string{"Host", "host"} {
		t.Run(key, func(t *testing.T) {
			s := lua.NewState()
			defer s.Close()
			PreloadWithOptions(s, config.EmptyProxy, nil, Options{Output: &bytes.Buffer{}})
			target := filepath.Join(t.TempDir(), "file")
			s.SetGlobal("url", lua.LString(srv.URL+"/resource"))
			s.SetGlobal("target", lua.LString(target))
			s.SetGlobal("key", lua.LString(key))

			for _, call := range []string{
				`local r, err = http.get({url = url, headers = {[key] = "override.example", ["X-One"] = "1"}}); assert(err == nil and r.status_code == 200, tostring(err))`,
				`local r, err = http.head({url = url, headers = {[key] = "override.example", ["X-One"] = "1"}}); assert(err == nil and r.status_code == 200, tostring(err))`,
				`local err = http.download_file({url = url, headers = {[key] = "override.example", ["X-One"] = "1"}}, target); assert(err == nil, tostring(err))`,
			} {
				gotHost, gotControl = "", ""
				if err := s.DoString("local http = require('http')\n" + call); err != nil {
					t.Fatal(err)
				}
				if gotHost != "override.example" || gotControl != "1" {
					t.Fatalf("call %q with key %q: got Host=%q X-One=%q", call, key, gotHost, gotControl)
				}
			}
		})
	}
}

func startRawProxy(t *testing.T) (addr string, got <-chan [3]string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ch := make(chan [3]string, 2)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			tp := textproto.NewReader(bufio.NewReader(conn))
			reqLine, err := tp.ReadLine()
			if err == nil {
				if hdrs, err := tp.ReadMIMEHeader(); err == nil {
					ch <- [3]string{reqLine, hdrs.Get("Host"), hdrs.Get("Authorization")}
				}
			}
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			_ = conn.Close()
		}
	}()
	return ln.Addr().String(), ch
}

func TestHostHeaderOverrideAndWrapTransportProxy(t *testing.T) {
	const script = `
		local http = require("http")
		local resp, err = http.get({
			url = "http://10.0.0.5/index.json?a=1",
			headers = {
				Host = "internal.example",
				Authorization = "Bearer test",
			}
		})
		assert(err == nil, err)
		assert(resp.status_code == 200)
		assert(resp.body == "ok")
	`

	t.Run("without WrapTransport", func(t *testing.T) {
		addr, got := startRawProxy(t)
		s := lua.NewState()
		defer s.Close()
		PreloadWithOptions(s, &config.Proxy{Enable: true, Url: "http://" + addr}, nil, Options{})
		if err := s.DoString(script); err != nil {
			t.Fatal(err)
		}
		wire := <-got
		if wire[0] != "GET http://10.0.0.5/index.json?a=1 HTTP/1.1" || wire[1] != "internal.example" || wire[2] != "Bearer test" {
			t.Fatalf("proxy saw line=%q host=%q auth=%q", wire[0], wire[1], wire[2])
		}
	})

	t.Run("with WrapTransport returning custom RoundTripper", func(t *testing.T) {
		addr, got := startRawProxy(t)
		wrapCalled := false
		s := lua.NewState()
		defer s.Close()
		PreloadWithOptions(s, &config.Proxy{Enable: true, Url: "http://" + addr}, nil, Options{
			WrapTransport: func(base http.RoundTripper) http.RoundTripper {
				wrapCalled = true
				return customRoundTripper{base: base}
			},
		})
		if err := s.DoString(script); err != nil {
			t.Fatal(err)
		}
		if !wrapCalled {
			t.Fatalf("expected WrapTransport to be called")
		}
		wire := <-got
		if wire[0] != "GET http://10.0.0.5/index.json?a=1 HTTP/1.1" || wire[1] != "internal.example" || wire[2] != "Bearer test" {
			t.Fatalf("proxy saw line=%q host=%q auth=%q", wire[0], wire[1], wire[2])
		}

		// Invalid Host header fails without leaking embedded secrets.
		bad := `
			local http = require("http")
			local _, err = http.get({
				url = "http://10.0.0.5/index.json",
				headers = { host = "https://user:TOKEN@mirror.corp" }
			})
			assert(err ~= nil, "expected error")
			assert(not string.find(err, "TOKEN", 1, true), "leaked secret: " .. err)
		`
		if err := s.DoString(bad); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("doWithHostProxyFix supports https proxy", func(t *testing.T) {
		certSrv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		cert := certSrv.TLS.Certificates[0]
		certSrv.Close()

		tlsLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
		if err != nil {
			t.Fatal(err)
		}
		defer tlsLn.Close()
		got := make(chan [2]string, 1)
		go func() {
			conn, err := tlsLn.Accept()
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
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
		}()

		proxyURL, _ := url.Parse("https://" + tlsLn.Addr().String())
		client := &http.Client{
			Transport: &http.Transport{
				Proxy:           http.ProxyURL(proxyURL),
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
			Timeout: 2 * time.Second,
		}
		req, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/index.json", nil)
		req.Host = "internal.example"
		resp, err := doWithHostProxyFix(client, req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		pair := <-got
		if pair[0] != "GET http://10.0.0.5/index.json HTTP/1.1" || pair[1] != "internal.example" {
			t.Fatalf("https proxy saw line=%q host=%q", pair[0], pair[1])
		}
	})

	t.Run("doWithHostProxyFix keeps client timeout on stalling proxy", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		defer func() {
			close(release)
			_ = ln.Close()
		}()
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = http.ReadRequest(bufio.NewReader(conn))
			<-release
		}()
		proxyURL, _ := url.Parse("http://" + ln.Addr().String())
		client := &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyURL(proxyURL),
				ResponseHeaderTimeout: 5 * time.Second,
			},
			Timeout: 100 * time.Millisecond,
		}
		req, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/stall", nil)
		req.Host = "internal.example"
		start := time.Now()
		_, err = doWithHostProxyFix(client, req)
		if err == nil {
			t.Fatal("expected timeout error from stalling proxy")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("stalling proxy waited %v, want ~100ms timeout", elapsed)
		}
	})
}
