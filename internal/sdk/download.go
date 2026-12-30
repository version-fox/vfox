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

package sdk

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/version-fox/vfox/internal/shared/util"
)

// archiveDownload fetches one archive in one or more attempts. If the body of an
// attempt breaks off, the next one asks only for the rest, provided the server
// can tell that the file is still the same.
type archiveDownload struct {
	dirMode     os.FileMode
	client      *http.Client
	req         *http.Request
	url         *url.URL
	installPath string
	// fromZero makes every attempt fetch the whole file.
	fromZero bool

	// path is the file, in a directory of its own; empty if there is none.
	path string
	// validator is the If-Range value for the rest of a file that broke off;
	// empty if the next attempt has to fetch the whole file.
	validator string
	// size is how much of the file has arrived, total how long all of it is.
	size, total int64
	// resumed reports whether the file was put together from several responses.
	resumed bool
}

// try makes one attempt. The failure is set if another one may succeed.
func (d *archiveDownload) try() (*util.TransientFailure, error) {
	resp, err := d.send()
	if err == nil && d.validator != "" &&
		(resp.StatusCode == http.StatusRequestedRangeNotSatisfiable || resp.StatusCode == http.StatusPartialContent && !d.isRest(resp)) {
		_ = resp.Body.Close()
		d.discard()
		resp, err = d.send()
	}
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			var netErr net.Error
			if errors.As(urlErr.Err, &netErr) && netErr.Timeout() {
				return util.TransientError(err), errors.New("request timeout")
			}
		}
		return util.TransientError(err), util.RedactError(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("source file not found: %s", util.RedactSourceURL(d.url.String()))
	}
	// Without a validator no range was asked for, and a 206 is an error.
	resuming := d.validator != "" && resp.StatusCode == http.StatusPartialContent
	if !resuming {
		if err := util.UnexpectedStatusError(resp, d.url.String()); err != nil {
			return util.TransientStatus(resp), err
		}
		if err := d.start(resp); err != nil {
			return nil, err
		}
	}
	d.resumed = resuming
	failure, err := d.save(resp.Body)
	if err != nil {
		if failure == nil || d.size == 0 {
			d.validator = ""
		}
		return failure, err
	}
	if d.resumed && d.size != d.total {
		// The response ended without an error, but it was not the rest.
		d.discard()
		return d.try()
	}
	return nil, nil
}

// send asks for the rest of the file if a part of it can be used, and for all of
// it otherwise.
func (d *archiveDownload) send() (*http.Response, error) {
	req := d.req.Clone(d.req.Context())
	if d.validator != "" {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", d.size))
		req.Header.Set("If-Range", d.validator)
	}
	return d.client.Do(req)
}

// isRest reports whether the body of a 206 is what is missing from the file. A
// server can ignore If-Range, so the response has to carry the validator itself:
// only parts that share it are of the same file (RFC 9110, section 15.3.7.3).
func (d *archiveDownload) isRest(resp *http.Response) bool {
	field := "Last-Modified"
	if strings.HasPrefix(d.validator, `"`) {
		field = "ETag"
	}
	if resp.Header.Get(field) != d.validator {
		return false
	}
	missing := fmt.Sprintf("bytes %d-%d/", d.size, d.total-1)
	length, ok := strings.CutPrefix(resp.Header.Get("Content-Range"), missing)
	return ok && (length == "*" || length == fmt.Sprint(d.total)) && !isEncoded(resp)
}

// start creates an empty file for a response with the whole archive.
func (d *archiveDownload) start(resp *http.Response) error {
	d.discard()
	if err := os.MkdirAll(d.installPath, d.dirMode); err != nil {
		return err
	}
	fileName := filepath.Base(d.url.Path)
	if strings.HasPrefix(d.url.Fragment, "/") && strings.Contains(d.url.Fragment, ".") {
		fileName = strings.Trim(d.url.Fragment, "/")
	} else if !strings.Contains(fileName, ".") {
		finalURL, err := url.Parse(resp.Request.URL.String())
		if err != nil {
			return err
		}
		fileName = filepath.Base(finalURL.Path)
	}
	// Each download gets a directory of its own. Installs are locked per
	// version, so two versions whose archives have the same name can download
	// at once, and a file left by an earlier download is never written over.
	removeStaleDownloads(d.installPath)
	dir, err := mkdirTempWithMode(d.installPath, downloadDirPrefix, d.dirMode)
	if err != nil {
		return err
	}
	d.path = filepath.Join(dir, fileName)
	d.total = resp.ContentLength
	if !d.fromZero {
		d.validator = resumeValidator(resp)
	}
	return nil
}

// mkdirTempWithMode creates a unique directory with the requested mode subject
// to the process umask. os.MkdirTemp always creates private 0700 directories,
// which prevents other members of a shared VFOX_HOME from reading a download.
func mkdirTempWithMode(parent, prefix string, mode os.FileMode) (string, error) {
	for range 100 {
		var suffix [12]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return "", err
		}
		path := filepath.Join(parent, prefix+hex.EncodeToString(suffix[:]))
		if err := os.Mkdir(path, mode.Perm()); err == nil {
			return path, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("create temporary directory in %s: %w", parent, os.ErrExist)
}

// save appends body to the file.
func (d *archiveDownload) save(body io.Reader) (*util.TransientFailure, error) {
	f, err := os.OpenFile(d.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	bar := util.NewDownloadBar(os.Stderr, d.total, "Downloading...")
	// The bar only draws on the terminal.
	defer func() { _ = bar.Close() }()
	if d.size > 0 {
		_ = bar.Set64(d.size)
	}
	received := &byteCounter{}
	failure, err := util.CopyBody(io.MultiWriter(f, received, bar), body)
	d.size += received.n
	if closeErr := f.Close(); closeErr != nil {
		// The file may lack bytes that were counted.
		failure = nil
		if err == nil {
			err = closeErr
		}
	}
	return failure, err
}

// discard removes the file, so that the next attempt starts from zero.
func (d *archiveDownload) discard() {
	if d.path != "" {
		_ = os.RemoveAll(filepath.Dir(d.path))
	}
	d.path, d.validator, d.size, d.total, d.resumed = "", "", 0, 0, false
}

type byteCounter struct{ n int64 }

func (c *byteCounter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// resumeValidator returns the If-Range value that ties a later request for the
// rest to the file of resp, or "" if the server gives none or offers no ranges.
func resumeValidator(resp *http.Response) string {
	if !strings.EqualFold(resp.Header.Get("Accept-Ranges"), "bytes") || resp.ContentLength <= 0 || isEncoded(resp) {
		return ""
	}
	if etag := resp.Header.Get("ETag"); etag != "" {
		if strings.HasPrefix(etag, `"`) {
			return etag
		}
		return "" // a weak one, W/"...", does not promise the same bytes
	}
	// A file can change twice in one second, so its date only identifies it once
	// that second is over (RFC 9110, section 8.8.2.2).
	lastModified := resp.Header.Get("Last-Modified")
	modified, err := http.ParseTime(lastModified)
	if err != nil {
		return ""
	}
	date, err := http.ParseTime(resp.Header.Get("Date"))
	if err != nil || date.Sub(modified) < time.Second {
		return ""
	}
	return lastModified
}

// isEncoded reports whether the ranges of resp count encoded bytes.
func isEncoded(resp *http.Response) bool {
	encoding := resp.Header.Get("Content-Encoding")
	return resp.Uncompressed || encoding != "" && !strings.EqualFold(encoding, "identity")
}
