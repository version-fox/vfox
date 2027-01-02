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

package util

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// failThrough asks for an https: URL through proxy and returns the error.
func failThrough(t *testing.T, proxy string) error {
	t.Helper()
	proxyURL, err := url.Parse(proxy)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	KeepProxyStatus(transport)
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Get("https://vfox.invalid/")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("the request did not fail")
	}
	return err
}

// The proxy answers the CONNECT of an https: URL, so its status is not the one
// of a response.
func TestTransientErrorOfConnect(t *testing.T) {
	transient := map[int]bool{408: true, 429: true, 500: true, 502: true, 503: true, 504: true}
	for _, status := range []int{403, 404, 407, 408, 429, 500, 501, 502, 503, 504} {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodConnect {
				t.Errorf("the proxy was asked to %s", r.Method)
			}
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(status)
		}))
		err := failThrough(t, proxy.URL)
		proxy.Close()
		// What net/http says without KeepProxyStatus.
		if want := `Get "https://vfox.invalid/": ` + http.StatusText(status); err.Error() != want {
			t.Errorf("%d: error = %q, want %q", status, err, want)
		}
		failure := TransientError(err)
		if (failure != nil) != transient[status] {
			t.Errorf("%d: TransientError(%v) = %v", status, err, failure)
		}
		if failure != nil && (failure.RetryAfter != 7*time.Second || !strings.Contains(failure.Reason, http.StatusText(status))) {
			t.Errorf("%d: failure = %+v", status, failure)
		}
	}
}

// net/http wraps every error of the connection to a proxy in a net.Error.
func TestTransientErrorOfTheProxyConnection(t *testing.T) {
	untrusted := httptest.NewUnstartedServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshake
	untrusted.StartTLS()
	defer untrusted.Close()
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	refused := httptest.NewServer(http.NotFoundHandler())
	refused.Close()
	for _, tc := range []struct {
		name, proxy string
		transient   bool
	}{
		{"untrusted certificate", untrusted.URL, false},
		{"HTTP on the port of HTTPS", strings.Replace(plain.URL, "http:", "https:", 1), false},
		{"refused", refused.URL, true},
		{"refused by an https proxy", strings.Replace(refused.URL, "http:", "https:", 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := failThrough(t, tc.proxy)
			if failure := TransientError(err); (failure != nil) != tc.transient {
				t.Errorf("TransientError(%v) = %v", err, failure)
			}
		})
	}
}

func TestTransientErrorOverHTTP2(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("the request came over %s", r.Proto)
		}
		panic(http.ErrAbortHandler) // resets the stream with INTERNAL_ERROR
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	reset := func(code string) string { return "\x00\x00\x04\x03\x00\x00\x00\x00\x01\x00\x00\x00" + code }
	for _, tc := range []struct {
		name, url string
		transient bool
	}{
		{"INTERNAL_ERROR", srv.URL, true},
		{"CANCEL", answerHTTP2(t, srv.TLS, reset("\x08")), true},
		{"HTTP_1_1_REQUIRED", answerHTTP2(t, srv.TLS, reset("\x0d")), false},
		{"closed without an answer", answerHTTP2(t, srv.TLS, ""), true},
		{"GOAWAY", answerHTTP2(t, srv.TLS, "\x00\x00\x08\x07\x00\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x00"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := *srv.Client()
			client.Timeout = 10 * time.Second
			resp, err := client.Get(tc.url)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("the request did not fail")
			}
			if failure := TransientError(err); (failure != nil) != tc.transient || failure != nil && failure.Reason == "request timeout" {
				t.Errorf("TransientError(%v) = %v", err, failure)
			}
		})
	}
	// net/http repeats this one itself for many seconds before it returns it.
	if failure := TransientError(http2StreamError{StreamID: 1, Code: 1}); failure != nil {
		t.Errorf("PROTOCOL_ERROR is transient: %v", failure)
	}
}

// answerHTTP2 starts a server that sends frame after the headers of a request
// and closes the connection. It returns the URL.
func answerHTTP2(t *testing.T, base *tls.Config, frame string) string {
	t.Helper()
	cfg := base.Clone()
	cfg.NextProtos = []string{"h2"}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	serve := func(conn net.Conn) {
		defer conn.Close()
		_, _ = io.CopyN(io.Discard, conn, int64(len("PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n")))
		_, _ = conn.Write([]byte("\x00\x00\x00\x04\x00\x00\x00\x00\x00")) // SETTINGS
		const headers = 1
		for head := make([]byte, 9); head[3] != headers; {
			if _, err := io.ReadFull(conn, head); err != nil {
				return
			}
			_, _ = io.CopyN(io.Discard, conn, int64(head[0])<<16|int64(head[1])<<8|int64(head[2]))
		}
		_, _ = conn.Write([]byte(frame))
		// Closing with unread frames would reset the connection.
		_ = conn.(*tls.Conn).CloseWrite()
		_, _ = io.Copy(io.Discard, conn)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	return "https://" + ln.Addr().String()
}
