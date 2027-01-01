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
	"testing"
)

func TestDecompressorsWindowsReservedDeviceNames(t *testing.T) {
	for _, name := range []string{"nul", "NUL"} {
		for _, archive := range writableOverwriteArchives(t, "demo-1.0/"+name) {
			if filepath.Ext(archive) == ".7z" {
				continue
			}
			t.Run(name+"/"+filepath.Base(archive), func(t *testing.T) {
				dest := filepath.Join(t.TempDir(), "dest")
				if err := NewDecompressor(archive).Decompress(dest); err != nil {
					t.Fatalf("Decompress() error = %v", err)
				}
			})
		}
	}

	archive := filepath.Join(t.TempDir(), "test.tar.gz")
	writeTar(t, archive, tarFormats[0].compress, []tarEntry{
		{header: tar.Header{Name: "demo-1.0/bin/tool", Typeflag: tar.TypeReg, Mode: 0644}, body: "tool"},
		{header: tar.Header{Name: "demo-1.0/nul", Typeflag: tar.TypeReg, Mode: 0644}, body: "ignored"},
	})
	dest := filepath.Join(t.TempDir(), "dest")
	if err := NewDecompressor(archive).Decompress(dest); err != nil {
		t.Fatalf("Decompress() error = %v", err)
	}
	assertExtractedContent(t, filepath.Join(dest, "bin", "tool"), "tool")
}

func TestDecompressorsWindowsOverwriteOpenFiles(t *testing.T) {
	for _, archive := range writableOverwriteArchives(t, "hello.txt") {
		t.Run(filepath.Base(archive), func(t *testing.T) {
			dest := t.TempDir()
			file := filepath.Join(dest, "hello.txt")
			if err := os.WriteFile(file, []byte("old"), 0644); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(file)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()

			if err := NewDecompressor(archive).Decompress(dest); err != nil {
				t.Fatalf("Decompress() error = %v", err)
			}
			want := "new"
			if filepath.Ext(archive) == ".7z" {
				want = "Hello, 7z!\n"
			}
			assertExtractedContent(t, file, want)
		})
	}
}
