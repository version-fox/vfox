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
	"syscall"
	"testing"
	"time"
)

func TestLoadVfoxToml_RefusesSymlinkToFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	tomlPath := filepath.Join(dir, ".vfox.toml")
	if err := os.Symlink(fifo, tomlPath); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := LoadVfoxToml(tomlPath)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
			t.Fatalf("expected a not-a-regular-file error, got: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("LoadVfoxToml did not return for a symlink to a FIFO")
	}
}

func TestLoadVfoxToml_FollowsSymlinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.toml")
	if err := os.WriteFile(target, []byte("[tools]\nnodejs = \"21.5.1\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tomlPath := filepath.Join(dir, ".vfox.toml")
	if err := os.Symlink(target, tomlPath); err != nil {
		t.Fatal(err)
	}
	config, err := LoadVfoxToml(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := config.Tools["nodejs"]; !ok {
		t.Fatalf("expected nodejs to be loaded, got %v", config.Tools)
	}
}
