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
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MaxRetryWait is the longest pause between two attempts.
const MaxRetryWait = 60 * time.Second

// Retry repeats a request that failed in a way that can pass. The zero value
// makes one attempt.
type Retry struct {
	// Retries is how many attempts may follow the first one.
	Retries int
	// Wait is the pause before the second attempt. It doubles before each one
	// after that, up to MaxRetryWait.
	Wait time.Duration
	// Notify, if set, is called before each pause. attempt is the one that
	// follows it.
	Notify func(reason string, pause time.Duration, attempt, attempts int)
}

// TransientFailure is an attempt that is worth repeating.
type TransientFailure struct {
	Reason string
	// RetryAfter is how long the server asked to wait, 0 if it did not.
	RetryAfter time.Duration
}

// RetryAfterError says that the server asked to wait longer than MaxRetryWait.
type RetryAfterError struct {
	RetryAfter time.Duration
}

func (e *RetryAfterError) Error() string {
	return fmt.Sprintf("the server asked to wait %s, and vfox waits at most %s", e.RetryAfter, MaxRetryWait)
}

// Do calls try until it returns nil, which means that the attempt succeeded or
// failed for good, or until no attempt is left. It returns how many attempts it
// made. The error only says why Do gave up while attempts were left: a
// *RetryAfterError, or the error of ctx. The result of the last attempt is for
// try to keep.
func (r Retry) Do(ctx context.Context, try func() *TransientFailure) (int, error) {
	wait := min(r.Wait, MaxRetryWait)
	for attempt := 1; ; attempt++ {
		failure := try()
		if failure == nil || attempt > r.Retries {
			return attempt, nil
		}
		if err := ctx.Err(); err != nil {
			return attempt, err
		}
		if failure.RetryAfter > MaxRetryWait {
			return attempt, &RetryAfterError{failure.RetryAfter}
		}
		pause := max(wait, failure.RetryAfter)
		if r.Notify != nil {
			r.Notify(failure.Reason, pause, attempt+1, r.Retries+1)
		}
		timer := time.NewTimer(pause)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return attempt, ctx.Err()
		}
		wait = min(wait*2, MaxRetryWait)
	}
}

// TransientStatus returns nil if asking again would not change the status of
// resp.
func TransientStatus(resp *http.Response) *TransientFailure {
	switch resp.StatusCode {
	case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return &TransientFailure{
			Reason:     "HTTP " + resp.Status,
			RetryAfter: retryAfter(resp.Header.Get("Retry-After")),
		}
	}
	return nil
}

// TransientError returns nil unless err, from http.Client.Do, is a connection
// error, a timeout or a status that TransientStatus takes from a proxy. A
// certificate that does not verify, a redirect loop or an unsupported URL stays
// as it is when asked again.
func TransientError(err error) *TransientFailure {
	// *url.Error is a net.Error whatever it wraps.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	var status *proxyStatusError
	if errors.As(err, &status) {
		return status.failure
	}
	reason := err.Error()
	// So is the *net.OpError around every error of the connection to a proxy.
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "proxyconnect" {
		err = opErr.Err
	}
	var netErr net.Error
	var reset http2StreamError
	switch {
	case errors.As(err, &netErr) && netErr.Timeout():
		return &TransientFailure{Reason: "request timeout"}
	case netErr != nil, errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
		errors.As(err, &reset) && reset.transient(),
		// An HTTP/2 connection the server closed. This error has no type to look for.
		strings.HasPrefix(err.Error(), "http2: server sent GOAWAY and closed the connection"):
		return &TransientFailure{Reason: reason}
	}
	return nil
}

// http2StreamError has the fields of the error that net/http returns when an
// HTTP/2 stream is reset. That type is not exported, but errors.As fills a
// struct with the same fields.
type http2StreamError struct {
	StreamID uint32
	Code     uint32
	Cause    error
}

func (e http2StreamError) Error() string {
	return fmt.Sprintf("stream %d was reset with code %d", e.StreamID, e.Code)
}

// transient reports whether the same request may get past the reset. It does
// not if the request itself is refused; net/http has also repeated it after a
// PROTOCOL_ERROR.
func (e http2StreamError) transient() bool {
	const protocolError, http11Required = 0x1, 0xd
	return e.Code != protocolError && e.Code != http11Required
}

// KeepProxyStatus lets TransientError see the status a proxy answers a CONNECT
// with. net/http only keeps its text.
func KeepProxyStatus(transport *http.Transport) {
	transport.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, resp *http.Response) error {
		failure := TransientStatus(resp)
		if failure == nil {
			return nil // net/http reports it, or goes on after a 200
		}
		failure.Reason += " from the proxy"
		return &proxyStatusError{resp.StatusCode, failure}
	}
}

// proxyStatusError reads like the error of net/http that it replaces.
type proxyStatusError struct {
	status  int
	failure *TransientFailure
}

func (e *proxyStatusError) Error() string { return http.StatusText(e.status) }

// CopyBody copies a response body to dst. The failure is set if the body broke
// off, and nil if dst did not take it.
func CopyBody(dst io.Writer, body io.Reader) (*TransientFailure, error) {
	src := &bodyReader{Reader: body}
	_, err := io.Copy(dst, src)
	if err == nil || src.err == nil || !errors.Is(err, src.err) {
		return nil, err
	}
	return &TransientFailure{Reason: src.err.Error()}, err
}

// bodyReader keeps the error that ended the body early.
type bodyReader struct {
	io.Reader
	err error
}

func (r *bodyReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// retryAfter reads a Retry-After header: seconds or a date. It returns 0 for
// anything else and for a date that has passed.
func retryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		// More seconds than a time.Duration holds.
		const limit = uint64(1<<63-1) / uint64(time.Second)
		return time.Duration(min(seconds, limit)) * time.Second
	}
	date, err := http.ParseTime(value)
	if err != nil {
		return 0
	}
	until := time.Until(date)
	if until > math.MaxInt64-time.Second {
		// time.Until stops at the largest time.Duration, so rounding up would
		// wrap around.
		return until
	}
	// A date has no fraction of a second, so neither has the pause.
	return max(until+time.Second-1, 0).Truncate(time.Second)
}
