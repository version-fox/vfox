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

// withTimeout runs fn and fails the test if it does not return, as it would when
// the file behind a link is a FIFO with no writer.
func withTimeout(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the file was opened instead of refused, and the read did not return")
		return nil
	}
}

func linkToFIFO(t *testing.T, link string) {
	t.Helper()
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fifo, link); err != nil {
		t.Fatal(err)
	}
}

func TestNewFileRecord_RefusesLinkToFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".tool-versions")
	linkToFIFO(t, path)

	err := withTimeout(t, func() error {
		_, err := NewFileRecord(path)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("expected a not-a-regular-file error, got: %v", err)
	}
}

func TestNewFileRecord_RefusesLinkToDevice(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".tool-versions")
	if err := os.Symlink(os.DevNull, path); err != nil {
		t.Fatal(err)
	}

	_, err := NewFileRecord(path)
	if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("expected a not-a-regular-file error, got: %v", err)
	}
}

func TestNewFileRecord_FollowsLinkToRegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real")
	if err := os.WriteFile(target, []byte("nodejs 21.5.1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".tool-versions")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}

	record, err := NewFileRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	if record.Record["nodejs"] != "21.5.1" {
		t.Fatalf("expected nodejs 21.5.1, got %v", record.Record)
	}
}

func TestLoadConfig_RefusesToolVersionsLinkedToFIFO(t *testing.T) {
	dir := t.TempDir()
	linkToFIFO(t, filepath.Join(dir, ".tool-versions"))

	err := withTimeout(t, func() error {
		_, err := LoadConfig(dir)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("expected a not-a-regular-file error, got: %v", err)
	}
}
