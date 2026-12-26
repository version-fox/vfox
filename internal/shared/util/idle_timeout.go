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
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// WithBodyIdleTimeout returns a transport that ends a response whose body
// stays silent for timeout: the read that waits for data then fails with an
// error whose Timeout method returns true. Unlike http.Client.Timeout it does
// not limit the whole transfer, so a large file on a slow connection arrives
// as long as data keeps coming.
func WithBodyIdleTimeout(base http.RoundTripper, timeout time.Duration) http.RoundTripper {
	return &bodyIdleTimeoutTransport{base: base, timeout: timeout}
}

type bodyIdleTimeoutTransport struct {
	base    http.RoundTripper
	timeout time.Duration
}

func (t *bodyIdleTimeoutTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Canceling the request is what unblocks a read of its response body.
	ctx, cancel := context.WithCancelCause(req.Context())
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel(nil)
		return nil, err
	}
	resp.Body = &idleTimeoutBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, timeout: t.timeout}
	return resp, nil
}

type idleTimeoutBody struct {
	io.ReadCloser
	ctx     context.Context
	cancel  context.CancelCauseFunc
	timeout time.Duration
}

func (b *idleTimeoutBody) Read(p []byte) (int, error) {
	// The timer runs only while a read waits, so the time the caller takes to
	// handle the data does not count.
	timer := time.AfterFunc(b.timeout, func() { b.cancel(&bodyIdleTimeoutError{b.timeout}) })
	n, err := b.ReadCloser.Read(p)
	timer.Stop()
	if err != nil && err != io.EOF {
		var idle *bodyIdleTimeoutError
		if errors.As(context.Cause(b.ctx), &idle) {
			err = idle
		}
	}
	return n, err
}

func (b *idleTimeoutBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel(nil)
	return err
}

// bodyIdleTimeoutError implements net.Error.
type bodyIdleTimeoutError struct {
	timeout time.Duration
}

func (e *bodyIdleTimeoutError) Error() string {
	return fmt.Sprintf("request timeout: no data received for %s", e.timeout)
}

func (e *bodyIdleTimeoutError) Timeout() bool   { return true }
func (e *bodyIdleTimeoutError) Temporary() bool { return true }
