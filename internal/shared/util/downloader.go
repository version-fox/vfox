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
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/schollz/progressbar/v3"
)

type Downloader struct {
	// URL is the URL to download the SDK from.
	LocalPath string `json:"local_path"`
}

func (d *Downloader) Download(url *url.URL) (string, error) {
	req, err := http.NewRequest("GET", url.String(), nil)
	if err != nil {
		return "", RedactError(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", RedactError(err)
	}

	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return "", errors.New("source file not found")
	}

	if err = UnexpectedStatusError(resp, url.String()); err != nil {
		return "", err
	}

	path := filepath.Join(d.LocalPath, filepath.Base(url.Path))

	// O_TRUNC: a file of the same name left by an earlier download must not keep
	// its bytes past the end of this one.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return "", err
	}

	// Only for the error paths: the success path closes it and checks the error.
	// The file of a download that failed is removed, so it is not left behind.
	saved := false
	defer func() {
		if !saved {
			_ = f.Close()
			_ = os.Remove(path)
		}
	}()

	bar := progressbar.DefaultBytes(
		resp.ContentLength,
		"Downloading",
	)
	_, err = io.Copy(io.MultiWriter(f, bar), resp.Body)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	saved = true
	return path, nil
}

func NewDownloader(localPath string) *Downloader {
	return &Downloader{
		LocalPath: localPath,
	}
}
