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
	"errors"
	"net/http"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// ValidateHostHeader checks that value can be sent as an HTTP Host header.
// It uses net/http's httpguts.ValidHostHeader rules and also rejects empty
// values so invalid overrides fail explicitly instead of sending an empty
// Host header. The error intentionally omits value so secrets (for example,
// a URL with embedded credentials) are never leaked into logs or terminals.
func ValidateHostHeader(value string) error {
	if value == "" || !httpguts.ValidHostHeader(value) {
		return errors.New("invalid Host header")
	}
	return nil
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
	punyHost, err := httpguts.PunycodeHostPort(req.URL.Host)
	if err != nil {
		return nil, err
	}
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	clone := req.Clone(req.Context())
	// An opaque URL starting with "//" is written verbatim as scheme://host/path
	// (with RawQuery appended by RequestURI) so the proxy dials req.URL.Host
	// while net/http sends req.Host as the Host header, preserving gzip decoding,
	// 1xx skipping, header validation, and immediate Close on stalled bodies.
	clone.URL.Opaque = "//" + punyHost + path
	return t.base.RoundTrip(clone)
}
