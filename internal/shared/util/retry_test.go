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
	"io"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
)

func TestRetryPauses(t *testing.T) {
	const s = time.Second
	for _, tc := range []struct {
		name       string
		retries    int
		wait       time.Duration
		retryAfter time.Duration
		succeedOn  int
		attempts   int
		pauses     []time.Duration
	}{
		{"no retries", 0, s, 0, 0, 1, nil},
		{"success at once", 3, s, 0, 1, 1, nil},
		{"success later", 3, s, 0, 3, 3, []time.Duration{s, 2 * s}},
		{"used up", 3, s, 0, 0, 4, []time.Duration{s, 2 * s, 4 * s}},
		{"capped", 4, 20 * s, 0, 0, 5, []time.Duration{20 * s, 40 * s, 60 * s, 60 * s}},
		{"wait above the cap", 1, time.Hour, 0, 0, 2, []time.Duration{60 * s}},
		{"no wait", 2, 0, 0, 0, 3, []time.Duration{0, 0}},
		{"longer Retry-After", 3, s, 3 * s, 0, 4, []time.Duration{3 * s, 3 * s, 4 * s}},
		{"Retry-After at the cap", 1, s, 60 * s, 0, 2, []time.Duration{60 * s}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var pauses []time.Duration
				var want time.Duration
				for _, pause := range tc.pauses {
					want += pause
				}
				calls := 0
				start := time.Now()
				attempts, err := Retry{Retries: tc.retries, Wait: tc.wait, Notify: func(reason string, pause time.Duration, attempt, total int) {
					if reason != "busy" || attempt != calls+1 || total != tc.retries+1 {
						t.Errorf("Notify(%q, attempt %d of %d) after %d calls", reason, attempt, total, calls)
					}
					pauses = append(pauses, pause)
				}}.Do(t.Context(), func() *TransientFailure {
					calls++
					if calls == tc.succeedOn {
						return nil
					}
					return &TransientFailure{Reason: "busy", RetryAfter: tc.retryAfter}
				})
				if err != nil || attempts != tc.attempts || calls != tc.attempts {
					t.Errorf("Do() = %d, %v after %d calls, want %d", attempts, err, calls, tc.attempts)
				}
				if !reflect.DeepEqual(pauses, tc.pauses) || time.Since(start) != want {
					t.Errorf("pauses = %v in %s, want %v", pauses, time.Since(start), tc.pauses)
				}
			})
		})
	}
}

func TestRetryGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var tooLong *RetryAfterError
		attempts, err := Retry{Retries: 3}.Do(t.Context(), func() *TransientFailure {
			return &TransientFailure{RetryAfter: 61 * time.Second}
		})
		if attempts != 1 || !errors.As(err, &tooLong) || !strings.Contains(err.Error(), "1m1s") {
			t.Errorf("Retry-After above the cap: %d, %v", attempts, err)
		}
		if time.Since(start) != 0 {
			t.Errorf("waited %s for a server that asked for too long", time.Since(start))
		}

		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		attempts, err = Retry{Retries: 3, Wait: time.Second}.Do(ctx, func() *TransientFailure { return &TransientFailure{} })
		if attempts != 2 || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 1500*time.Millisecond {
			t.Errorf("deadline in the second pause: %d, %v after %s", attempts, err, time.Since(start))
		}
		// An attempt that the context ended is not followed by another.
		attempts, err = Retry{Retries: 3}.Do(ctx, func() *TransientFailure { return &TransientFailure{} })
		if attempts != 1 || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("context that has ended: %d, %v", attempts, err)
		}
	})
}

func TestTransientStatus(t *testing.T) {
	transient := map[int]bool{408: true, 429: true, 500: true, 502: true, 503: true, 504: true}
	for status := 200; status < 600; status++ {
		failure := TransientStatus(&http.Response{StatusCode: status, Status: http.StatusText(status)})
		if (failure != nil) != transient[status] {
			t.Errorf("TransientStatus(%d) = %v", status, failure)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(300 * time.Millisecond) // a date has whole seconds, now does not
		for value, want := range map[string]time.Duration{
			"":     0,
			"5":    5 * time.Second,
			" 5 ":  5 * time.Second,
			"0":    0,
			"-5":   0,
			"1.5":  0,
			"soon": 0,
			time.Now().Add(10 * time.Second).UTC().Format(http.TimeFormat): 10 * time.Second,
			time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat):       0,
		} {
			if got := retryAfter(value); got != want {
				t.Errorf("retryAfter(%q) = %s, want %s", value, got, want)
			}
		}
		// Too large for a time.Duration, or even for a uint64, and dates that are
		// further ahead than a time.Duration reaches.
		for _, value := range []string{
			"99999999999", "18446744073709551615", "99999999999999999999999",
			"Fri, 31 Dec 9999 23:59:59 GMT",
			time.Now().Add(math.MaxInt64).UTC().Format(http.TimeFormat),
		} {
			if got := retryAfter(value); got <= MaxRetryWait {
				t.Errorf("retryAfter(%q) = %s, want more than %s", value, got, MaxRetryWait)
			}
		}
	})
}

func TestTransientError(t *testing.T) {
	cut := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer cut.Close()
	loop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/", http.StatusFound) }))
	defer loop.Close()
	done := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-done }))
	defer silent.Close()
	defer close(done)
	untrusted := httptest.NewUnstartedServer(http.NotFoundHandler())
	untrusted.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshake
	untrusted.StartTLS()
	defer untrusted.Close()
	refused := httptest.NewServer(http.NotFoundHandler())
	refused.Close()

	for _, tc := range []struct {
		name, url string
		timeout   time.Duration
		reason    string // empty: not transient
	}{
		{"closed without an answer", cut.URL, 0, "EOF"},
		{"refused", refused.URL, 0, "dial tcp"},
		{"timeout", silent.URL, 100 * time.Millisecond, "request timeout"},
		{"redirect loop", loop.URL, 0, ""},
		{"untrusted certificate", untrusted.URL, 0, ""},
		{"HTTP on the port of HTTPS", strings.Replace(cut.URL, "http:", "https:", 1), 0, ""},
		{"unsupported scheme", "ftp://127.0.0.1/", 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: &http.Transport{}, Timeout: tc.timeout}
			defer client.CloseIdleConnections()
			resp, err := client.Get(tc.url)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("the request did not fail")
			}
			failure := TransientError(err)
			if (failure != nil) != (tc.reason != "") {
				t.Fatalf("TransientError(%v) = %v", err, failure)
			}
			if failure == nil {
				return
			}
			if !strings.Contains(failure.Reason, tc.reason) || strings.Contains(failure.Reason, "://") {
				t.Errorf("reason = %q, want %q and no URL", failure.Reason, tc.reason)
			}
		})
	}
	if failure := TransientError(&url.Error{Op: "Get", URL: "http://x", Err: errors.New("anything else")}); failure != nil {
		t.Errorf("an unknown error is transient: %v", failure)
	}
}

// A disk that is full is not a reason to download again.
func TestCopyBodyTellsReadsFromWrites(t *testing.T) {
	broken := errors.New("broken")
	full, err := os.Create(t.TempDir() + "/closed")
	if err != nil {
		t.Fatal(err)
	}
	_ = full.Close()
	for _, tc := range []struct {
		name      string
		dst       io.Writer
		body      io.Reader
		transient bool
		failed    bool
	}{
		{"complete", io.Discard, strings.NewReader("body"), false, false},
		{"read fails", io.Discard, io.MultiReader(strings.NewReader("bo"), iotest.ErrReader(broken)), true, true},
		{"write fails", full, strings.NewReader("body"), false, true},
		{"both fail", full, iotest.DataErrReader(io.MultiReader(strings.NewReader("bo"), iotest.ErrReader(broken))), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure, err := CopyBody(tc.dst, tc.body)
			if (failure != nil) != tc.transient || (err != nil) != tc.failed {
				t.Errorf("CopyBody() = %v, %v", failure, err)
			}
		})
	}
}
