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
	"archive/tar"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/bodgit/sevenzip"
)

func TestSevenZipDecompressorReplacesDuplicateReadOnlyFile(t *testing.T) {
	// Two files named tool, both with mode 0555 and contents "first" and "second".
	const duplicateReadOnly7z = "N3q8ryccAAT71QpCYgAAAAAAAAAgAAAAAAAAAB/ME6sBAApmaXJzdHNlY29uZAAAAIEzB64Pzt0HYQkqrtOqhSYoGKffAS9PtIBFrdNdvvpW8rrfWHTfjD2km/VBGNdGyGwD1XyB3YwGP/GiDuGHISU5iCav/giNtf8ZnaUWaAAAABcGDwEJUwAHCwEAASMDAQEFXQAQAAAMZgoBY4AewwAA"
	archive := filepath.Join(t.TempDir(), "test.7z")
	writeSevenZip(t, archive, duplicateReadOnly7z)

	r, err := sevenzip.OpenReader(archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != 2 {
		r.Close()
		t.Fatalf("archive has %d entries, want 2", len(r.File))
	}
	for _, f := range r.File {
		if f.Name != "tool" || f.Mode().Perm()&0200 != 0 {
			t.Errorf("entry %q has mode %v, want read-only tool", f.Name, f.Mode())
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "dest")
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(dest, "tool"), 0644)
	})
	if err := NewDecompressor(archive).Decompress(dest); err != nil {
		t.Fatalf("Decompress() error = %v", err)
	}
	assertExtractedContent(t, filepath.Join(dest, "tool"), "second")
}

func assertExtractedContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", path, err)
	}
	if string(got) != want {
		t.Errorf("%s content = %q, want %q", path, got, want)
	}
}

func writableOverwriteArchives(t *testing.T, name string) []string {
	t.Helper()
	dir := t.TempDir()
	tarPath := filepath.Join(dir, "test.tar.gz")
	writeTar(t, tarPath, tarFormats[0].compress, []tarEntry{
		{header: tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0644}, body: "new"},
	})
	zipPath := filepath.Join(dir, "test.zip")
	writeZipPlainFile(t, zipPath, name, "new")

	sevenPath := filepath.Join(dir, "test.7z")
	writeSevenZip(t, sevenPath, validSevenZip)
	return []string{tarPath, zipPath, sevenPath}
}

func TestDecompressorsOverwriteWritableFilesInReadOnlyDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory write permissions are specific to Unix")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	for _, existingMode := range []os.FileMode{0644, 0444} {
		for _, archive := range writableOverwriteArchives(t, "hello.txt") {
			t.Run(filepath.Base(archive)+"/"+existingMode.String(), func(t *testing.T) {
				dest := t.TempDir()
				dir, want := dest, "new"
				file := filepath.Join(dest, "hello.txt")
				if filepath.Ext(archive) == ".7z" {
					want = "Hello, 7z!\n"
				}
				if err := os.WriteFile(file, []byte("old"), existingMode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(file, existingMode); err != nil {
					t.Fatal(err)
				}
				before, err := os.Stat(file)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, 0555); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

				err = NewDecompressor(archive).Decompress(dest)
				after, statErr := os.Stat(file)
				if statErr != nil {
					t.Fatal(statErr)
				}
				if existingMode == 0644 {
					if err != nil {
						t.Fatalf("Decompress() error = %v", err)
					}
					assertExtractedContent(t, file, want)
					if !os.SameFile(before, after) {
						t.Error("writable file was replaced instead of overwritten")
					}
				} else {
					if err == nil {
						t.Error("Decompress() succeeded, want an error for a read-only file in a read-only directory")
					}
					assertExtractedContent(t, file, "old")
					if after.Mode().Perm() != existingMode {
						t.Errorf("mode = %v, want %v", after.Mode().Perm(), existingMode)
					}
				}
			})
		}
	}
}
