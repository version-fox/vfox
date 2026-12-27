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
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadBarColor(t *testing.T) {
	for _, tc := range []struct {
		noColor string
		color   bool
	}{{"", true}, {"1", false}} {
		t.Setenv("NO_COLOR", tc.noColor)
		var out bytes.Buffer
		if _, err := NewDownloadBar(&out, 4, "sdk.zip").Write([]byte("data")); err != nil {
			t.Fatal(err)
		}
		printed := out.String()
		if !strings.Contains(printed, "sdk.zip") || !strings.Contains(printed, "100%") {
			t.Errorf("NO_COLOR=%q: printed %q, want a finished bar", tc.noColor, printed)
		}
		if got := strings.Contains(printed, "\x1b"); got != tc.color {
			t.Errorf("NO_COLOR=%q: printed %q, colour = %v, want %v", tc.noColor, printed, got, tc.color)
		}
		if strings.Contains(printed, "[green]") || strings.Contains(printed, "[reset]") {
			t.Errorf("NO_COLOR=%q: printed the colour tags: %q", tc.noColor, printed)
		}
	}
}

func TestDownloadBarInAFile(t *testing.T) {
	for _, tc := range []struct {
		progress string
		drawn    bool
	}{{"", false}, {"1", true}} {
		t.Setenv("VFOX_PROGRESS", tc.progress)
		path := filepath.Join(t.TempDir(), "err.log")
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		bar := NewDownloadBar(f, 4, "Downloading...")
		if _, err := bar.Write([]byte("data")); err != nil {
			t.Fatal(err)
		}
		_ = bar.Close()
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !tc.drawn && len(got) != 0 {
			t.Errorf("the bar wrote %q to a file", got)
		}
		if tc.drawn && !strings.Contains(string(got), "Downloading... 100%") {
			t.Errorf("VFOX_PROGRESS=%s: the file holds %q, want the percentage", tc.progress, got)
		}
	}
}
