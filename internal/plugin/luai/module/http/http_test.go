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
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestHostHeaderOverride(t *testing.T) {
	for _, key := range []string{"Host", "host"} {
		for _, method := range []string{"get", "head", "download_file"} {
			t.Run(key+"/"+method, func(t *testing.T) {
				var gotHost, gotControl string
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotHost = r.Host
					gotControl = r.Header.Get("X-One")
					if r.Method == http.MethodHead {
						w.WriteHeader(http.StatusOK)
						return
					}
					_, _ = w.Write([]byte("ok"))
				}))
				defer server.Close()

				m := newModule(config.EmptyProxy, nil)
				ls := lua.NewState()
				defer ls.Close()
				ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
				ls.SetGlobal("url", lua.LString(server.URL))
				ls.SetGlobal("hostKey", lua.LString(key))
				ls.SetGlobal("destination", lua.LString(filepath.Join(t.TempDir(), "download")))

				script := fmt.Sprintf(`local resp, err = http.%s({url = url, headers = {[hostKey] = "example.test", ["X-One"] = "1"}}); assert(err == nil, err); assert(resp.status_code == 200)`, method)
				if method == "download_file" {
					script = `local err = http.download_file({url = url, headers = {[hostKey] = "example.test", ["X-One"] = "1"}}, destination); assert(err == nil, err)`
				}
				if err := ls.DoString(script); err != nil {
					t.Fatal(err)
				}
				if gotHost != "example.test" {
					t.Fatalf("Host = %q, want %q", gotHost, "example.test")
				}
				if gotControl != "1" {
					t.Fatalf("X-One = %q, want %q", gotControl, "1")
				}
			})
		}
	}
}

func TestHostHeaderOverrideRejectsInvalidValues(t *testing.T) {
	for _, key := range []string{"Host", "host"} {
		for _, host := range []string{"", "  a.test  ", "a.test\r\nX-Evil: 1", "a.test/path", "https://user:TOKEN@mirror.corp"} {
			for _, method := range []string{"get", "head", "download_file"} {
				t.Run(key+"/"+method+"/"+fmt.Sprintf("%q", host), func(t *testing.T) {
					called := false
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						called = true
						w.WriteHeader(http.StatusOK)
					}))
					defer server.Close()

					m := newModule(config.EmptyProxy, nil)
					ls := lua.NewState()
					defer ls.Close()
					ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
					ls.SetGlobal("url", lua.LString(server.URL))
					ls.SetGlobal("hostKey", lua.LString(key))
					ls.SetGlobal("badHost", lua.LString(host))
					destination := filepath.Join(t.TempDir(), "download")
					ls.SetGlobal("destination", lua.LString(destination))

					script := fmt.Sprintf(`local resp, err = http.%s({url = url, headers = {[hostKey] = badHost}}); assert(resp == nil); assert(err ~= nil and string.find(err, "invalid Host header", 1, true) ~= nil, tostring(err)); assert(string.find(err, "TOKEN", 1, true) == nil, tostring(err))`, method)
					if method == "download_file" {
						script = `local err = http.download_file({url = url, headers = {[hostKey] = badHost}}, destination); assert(err ~= nil and string.find(err, "invalid Host header", 1, true) ~= nil, tostring(err)); assert(string.find(err, "TOKEN", 1, true) == nil, tostring(err))`
					}
					if err := ls.DoString(script); err != nil {
						t.Fatal(err)
					}
					if called {
						t.Fatalf("request with invalid %s %q reached server", key, host)
					}
					if method == "download_file" && util.FileExists(destination) {
						t.Fatalf("download with invalid %s %q created target file", key, host)
					}
				})
			}
		}
	}
}

func TestHostHeaderOverrideThroughProxy(t *testing.T) {
	for _, method := range []string{"get", "head", "download_file"} {
		t.Run(method, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			defer ln.Close()

			type captured struct {
				reqLine string
				host    string
				auth    string
			}
			ch := make(chan captured, 1)
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				tp := textproto.NewReader(bufio.NewReader(conn))
				line, err := tp.ReadLine()
				if err != nil {
					return
				}
				hdrs, err := tp.ReadMIMEHeader()
				if err != nil {
					return
				}
				ch <- captured{
					reqLine: line,
					host:    hdrs.Get("Host"),
					auth:    hdrs.Get("Authorization"),
				}
				if strings.HasPrefix(line, "HEAD ") {
					_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
					return
				}
				_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 7\r\nConnection: close\r\n\r\nproxied"))
			}()

			m := newModule(&config.Proxy{Enable: true, Url: "http://" + ln.Addr().String()}, nil)
			ls := lua.NewState()
			defer ls.Close()
			ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
			ls.SetGlobal("destination", lua.LString(filepath.Join(t.TempDir(), "download")))

			script := fmt.Sprintf(`local resp, err = http.%s({url = "http://10.0.0.5/index.json", headers = {Host = "internal.example", Authorization = "Bearer test"}}); assert(err == nil, err); assert(resp.status_code == 200)`, method)
			if method == "download_file" {
				script = `local err = http.download_file({url = "http://10.0.0.5/index.json", headers = {Host = "internal.example", Authorization = "Bearer test"}}, destination); assert(err == nil, err)`
			}
			if err := ls.DoString(script); err != nil {
				t.Fatal(err)
			}
			got := <-ch
			wantVerb := "GET"
			if method == "head" {
				wantVerb = "HEAD"
			}
			wantLine := wantVerb + " http://10.0.0.5/index.json HTTP/1.1"
			if got.reqLine != wantLine {
				t.Fatalf("proxy request line = %q, want %q", got.reqLine, wantLine)
			}
			if got.host != "internal.example" {
				t.Fatalf("proxy Host header = %q, want %q", got.host, "internal.example")
			}
			if got.auth != "Bearer test" {
				t.Fatalf("proxy Authorization = %q, want %q", got.auth, "Bearer test")
			}
		})
	}
}

func TestHostHeaderOverrideThroughProxyAuthAndHTTPS(t *testing.T) {
	t.Run("proxy_auth", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()

		ch := make(chan textproto.MIMEHeader, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			tp := textproto.NewReader(bufio.NewReader(conn))
			if _, err := tp.ReadLine(); err != nil {
				return
			}
			hdrs, err := tp.ReadMIMEHeader()
			if err != nil {
				return
			}
			ch <- hdrs
			_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok"))
		}()

		m := newModule(&config.Proxy{Enable: true, Url: "http://puser:ppass@" + ln.Addr().String()}, nil)
		ls := lua.NewState()
		defer ls.Close()
		ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
		if err := ls.DoString(`local resp, err = http.get({url = "http://10.0.0.5/index.json", headers = {Host = "internal.example"}}); assert(err == nil, err); assert(resp.status_code == 200)`); err != nil {
			t.Fatal(err)
		}
		hdrs := <-ch
		const wantProxyAuth = "Basic cHVzZXI6cHBhc3M="
		if got := hdrs.Get("Proxy-Authorization"); got != wantProxyAuth {
			t.Fatalf("Proxy-Authorization = %q, want %q", got, wantProxyAuth)
		}
	})

	t.Run("https_uses_connect", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		defer ln.Close()

		ch := make(chan string, 1)
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			tp := textproto.NewReader(bufio.NewReader(conn))
			line, err := tp.ReadLine()
			if err != nil {
				return
			}
			_, _ = tp.ReadMIMEHeader()
			ch <- line
			_, _ = conn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
		}()

		m := newModule(&config.Proxy{Enable: true, Url: "http://" + ln.Addr().String()}, nil)
		ls := lua.NewState()
		defer ls.Close()
		ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
		if err := ls.DoString(`local resp, err = http.get({url = "https://10.0.0.5/index.json", headers = {Host = "internal.example"}}); assert(resp == nil and err ~= nil)`); err != nil {
			t.Fatal(err)
		}
		if got := <-ch; got != "CONNECT 10.0.0.5:443 HTTP/1.1" {
			t.Fatalf("proxy request line = %q, want %q", got, "CONNECT 10.0.0.5:443 HTTP/1.1")
		}
	})

	t.Run("redacts_url_secrets_on_proxy_error", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		closedAddr := ln.Addr().String()
		_ = ln.Close()

		m := newModule(&config.Proxy{Enable: true, Url: "http://" + closedAddr}, nil)
		ls := lua.NewState()
		defer ls.Close()
		ls.SetGlobal("http", ls.SetFuncs(ls.NewTable(), m.luaMap()))
		if err := ls.DoString(`local resp, err = http.get({url = "http://user:SECRETPW@10.0.0.5/index.json?token=SECRETTOKEN", headers = {Host = "internal.example"}}); assert(resp == nil and err ~= nil); errMsg = err`); err != nil {
			t.Fatal(err)
		}
		msg := ls.GetGlobal("errMsg").String()
		if strings.Contains(msg, "SECRETPW") || strings.Contains(msg, "SECRETTOKEN") {
			t.Fatalf("error leaked URL secret: %s", msg)
		}
	})
}
