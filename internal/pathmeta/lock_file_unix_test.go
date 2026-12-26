//go:build !windows

// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package pathmeta

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The file comes with the project, so opening it must neither hang nor read on
// without an end.
func TestUpdateLockFileRefusesWhatIsNoRegularFile(t *testing.T) {
	for name, link := range map[string]func(t *testing.T, file string){
		"FIFO": linkToFIFO,
		"device": func(t *testing.T, file string) {
			if err := os.Symlink("/dev/zero", file); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), LockFileName)
			link(t, file)
			err := withTimeout(t, func() error {
				return UpdateLockFile(file, func(*LockFile) []LockedSDK { return lockedSDKs })
			})
			if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
				t.Errorf("error = %v, want one that says it is not a regular file", err)
			}
		})
	}
}
