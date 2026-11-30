//go:build !windows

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

package config

import (
	"os"
	"path/filepath"
	"testing"
)

// Loading the config must not change the mode the user gave the file: it used to
// force 0666, which made a file the user had set to 0644 or 0600 writable for
// everybody. Only a file the owner cannot read or write is made usable again.
func TestLoadingTheConfigKeepsTheModeOfTheFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
		want os.FileMode
	}{
		{name: "644 stays 644", mode: 0644, want: 0644},
		{name: "600 stays 600", mode: 0600, want: 0600},
		{name: "640 stays 640", mode: 0640, want: 0640},
		{name: "666 stays 666", mode: 0666, want: 0666},
		{name: "444 gets the owner's write bit and nothing else", mode: 0444, want: 0644},
		{name: "400 gets the owner's write bit and nothing else", mode: 0400, want: 0600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("path:\n  mode: legacy\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}

			if _, err := NewConfigWithPath(path); err != nil {
				t.Fatal(err)
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tc.want {
				t.Errorf("mode after loading = %o, want %o", got, tc.want)
			}
		})
	}
}
