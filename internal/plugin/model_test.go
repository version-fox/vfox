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

package plugin

import (
	"slices"
	"testing"

	"github.com/version-fox/vfox/internal/shared"
)

func TestPreInstallPackageItem_Checksum(t *testing.T) {
	t.Run("Returns NoneChecksum when CheckSumItem is nil", func(t *testing.T) {
		// This is the case that was causing the nil pointer dereference
		item := &PreInstallPackageItem{
			Name:         "test-sdk",
			Version:      "1.0.0",
			Path:         "https://example.com/test.tar.gz",
			CheckSumItem: nil, // Explicitly nil
		}

		checksum := item.Checksum()

		if checksum != shared.NoneChecksum {
			t.Errorf("Expected NoneChecksum, got %v", checksum)
		}

		if checksum.Type != "none" {
			t.Errorf("Expected checksum type 'none', got '%s'", checksum.Type)
		}

		if checksum.Value != "" {
			t.Errorf("Expected empty checksum value, got '%s'", checksum.Value)
		}
	})

	t.Run("Returns checksum when CheckSumItem has sha256", func(t *testing.T) {
		item := &PreInstallPackageItem{
			Name:    "test-sdk",
			Version: "1.0.0",
			Path:    "https://example.com/test.tar.gz",
			CheckSumItem: &CheckSumItem{
				Sha256: "abc123def456",
			},
		}

		checksum := item.Checksum()

		if checksum.Type != "sha256" {
			t.Errorf("Expected checksum type 'sha256', got '%s'", checksum.Type)
		}

		if checksum.Value != "abc123def456" {
			t.Errorf("Expected checksum value 'abc123def456', got '%s'", checksum.Value)
		}
	})

	t.Run("Returns checksum when CheckSumItem has md5", func(t *testing.T) {
		item := &PreInstallPackageItem{
			Name:    "test-sdk",
			Version: "1.0.0",
			Path:    "https://example.com/test.tar.gz",
			CheckSumItem: &CheckSumItem{
				Md5: "xyz789",
			},
		}

		checksum := item.Checksum()

		if checksum.Type != "md5" {
			t.Errorf("Expected checksum type 'md5', got '%s'", checksum.Type)
		}

		if checksum.Value != "xyz789" {
			t.Errorf("Expected checksum value 'xyz789', got '%s'", checksum.Value)
		}
	})

	t.Run("Returns NoneChecksum when CheckSumItem has no checksums", func(t *testing.T) {
		item := &PreInstallPackageItem{
			Name:         "test-sdk",
			Version:      "1.0.0",
			Path:         "https://example.com/test.tar.gz",
			CheckSumItem: &CheckSumItem{
				// All fields empty
			},
		}

		checksum := item.Checksum()

		if checksum != shared.NoneChecksum {
			t.Errorf("Expected NoneChecksum when all checksum fields are empty, got %v", checksum)
		}
	})
}

func TestPreInstallPackageItem_Checksums(t *testing.T) {
	item := &PreInstallPackageItem{Name: "test-sdk", Version: "1.0.0"}
	if got := item.Checksums(); len(got) != 0 {
		t.Errorf("Checksums() = %v without a CheckSumItem, want none", got)
	}
	item.CheckSumItem = &CheckSumItem{}
	if got := item.Checksums(); len(got) != 0 {
		t.Errorf("Checksums() = %v for empty fields, want none", got)
	}

	item.CheckSumItem = &CheckSumItem{Sha256: "a", Sha512: "b", Sha1: "c", Md5: "d"}
	var got []shared.Checksum
	for _, checksum := range item.Checksums() {
		got = append(got, *checksum)
	}
	want := []shared.Checksum{
		{Type: "sha256", Value: "a"},
		{Type: "md5", Value: "d"},
		{Type: "sha1", Value: "c"},
		{Type: "sha512", Value: "b"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Checksums() = %v, want %v", got, want)
	}
	// The receipt records this one.
	if first := item.Checksum(); *first != want[0] {
		t.Errorf("Checksum() = %v, want %v", *first, want[0])
	}
}

func TestInstalledPackageItem_Note(t *testing.T) {
	t.Run("InstalledPackageItem includes Note field", func(t *testing.T) {
		item := &InstalledPackageItem{
			Name:    "test-sdk",
			Version: "1.0.0",
			Path:    "/path/to/sdk",
			Note:    "This is a test note",
		}

		if item.Note != "This is a test note" {
			t.Errorf("Expected note 'This is a test note', got '%s'", item.Note)
		}
	})

	t.Run("InstalledPackageItem with empty Note", func(t *testing.T) {
		item := &InstalledPackageItem{
			Name:    "test-sdk",
			Version: "1.0.0",
			Path:    "/path/to/sdk",
			Note:    "",
		}

		if item.Note != "" {
			t.Errorf("Expected empty note, got '%s'", item.Note)
		}
	})
}
