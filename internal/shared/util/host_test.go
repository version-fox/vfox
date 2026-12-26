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
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestValidateHostHeader(t *testing.T) {
	for _, valid := range []string{
		"example.test",
		"example.test:8443",
		"[::1]:8443",
		"sub-1.example.com",
		"127.0.0.1:8080",
	} {
		if err := ValidateHostHeader(valid); err != nil {
			t.Errorf("ValidateHostHeader(%q) = %v, want nil", valid, err)
		}
	}
	for _, invalid := range []string{
		"",
		"   ",
		"  a.test  ",
		"a.test\r\nX-Evil: 1",
		"a.test\n",
		"a.test/path",
		"user@a.test",
		"https://user:TOKEN@mirror.corp",
		"a.test?x=1",
		"a.test#frag",
		"exämple.test",
	} {
		err := ValidateHostHeader(invalid)
		if err == nil {
			t.Errorf("ValidateHostHeader(%q) = nil, want error", invalid)
			continue
		}
		if strings.Contains(err.Error(), "TOKEN") || strings.Contains(err.Error(), "mirror.corp") || strings.Contains(err.Error(), "X-Evil") {
			t.Errorf("ValidateHostHeader(%q) leaked value in error: %v", invalid, err)
		}
	}
}

func TestWithHostOverrideProxyFix_TLSHandshakeTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		time.Sleep(1500 * time.Millisecond)
	}()

	proxyURL, _ := url.Parse("https://" + ln.Addr().String())
	tr := &http.Transport{
		Proxy:               http.ProxyURL(proxyURL),
		TLSHandshakeTimeout: 150 * time.Millisecond,
	}
	client := &http.Client{
		Transport: WithHostOverrideProxyFix(tr),
		Timeout:   2 * time.Second,
	}
	req, err := http.NewRequest(http.MethodGet, "http://10.0.0.5/index.json", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Host = "internal.example"

	start := time.Now()
	_, err = client.Do(req)
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "TLS handshake timeout") {
		t.Fatalf("err = %v, want TLS handshake timeout", err)
	}
	if elapsed >= time.Second {
		t.Fatalf("handshake took %v, want < 1s", elapsed)
	}
}

func TestWithHostOverrideProxyFix_OmitsBodyFramingHeaders(t *testing.T) {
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

	proxyURL, _ := url.Parse("http://" + ln.Addr().String())
	client := &http.Client{
		Transport: WithHostOverrideProxyFix(&http.Transport{Proxy: http.ProxyURL(proxyURL)}),
	}
	req, _ := http.NewRequest(http.MethodGet, "http://10.0.0.5/index.json", nil)
	req.Host = "internal.example"
	req.Header.Set("Content-Length", "99")
	req.Header.Set("Transfer-Encoding", "chunked")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	hdrs := <-ch
	if hdrs.Get("Content-Length") != "" || hdrs.Get("Transfer-Encoding") != "" {
		t.Fatalf("unexpected body framing headers on wire: %v", hdrs)
	}
}
