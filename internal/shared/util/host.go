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
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ValidateHostHeader checks that value can be sent as an HTTP Host header.
// It matches net/http's validHostByte rules and also rejects empty values so
// invalid overrides fail explicitly instead of sending an empty Host header.
// The error intentionally omits value so secrets (for example, a URL with
// embedded credentials) are never leaked into terminals or CI logs.
func ValidateHostHeader(value string) error {
	if value == "" {
		return errors.New("invalid Host header")
	}
	for i := 0; i < len(value); i++ {
		if !validHostByte(value[i]) {
			return errors.New("invalid Host header")
		}
	}
	return nil
}

// validHostByte matches golang.org/x/net/http/httpguts.ValidHostHeader.
func validHostByte(b byte) bool {
	if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') {
		return true
	}
	switch b {
	case '!', '$', '%', '&', '(', ')', '*', '+', ',', '-', '.', ':', ';', '=', '[', '\'', ']', '_', '~':
		return true
	default:
		return false
	}
}

// WithHostOverrideProxyFix preserves req.URL.Host in the absolute-URI request
// line when sending an HTTP (non-CONNECT) request through an HTTP(S) proxy with
// a custom req.Host. Go's net/http otherwise writes req.Host into the request
// line, which redirects the proxy to the wrong upstream host.
func WithHostOverrideProxyFix(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	tr, ok := base.(*http.Transport)
	if !ok {
		return base
	}
	return &hostOverrideProxyTransport{base: tr}
}

type hostOverrideProxyTransport struct {
	base *http.Transport
}

func (t *hostOverrideProxyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "http" || req.URL.Opaque != "" ||
		req.Host == "" || strings.EqualFold(req.Host, req.URL.Host) || t.base.Proxy == nil {
		return t.base.RoundTrip(req)
	}
	proxyURL, err := t.base.Proxy(req)
	if err != nil {
		return nil, err
	}
	if proxyURL == nil || (proxyURL.Scheme != "http" && proxyURL.Scheme != "https") {
		return t.base.RoundTrip(req)
	}
	if err := ValidateHostHeader(req.Host); err != nil {
		return nil, err
	}
	if req.Body != nil && req.Body != http.NoBody {
		return nil, errors.New("proxied HTTP Host header override does not support request bodies")
	}
	return t.roundTripViaProxy(req, proxyURL)
}

func (t *hostOverrideProxyTransport) roundTripViaProxy(req *http.Request, proxyURL *url.URL) (*http.Response, error) {
	addr := proxyURL.Host
	if proxyURL.Port() == "" {
		port := "80"
		if proxyURL.Scheme == "https" {
			port = "443"
		}
		addr = net.JoinHostPort(proxyURL.Hostname(), port)
	}

	dial := t.base.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	}
	conn, err := dial(req.Context(), "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("proxyconnect tcp: %w", err)
	}

	if proxyURL.Scheme == "https" {
		var tlsCfg *tls.Config
		if t.base.TLSClientConfig != nil {
			tlsCfg = t.base.TLSClientConfig.Clone()
		} else {
			tlsCfg = &tls.Config{}
		}
		if tlsCfg.ServerName == "" {
			tlsCfg.ServerName = proxyURL.Hostname()
		}
		tlsConn := tls.Client(conn, tlsCfg)
		hsCtx := req.Context()
		var cancelHS context.CancelFunc
		if t.base.TLSHandshakeTimeout > 0 {
			hsCtx, cancelHS = context.WithTimeout(hsCtx, t.base.TLSHandshakeTimeout)
		}
		hsErr := tlsConn.HandshakeContext(hsCtx)
		timedOut := cancelHS != nil && errors.Is(hsCtx.Err(), context.DeadlineExceeded) && !errors.Is(req.Context().Err(), context.DeadlineExceeded)
		if cancelHS != nil {
			cancelHS()
		}
		if hsErr != nil {
			_ = conn.Close()
			if timedOut {
				return nil, errors.New("proxyconnect tcp: net/http: TLS handshake timeout")
			}
			return nil, fmt.Errorf("proxyconnect tcp: %w", hsErr)
		}
		conn = tlsConn
	}

	stopCancel := context.AfterFunc(req.Context(), func() {
		_ = conn.Close()
	})
	closeOnErr := true
	defer func() {
		if closeOnErr {
			stopCancel()
			_ = conn.Close()
		}
	}()

	if deadline, ok := req.Context().Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	method := firstNonEmpty(req.Method, http.MethodGet)
	var wire strings.Builder
	fmt.Fprintf(&wire, "%s %s://%s%s HTTP/1.1\r\n", method, req.URL.Scheme, req.URL.Host, req.URL.RequestURI())
	fmt.Fprintf(&wire, "Host: %s\r\n", req.Host)
	if proxyURL.User != nil && req.Header.Get("Proxy-Authorization") == "" {
		cred := proxyURL.User.Username()
		if pw, ok := proxyURL.User.Password(); ok {
			cred += ":" + pw
		}
		fmt.Fprintf(&wire, "Proxy-Authorization: Basic %s\r\n", base64.StdEncoding.EncodeToString([]byte(cred)))
	}
	if err := req.Header.WriteSubset(&wire, map[string]bool{
		"Host":              true,
		"Connection":        true,
		"Content-Length":    true,
		"Transfer-Encoding": true,
	}); err != nil {
		return nil, err
	}
	wire.WriteString("Connection: close\r\n\r\n")

	if _, err := io.WriteString(conn, wire.String()); err != nil {
		return nil, err
	}

	if t.base.ResponseHeaderTimeout > 0 {
		rhDeadline := time.Now().Add(t.base.ResponseHeaderTimeout)
		if ctxDeadline, ok := req.Context().Deadline(); !ok || rhDeadline.Before(ctxDeadline) {
			_ = conn.SetReadDeadline(rhDeadline)
		}
	}

	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return nil, err
	}
	if deadline, ok := req.Context().Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
	} else {
		_ = conn.SetReadDeadline(time.Time{})
	}
	resp.Body = &connClosingBody{
		ReadCloser: resp.Body,
		conn:       conn,
		stopCancel: stopCancel,
	}
	closeOnErr = false
	return resp, nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

type connClosingBody struct {
	io.ReadCloser
	conn       net.Conn
	stopCancel func() bool
}

func (b *connClosingBody) Close() error {
	b.stopCancel()
	bodyErr := b.ReadCloser.Close()
	connErr := b.conn.Close()
	if bodyErr != nil {
		return bodyErr
	}
	return connErr
}
