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

package env

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/config"
)

// testClientDeadline ends a request that HttpClient left without a limit, so
// that a regression fails the test instead of hanging it.
const testClientDeadline = 5 * time.Second

func timeoutTestClient(t *testing.T, timeout time.Duration, proxy *config.Proxy) *http.Client {
	t.Helper()
	ctx := &RuntimeEnvContext{UserConfig: &config.Config{
		Proxy:  proxy,
		Plugin: config.Plugin{HTTP: &config.HTTP{Timeout: timeout}},
	}}
	client, err := ctx.HttpClient()
	if err != nil {
		t.Fatalf("HttpClient() error = %v", err)
	}
	client.Timeout = testClientDeadline
	return client
}

// stallingServer calls respond and then keeps the connection open without
// sending anything until the test ends.
func stallingServer(t *testing.T, respond func(http.ResponseWriter)) *httptest.Server {
	t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond(w)
		<-done
	}))
	t.Cleanup(func() {
		close(done)
		srv.Close()
	})
	return srv
}

func assertTimeout(t *testing.T, err error, start time.Time) {
	t.Helper()
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("error = %v, want a timeout", err)
	}
	if elapsed := time.Since(start); elapsed >= testClientDeadline {
		t.Fatalf("the request took %v: only the deadline of the test ended it", elapsed)
	}
}

func TestHttpClient_TimesOutWithoutResponseHeaders(t *testing.T) {
	srv := stallingServer(t, func(http.ResponseWriter) {})

	for name, tt := range map[string]struct {
		proxy *config.Proxy
		url   string
	}{
		"direct": {config.EmptyProxy, srv.URL},
		"proxy":  {&config.Proxy{Enable: true, Url: srv.URL}, "http://vfox.invalid/index.json"},
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			resp, err := timeoutTestClient(t, 100*time.Millisecond, tt.proxy).Get(tt.url)
			if err == nil {
				_ = resp.Body.Close()
			}
			assertTimeout(t, err, start)
		})
	}
}

func TestHttpClient_TimesOutWhenBodyStalls(t *testing.T) {
	srv := stallingServer(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
	})

	start := time.Now()
	resp, err := timeoutTestClient(t, 100*time.Millisecond, config.EmptyProxy).Get(srv.URL)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	assertTimeout(t, err, start)
	if string(got) != "partial" {
		t.Fatalf("body = %q, want the bytes that arrived before the stall", got)
	}
	if want := "no data received for 100ms"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err, want)
	}
}

// A transfer may take longer than the timeout as long as data keeps arriving.
func TestHttpClient_SlowBodyIsNotCutOff(t *testing.T) {
	const chunks, timeout = 8, 500 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for range chunks {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(timeout / 5)
		}
	}))
	defer srv.Close()

	start := time.Now()
	resp, err := timeoutTestClient(t, timeout, config.EmptyProxy).Get(srv.URL)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(got) != strings.Repeat("x", chunks) {
		t.Fatalf("body = %q, want %d bytes", got, chunks)
	}
	if elapsed := time.Since(start); elapsed <= timeout {
		t.Fatalf("the transfer took %v, not longer than the timeout of %v", elapsed, timeout)
	}
}

// Time the caller spends between two reads is not the server's silence.
func TestHttpClient_SlowReaderIsNotCutOff(t *testing.T) {
	const timeout = 100 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("body"))
	}))
	defer srv.Close()

	resp, err := timeoutTestClient(t, timeout, config.EmptyProxy).Get(srv.URL)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	defer resp.Body.Close()
	time.Sleep(3 * timeout)
	got, err := io.ReadAll(resp.Body)
	if err != nil || string(got) != "body" {
		t.Fatalf("body = %q, error = %v", got, err)
	}
}
