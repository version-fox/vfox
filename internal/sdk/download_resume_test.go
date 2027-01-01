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

package sdk

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/plugin"
)

const (
	resumeETag = `"v1"`
	resumeCut  = 40_000 // where a cut body ends
)

// resumeBody is an archive in which no part looks like another one.
func resumeBody(name string) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < 100_000; i++ {
		fmt.Fprintf(&b, "%s %d\n", name, i)
	}
	return b.Bytes()[:100_000]
}

// rangeServer answers request i with answers[i], and later ones with the last of
// them. It returns the URL and the Range and If-Range headers it was sent.
func rangeServer(t *testing.T, answers ...http.HandlerFunc) (*url.URL, func() []string) {
	t.Helper()
	var requests []string
	turn := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn <- struct{}{}
		n := len(requests)
		requests = append(requests, strings.TrimSpace(r.Header.Get("Range")+" "+r.Header.Get("If-Range")))
		<-turn
		answers[min(n, len(answers)-1)](w, r)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL + "/repro.bin")
	if err != nil {
		t.Fatal(err)
	}
	return u, func() []string {
		turn <- struct{}{}
		defer func() { <-turn }()
		return slices.Clone(requests)
	}
}

// cut sends headers and the first resumeCut bytes of body, and breaks off.
func cut(body []byte, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		setHeaders(w, headers)
		_, _ = w.Write(body[:resumeCut])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
}

// respond sends headers, the status and body.
func respond(status int, body []byte, headers ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		setHeaders(w, headers)
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}
}

func setHeaders(w http.ResponseWriter, headers []string) {
	for i := 0; i < len(headers); i += 2 {
		w.Header().Set(headers[i], headers[i+1])
	}
}

func newResumeTestSDK(t *testing.T, retries int) *impl {
	sdk := newDownloadTestSDK(t)
	sdk.envContext.UserConfig.Plugin.HTTP = &config.HTTP{Retries: retries, RetryWait: time.Millisecond}
	return sdk
}

func assertNoDownloads(t *testing.T, sdk *impl) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(sdk.InstallPath, downloadDirPrefix+"*")); len(left) != 0 {
		t.Errorf("left %v, want no download", left)
	}
}

func TestSdk_Download_ResumesACutBody(t *testing.T) {
	body, changed := resumeBody("first"), resumeBody("changed")
	const (
		whole    = "" // no Range
		rest     = "bytes=40000- " + resumeETag
		modified = "Mon, 02 Jan 2006 15:04:05 GMT"
		later    = "Mon, 02 Jan 2006 15:04:06 GMT"
	)
	restOf := func(contentRange string, headers ...string) http.HandlerFunc {
		return respond(206, body[resumeCut:], append([]string{"Content-Range", contentRange, "ETag", resumeETag}, headers...)...)
	}
	good := restOf("bytes 40000-99999/100000")
	restOfChanged := func(field, value string) http.HandlerFunc {
		return respond(206, changed[resumeCut:], "Content-Range", "bytes 40000-99999/100000", field, value)
	}
	offer := func(headers ...string) http.HandlerFunc {
		return cut(body, append([]string{"Accept-Ranges", "bytes"}, headers...)...)
	}
	first, all := offer("ETag", resumeETag), respond(200, body)

	for _, tc := range []struct {
		name     string
		answers  []http.HandlerFunc
		requests []string
		want     []byte
	}{
		{"appends the rest", []http.HandlerFunc{first, good}, []string{whole, rest}, body},
		{"appends a rest of unstated total length", []http.HandlerFunc{first, restOf("bytes 40000-99999/*")}, []string{whole, rest}, body},
		{"uses the date if there is no ETag", []http.HandlerFunc{offer("Last-Modified", modified, "Date", later),
			respond(206, body[resumeCut:], "Content-Range", "bytes 40000-99999/100000", "Last-Modified", modified)},
			[]string{whole, "bytes=40000- " + modified}, body},
		{"keeps the part over a 503 and a closed connection",
			[]http.HandlerFunc{first, answer(503, ""), func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, good},
			[]string{whole, rest, rest, rest}, body},
		{"resumes a rest that is cut again", []http.HandlerFunc{first, func(w http.ResponseWriter, _ *http.Request) {
			setHeaders(w, []string{"Content-Range", "bytes 40000-99999/100000", "ETag", resumeETag, "Content-Length", "60000"})
			w.WriteHeader(206)
			_, _ = w.Write(body[40_000:70_000])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, respond(206, body[70_000:], "Content-Range", "bytes 70000-99999/100000", "ETag", resumeETag)},
			[]string{whole, rest, "bytes=70000- " + resumeETag}, body},

		// The answer to the Range request is the whole file.
		{"takes a 200", []http.HandlerFunc{first, all}, []string{whole, rest}, body},
		{"takes a 200 with a changed file", []http.HandlerFunc{first, respond(200, changed)}, []string{whole, rest}, changed},
		{"resumes a changed file from its own part",
			[]http.HandlerFunc{first, cut(changed, "Accept-Ranges", "bytes", "ETag", `"v2"`),
				respond(206, changed[resumeCut:], "Content-Range", "bytes 40000-99999/100000", "ETag", `"v2"`)},
			[]string{whole, rest, `bytes=40000- "v2"`}, changed},

		// The answer to the Range request is of no use, so another one follows.
		{"starts over after a 416", []http.HandlerFunc{first, answer(416, ""), all}, []string{whole, rest, whole}, body},
		{"starts over after another start", []http.HandlerFunc{first, restOf("bytes 0-59999/100000"), all}, []string{whole, rest, whole}, body},
		{"starts over after another end", []http.HandlerFunc{first, restOf("bytes 40000-49999/100000"), all}, []string{whole, rest, whole}, body},
		{"starts over after another length", []http.HandlerFunc{first, restOf("bytes 40000-99999/100001"), all}, []string{whole, rest, whole}, body},
		{"starts over after a 206 without a range", []http.HandlerFunc{first, respond(206, body[resumeCut:], "ETag", resumeETag), all}, []string{whole, rest, whole}, body},
		{"starts over after an encoded rest", []http.HandlerFunc{first, restOf("bytes 40000-99999/100000", "Content-Encoding", "gzip"), all},
			[]string{whole, rest, whole}, body},
		{"starts over after a rest that ends early", []http.HandlerFunc{first, respond(206, body[resumeCut:90_000], "Content-Range", "bytes 40000-99999/100000", "ETag", resumeETag), all},
			[]string{whole, rest, whole}, body},
		{"starts over after a rest that is too long", []http.HandlerFunc{first, respond(206, body, "Content-Range", "bytes 40000-99999/100000", "ETag", resumeETag), all},
			[]string{whole, rest, whole}, body},

		// The server ignored If-Range: the rest is of a file that changed.
		{"starts over after a rest with another ETag", []http.HandlerFunc{first, restOfChanged("ETag", `"v2"`), respond(200, changed)},
			[]string{whole, rest, whole}, changed},
		{"starts over after a rest with another date",
			[]http.HandlerFunc{offer("Last-Modified", modified, "Date", later), restOfChanged("Last-Modified", later), respond(200, changed)},
			[]string{whole, "bytes=40000- " + modified, whole}, changed},
		{"starts over after a rest without an ETag", []http.HandlerFunc{first, restOfChanged("Last-Modified", modified), respond(200, changed)},
			[]string{whole, rest, whole}, changed},
		{"starts over after a rest without a date",
			[]http.HandlerFunc{offer("Last-Modified", modified, "Date", later), restOfChanged("ETag", resumeETag), respond(200, changed)},
			[]string{whole, "bytes=40000- " + modified, whole}, changed},

		// The first answer does not allow a Range request.
		{"without Accept-Ranges", []http.HandlerFunc{cut(body, "ETag", resumeETag), all}, []string{whole, whole}, body},
		{"with Accept-Ranges: none", []http.HandlerFunc{cut(body, "ETag", resumeETag, "Accept-Ranges", "none"), all}, []string{whole, whole}, body},
		{"without a validator", []http.HandlerFunc{offer(), all}, []string{whole, whole}, body},
		{"with a weak ETag and a date", []http.HandlerFunc{offer("ETag", `W/"v1"`, "Last-Modified", modified, "Date", later), all}, []string{whole, whole}, body},
		{"with a date of the same second", []http.HandlerFunc{offer("Last-Modified", modified, "Date", modified), all}, []string{whole, whole}, body},
		{"with an encoded body", []http.HandlerFunc{offer("ETag", resumeETag, "Content-Encoding", "gzip"), all}, []string{whole, whole}, body},
		{"with no byte received", []http.HandlerFunc{func(w http.ResponseWriter, _ *http.Request) {
			setHeaders(w, []string{"Accept-Ranges", "bytes", "ETag", resumeETag, "Content-Length", "100000"})
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, all}, []string{whole, whole}, body},
		{"without Content-Length", []http.HandlerFunc{func(w http.ResponseWriter, _ *http.Request) {
			setHeaders(w, []string{"Accept-Ranges", "bytes", "ETag", resumeETag})
			_, _ = w.Write(body[:resumeCut])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, all}, []string{whole, whole}, body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, requests := rangeServer(t, tc.answers...)
			sdk := newResumeTestSDK(t, 3)
			path, err := sdk.Download("test-sdk@1.0.0", u, nil)
			if err != nil {
				t.Fatalf("Download() error = %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, tc.want) {
				t.Errorf("downloaded %d bytes, %v, not the ones wanted", len(got), err)
			}
			if got := requests(); !slices.Equal(got, tc.requests) {
				t.Errorf("requests = %q, want %q", got, tc.requests)
			}
			if dirs, _ := filepath.Glob(filepath.Join(sdk.InstallPath, "*")); len(dirs) != 1 {
				t.Errorf("Download() left %v, want one directory", dirs)
			}
		})
	}
}

// http.ServeContent answers Range and If-Range as a real server does.
func TestSdk_Download_ResumesFromAFileServer(t *testing.T) {
	body := resumeBody("first")
	modified := time.Now().Add(-time.Hour)
	serve := func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "repro.bin", modified, bytes.NewReader(body))
	}
	u, requests := rangeServer(t, func(w http.ResponseWriter, r *http.Request) {
		serve(&cutWriter{w, resumeCut}, r)
	}, serve)
	path, err := newResumeTestSDK(t, 1).Download("test-sdk@1.0.0", u, nil)
	if err != nil {
		t.Fatalf("Download() error = %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, body) {
		t.Errorf("downloaded %d bytes, %v, not the ones wanted", len(got), err)
	}
	if got := requests(); len(got) != 2 || !strings.HasPrefix(got[1], "bytes=40000- ") {
		t.Errorf("requests = %q, want a Range in the second one", got)
	}
}

// cutWriter breaks the connection off after left bytes.
type cutWriter struct {
	http.ResponseWriter
	left int
}

func (w *cutWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p[:min(len(p), w.left)])
	if w.left -= n; w.left == 0 {
		w.ResponseWriter.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
	return n, err
}

func TestSdk_Download_FailedResumeLeavesNothing(t *testing.T) {
	first := cut(resumeBody("first"), "Accept-Ranges", "bytes", "ETag", resumeETag)
	const rest = "bytes=40000- " + resumeETag
	for _, tc := range []struct {
		name     string
		retries  int
		answers  []http.HandlerFunc
		requests []string
		want     string
	}{
		{"no retries", 0, []http.HandlerFunc{first}, []string{""}, "unexpected EOF"},
		{"no attempt left", 2, []http.HandlerFunc{first, answer(503, "")}, []string{"", rest, rest}, "503 Service Unavailable"},
		{"gone in between", 3, []http.HandlerFunc{first, answer(404, "")}, []string{"", rest}, "source file not found"},
		{"a long Retry-After", 3, []http.HandlerFunc{first, answer(503, "120")}, []string{"", rest}, "asked to wait 2m0s"},
		{"416 to a request without a range", 3, []http.HandlerFunc{first, answer(416, "")}, []string{"", rest, ""}, "416"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, requests := rangeServer(t, tc.answers...)
			sdk := newResumeTestSDK(t, tc.retries)
			if _, err := sdk.Download("test-sdk@1.0.0", u, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Download() error = %v, want %q", err, tc.want)
			}
			if got := requests(); !slices.Equal(got, tc.requests) {
				t.Errorf("requests = %q, want %q", got, tc.requests)
			}
			assertNoDownloads(t, sdk)
		})
	}
}

// The range a plugin asks for is not replaced, and the 206 stays an error.
func TestSdk_Download_KeepsTheRangeOfThePlugin(t *testing.T) {
	body := resumeBody("first")
	u, requests := rangeServer(t,
		cut(body, "Accept-Ranges", "bytes", "ETag", resumeETag),
		respond(206, body[5:], "Content-Range", "bytes 5-99999/100000"))
	_, err := newResumeTestSDK(t, 3).Download("test-sdk@1.0.0", u, map[string]string{"range": "bytes=5-"})
	if err == nil || !strings.Contains(err.Error(), "206 Partial Content") {
		t.Errorf("Download() error = %v, want the status", err)
	}
	if got, want := requests(), []string{"bytes=5-", "bytes=5-"}; !slices.Equal(got, want) {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

// A server can call a changed file the same. The checksum tells, and the file is
// fetched once more, all of it.
func TestSdk_moveRemoteFile_WrongChecksumAfterAResume(t *testing.T) {
	body, changed := resumeBody("first"), resumeBody("changed")
	const rest = "bytes=40000- " + resumeETag
	offer := []string{"Accept-Ranges", "bytes", "ETag", resumeETag}
	first := cut(changed, offer...)
	good := respond(206, body[resumeCut:], "Content-Range", "bytes 40000-99999/100000", "ETag", resumeETag)
	sum := sha256.Sum256(body)

	for _, tc := range []struct {
		name     string
		retries  int
		answers  []http.HandlerFunc
		requests []string
		want     string // what the error says; none if the file is moved
	}{
		{"right the second time", 1, []http.HandlerFunc{first, good, respond(200, body)}, []string{"", rest, ""}, ""},
		{"wrong again", 1, []http.HandlerFunc{first, good, respond(200, changed)}, []string{"", rest, ""}, "checksum error"},
		{"cut again, and not resumed", 1, []http.HandlerFunc{first, good, cut(body, offer...), respond(200, body)}, []string{"", rest, "", ""}, ""},
		{"fails the second time", 1, []http.HandlerFunc{first, good, answer(403, "")}, []string{"", rest, ""}, "403 Forbidden"},
		{"wrong without a resume", 3, []http.HandlerFunc{respond(200, changed)}, []string{""}, "checksum error"},
		{"wrong after starting over", 3, []http.HandlerFunc{first, respond(200, changed)}, []string{"", rest}, "checksum error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, requests := rangeServer(t, tc.answers...)
			sdk := newResumeTestSDK(t, tc.retries)
			target := t.TempDir()
			err := sdk.moveRemoteFile(&plugin.PreInstallPackageItem{
				Path:         u.String(),
				CheckSumItem: &plugin.CheckSumItem{Sha256: hex.EncodeToString(sum[:])},
			}, target)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("moveRemoteFile() error = %v, want %q", err, tc.want)
			}
			got, _ := os.ReadFile(filepath.Join(target, "repro.bin"))
			if tc.want == "" && !bytes.Equal(got, body) || tc.want != "" && got != nil {
				t.Errorf("moveRemoteFile() moved %d bytes, not the ones wanted", len(got))
			}
			if got := requests(); !slices.Equal(got, tc.requests) {
				t.Errorf("requests = %q, want %q", got, tc.requests)
			}
			assertNoDownloads(t, sdk)
		})
	}
}
