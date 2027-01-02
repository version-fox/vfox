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

package util

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidateHostHeader(t *testing.T) {
	for _, valid := range []string{"internal.example", "internal.example:8080", "[::1]:8080", "localhost"} {
		if err := ValidateHostHeader(valid); err != nil {
			t.Fatalf("expected %q to be valid, got %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "a.test/path", "bad host", "a.test\r\nX-Inject: 1", "https://user:TOKEN@mirror.corp"} {
		err := ValidateHostHeader(invalid)
		if err == nil {
			t.Fatalf("expected %q to be rejected", invalid)
		}
		if strings.Contains(err.Error(), "TOKEN") || (invalid != "" && strings.Contains(err.Error(), invalid)) {
			t.Fatalf("error %q leaked raw header value %q", err.Error(), invalid)
		}
	}
}

// readRawRequest parses the exact request line and wire Host header before Go's
// net/http server normalizes r.Host to r.URL.Host for absolute-URI requests.
func readRawRequest(conn net.Conn) (requestTarget, hostHeader string, err error) {
	br := bufio.NewReader(conn)
	tp := textproto.NewReader(br)
	line, err := tp.ReadLine()
	if err != nil {
		return "", "", err
	}
	parts := strings.SplitN(line, " ", 3)
	if len(parts) < 2 {
		return "", "", io.ErrUnexpectedEOF
	}
	hdrs, err := tp.ReadMIMEHeader()
	if err != nil {
		return "", "", err
	}
	return parts[1], hdrs.Get("Host"), nil
}

func TestWithHostOverrideProxyFix_PreservesTargetAndQuery(t *testing.T) {
	for _, tc := range []struct {
		target string
		want   string
	}{
		{"http://10.0.0.5/index.json?a=1&b=2", "http://10.0.0.5/index.json?a=1&b=2"},
		{"http://10.0.0.5/a%2Fb/index.json?a=1", "http://10.0.0.5/a%2Fb/index.json?a=1"},
		{"http://10.0.0.5?a=1", "http://10.0.0.5/?a=1"},
		{"http://exämple.test/index.json", "http://xn--exmple-cua.test/index.json"},
	} {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		got := make(chan [2]string, 1)
		go func() {
			defer ln.Close()
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			rt, hh, _ := readRawRequest(conn)
			got <- [2]string{rt, hh}
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
		}()

		proxyURL, _ := url.Parse("http://" + ln.Addr().String())
		tr := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
		client := &http.Client{Transport: WithHostOverrideProxyFix(tr)}

		req, err := http.NewRequest(http.MethodGet, tc.target, nil)
		if err != nil {
			t.Fatalf("NewRequest(%q): %v", tc.target, err)
		}
		req.Host = "internal.example"
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Do(%q): %v", tc.target, err)
		}
		_ = resp.Body.Close()
		pair := <-got
		if pair[0] != tc.want {
			t.Fatalf("target %q: got request-target %q, want %q", tc.target, pair[0], tc.want)
		}
		if pair[1] != "internal.example" {
			t.Fatalf("target %q: got wire Host %q, want %q", tc.target, pair[1], "internal.example")
		}
	}
}

func TestWithHostOverrideProxyFix_GzipEarlyHintsInvalidHeadersAndFastClose(t *testing.T) {
	// Gzip response must be transparently decoded by net/http.
	var gzBuf bytes.Buffer
	zw := gzip.NewWriter(&gzBuf)
	_, _ = io.WriteString(zw, `{"hello":"world"}`)
	_ = zw.Close()

	gzProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept-Encoding") == "" {
			t.Errorf("expected Accept-Encoding to be set by net/http")
		}
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(gzBuf.Bytes())
	}))
	defer gzProxy.Close()

	gzURL, _ := url.Parse(gzProxy.URL)
	gzClient := &http.Client{Transport: WithHostOverrideProxyFix(&http.Transport{Proxy: http.ProxyURL(gzURL)})}

	req, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/gz", nil)
	req.Host = "internal.example"
	resp, err := gzClient.Do(req)
	if err != nil {
		t.Fatalf("gzip Do: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != `{"hello":"world"}` {
		t.Fatalf("got body %q, want decoded json", string(body))
	}

	// Invalid header value and invalid header name must fail before sending.
	for _, tc := range []struct {
		name, value string
	}{
		{"X-Bad", "one\r\ntwo"},
		{"X Bad", "ok"},
	} {
		badReq, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/bad", nil)
		badReq.Host = "internal.example"
		badReq.Header.Add(tc.name, tc.value)
		if _, err := gzClient.Do(badReq); err == nil {
			t.Fatalf("expected invalid header %q=%q to fail", tc.name, tc.value)
		}
	}

	// Raw TCP proxy: 103 Early Hints followed by 200 OK returns 200.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 103 Early Hints\r\nLink: </a.css>; rel=preload\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	}()
	rawURL, _ := url.Parse("http://" + ln.Addr().String())
	rawClient := &http.Client{Transport: WithHostOverrideProxyFix(&http.Transport{Proxy: http.ProxyURL(rawURL)})}
	ehReq, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/eh", nil)
	ehReq.Host = "internal.example"
	ehResp, err := rawClient.Do(ehReq)
	if err != nil {
		t.Fatalf("103 Do: %v", err)
	}
	ehBody, _ := io.ReadAll(ehResp.Body)
	_ = ehResp.Body.Close()
	if ehResp.StatusCode != http.StatusOK || string(ehBody) != "ok" {
		t.Fatalf("got status %d body %q, want 200 ok", ehResp.StatusCode, string(ehBody))
	}

	// Closing an unread stalled body must return promptly (not wait for server EOF).
	stallLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen stall: %v", err)
	}
	release := make(chan struct{})
	defer func() {
		close(release)
		_ = stallLn.Close()
	}()
	go func() {
		conn, err := stallLn.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = http.ReadRequest(bufio.NewReader(conn))
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n0123456789")
		<-release
	}()
	stallURL, _ := url.Parse("http://" + stallLn.Addr().String())
	stallClient := &http.Client{Transport: WithHostOverrideProxyFix(&http.Transport{Proxy: http.ProxyURL(stallURL)})}
	sReq, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/stall", nil)
	sReq.Host = "internal.example"
	sResp, err := stallClient.Do(sReq)
	if err != nil {
		t.Fatalf("stall Do: %v", err)
	}
	start := time.Now()
	_ = sResp.Body.Close()
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Close on stalled body blocked for %v", elapsed)
	}
}

func TestWithHostOverrideProxyFix_HTTPSProxyAndEqualFold(t *testing.T) {
	// Capture the raw HTTP request inside the TLS proxy connection.
	certSrv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	cert := certSrv.TLS.Certificates[0]
	certSrv.Close()

	tlsLn, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls listen: %v", err)
	}
	defer tlsLn.Close()
	got := make(chan [2]string, 2)
	go func() {
		for i := 0; i < 2; i++ {
			conn, err := tlsLn.Accept()
			if err != nil {
				return
			}
			rt, hh, _ := readRawRequest(conn)
			got <- [2]string{rt, hh}
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 6\r\nConnection: close\r\n\r\ntls-ok")
			_ = conn.Close()
		}
	}()

	proxyURL, _ := url.Parse("https://" + tlsLn.Addr().String())
	tr := &http.Transport{
		Proxy:           http.ProxyURL(proxyURL),
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	client := &http.Client{Transport: WithHostOverrideProxyFix(tr)}

	req, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/path?k=v", nil)
	req.Host = "internal.example"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("https proxy Do: %v", err)
	}
	_ = resp.Body.Close()
	pair := <-got
	if pair[0] != "http://10.0.0.5/path?k=v" || pair[1] != "internal.example" {
		t.Fatalf("https proxy got uri=%q wire Host=%q", pair[0], pair[1])
	}

	// Same host (case-insensitive) must still succeed without rewriting target.
	sameReq, _ := http.NewRequest(http.MethodGet, "http://EXAMPLE.TEST/path", nil)
	sameReq.Host = "example.test"
	sameResp, err := client.Do(sameReq)
	if err != nil {
		t.Fatalf("same host Do: %v", err)
	}
	_ = sameResp.Body.Close()
	pair = <-got
	if pair[0] != "http://example.test/path" {
		t.Fatalf("same host got uri=%q", pair[0])
	}
}

func TestWithHostOverrideProxyFix_HTTPSURLUsesConnect(t *testing.T) {
	var gotHost, gotURI string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotURI = r.RequestURI
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()
	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse upstream URL: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	gotConnect := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		tp := textproto.NewReader(br)
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		if _, err := tp.ReadMIMEHeader(); err != nil {
			return
		}
		gotConnect <- line
		parts := strings.Fields(line)
		if len(parts) < 2 {
			_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n")
			return
		}
		dst, err := net.DialTimeout("tcp", parts[1], 5*time.Second)
		if err != nil {
			_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
			return
		}
		defer dst.Close()
		_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		errc := make(chan struct{}, 2)
		go func() { _, _ = io.Copy(dst, br); errc <- struct{}{} }()
		go func() { _, _ = io.Copy(conn, dst); errc <- struct{}{} }()
		<-errc
	}()

	proxyURL, _ := url.Parse("http://" + ln.Addr().String())
	tr := upstream.Client().Transport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(proxyURL)
	client := &http.Client{Transport: WithHostOverrideProxyFix(tr)}

	req, err := http.NewRequest(http.MethodGet, upstream.URL+"/archive.tar.gz", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Host = "internal.example"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	tr.CloseIdleConnections()
	<-done

	wantConnect := "CONNECT " + upstreamURL.Host + " HTTP/1.1"
	if line := <-gotConnect; line != wantConnect {
		t.Fatalf("https target via proxy sent %q, want %q", line, wantConnect)
	}
	if gotHost != "internal.example" || gotURI != "/archive.tar.gz" {
		t.Fatalf("upstream saw Host=%q RequestURI=%q, want %q %q", gotHost, gotURI, "internal.example", "/archive.tar.gz")
	}
}
