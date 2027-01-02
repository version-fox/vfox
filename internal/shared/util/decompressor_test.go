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
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

func TestNewDecompressor(t *testing.T) {
	gzipTarDecompressor := NewDecompressor("test.tar.gz")
	if _, ok := gzipTarDecompressor.(*GzipTarDecompressor); !ok {
		t.Errorf("Expected GzipTarDecompressor, got %T", gzipTarDecompressor)
	}

	zipDecompressor := NewDecompressor("test.zip")
	if _, ok := zipDecompressor.(*ZipDecompressor); !ok {
		t.Errorf("Expected ZipDecompressor, got %T", zipDecompressor)
	}

	zstdTarDecompressor := NewDecompressor("test.tar.zst")
	if _, ok := zstdTarDecompressor.(*ZstdTarDecompressor); !ok {
		t.Errorf("Expected ZstdTarDecompressor, got %T", zstdTarDecompressor)
	}

	tzstDecompressor := NewDecompressor("test.tzst")
	if _, ok := tzstDecompressor.(*ZstdTarDecompressor); !ok {
		t.Errorf("Expected ZstdTarDecompressor, got %T", tzstDecompressor)
	}

	xzTarDecompressor := NewDecompressor("test.tar.xz")
	if _, ok := xzTarDecompressor.(*XZTarDecompressor); !ok {
		t.Errorf("Expected XZTarDecompressor, got %T", xzTarDecompressor)
	}

	sevenZipDecompressor := NewDecompressor("test.7z")
	if _, ok := sevenZipDecompressor.(*SevenZipDecompressor); !ok {
		t.Errorf("Expected SevenZipDecompressor, got %T", sevenZipDecompressor)
	}

	unknownDecompressor := NewDecompressor("test.unknown")
	if unknownDecompressor != nil {
		t.Errorf("Expected nil, got %T", unknownDecompressor)
	}
}

func TestZstdTarDecompressor(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.tar.zst")
	dest := filepath.Join(tempDir, "dest")
	body := "Hello, zstd!"

	writeZstdTar(t, archivePath, "test.txt", body)

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}

	decompressedFile, err := os.ReadFile(filepath.Join(dest, "test.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(decompressedFile)) != body {
		t.Errorf("Expected %q, got %q", body, string(decompressedFile))
	}
}

func TestZstdTarDecompressorStripsCommonRootFolder(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.tar.zst")
	dest := filepath.Join(tempDir, "dest")
	body := "Hello from root!"

	writeZstdTar(t, archivePath, "root/test.txt", body)

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}

	decompressedFile, err := os.ReadFile(filepath.Join(dest, "test.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(decompressedFile)) != body {
		t.Errorf("Expected %q, got %q", body, string(decompressedFile))
	}
}

func TestZstdTarDecompressorRejectsPathTraversal(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.tar.zst")
	dest := filepath.Join(tempDir, "dest")

	writeZstdTar(t, archivePath, "root/../../evil.txt", "evil")

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err == nil {
		t.Fatal("Expected path traversal archive entry to fail")
	}
	if _, err := os.Stat(filepath.Join(tempDir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("Expected no file outside destination, got err %v", err)
	}
}

func writeZstdTar(t *testing.T, archivePath string, name string, body string) {
	t.Helper()

	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}

	zw, err := zstd.NewWriter(file)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(zw)

	err = tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0600,
		Size:     int64(len(body)),
		Typeflag: tar.TypeReg,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestXZTarDecompressor(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.tar.xz")
	dest := filepath.Join(tempDir, "dest")
	body := "Hello, xz!"

	writeXzTar(t, archivePath, "test.txt", body)

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}

	decompressedFile, err := os.ReadFile(filepath.Join(dest, "test.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(decompressedFile)) != body {
		t.Errorf("Expected %q, got %q", body, string(decompressedFile))
	}
}

func TestXZTarDecompressorStripsCommonRootFolder(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.tar.xz")
	dest := filepath.Join(tempDir, "dest")
	body := "Hello from root!"

	writeXzTar(t, archivePath, "root/test.txt", body)

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}

	decompressedFile, err := os.ReadFile(filepath.Join(dest, "test.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(decompressedFile)) != body {
		t.Errorf("Expected %q, got %q", body, string(decompressedFile))
	}
}

func TestXZTarDecompressorMultipleFiles(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.tar.xz")
	dest := filepath.Join(tempDir, "dest")

	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	xw, err := xz.NewWriter(file)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(xw)

	files := []struct {
		Name, Body string
	}{
		{"root/a.txt", "content-a"},
		{"root/b.txt", "content-b"},
		{"root/sub/c.txt", "content-c"},
	}
	for _, f := range files {
		err = tw.WriteHeader(&tar.Header{
			Name:     f.Name,
			Mode:     0600,
			Size:     int64(len(f.Body)),
			Typeflag: tar.TypeReg,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.Body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := xw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}

	for _, f := range files {
		// root/ prefix is stripped by decompressor
		stripped := strings.TrimPrefix(f.Name, "root/")
		content, err := os.ReadFile(filepath.Join(dest, stripped))
		if err != nil {
			t.Fatalf("Failed to read %s: %v", stripped, err)
		}
		if string(content) != f.Body {
			t.Errorf("File %s: expected %q, got %q", stripped, f.Body, string(content))
		}
	}
}

func TestXZTarDecompressorRejectsPathTraversal(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.tar.xz")
	dest := filepath.Join(tempDir, "dest")

	writeXzTar(t, archivePath, "root/../../evil.txt", "evil")

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err == nil {
		t.Fatal("Expected path traversal archive entry to fail")
	}
	if _, err := os.Stat(filepath.Join(tempDir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("Expected no file outside destination, got err %v", err)
	}
}

func writeXzTar(t *testing.T, archivePath string, name string, body string) {
	t.Helper()

	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}

	xw, err := xz.NewWriter(file)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(xw)

	err = tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0600,
		Size:     int64(len(body)),
		Typeflag: tar.TypeReg,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := xw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

//func TestDecompress(t *testing.T) {
//	// Create a temporary directory for testing
//	tempDir, err := os.MkdirTemp("", "decompress_test")
//	if err != nil {
//		t.Fatal(err)
//	}
//	defer os.RemoveAll(tempDir)
//
//	// Create a temporary .tar.gz file for testing
//	tempFile, err := os.CreateTemp("", "test.*.tar.gz")
//	if err != nil {
//		t.Fatal(err)
//	}
//	defer os.Remove(tempFile.Name())
//
//	// 创建一个新的gzip.Writer
//	gw := gzip.NewWriter(tempFile)
//	defer gw.Close()
//
//	// 创建一个新的tar.Writer
//	tw := tar.NewWriter(gw)
//	defer tw.Close()
//
//	var files = []struct {
//		Name, Body string
//	}{
//		{"test.txt", "Hello, World!"},
//		{"test2.txt", "This is a test."},
//	}
//
//	// 将内容写入.tar.gz文件
//	for _, file := range files {
//		hdr := &tar.Header{
//			Name: file.Name,
//			Mode: 0600,
//			Size: int64(len(file.Body)),
//		}
//		if err := tw.WriteHeader(hdr); err != nil {
//			t.Fatal(err)
//		}
//		if _, err := io.Copy(tw, strings.NewReader(file.Body)); err != nil {
//			t.Fatal(err)
//		}
//	}
//
//	decompressor := NewDecompressor(tempFile.Name())
//	err = decompressor.Decompress(tempDir)
//	if err != nil {
//		t.Errorf("Failed to decompress: %v", err)
//	}
//	// 比较解压后的文件和原始文件
//	for _, file := range files {
//		decompressedFile, err := os.ReadFile(filepath.Join(tempDir, file.Name))
//		if err != nil {
//			t.Fatal(err)
//		}
//
//		if string(decompressedFile) != file.Body {
//			t.Errorf("Decompressed file content does not match original content")
//		}
//	}
//}
//
//func TestZipDecompressor(t *testing.T) {
//	// Create a temporary directory for testing
//	tempDir, err := os.MkdirTemp("", "decompress_test")
//	if err != nil {
//		t.Fatal(err)
//	}
//	defer os.RemoveAll(tempDir)
//
//	// Create a temporary .zip file for testing
//	tempFile, err := os.CreateTemp("", "test.*.zip")
//	if err != nil {
//		t.Fatal(err)
//	}
//	defer os.Remove(tempFile.Name())
//
//	// Create a new zip.Writer
//	zw := zip.NewWriter(tempFile)
//	defer zw.Close()
//
//	var files = []struct {
//		Name, Body string
//	}{
//		{"a.txt", "aaaa"},
//		{"b.txt", "bbbb"},
//	}
//
//	// Write content to .zip file
//	for _, file := range files {
//		fw, err := zw.Create(file.Name)
//		if err != nil {
//			t.Fatal(err)
//		}
//		_, err = fw.Write([]byte(file.Body))
//		if err != nil {
//			t.Fatal(err)
//		}
//	}
//
//	decompressor := NewDecompressor(tempFile.Name())
//	err = decompressor.Decompress(tempDir)
//	if err != nil {
//		t.Errorf("Failed to decompress: %v", err)
//	}
//
//	// Compare decompressed files with original files
//	for _, file := range files {
//		decompressedFile, err := os.ReadFile(filepath.Join(tempDir, file.Name))
//		if err != nil {
//			t.Fatal(err)
//		}
//
//		if string(decompressedFile) != file.Body {
//			t.Errorf("Decompressed file content does not match original content")
//		}
//	}
//}

func TestEnsureWithinDestWrapsRelError(t *testing.T) {
	// filepath.Rel fails when target cannot be made relative to dest (for
	// example an absolute target against a relative dest, or different
	// volumes on Windows). ensureWithinDest must return the consistent
	// "outside destination" error instead of leaking the low-level Rel error.
	err := ensureWithinDest("relative/dest", "/abs/target")
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "outside destination") {
		t.Errorf("expected an outside destination error, got: %v", err)
	}
	if strings.Contains(err.Error(), "Rel:") {
		t.Errorf("raw filepath.Rel error leaked to caller: %v", err)
	}
}

// tarFormats are the tar formats the tests can write; Go has no bzip2 writer.
var tarFormats = []struct {
	archive  string
	compress func(io.Writer) (io.WriteCloser, error)
}{
	{"test.tar.gz", func(w io.Writer) (io.WriteCloser, error) { return gzip.NewWriter(w), nil }},
	{"test.tar.xz", func(w io.Writer) (io.WriteCloser, error) { return xz.NewWriter(w) }},
	{"test.tar.zst", func(w io.Writer) (io.WriteCloser, error) { return zstd.NewWriter(w) }},
}

type tarEntry struct {
	header tar.Header
	body   string
}

func writeTar(t *testing.T, archivePath string, compress func(io.Writer) (io.WriteCloser, error), entries []tarEntry) {
	t.Helper()

	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	cw, err := compress(file)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(cw)
	for _, e := range entries {
		header := e.header
		header.Size = int64(len(e.body))
		if err := tw.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTarDecompressorsKeepLayoutWithoutRootFolder(t *testing.T) {
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")

			// As written by `tar czf sdk.tar.gz bin lib README`.
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "bin/", Mode: 0755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
				{header: tar.Header{Name: "lib/libtool.so", Mode: 0644, Typeflag: tar.TypeReg}, body: "lib"},
				{header: tar.Header{Name: "lib/tool", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "bin/tool"}},
				{header: tar.Header{Name: "README", Mode: 0644, Typeflag: tar.TypeReg}, body: "readme"},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			for name, body := range map[string]string{
				filepath.Join("bin", "tool"):       "tool",
				filepath.Join("lib", "libtool.so"): "lib",
				filepath.Join("lib", "tool"):       "tool",
				"README":                           "readme",
			} {
				content, err := os.ReadFile(filepath.Join(dest, name))
				if err != nil {
					t.Errorf("%s was not extracted: %v", name, err)
					continue
				}
				if string(content) != body {
					t.Errorf("%s: expected %q, got %q", name, body, string(content))
				}
			}
		})
	}
}

func TestTarDecompressorsStripRootFolderAfterPAXGlobalHeader(t *testing.T) {
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")

			// As written by `git archive --prefix=sdk-1.0/`, like the source
			// tarballs of GitHub.
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "0123456789abcdef"}}},
				{header: tar.Header{Name: "sdk-1.0/", Mode: 0755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "sdk-1.0/bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			content, err := os.ReadFile(filepath.Join(dest, "bin", "tool"))
			if err != nil {
				t.Fatalf("bin/tool was not extracted: %v", err)
			}
			if string(content) != "tool" {
				t.Errorf("bin/tool: expected %q, got %q", "tool", string(content))
			}
		})
	}
}

func TestTarDecompressorsExtractRootFolderEntry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []tarEntry
		want    []string
	}{
		// As written by `tar -C sdk -czf sdk.tar.gz .`.
		{"dot", []tarEntry{
			{header: tar.Header{Name: "./", Mode: 0755, Typeflag: tar.TypeDir}},
			{header: tar.Header{Name: "./bin/", Mode: 0755, Typeflag: tar.TypeDir}},
			{header: tar.Header{Name: "./bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
			{header: tar.Header{Name: "./README", Mode: 0644, Typeflag: tar.TypeReg}, body: "readme"},
		}, []string{"README", "bin"}},
		// As written by `tar czf sdk.tar.gz sdk-1.0`.
		{"root folder", []tarEntry{
			{header: tar.Header{Name: "sdk-1.0/", Mode: 0755, Typeflag: tar.TypeDir}},
			{header: tar.Header{Name: "sdk-1.0/bin/", Mode: 0755, Typeflag: tar.TypeDir}},
			{header: tar.Header{Name: "sdk-1.0/bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
		}, []string{"bin"}},
	} {
		for _, format := range tarFormats {
			t.Run(tc.name+"/"+format.archive, func(t *testing.T) {
				tempDir := t.TempDir()
				archivePath := filepath.Join(tempDir, format.archive)
				dest := filepath.Join(tempDir, "dest")
				writeTar(t, archivePath, format.compress, tc.entries)

				if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
					t.Fatalf("Failed to decompress: %v", err)
				}
				content, err := os.ReadFile(filepath.Join(dest, "bin", "tool"))
				if err != nil {
					t.Fatalf("bin/tool was not extracted: %v", err)
				}
				if string(content) != "tool" {
					t.Errorf("bin/tool: expected %q, got %q", "tool", string(content))
				}
				entries, err := os.ReadDir(dest)
				if err != nil {
					t.Fatal(err)
				}
				var names []string
				for _, e := range entries {
					names = append(names, e.Name())
				}
				if !slices.Equal(names, tc.want) {
					t.Errorf("expected %v in dest, got %v", tc.want, names)
				}
			})
		}
	}
}

func TestTarDecompressorsExtractHardLinks(t *testing.T) {
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")

			// Laid out like the Arm GNU Toolchain archives, which store
			// bin/arm-none-eabi-c++ and arm-none-eabi/bin/nm as hard links.
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/bin/", Mode: 0755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/bin/g++", Mode: 0755, Typeflag: tar.TypeReg}, body: "g++"},
				{header: tar.Header{Name: "root/bin/nm", Mode: 0755, Typeflag: tar.TypeReg}, body: "nm"},
				{header: tar.Header{Name: "root/bin/c++", Mode: 0755, Typeflag: tar.TypeLink, Linkname: "root/bin/g++"}},
				{header: tar.Header{Name: "root/target/bin/nm", Mode: 0755, Typeflag: tar.TypeLink, Linkname: "root/bin/nm"}},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			for link, body := range map[string]string{
				filepath.Join("bin", "c++"):          "g++",
				filepath.Join("target", "bin", "nm"): "nm",
			} {
				content, err := os.ReadFile(filepath.Join(dest, link))
				if err != nil {
					t.Errorf("hard link %s was not extracted: %v", link, err)
					continue
				}
				if string(content) != body {
					t.Errorf("hard link %s: expected %q, got %q", link, body, string(content))
				}
			}
		})
	}
}

func TestTarDecompressorsRejectHardLinksOutsideDest(t *testing.T) {
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")
			if err := os.WriteFile(filepath.Join(tempDir, "outside.txt"), []byte("outside"), 0600); err != nil {
				t.Fatal(err)
			}

			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/link", Mode: 0600, Typeflag: tar.TypeLink, Linkname: "root/../outside.txt"}},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err == nil {
				t.Fatal("Expected a hard link to a file outside the destination to fail")
			}
			if _, err := os.Lstat(filepath.Join(dest, "link")); !os.IsNotExist(err) {
				t.Fatalf("Expected no link to a file outside the destination, got err %v", err)
			}
		})
	}
}

func TestTarDecompressorsReplaceExistingHardLinkNames(t *testing.T) {
	cases := []struct {
		name    string
		entries []tarEntry
		want    map[string]string
	}{
		{
			// tar -czf a.tar.gz root root/bin/tool stores root/bin/tool
			// twice, the second time as a hard link to itself.
			name: "self link",
			entries: []tarEntry{
				{header: tar.Header{Name: "root/bin/", Mode: 0755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
				{header: tar.Header{Name: "root/bin/tool", Mode: 0755, Typeflag: tar.TypeLink, Linkname: "root/bin/tool"}},
			},
			want: map[string]string{filepath.Join("bin", "tool"): "tool"},
		},
		{
			// GNU tar replaces an earlier file whose name a hard link takes.
			name: "name of an earlier file",
			entries: []tarEntry{
				{header: tar.Header{Name: "root/bin/", Mode: 0755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
				{header: tar.Header{Name: "root/bin/alias", Mode: 0755, Typeflag: tar.TypeReg}, body: "old"},
				{header: tar.Header{Name: "root/bin/alias", Mode: 0755, Typeflag: tar.TypeLink, Linkname: "root/bin/tool"}},
			},
			want: map[string]string{
				filepath.Join("bin", "tool"):  "tool",
				filepath.Join("bin", "alias"): "tool",
			},
		},
	}
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					tempDir := t.TempDir()
					archivePath := filepath.Join(tempDir, format.archive)
					dest := filepath.Join(tempDir, "dest")
					writeTar(t, archivePath, format.compress, c.entries)

					if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
						t.Fatalf("Failed to decompress: %v", err)
					}
					for name, body := range c.want {
						content, err := os.ReadFile(filepath.Join(dest, name))
						if err != nil {
							t.Errorf("%s was not extracted: %v", name, err)
							continue
						}
						if string(content) != body {
							t.Errorf("%s: expected %q, got %q", name, body, string(content))
						}
					}
				})
			}
		})
	}
}

// GNU tar appends a changed copy of a hard linked file as a new entry:
//
//	echo old > tool; ln tool tool-alias; tar -cf a.tar tool tool-alias
//	rm tool-alias; echo new > tool-alias; tar -rf a.tar tool-alias
//
// The later entry wins, as it does with GNU tar.
func TestTarDecompressorsLetLaterFilesReplaceHardLinks(t *testing.T) {
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "old"},
				{header: tar.Header{Name: "root/tool-alias", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/tool"}},
				{header: tar.Header{Name: "root/tool-alias", Mode: 0644, Typeflag: tar.TypeReg}, body: "new"},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			for name, body := range map[string]string{"tool": "old", "tool-alias": "new"} {
				content, err := os.ReadFile(filepath.Join(dest, name))
				if err != nil {
					t.Errorf("%s was not extracted: %v", name, err)
					continue
				}
				if string(content) != body {
					t.Errorf("%s: expected %q, got %q", name, body, string(content))
				}
			}
		})
	}
}

// GNU tar appends a changed copy of the file that a hard link points to:
//
//	echo old > tool; ln tool tool-alias; tar -cf a.tar tool tool-alias
//	rm tool; echo new > tool; tar -rf a.tar tool
//
// The link keeps the content it had, and nothing set aside is left behind.
func TestTarDecompressorsKeepHardLinkContentWhenTargetIsReplaced(t *testing.T) {
	cases := []struct {
		name    string
		entries []tarEntry
		want    map[string]string
	}{
		{
			name: "later file at the link target",
			entries: []tarEntry{
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "old"},
				{header: tar.Header{Name: "root/tool-alias", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/tool"}},
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "new"},
			},
			want: map[string]string{"tool": "new", "tool-alias": "old"},
		},
		{
			name: "later files at the link target and the link name",
			entries: []tarEntry{
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "old"},
				{header: tar.Header{Name: "root/tool-alias", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/tool"}},
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "new"},
				{header: tar.Header{Name: "root/tool-alias", Mode: 0644, Typeflag: tar.TypeReg}, body: "own"},
			},
			want: map[string]string{"tool": "new", "tool-alias": "own"},
		},
	}
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					tempDir := t.TempDir()
					archivePath := filepath.Join(tempDir, format.archive)
					dest := filepath.Join(tempDir, "dest")
					writeTar(t, archivePath, format.compress, c.entries)

					if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
						t.Fatalf("Failed to decompress: %v", err)
					}
					for name, body := range c.want {
						content, err := os.ReadFile(filepath.Join(dest, name))
						if err != nil {
							t.Errorf("%s was not extracted: %v", name, err)
							continue
						}
						if string(content) != body {
							t.Errorf("%s: expected %q, got %q", name, body, string(content))
						}
					}
					entries, err := os.ReadDir(dest)
					if err != nil {
						t.Fatal(err)
					}
					if len(entries) != len(c.want) {
						var names []string
						for _, e := range entries {
							names = append(names, e.Name())
						}
						t.Errorf("expected only %d files in dest, got %v", len(c.want), names)
					}
				})
			}
		})
	}
}

// A file appended under the name of an earlier, longer one replaces it whole.
func TestTarDecompressorsLetShorterLaterFilesReplaceEarlierOnes(t *testing.T) {
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "longer content"},
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "new"},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			content, err := os.ReadFile(filepath.Join(dest, "tool"))
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != "new" {
				t.Errorf("tool: expected %q, got %q", "new", string(content))
			}
		})
	}
}

// sparseTarBz2 is a root/tool of "head", a 65532-byte hole and "tail", written
// by GNU tar with -cSjf, since archive/tar does not write sparse files.
const sparseTarBz2 = "QlpoOTFBWSZTWdTdaTkAAMB7gPnFAQBAAP+ACIhmZJ8ABAggAIAkkTCh6jTJpkMjRo9QxhMTQYIxDIwmVLpeuWOHMkJLNgjuECvY" +
	"SRhjR9LTgNyg6ZB7giIQwkwUPY42LBIgMhBlQ8Zu7zEfmjJw2gzZDx+lyvIw7tFTOBdItJqLEcJlkCTw1vWvvV22zQ7Diw+VqWH2" +
	"p+qWiQfxdyRThQkNTdaTkA=="

func TestTarDecompressorsExtractGNUSparseFiles(t *testing.T) {
	bz2Archive, err := base64.StdEncoding.DecodeString(sparseTarBz2)
	if err != nil {
		t.Fatal(err)
	}
	rawTar, err := io.ReadAll(bzip2.NewReader(bytes.NewReader(bz2Archive)))
	if err != nil {
		t.Fatal(err)
	}
	archives := map[string][]byte{"test.tar.bz2": bz2Archive}
	for _, format := range tarFormats {
		var buf bytes.Buffer
		cw, err := format.compress(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cw.Write(rawTar); err != nil {
			t.Fatal(err)
		}
		if err := cw.Close(); err != nil {
			t.Fatal(err)
		}
		archives[format.archive] = buf.Bytes()
	}

	want := "head" + strings.Repeat("\x00", 65532) + "tail"
	for name, archive := range archives {
		t.Run(name, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, name)
			dest := filepath.Join(tempDir, "dest")
			if err := os.WriteFile(archivePath, archive, 0644); err != nil {
				t.Fatal(err)
			}

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			tool := filepath.Join(dest, "tool")
			content, err := os.ReadFile(tool)
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != want {
				t.Errorf("tool: got %d bytes that differ from the %d archived ones", len(content), len(want))
			}
			info, err := os.Stat(tool)
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm()&0100 == 0 {
				t.Errorf("tool: expected an executable, got mode %v", info.Mode())
			}
		})
	}
}

// bsdtar, the tar of macOS and Windows, stores a symlink once for each time it
// is named, as in "tar -czf a.tar.gz root root/bin". A symlink listed again
// with another target is refused.
func TestTarDecompressorsAcceptRepeatedSymlinks(t *testing.T) {
	skipWithoutSymlinks(t)
	symlinkEntry := func(name, target string) tarEntry {
		return tarEntry{header: tar.Header{Name: "root/bin/" + name, Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: target}}
	}
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
				{header: tar.Header{Name: "root/bin/other", Mode: 0755, Typeflag: tar.TypeReg}, body: "other"},
				{header: tar.Header{Name: "root/lib/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
				symlinkEntry("same", "tool"),
				symlinkEntry("once", "tool"),
				symlinkEntry("same", "tool"),
				symlinkEntry("dir", "../lib"),
				symlinkEntry("dir/through", "tool"),
				symlinkEntry("dir", "../lib"),
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			for name, want := range map[string]string{"same": "tool", "once": "tool", "dir/through": "tool"} {
				link := filepath.Join(dest, "bin", name)
				if target, err := os.Readlink(link); err != nil || target != want {
					t.Errorf("%s: expected a symlink to %q, got %q, %v", name, want, target, err)
				}
				if content, err := os.ReadFile(link); err != nil || string(content) != want {
					t.Errorf("%s: expected the content %q, got %q, %v", name, want, content, err)
				}
			}

			changedPath := filepath.Join(tempDir, "changed-"+format.archive)
			writeTar(t, changedPath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/bin/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
				symlinkEntry("changed", "other"),
				symlinkEntry("changed", "tool"),
			})
			if err := NewDecompressor(changedPath).Decompress(filepath.Join(tempDir, "changed")); !errors.Is(err, os.ErrExist) {
				t.Errorf("expected a symlink with two targets to be refused, got %v", err)
			}
		})
	}
}

func TestTarDecompressorsLetLaterSymlinksReplaceHardLinks(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/tool", Mode: 0644, Typeflag: tar.TypeReg}, body: "tool"},
				{header: tar.Header{Name: "root/other", Mode: 0644, Typeflag: tar.TypeReg}, body: "other"},
				{header: tar.Header{Name: "root/tool-alias", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/tool"}},
				{header: tar.Header{Name: "root/tool-alias", Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: "other"}},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			got, err := os.Readlink(filepath.Join(dest, "tool-alias"))
			if err != nil {
				t.Fatalf("tool-alias is not the later symlink: %v", err)
			}
			if got != "other" {
				t.Errorf("tool-alias: expected a symlink to %q, got one to %q", "other", got)
			}
		})
	}
}

// skipWithoutSymlinks skips a test where this process may not create
// symlinks, such as on Windows without Developer Mode.
func skipWithoutSymlinks(t *testing.T) {
	t.Helper()
	if err := os.Symlink("target", filepath.Join(t.TempDir(), "link")); err != nil {
		t.Skipf("symlink creation is not permitted here: %v", err)
	}
}

func TestTarDecompressorsRejectHardLinksThroughSymlinksOutsideDest(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			t.Run("link name", func(t *testing.T) {
				tempDir := t.TempDir()
				archivePath := filepath.Join(tempDir, format.archive)
				dest := filepath.Join(tempDir, "dest")

				// dest/up points at tempDir, outside dest.
				writeTar(t, archivePath, format.compress, []tarEntry{
					{header: tar.Header{Name: "root/payload", Mode: 0644, Typeflag: tar.TypeReg}, body: "payload"},
					{header: tar.Header{Name: "root/up", Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: ".."}},
					{header: tar.Header{Name: "root/up/planted", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/payload"}},
				})

				if err := NewDecompressor(archivePath).Decompress(dest); err == nil {
					t.Error("Expected a hard link named through a symlink out of the destination to fail")
				}
				if _, err := os.Lstat(filepath.Join(tempDir, "planted")); !os.IsNotExist(err) {
					t.Errorf("Expected no hard link outside the destination, got err %v", err)
				}
			})
			t.Run("link target", func(t *testing.T) {
				tempDir := t.TempDir()
				archivePath := filepath.Join(tempDir, format.archive)
				dest := filepath.Join(tempDir, "dest")
				if err := os.WriteFile(filepath.Join(tempDir, "secret"), []byte("secret"), 0600); err != nil {
					t.Fatal(err)
				}

				// dest/up points at tempDir, outside dest.
				writeTar(t, archivePath, format.compress, []tarEntry{
					{header: tar.Header{Name: "root/up", Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: ".."}},
					{header: tar.Header{Name: "root/stolen", Mode: 0600, Typeflag: tar.TypeLink, Linkname: "root/up/secret"}},
				})

				if err := NewDecompressor(archivePath).Decompress(dest); err == nil {
					t.Error("Expected a hard link to a file reached through a symlink out of the destination to fail")
				}
				if _, err := os.Lstat(filepath.Join(dest, "stolen")); !os.IsNotExist(err) {
					t.Errorf("Expected no link to a file outside the destination, got err %v", err)
				}
			})
		})
	}
}

func TestTarDecompressorsExtractHardLinksThroughSymlinksInsideDest(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, format.archive)
			dest := filepath.Join(tempDir, "dest")

			// alias is a symlink to the real directory, inside dest.
			writeTar(t, archivePath, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/real/", Mode: 0755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/real/tool", Mode: 0755, Typeflag: tar.TypeReg}, body: "tool"},
				{header: tar.Header{Name: "root/alias", Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: "real"}},
				{header: tar.Header{Name: "root/alias/named", Mode: 0755, Typeflag: tar.TypeLink, Linkname: "root/real/tool"}},
				{header: tar.Header{Name: "root/copy", Mode: 0755, Typeflag: tar.TypeLink, Linkname: "root/alias/tool"}},
			})

			if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
				t.Fatalf("Failed to decompress: %v", err)
			}
			for _, name := range []string{filepath.Join("real", "named"), "copy"} {
				content, err := os.ReadFile(filepath.Join(dest, name))
				if err != nil {
					t.Errorf("hard link %s was not extracted: %v", name, err)
					continue
				}
				if string(content) != "tool" {
					t.Errorf("hard link %s: expected %q, got %q", name, "tool", string(content))
				}
			}
		})
	}
}

// Regression test for issue #1352: on Windows, os.Root.MkdirAll panics in Go
// 1.26/1.27 when a trailing directory symlink collapses back to its parent
// directory (such as a/x -> ../a or a/x -> . with a hard link at a/x/z).
func TestTarDecompressorsExtractHardLinksThroughRelativeParentSymlink(t *testing.T) {
	skipWithoutSymlinks(t)
	layouts := []struct {
		name     string
		linkname string
	}{
		{name: "parent-dotdot", linkname: "../a"},
		{name: "self-dot", linkname: "."},
	}
	for _, layout := range layouts {
		t.Run(layout.name, func(t *testing.T) {
			for _, format := range tarFormats {
				t.Run(format.archive, func(t *testing.T) {
					tempDir := t.TempDir()
					archivePath := filepath.Join(tempDir, format.archive)
					dest := filepath.Join(tempDir, "dest")
					assertExtractHardLinkThroughRelativeParent(t, archivePath, dest, format.compress, layout.linkname)
				})
			}
		})
	}
}

func assertExtractHardLinkThroughRelativeParent(t *testing.T, archivePath, dest string, compress func(io.Writer) (io.WriteCloser, error), linkname string) {
	t.Helper()
	writeTar(t, archivePath, compress, []tarEntry{
		{header: tar.Header{Name: "demo-1.0/b", Mode: 0644, Typeflag: tar.TypeReg}, body: "b\n"},
		{header: tar.Header{Name: "demo-1.0/a/x", Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: linkname}},
		{header: tar.Header{Name: "demo-1.0/a/x/z", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "demo-1.0/b"}},
	})

	if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}
	srcInfo, err := os.Stat(filepath.Join(dest, "b"))
	if err != nil {
		t.Fatalf("source file b missing: %v", err)
	}
	linkPath := filepath.Join(dest, "a", "z")
	linkInfo, err := os.Stat(linkPath)
	if err != nil {
		t.Fatalf("hard link a/z missing: %v", err)
	}
	if !os.SameFile(srcInfo, linkInfo) {
		t.Errorf("a/z is not a hard link to b")
	}
	content, err := os.ReadFile(linkPath)
	if err != nil {
		t.Fatalf("Failed to read a/z: %v", err)
	}
	if string(content) != "b\n" {
		t.Errorf("a/z: expected %q, got %q", "b\n", string(content))
	}
}

// Regression test for issue #1352 when the destination lives below a Windows
// junction (for example VFOX_HOME moved with mklink /J). filepath.EvalSymlinks
// fails for paths with a junction in the middle, so resolveHardLinkPath must
// not rely on it.
func TestTarDecompressorsExtractHardLinksBelowJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows junction test")
	}
	skipWithoutSymlinks(t)
	layouts := []struct {
		name     string
		linkname string
	}{
		{name: "parent-dotdot", linkname: "../a"},
		{name: "self-dot", linkname: "."},
	}
	for _, layout := range layouts {
		t.Run(layout.name, func(t *testing.T) {
			for _, format := range tarFormats {
				t.Run(format.archive, func(t *testing.T) {
					tempDir := t.TempDir()
					realRoot := filepath.Join(tempDir, "real")
					if err := os.MkdirAll(realRoot, 0755); err != nil {
						t.Fatal(err)
					}
					juncRoot := filepath.Join(tempDir, "junc")
					if err := MkSymlink(realRoot, juncRoot); err != nil {
						t.Fatalf("MkSymlink junction failed: %v", err)
					}
					t.Cleanup(func() { _ = os.Remove(juncRoot) })

					archivePath := filepath.Join(tempDir, format.archive)
					dest := filepath.Join(juncRoot, "dest")
					assertExtractHardLinkThroughRelativeParent(t, archivePath, dest, format.compress, layout.linkname)
				})
			}
		})
	}
}

// Verify compatibility with main on archives where a parent symlink points to a
// directory inside dest that does not exist yet: deeper paths (l/deeper/z)
// succeed and create the directory, while a hard link directly under the
// dangling symlink (l/z) is refused with a clear error.
func TestTarDecompressorsExtractHardLinksThroughSymlinkToMissingDir(t *testing.T) {
	skipWithoutSymlinks(t)
	allowedLayouts := []struct {
		name        string
		symlinkName string
		linkname    string
		hardlink    string
	}{
		{
			name:        "top-level symlink deeper path",
			symlinkName: "root/l",
			linkname:    "sub",
			hardlink:    "root/l/deeper/z",
		},
		{
			name:        "relative symlink deeper path",
			symlinkName: "root/a/l",
			linkname:    "../sub",
			hardlink:    "root/a/l/deeper/z",
		},
	}
	for _, layout := range allowedLayouts {
		t.Run(layout.name, func(t *testing.T) {
			for _, format := range tarFormats {
				t.Run(format.archive, func(t *testing.T) {
					tempDir := t.TempDir()
					archivePath := filepath.Join(tempDir, format.archive)
					dest := filepath.Join(tempDir, "dest")

					writeTar(t, archivePath, format.compress, []tarEntry{
						{header: tar.Header{Name: "root/b", Mode: 0644, Typeflag: tar.TypeReg}, body: "b\n"},
						{header: tar.Header{Name: layout.symlinkName, Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: layout.linkname}},
						{header: tar.Header{Name: layout.hardlink, Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/b"}},
					})

					if err := NewDecompressor(archivePath).Decompress(dest); err != nil {
						t.Fatalf("Failed to decompress: %v", err)
					}
					srcInfo, err := os.Stat(filepath.Join(dest, "b"))
					if err != nil {
						t.Fatalf("source file b missing: %v", err)
					}
					linkPath := filepath.Join(dest, "sub", "deeper", "z")
					linkInfo, err := os.Stat(linkPath)
					if err != nil {
						t.Fatalf("hard link sub/deeper/z missing: %v", err)
					}
					if !os.SameFile(srcInfo, linkInfo) {
						t.Errorf("sub/deeper/z is not a hard link to b")
					}
				})
			}
		})
	}

	t.Run("directly under dangling symlink refused", func(t *testing.T) {
		for _, format := range tarFormats {
			t.Run(format.archive, func(t *testing.T) {
				tempDir := t.TempDir()
				archivePath := filepath.Join(tempDir, format.archive)
				dest := filepath.Join(tempDir, "dest")

				writeTar(t, archivePath, format.compress, []tarEntry{
					{header: tar.Header{Name: "root/b", Mode: 0644, Typeflag: tar.TypeReg}, body: "b\n"},
					{header: tar.Header{Name: "root/l", Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: "sub"}},
					{header: tar.Header{Name: "root/l/z", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/b"}},
				})

				err := NewDecompressor(archivePath).Decompress(dest)
				if err == nil {
					t.Fatal("expected error for hard link directly under dangling symlink")
				}
				if !strings.Contains(err.Error(), "does not exist") {
					t.Errorf("expected 'does not exist' error, got: %v", err)
				}
				if _, statErr := os.Lstat(filepath.Join(dest, "sub", "z")); !os.IsNotExist(statErr) {
					t.Errorf("expected no hard link at sub/z, got err: %v", statErr)
				}
			})
		}
	})

	// On POSIX systems, l -> nothing/../a and l -> f/../a (where f is a file)
	// fail to resolve even though lexical cleaning yields dest/a, which exists.
	// Windows collapses ".." lexically before filesystem resolution, so main
	// installs both archives there.
	brokenDotDotLayouts := []struct {
		name     string
		linkname string
	}{
		{name: "missing dir before dotdot", linkname: "nothing/../a"},
		{name: "regular file before dotdot", linkname: "f/../a"},
	}
	for _, layout := range brokenDotDotLayouts {
		t.Run(layout.name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("Windows collapses .. lexically before resolving symlink targets")
			}
			for _, format := range tarFormats {
				t.Run(format.archive, func(t *testing.T) {
					tempDir := t.TempDir()
					archivePath := filepath.Join(tempDir, format.archive)
					dest := filepath.Join(tempDir, "dest")

					writeTar(t, archivePath, format.compress, []tarEntry{
						{header: tar.Header{Name: "root/a/", Mode: 0755, Typeflag: tar.TypeDir}},
						{header: tar.Header{Name: "root/b", Mode: 0644, Typeflag: tar.TypeReg}, body: "b\n"},
						{header: tar.Header{Name: "root/f", Mode: 0644, Typeflag: tar.TypeReg}, body: "f\n"},
						{header: tar.Header{Name: "root/l", Mode: 0777, Typeflag: tar.TypeSymlink, Linkname: layout.linkname}},
						{header: tar.Header{Name: "root/l/z", Mode: 0644, Typeflag: tar.TypeLink, Linkname: "root/b"}},
					})

					err := NewDecompressor(archivePath).Decompress(dest)
					if err == nil {
						t.Fatalf("expected error for hard link under broken symlink %s", layout.linkname)
					}
					if !strings.Contains(err.Error(), "does not exist") {
						t.Errorf("expected 'does not exist' error, got: %v", err)
					}
					if _, statErr := os.Lstat(filepath.Join(dest, "a", "z")); !os.IsNotExist(statErr) {
						t.Errorf("expected no hard link at a/z, got err: %v", statErr)
					}
				})
			}
		})
	}
}

func TestResolveHardLinkPath(t *testing.T) {
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dest, "a"), 0755); err != nil {
		t.Fatal(err)
	}

	type hardLinkCase struct {
		name    string
		dest    string
		path    string
		want    string
		wantErr string
	}
	cases := []hardLinkCase{
		{
			name: "plain file inside dest",
			dest: dest,
			path: filepath.Join(dest, "a", "z"),
			want: filepath.Join("a", "z"),
		},
		{
			name: "missing parent inside dest",
			dest: dest,
			path: filepath.Join(dest, "a", "sub", "z"),
			want: filepath.Join("a", "sub", "z"),
		},
		{
			name:    "path outside dest",
			dest:    dest,
			path:    filepath.Join(filepath.Dir(dest), "outside"),
			wantErr: "outside destination",
		},
	}

	if runtime.GOOS == "windows" {
		juncBase := t.TempDir()
		realRoot := filepath.Join(juncBase, "real")
		if err := os.MkdirAll(filepath.Join(realRoot, "dest", "a"), 0755); err != nil {
			t.Fatal(err)
		}
		juncRoot := filepath.Join(juncBase, "junc")
		if err := MkSymlink(realRoot, juncRoot); err != nil {
			t.Fatalf("MkSymlink junction failed: %v", err)
		}
		t.Cleanup(func() { _ = os.Remove(juncRoot) })
		juncDest := filepath.Join(juncRoot, "dest")
		cases = append(cases,
			hardLinkCase{
				name: "below junction plain file",
				dest: juncDest,
				path: filepath.Join(juncDest, "a", "z"),
				want: filepath.Join("a", "z"),
			},
			hardLinkCase{
				name:    "below junction outside dest",
				dest:    juncDest,
				path:    filepath.Join(juncRoot, "outside"),
				wantErr: "outside destination",
			},
		)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveHardLinkPath(tc.dest, tc.path)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got %q", tc.wantErr, got)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("expected error containing %q, got: %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("symlinks", func(t *testing.T) {
		skipWithoutSymlinks(t)
		symDest := t.TempDir()
		if err := os.MkdirAll(filepath.Join(symDest, "a"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../a", filepath.Join(symDest, "a", "x")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("sub", filepath.Join(symDest, "l")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(symDest, "f"), []byte("f"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("nothing/../a", filepath.Join(symDest, "missing-dotdot")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("f/../a", filepath.Join(symDest, "file-dotdot")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../outside", filepath.Join(symDest, "esc")); err != nil {
			t.Fatal(err)
		}
		symCases := []struct {
			name      string
			path      string
			want      string
			wantErr   string
			skipOnWin bool
		}{
			{
				name: "relative parent symlink",
				path: filepath.Join(symDest, "a", "x", "z"),
				want: filepath.Join("a", "z"),
			},
			{
				name: "dangling symlink deeper path",
				path: filepath.Join(symDest, "l", "deeper", "z"),
				want: filepath.Join("sub", "deeper", "z"),
			},
			{
				name:    "dangling symlink direct child",
				path:    filepath.Join(symDest, "l", "z"),
				wantErr: "does not exist",
			},
			{
				name:      "missing dir before dotdot",
				path:      filepath.Join(symDest, "missing-dotdot", "z"),
				wantErr:   "does not exist",
				skipOnWin: true,
			},
			{
				name:      "regular file before dotdot",
				path:      filepath.Join(symDest, "file-dotdot", "z"),
				wantErr:   "does not exist",
				skipOnWin: true,
			},
			{
				name:    "escaping symlink to missing dir",
				path:    filepath.Join(symDest, "esc", "deeper", "z"),
				wantErr: "outside destination",
			},
		}
		for _, tc := range symCases {
			t.Run(tc.name, func(t *testing.T) {
				if tc.skipOnWin && runtime.GOOS == "windows" {
					t.Skip("Windows collapses .. lexically before resolving symlink targets")
				}
				got, err := resolveHardLinkPath(symDest, tc.path)
				if tc.wantErr != "" {
					if err == nil {
						t.Fatalf("expected error containing %q, got %q", tc.wantErr, got)
					}
					if !strings.Contains(err.Error(), tc.wantErr) {
						t.Errorf("expected error containing %q, got: %v", tc.wantErr, err)
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got != tc.want {
					t.Errorf("got %q, want %q", got, tc.want)
				}
			})
		}
	})
}

// writeEscapeZip builds a zip whose second entry is a symbolic link pointing
// outside the destination and whose third entry is written through it.
func writeEscapeZip(t *testing.T, path string, linkTarget string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zw := zip.NewWriter(f)
	entries := []struct {
		name string
		body string
		link bool
	}{
		{"root/file.txt", "from the archive\n", false},
		{"root/up", linkTarget, true},
		{"root/up/planted.txt", "written outside the SDK\n", false},
	}
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
		if e.link {
			hdr.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestZipDecompressorRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "escape.zip")
	// dest sits four levels below base, so "../../../.." from dest/up lands in
	// base, which this test controls.
	writeEscapeZip(t, archive, "../../../..")
	dest := filepath.Join(base, "a", "b", "c", "d")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "planted.txt")
	if err := os.WriteFile(outside, []byte("original content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := NewDecompressor(archive).Decompress(dest)
	if err == nil {
		t.Fatal("expected Decompress to refuse a symbolic link that leaves the destination, got nil")
	}
	if !strings.Contains(err.Error(), "outside destination") {
		t.Errorf("expected an outside destination error, got: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dest, "up")); statErr == nil {
		t.Errorf("escaping symbolic link was created at %s", filepath.Join(dest, "up"))
	}
	got, readErr := os.ReadFile(outside)
	if readErr != nil {
		t.Fatalf("file outside the destination disappeared: %v", readErr)
	}
	if string(got) != "original content\n" {
		t.Errorf("file outside the destination was overwritten with %q", string(got))
	}
}

func TestZipDecompressorKeepsSymlinkInsideDest(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "inside.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range []struct {
		name string
		body string
		link bool
	}{
		{"root/lib/libfoo.so.1", "elf payload\n", false},
		{"root/lib/libfoo.so", "libfoo.so.1", true},
	} {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
		if e.link {
			hdr.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(base, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := NewDecompressor(archive).Decompress(dest); err != nil {
		t.Fatalf("Decompress refused a symbolic link that stays inside the destination: %v", err)
	}
	link := filepath.Join(dest, "lib", "libfoo.so")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("expected a symbolic link at %s: %v", link, err)
	}
	if target != "libfoo.so.1" {
		t.Errorf("link target = %q, want %q", target, "libfoo.so.1")
	}
	got, err := os.ReadFile(link)
	if err != nil {
		t.Fatalf("reading through the link: %v", err)
	}
	if string(got) != "elf payload\n" {
		t.Errorf("content through the link = %q", string(got))
	}
}

func TestGzipTarDecompressorRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "escape.tar.gz")
	writeTarWithSymlink(t, archive, "../../../..")
	dest := filepath.Join(base, "a", "b", "c", "d")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}

	err := NewDecompressor(archive).Decompress(dest)
	if err == nil {
		t.Fatal("expected Decompress to refuse a tar symbolic link that leaves the destination, got nil")
	}
	if !strings.Contains(err.Error(), "outside destination") {
		t.Errorf("expected an outside destination error, got: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dest, "up")); statErr == nil {
		t.Errorf("escaping symbolic link was created at %s", filepath.Join(dest, "up"))
	}
}

func TestGzipTarDecompressorKeepsSymlinkInsideDest(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "inside.tar.gz")
	writeTarWithSymlink(t, archive, "file.txt")
	dest := filepath.Join(base, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := NewDecompressor(archive).Decompress(dest); err != nil {
		t.Fatalf("Decompress refused a tar symbolic link that stays inside the destination: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "up"))
	if err != nil {
		t.Fatalf("reading through the link: %v", err)
	}
	if string(got) != "from the archive\n" {
		t.Errorf("content through the link = %q", string(got))
	}
}

// writeTarWithSymlink builds a gzipped tar with a regular file and a symbolic
// link whose target is linkTarget.
func writeTarWithSymlink(t *testing.T, path string, linkTarget string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	body := []byte("from the archive\n")
	if err := tw.WriteHeader(&tar.Header{Name: "root/file.txt", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: "root/up", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: linkTarget}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestZipDecompressorRefusesWriteThroughExistingSymlink(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "through.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range []struct {
		name string
		body string
	}{
		{"root/file.txt", "from the archive\n"},
		{"root/up/planted.txt", "written outside the SDK\n"},
	} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// dest already holds the link, as a previous extraction or a plugin could
	// have left it.
	dest := filepath.Join(base, "a", "b", "c", "d")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../../..", filepath.Join(dest, "up")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "planted.txt")
	if err := os.WriteFile(outside, []byte("original content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err = NewDecompressor(archive).Decompress(dest)
	if err == nil {
		t.Fatal("expected Decompress to refuse writing through a symbolic link that leaves the destination, got nil")
	}
	if !strings.Contains(err.Error(), "outside destination") {
		t.Errorf("expected an outside destination error, got: %v", err)
	}
	got, readErr := os.ReadFile(outside)
	if readErr != nil {
		t.Fatalf("file outside the destination disappeared: %v", readErr)
	}
	if string(got) != "original content\n" {
		t.Errorf("file outside the destination was overwritten with %q", string(got))
	}
}

// A chain of links can escape even when each target looks inside the
// destination on its own: a link to "." places the next link at the destination
// root, where a target of ".." points above it.
func TestZipDecompressorRejectsChainedSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "chain.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range []struct {
		name string
		body string
		link bool
	}{
		{"root/a", ".", true},
		{"root/a/out", "..", true},
		{"root/a/out/planted.txt", "written outside the SDK\n", false},
	} {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
		if e.link {
			hdr.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(base, "x", "y", "z", "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "x", "y", "z", "planted.txt")
	if err := os.WriteFile(outside, []byte("original content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err = NewDecompressor(archive).Decompress(dest)
	if err == nil {
		t.Fatal("expected Decompress to refuse a chained symbolic link escape, got nil")
	}
	if !strings.Contains(err.Error(), "outside destination") {
		t.Errorf("expected an outside destination error, got: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dest, "out")); statErr == nil {
		t.Errorf("escaping symbolic link was created at %s", filepath.Join(dest, "out"))
	}
	got, readErr := os.ReadFile(outside)
	if readErr != nil {
		t.Fatalf("file outside the destination disappeared: %v", readErr)
	}
	if string(got) != "original content\n" {
		t.Errorf("file outside the destination was overwritten with %q", string(got))
	}
}

// A target is a path, not a string: "a/.." stays inside the destination while a
// is missing and leaves it as soon as a is a link to ".", so a link can be
// given a new meaning by an entry that comes after it.
func TestZipDecompressorRejectsLinkRepointedByLaterEntry(t *testing.T) {
	for _, order := range [][]string{{"a", "up"}, {"up", "a"}} {
		t.Run(strings.Join(order, "_then_"), func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, "repoint.zip")
			f, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			zw := zip.NewWriter(f)
			targets := map[string]string{"a": ".", "up": "a/.."}
			for _, name := range order {
				hdr := &zip.FileHeader{Name: "root/" + name, Method: zip.Store}
				hdr.SetMode(os.ModeSymlink | 0o777)
				w, err := zw.CreateHeader(hdr)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := w.Write([]byte(targets[name])); err != nil {
					t.Fatal(err)
				}
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}

			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected Decompress to refuse a link that a later entry repoints outside the destination, got nil")
			}
			assertNoLinkLeaves(t, dest)
		})
	}
}

func TestGzipTarDecompressorRejectsLinkRepointedByLaterEntry(t *testing.T) {
	for _, order := range [][]string{{"a", "up"}, {"up", "a"}} {
		t.Run(strings.Join(order, "_then_"), func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, "repoint.tar.gz")
			f, err := os.Create(archive)
			if err != nil {
				t.Fatal(err)
			}
			gz := gzip.NewWriter(f)
			tw := tar.NewWriter(gz)
			targets := map[string]string{"a": ".", "up": "a/.."}
			for _, name := range order {
				if err := tw.WriteHeader(&tar.Header{Name: "root/" + name, Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: targets[name]}); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}

			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected Decompress to refuse a tar link that a later entry repoints outside the destination, got nil")
			}
			assertNoLinkLeaves(t, dest)
		})
	}
}

// assertNoLinkLeaves fails when a link under dest resolves outside it.
func assertNoLinkLeaves(t *testing.T, dest string) {
	t.Helper()
	destReal, err := filepath.EvalSymlinks(dest)
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(dest, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil
		}
		if rel, err := filepath.Rel(destReal, resolved); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			t.Errorf("link %s resolves to %s, outside %s", path, resolved, destReal)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A link whose own target does not exist yet still points out of the
// destination: the kernel resolves it to where the last link leads, so a check
// that gives up when the final name is missing leaves the link in place and a
// later entry written through it lands outside.
func TestZipDecompressorRejectsLinkToMissingPathOutsideDest(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "missing.zip")
	dest := filepath.Join(base, "x", "y", "z", "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}

	// "c" is a link to ".", so this target reads as an inside path once its
	// names cancel and steps above dest once the filesystem resolves it.
	sep := string(os.PathSeparator)
	escape := dest + sep + "c" + sep + ".." + sep + "b"

	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range []struct {
		name   string
		target string
	}{
		{"root/c", "."},
		{"root/a/c", escape},
	} {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.target)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	err = NewDecompressor(archive).Decompress(dest)
	if err == nil {
		t.Fatal("expected Decompress to refuse a link whose target does not exist and leads outside the destination, got nil")
	}
	if !strings.Contains(err.Error(), "outside destination") {
		t.Errorf("expected an outside destination error, got: %v", err)
	}
	if _, statErr := os.Lstat(filepath.Join(dest, "a", "c")); statErr == nil {
		t.Errorf("escaping symbolic link was created at %s", filepath.Join(dest, "a", "c"))
	}
}

// The destination can be reached through a link, and then the filesystem
// resolves it to the directory the link points at. A link inside it is still
// inside: a check that compares the resolved destination with a link path built
// from the path the archive was given refuses every link. Windows takes this
// path whenever a short name such as RUNNER~1 resolves to the long one.
func TestZipDecompressorAcceptsInsideLinkWhenDestIsReachedThroughLink(t *testing.T) {
	skipWithoutSymlinks(t)

	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(alias, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}

	archive := filepath.Join(base, "inside.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range []struct {
		name   string
		body   string
		isLink bool
	}{
		{"root/lib/libfoo.so.1", "the library\n", false},
		{"root/lib/libfoo.so", "libfoo.so.1", true},
	} {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
		if e.isLink {
			hdr.SetMode(os.ModeSymlink | 0o777)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	if err := NewDecompressor(archive).Decompress(dest); err != nil {
		t.Fatalf("Decompress refused a link that stays inside a destination reached through a link: %v", err)
	}
	target, err := os.Readlink(filepath.Join(dest, "lib", "libfoo.so"))
	if err != nil {
		t.Fatalf("link was not created: %v", err)
	}
	if target != "libfoo.so.1" {
		t.Errorf("link target = %q, want libfoo.so.1", target)
	}
}

// A tar hard link can name a symlink, and then it is the same link under a
// second name whose target is read from the directory the second name is in. A
// link that stays inside where it was written leaves the destination under the
// new name, and the hard links are made after the links were checked.
func TestTarDecompressorsRejectHardLinkToSymlinkOutsideDest(t *testing.T) {
	skipWithoutSymlinks(t)

	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, format.archive)
			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}

			writeTar(t, archive, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/a/b/", Mode: 0o755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/a/b/s", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "../../x"}},
				{header: tar.Header{Name: "root/h", Mode: 0o777, Typeflag: tar.TypeLink, Linkname: "root/a/b/s"}},
			})

			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected Decompress to refuse a hard link that gives a symlink a name outside the destination, got nil")
			} else if !strings.Contains(err.Error(), "outside destination") {
				t.Errorf("expected an outside destination error, got: %v", err)
			}
			assertNoLinkLeaves(t, dest)
		})
	}
}

// The same shape the other way round: the link is checked while the name it
// points through does not exist yet, and the hard link makes it exist.
func TestTarDecompressorsRejectSymlinkRepointedByHardLink(t *testing.T) {
	skipWithoutSymlinks(t)

	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, format.archive)
			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}

			writeTar(t, archive, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/up", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "h/.."}},
				{header: tar.Header{Name: "root/a/b/", Mode: 0o755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/a/b/s", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "../../x"}},
				{header: tar.Header{Name: "root/h", Mode: 0o777, Typeflag: tar.TypeLink, Linkname: "root/a/b/s"}},
			})

			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected Decompress to refuse a link a hard link repoints outside the destination, got nil")
			} else if !strings.Contains(err.Error(), "outside destination") {
				t.Errorf("expected an outside destination error, got: %v", err)
			}
			assertNoLinkLeaves(t, dest)
		})
	}
}

// A hard link to a symlink that stays inside the destination still works, and
// the second name is the same link.
func TestTarDecompressorsKeepHardLinkToSymlinkInsideDest(t *testing.T) {
	skipWithoutSymlinks(t)

	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, format.archive)
			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}

			writeTar(t, archive, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/lib/", Mode: 0o755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/lib/libfoo.so.1", Mode: 0o644, Typeflag: tar.TypeReg}, body: "the library\n"},
				{header: tar.Header{Name: "root/lib/libfoo.so", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "libfoo.so.1"}},
				{header: tar.Header{Name: "root/lib/libfoo-alias.so", Mode: 0o777, Typeflag: tar.TypeLink, Linkname: "root/lib/libfoo.so"}},
			})

			if err := NewDecompressor(archive).Decompress(dest); err != nil {
				t.Fatalf("Decompress refused a hard link to a link that stays inside the destination: %v", err)
			}
			target, err := os.Readlink(filepath.Join(dest, "lib", "libfoo-alias.so"))
			if err != nil {
				t.Fatalf("hard link to the link was not created: %v", err)
			}
			if target != "libfoo.so.1" {
				t.Errorf("hard link target = %q, want libfoo.so.1", target)
			}
		})
	}
}

// assertNoLinkUnder fails when the tree holds a symbolic link, or a directory
// reached through one, after a refused archive.
func assertNoLinkUnder(t *testing.T, dest string) {
	t.Helper()
	err := filepath.Walk(dest, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			t.Errorf("symbolic link left behind at %s -> %s", path, target)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking the destination: %v", err)
	}
}

// The links an archive made before the entry that was refused go with it: they
// can lead out of dest on their own, and a caller that keeps the tree would keep
// them.
func TestTarDecompressorsLeaveNoLinksBehindWhenAnEntryIsRefused(t *testing.T) {
	skipWithoutSymlinks(t)

	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, format.archive)
			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}

			writeTar(t, archive, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/x", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "y/.."}},
				{header: tar.Header{Name: "root/y", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "."}},
				{header: tar.Header{Name: "root/z", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "/etc"}},
			})

			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected Decompress to refuse a link to an absolute path, got nil")
			}
			assertNoLinkUnder(t, dest)
		})
	}
}

// Removing the links in the order they were made stops at the first one that is
// gone: once the link a second one lives under is removed, the second one cannot
// be named. They go newest first.
func TestTarDecompressorsRemoveLinksUnderALinkTheyMade(t *testing.T) {
	skipWithoutSymlinks(t)

	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, format.archive)
			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}

			writeTar(t, archive, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/d", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "."}},
				{header: tar.Header{Name: "root/d/x", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "m/.."}},
				{header: tar.Header{Name: "root/d/m", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "."}},
			})

			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected Decompress to refuse a link that leaves the destination once a second link exists, got nil")
			}
			assertNoLinkUnder(t, dest)
		})
	}
}

// A hard link can be the copy that fails: the names the earlier ones gave to a
// link are only known once linkAll returns, so a hard link that fails part way
// leaves those copies in the tree unless each name is listed as it is made.
func TestTarDecompressorsLeaveNoLinksBehindWhenAHardLinkFails(t *testing.T) {
	skipWithoutSymlinks(t)

	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			base := t.TempDir()
			archive := filepath.Join(base, format.archive)
			dest := filepath.Join(base, "x", "y", "z", "dest")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}

			writeTar(t, archive, format.compress, []tarEntry{
				{header: tar.Header{Name: "root/d1/", Mode: 0o755, Typeflag: tar.TypeDir}},
				{header: tar.Header{Name: "root/d1/s", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "../x"}},
				{header: tar.Header{Name: "root/h", Mode: 0o777, Typeflag: tar.TypeLink, Linkname: "root/d1/s"}},
				{header: tar.Header{Name: "root/z", Mode: 0o777, Typeflag: tar.TypeLink, Linkname: "root/y"}},
			})

			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected Decompress to fail on a hard link to a file the archive does not hold, got nil")
			}
			assertNoLinkUnder(t, dest)
		})
	}
}

// The tree is what is checked, so these are built on disk rather than unpacked:
// the pass refuses a link that reaches outside however it came to be there, and
// accepts the links a real archive leaves inside.
func TestVerifyLinksWithinDest(t *testing.T) {
	skipWithoutSymlinks(t)

	cases := []struct {
		name    string
		build   func(t *testing.T, dest string)
		refused bool
	}{
		{
			name: "link to a file inside",
			build: func(t *testing.T, dest string) {
				t.Helper()
				mustMkdirDest(t, filepath.Join(dest, "lib"))
				mustWrite(t, filepath.Join(dest, "lib", "libfoo.so.1"), "x\n", 0o644)
				mustSymlink(t, "libfoo.so.1", filepath.Join(dest, "lib", "libfoo.so"))
			},
		},
		{
			name: "link to a missing name inside",
			build: func(t *testing.T, dest string) {
				t.Helper()
				mustMkdirDest(t, filepath.Join(dest, "lib"))
				mustSymlink(t, "libfoo.so.2", filepath.Join(dest, "lib", "libfoo.so"))
			},
		},
		{
			name: "link to an absolute path outside",
			build: func(t *testing.T, dest string) {
				t.Helper()
				mustSymlink(t, string(os.PathSeparator)+"etc", filepath.Join(dest, "z"))
			},
			refused: true,
		},
		{
			name: "link above the destination",
			build: func(t *testing.T, dest string) {
				t.Helper()
				mustSymlink(t, ".."+string(os.PathSeparator)+"x", filepath.Join(dest, "up"))
			},
			refused: true,
		},
		{
			name: "link that leaves once a second link exists",
			build: func(t *testing.T, dest string) {
				t.Helper()
				mustSymlink(t, ".", filepath.Join(dest, "d"))
				mustSymlink(t, "m"+string(os.PathSeparator)+"..", filepath.Join(dest, "d", "x"))
				mustSymlink(t, ".", filepath.Join(dest, "d", "m"))
			},
			refused: true,
		},
		{
			name: "hard link that copies a link outside",
			build: func(t *testing.T, dest string) {
				t.Helper()
				mustMkdirDest(t, filepath.Join(dest, "a", "b"))
				mustSymlink(t, ".."+string(os.PathSeparator)+".."+string(os.PathSeparator)+"x", filepath.Join(dest, "a", "b", "s"))
				if err := os.Link(filepath.Join(dest, "a", "b", "s"), filepath.Join(dest, "h")); err != nil {
					// macOS link(2) follows the symbolic link, and its target is
					// outside the destination and absent, so the call fails with
					// ENOENT. There is no way to give a symbolic link a second
					// name on that platform, so an archive cannot produce this
					// shape there either; Linux link(2) does not follow, which is
					// the case covered here.
					t.Skipf("this platform cannot give a symbolic link a second name: %v", err)
				}
			},
			refused: true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "x", "y", "z", "dest")
			mustMkdirDest(t, dest)
			testCase.build(t, dest)

			err := verifyLinksWithinDest(dest, nil)
			if testCase.refused && err == nil {
				t.Fatal("expected the tree to be refused, got nil")
			}
			if !testCase.refused && err != nil {
				t.Fatalf("expected the tree to be accepted, got: %v", err)
			}
		})
	}
}

func TestZipDecompressorRefusesALinkRepointedThroughItsDirectory(t *testing.T) {
	skipWithoutSymlinks(t)
	base := t.TempDir()
	archive := filepath.Join(base, "redirect.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	// d is a link to the destination itself, so d/x is written at dest/x; the
	// last entry gives d a different meaning, and then the name d/x reaches
	// nothing while the link written at dest/x still leads out.
	for _, e := range []struct{ name, target string }{
		{"root/d", "."},
		{"root/d/x", "m/.."},
		{"root/d/m", "."},
		{"root/d", "sub"},
	} {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.target)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(base, "dest")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := NewDecompressor(archive).Decompress(dest); err == nil {
		t.Fatal("expected the archive to be refused, got nil")
	}
	var left []string
	_ = filepath.WalkDir(dest, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			rel, _ := filepath.Rel(dest, path)
			left = append(left, rel+" -> "+target)
		}
		return nil
	})
	if len(left) != 0 {
		t.Fatalf("a refused archive left links behind: %v", left)
	}
}

// A destination that is itself a link is the tree it points at: the walk has to
// run on the resolved path, or nothing in the tree is checked at all.
func TestDecompressorsRefuseALinkThatLeavesADestinationGivenAsALink(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range []string{"tar.gz", "zip"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			real := filepath.Join(base, "real")
			mustMkdirDest(t, real)
			linked := filepath.Join(base, "linked")
			mustSymlink(t, real, linked)

			archive := filepath.Join(base, "escape."+format)
			// x comes first, while y does not exist yet, so the link is written;
			// y then makes it reach the directory above the destination.
			entries := []struct{ name, target string }{
				{"root/x", "y/.."},
				{"root/y", "."},
			}
			if format == "zip" {
				writeZipLinks(t, archive, entries)
			} else {
				writeTarLinks(t, archive, entries)
			}

			err := NewDecompressor(archive).Decompress(linked)
			if err == nil {
				t.Fatal("expected the archive to be refused, got nil")
			}
			var left []string
			_ = filepath.WalkDir(real, func(path string, entry os.DirEntry, walkErr error) error {
				if walkErr != nil || entry.Type()&os.ModeSymlink == 0 {
					return nil
				}
				target, _ := os.Readlink(path)
				rel, _ := filepath.Rel(real, path)
				left = append(left, rel+" -> "+target)
				return nil
			})
			if len(left) != 0 {
				t.Fatalf("a refused archive left links behind: %v", left)
			}
		})
	}
}

// A link the destination already holds is not the archive's to answer for: an
// archive of plain files next to it must unpack.
func TestDecompressorsAcceptAnArchiveNextToALinkTheDestinationAlreadyHolds(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range []string{"tar.gz", "zip"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "dest")
			mustMkdirDest(t, dest)
			mustSymlink(t, string(os.PathSeparator)+"etc", filepath.Join(dest, "conf"))

			archive := filepath.Join(base, "plain."+format)
			if format == "zip" {
				writeZipPlainFile(t, archive, "root/a.txt", "plain\n")
			} else {
				writeTarPlainFile(t, archive, "root/a.txt", "plain\n")
			}

			if err := NewDecompressor(archive).Decompress(dest); err != nil {
				t.Fatalf("Decompress refused an archive of one plain file next to a link the destination already held: %v", err)
			}
			if target, err := os.Readlink(filepath.Join(dest, "conf")); err != nil || target != string(os.PathSeparator)+"etc" {
				t.Errorf("the link the destination already held is gone: target %q, err %v", target, err)
			}
			if got, err := os.ReadFile(filepath.Join(dest, "a.txt")); err != nil || string(got) != "plain\n" {
				t.Errorf("the archive's own file did not land: %q, %v", got, err)
			}
		})
	}
}

func writeZipLinks(t *testing.T, path string, entries []struct{ name, target string }) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
		hdr.SetMode(os.ModeSymlink | 0o777)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.target)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeTarLinks(t *testing.T, path string, entries []struct{ name, target string }) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: e.target}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeZipPlainFile(t *testing.T, path, name, body string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeTarPlainFile(t *testing.T, path, name, body string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// A link the destination already held is the archive's to answer for once the
// archive has replaced it: the exemption goes by the target, not by the path.
func TestDecompressorsRefuseALinkTheArchiveReplaced(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "dest")
			mustMkdirDest(t, filepath.Join(dest, "v1"))
			mustSymlink(t, "v1", filepath.Join(dest, "current"))

			archive := filepath.Join(base, "replace."+format)
			if format == "zip" {
				writeZipLinks(t, archive, []struct{ name, target string }{
					{"root/current", "y/.."},
					{"root/y", "."},
				})
			} else {
				// A tar gives the old name to a hard link to a link instead.
				writeTarHardLinkToLink(t, archive, "root/current")
			}

			if err := NewDecompressor(archive).Decompress(dest); err == nil {
				t.Fatal("expected the archive to be refused, got nil")
			}
			if target, err := os.Readlink(filepath.Join(dest, "current")); err != nil || target != "v1" {
				t.Errorf("the link the destination held was not put back: target %q, err %v", target, err)
			}
			var left []string
			_ = filepath.WalkDir(dest, func(path string, entry os.DirEntry, walkErr error) error {
				if walkErr != nil || entry.Type()&os.ModeSymlink == 0 {
					return nil
				}
				rel, _ := filepath.Rel(dest, path)
				if rel == "current" {
					return nil
				}
				target, _ := os.Readlink(path)
				left = append(left, rel+" -> "+target)
				return nil
			})
			if len(left) != 0 {
				t.Fatalf("a refused archive left links behind: %v", left)
			}
		})
	}
}

// A link the destination held that led out of it is the destination's own state
// and is left alone, but an entry of the archive can make a link that stayed
// inside lead out, and then the archive is refused.
func TestDecompressorsRefuseALinkAnEarlierArchiveMadeLeadOut(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "dest")
			mustMkdirDest(t, dest)

			first := filepath.Join(base, "first."+format)
			second := filepath.Join(base, "second."+format)
			links := []struct{ name, target string }{{"root/current", "y/.."}}
			fill := []struct{ name, target string }{{"root/y", "."}}
			if format == "zip" {
				writeZipLinks(t, first, links)
				writeZipLinks(t, second, fill)
			} else {
				writeTarLinks(t, first, links)
				writeTarLinks(t, second, fill)
			}
			if err := NewDecompressor(first).Decompress(dest); err != nil {
				t.Fatalf("the first archive should unpack: %v", err)
			}
			if err := NewDecompressor(second).Decompress(dest); err == nil {
				t.Fatal("expected the second archive to be refused, got nil")
			}
		})
	}
}

// A refused archive leaves the destination the way it found it, including the
// links that were already there and led out.
func TestRefusedArchiveLeavesALinkTheDestinationAlreadyHeld(t *testing.T) {
	skipWithoutSymlinks(t)
	base := t.TempDir()
	dest := filepath.Join(base, "dest")
	mustMkdirDest(t, dest)
	mustSymlink(t, string(os.PathSeparator)+"etc", filepath.Join(dest, "conf"))

	archive := filepath.Join(base, "escape.zip")
	writeZipLinks(t, archive, []struct{ name, target string }{{"root/x", ".." + string(os.PathSeparator) + ".." + string(os.PathSeparator) + "x"}})
	if err := NewDecompressor(archive).Decompress(dest); err == nil {
		t.Fatal("expected the archive to be refused, got nil")
	}
	if target, err := os.Readlink(filepath.Join(dest, "conf")); err != nil || target != string(os.PathSeparator)+"etc" {
		t.Errorf("the link the destination already held was removed by the refusal: target %q, err %v", target, err)
	}
}

func writeTarHardLinkToLink(t *testing.T, path, linkName string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "root/a/b/s", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "../../x"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.WriteHeader(&tar.Header{Name: linkName, Mode: 0o777, Typeflag: tar.TypeLink, Linkname: "root/a/b/s"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func mustMkdirDest(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// A link the destination already holds can be given a target by an entry of the
// archive. It did not resolve before the archive started, so where it leads
// afterwards is the archive's doing and the archive is refused for it.
func TestDecompressorsRefuseALinkThatOnlyLeadsOutOnceAnEntryFillsIt(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "dest")
			mustMkdirDest(t, dest)
			// c does not resolve, because there is no a. The archive supplies one.
			// Windows rewrites / as \ in a link's target, so the same value is
			// built and compared there.
			fillTarget := filepath.FromSlash("a/../c")
			mustSymlink(t, fillTarget, filepath.Join(dest, "c"))

			archive := filepath.Join(base, "fill."+format)
			entries := []struct{ name, target string }{{"root/a", "."}}
			if format == "zip" {
				writeZipLinks(t, archive, entries)
			} else {
				writeTarLinks(t, archive, entries)
			}

			err := NewDecompressor(archive).Decompress(dest)
			if err == nil {
				t.Fatal("expected the archive to be refused, got nil")
			}
			if !strings.Contains(err.Error(), "outside destination") {
				t.Errorf("the refusal does not say the link leaves the destination: %v", err)
			}
			if target, err := os.Readlink(filepath.Join(dest, "c")); err != nil || target != fillTarget {
				t.Errorf("the link the destination already held changed: target %q, err %v", target, err)
			}
		})
	}
}

// A link the destination already holds that never resolves is the
// destination's own as long as nothing gives it a target: an archive that
// leaves it alone is accepted, even though the link could never resolve.
func TestDecompressorsAcceptADanglingLinkTheArchiveLeavesAlone(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "dest")
			mustMkdirDest(t, dest)
			// c points at itself: no entry of the archive will make it resolve.
			mustSymlink(t, "c", filepath.Join(dest, "c"))

			archive := filepath.Join(base, "plain."+format)
			entries := []struct{ name, target string }{{"root/a", "."}}
			if format == "zip" {
				writeZipLinks(t, archive, entries)
			} else {
				writeTarLinks(t, archive, entries)
			}

			if err := NewDecompressor(archive).Decompress(dest); err != nil {
				t.Fatalf("an archive that leaves a dangling link alone was refused: %v", err)
			}
			if target, err := os.Readlink(filepath.Join(dest, "c")); err != nil || target != "c" {
				t.Errorf("the link the destination already held changed: target %q, err %v", target, err)
			}
		})
	}
}

// The snapshot of what the destination already holds walks the tree the
// destination resolves to. Walking the name given finds nothing when that name
// is itself a link, and a link the destination held then looks like the
// archive's own.
func TestDestLinksWalkADestinationGivenAsALink(t *testing.T) {
	skipWithoutSymlinks(t)
	base := t.TempDir()
	real := filepath.Join(base, "real")
	mustMkdirDest(t, real)
	mustSymlink(t, string(os.PathSeparator)+"etc", filepath.Join(real, "conf"))
	linked := filepath.Join(base, "linked")
	mustSymlink(t, real, linked)

	archive := filepath.Join(base, "plain.zip")
	writeZipPlainFile(t, archive, "root/a.txt", "plain\n")
	if err := NewDecompressor(archive).Decompress(linked); err != nil {
		t.Fatalf("Decompress refused an archive of one plain file next to a link the destination already held: %v", err)
	}
	if target, err := os.Readlink(filepath.Join(real, "conf")); err != nil || target != string(os.PathSeparator)+"etc" {
		t.Errorf("the link the destination already held is gone: target %q, err %v", target, err)
	}
	if _, err := os.Stat(filepath.Join(real, "a.txt")); err != nil {
		t.Errorf("the archive's own file did not land: %v", err)
	}
}

// Tiny LZMA2 archives generated with 7-Zip, stored as base64 so the tests do
// not depend on a 7z writer or a binary fixture in the tree.
const (
	validSevenZip  = "N3q8ryccAASkc7jiDwAAAAAAAABaAAAAAAAAALna8PgBAApIZWxsbywgN3ohCgABBAYAAQkPAAcLAQABISEBAAwLAAgKARBGUJkAAAUBGQwAAAAAAAAAAAAAAAARFQBoAGUAbABsAG8ALgB0AHgAdAAAABQKAQB4LM7fl5LdARUGAQAggKSBAAA="
	rootedSevenZip = "N3q8ryccAAS3V1HweAAAAAAAAAAgAAAAAAAAAC3scv4BABBIZWxsbyBmcm9tIHJvb3QhCgAAAIEzB64Pz0tvjAfIQ39Bsfr95GF52yKpWURdtjwMcnnYMS7G/Pt0DJ3DMme8E69tyf6SHcBX/MmE0Smbntc5oo9x02F97y0WrR1FaMUa+6wX1WMl59BWD6FF+cumgtEAAAAXBhUBCWMABwsBAAEjAwEBBV0AEAAADH4KAT5dgMgAAA=="
	// Damaged archives from https://github.com/version-fox/vfox/issues/1019.
	// On bodgit/sevenzip v1.5.1 the first panics in readCoder and the second
	// asks for a 103 GB buffer; v1.6.2 and later return an error.
	brokenPanicSevenZip = "N3q8ryccAAQMd/NDoQAAAAAAAAAiAAAAAAAAACXEUJ4BAA0jIS9iaW4vc2gKbGliCgAAAIEzB64PzxYxDAfIQ39Bsfr931/lO9ZICPvBaeTI1BgyxmngAFIZj0JpAwKw2YZoElOIlqAIRgIWd7JUxfGpEwPaeun3BX7pG05Fd8UCwyjHqkmICfwfMc42sR30a9AsPT3NmFFL/eDfVvoVLvC87oJZ+6HjKEyQK611Ai1OWIcyzTDLv3M43KtaTAAAABcGEgEJgI8ABwsBAAEjA////10AEAAADID6CgFSuRukAAA="
	brokenOOMSevenZip   = "N3q8ryccAAS+kZk+vQAAAAAAAAAiAAAAAAAAAPMuqLYBABsvdG1wcmVhbApyZWFsLi4vb3V0c2lkZS4uLy4uAAAAgTMHrg/QDrA8nz9HQQuzhjUvF/0mG4dVtnRnt+wWp+HRdF/zqd8+sJnq10SNqViqadLCHsnsdCDC27BddA6XpC8T6nlbgf2cuvksqTZZOwbUzYu7rZXDvZJ9bK7pMX/XBQI1teUgtrBaYY0kJrSMLwlADUg9XjZ3lEyAC9w0PmznXqzU7wDPQCloYjN1HdfqJuy2k5leSGVgAAAXBiABCYCdAAcLAQDzLqi2AQAbL3RtcHJlYWwKcmVhbC4uL291dHNpZGUuLi8uLgAAAIEzB64P0A6wPAEjAwEBBV0AEAAADID2CgHGECC4AAA="
)

func writeSevenZip(t *testing.T, archivePath, encoded string) {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archivePath, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSevenZipDecompressor(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.7z")
	dest := filepath.Join(tempDir, "dest")
	body := "Hello, 7z!\n"

	writeSevenZip(t, archivePath, validSevenZip)

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}

	decompressedFile, err := os.ReadFile(filepath.Join(dest, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(decompressedFile) != body {
		t.Errorf("Expected %q, got %q", body, string(decompressedFile))
	}
}

func TestSevenZipDecompressorStripsCommonRootFolder(t *testing.T) {
	tempDir := t.TempDir()
	archivePath := filepath.Join(tempDir, "test.7z")
	dest := filepath.Join(tempDir, "dest")
	body := "Hello from root!\n"

	writeSevenZip(t, archivePath, rootedSevenZip)

	decompressor := NewDecompressor(archivePath)
	if err := decompressor.Decompress(dest); err != nil {
		t.Fatalf("Failed to decompress: %v", err)
	}

	decompressedFile, err := os.ReadFile(filepath.Join(dest, "hello.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(decompressedFile) != body {
		t.Errorf("Expected %q, got %q", body, string(decompressedFile))
	}
}

func TestSevenZipDecompressorDamagedArchiveReturnsError(t *testing.T) {
	tests := []struct {
		name    string
		encoded string
	}{
		{name: "broken-panic.7z", encoded: brokenPanicSevenZip},
		{name: "broken-oom.7z", encoded: brokenOOMSevenZip},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tempDir := t.TempDir()
			archivePath := filepath.Join(tempDir, tc.name)
			dest := filepath.Join(tempDir, "dest")
			writeSevenZip(t, archivePath, tc.encoded)

			err := NewDecompressor(archivePath).Decompress(dest)
			if err == nil {
				t.Fatal("expected a damaged 7z archive to return an error")
			}
		})
	}
}

// Archives of sdk/ (1999-01-01), sdk/bin/ (2000-06-15 12:00:00) and
// sdk/bin/tool (2001-02-03 04:05:06), written by bsdtar because Go has no
// writer for these formats.
const (
	timesTarBz2 = "QlpoOTFBWSZTWdTJ0QkAAJrbkNGQQAD/hAREdC2eAAQAAAggAJKGoelPU9IABoAAilDJMTQA0GT1PUvfW4zLcHCqXghcb+OzeDJCcITVxyHlkWDIljwJXGurE3LOxAkwATgA52vZhDvporo6PEooXPDjahNSIbwXlBXCcQElZgrBWmEYWThiM0KPko6mzQoQTKO6pVwcbaskP4u5IpwoSGpk6ISA"
	times7z     = "N3q8ryccAANEJfy4mQAAAAAAAAAiAAAAAAAAAIsVey4AOhvs2AqBXv///8AQAAAAAIEzB64Pzt0HYQkqrtViZNtPpJt61ji0ejSygvLLdJ3A92iWqt+gC19Nyc5eO0Z1QGzJgqcA4JAWNNMH9bTV/2I4tZtjtB2eMbp1ae9C7rfKUJFpqk6c99H6/6gzdYCv8EkDP+FyC09V8ZfuFgRlVJbghcC8qHSQKnJ+BLUw0anhJfFf/wU0AAAXBg8BCYCKAAcLAQABIwMBAQVdAACAAAyAwwoB0AVV5AAA"
	// sdk/bin/ and sdk/bin/tool without times, like 7z a -mtm=off makes them.
	noTimes7z = "N3q8ryccAANIpxVDQQAAAAAAAAAgAAAAAAAAACbm1HMAAIF6w8VgQa0zcw3mFPiBS0a1O7B+w+QS2bpEksLsqkEXwSgWH8O402cxlqgWSLQsv9LVm60DZTyeA///+56AABcGAAEJQQAHCwEAASMDAQEFXQAAgAAMUAoB5tsljwAA"
)

func TestDecompressorsKeepModTimes(t *testing.T) {
	rootTime := time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)
	dirTime := time.Date(2000, 6, 15, 12, 0, 0, 0, time.UTC)
	fileTime := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)

	base := t.TempDir()
	archives := []string{"test.zip", "test.tar.bz2", "test.7z"}
	for _, format := range tarFormats {
		archives = append(archives, format.archive)
		writeTar(t, filepath.Join(base, format.archive), format.compress, []tarEntry{
			{header: tar.Header{Name: "sdk/", Typeflag: tar.TypeDir, Mode: 0755, ModTime: rootTime}},
			{header: tar.Header{Name: "sdk/bin/", Typeflag: tar.TypeDir, Mode: 0755, ModTime: dirTime}},
			{header: tar.Header{Name: "sdk/bin/tool", Typeflag: tar.TypeReg, Mode: 0644, ModTime: fileTime}, body: "tool\n"},
		})
	}
	for name, content := range map[string]string{"test.tar.bz2": timesTarBz2, "test.7z": times7z} {
		data, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, name), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	writeZipTimes(t, filepath.Join(base, "test.zip"), []zip.FileHeader{
		{Name: "sdk/", Modified: rootTime},
		{Name: "sdk/bin/", Modified: dirTime},
		{Name: "sdk/bin/tool", Modified: fileTime},
	})

	for _, archive := range archives {
		t.Run(archive, func(t *testing.T) {
			start := time.Now().Add(-time.Minute)
			kept, fresh := filepath.Join(t.TempDir(), "kept"), filepath.Join(t.TempDir(), "fresh")
			if err := NewDecompressor(filepath.Join(base, archive), KeepModTimes).Decompress(kept); err != nil {
				t.Fatal(err)
			}
			if err := NewDecompressor(filepath.Join(base, archive)).Decompress(fresh); err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string]time.Time{"bin": dirTime, "bin/tool": fileTime} {
				if got := modTime(t, filepath.Join(kept, name)); !got.Equal(want) {
					t.Errorf("%s has the time %v, want the stored %v", name, got, want)
				}
				if got := modTime(t, filepath.Join(fresh, name)); got.Before(start) {
					t.Errorf("%s has the time %v without KeepModTimes, want that of the extraction", name, got)
				}
			}
			if got := modTime(t, kept); got.Before(start) {
				t.Errorf("the destination has the time %v, want it left alone", got)
			}
		})
	}
}

func TestZipDecompressorKeepsExtractionTimeOfEntryWithoutTime(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	archive := filepath.Join(t.TempDir(), "test.zip")
	writeZipTimes(t, archive, []zip.FileHeader{{Name: "sdk/bin/"}, {Name: "sdk/tool"}})
	dest := filepath.Join(t.TempDir(), "dest")
	if err := NewDecompressor(archive, KeepModTimes).Decompress(dest); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bin", "tool"} {
		if got := modTime(t, filepath.Join(dest, name)); got.Before(start) {
			t.Errorf("%s has the time %v, want that of the extraction", name, got)
		}
	}
}

func TestSevenZipDecompressorKeepsExtractionTimeOfEntryWithoutTime(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	archive := filepath.Join(t.TempDir(), "test.7z")
	writeSevenZip(t, archive, noTimes7z)
	dest := filepath.Join(t.TempDir(), "dest")
	if err := NewDecompressor(archive, KeepModTimes).Decompress(dest); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"bin", "bin/tool"} {
		if got := modTime(t, filepath.Join(dest, name)); got.Before(start) {
			t.Errorf("%s has the time %v, want that of the extraction", name, got)
		}
	}
}

// A symlink that replaces a directory must not pass the directory's time on to
// its target.
func TestZipDecompressorDoesNotGiveTheTimeOfAReplacedDirectoryToTheLinkTarget(t *testing.T) {
	skipWithoutSymlinks(t)
	fileTime := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	dirTime := time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC)
	link := zip.FileHeader{Name: "sdk/d", Modified: dirTime}
	link.SetMode(os.ModeSymlink | 0o777)

	archive := filepath.Join(t.TempDir(), "test.zip")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	for _, entry := range []struct {
		header zip.FileHeader
		body   string
	}{
		{zip.FileHeader{Name: "sdk/file", Modified: fileTime}, "file"},
		{zip.FileHeader{Name: "sdk/d/", Modified: dirTime}, ""},
		{link, "file"},
	} {
		w, err := zw.CreateHeader(&entry.header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "dest")
	if err := NewDecompressor(archive, KeepModTimes).Decompress(dest); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dest, "d")); err != nil || target != "file" {
		t.Fatalf("Readlink(d) = %q, %v, want the link to file", target, err)
	}
	if got := modTime(t, filepath.Join(dest, "file")); !got.Equal(fileTime) {
		t.Errorf("file has the time %v, want its own %v", got, fileTime)
	}
}

func TestTarDecompressorsDoNotGiveTheTimeOfASymlinkToItsTarget(t *testing.T) {
	skipWithoutSymlinks(t)
	fileTime := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	for _, format := range tarFormats {
		t.Run(format.archive, func(t *testing.T) {
			archive := filepath.Join(t.TempDir(), format.archive)
			writeTar(t, archive, format.compress, []tarEntry{
				{header: tar.Header{Name: "sdk/tool", Typeflag: tar.TypeReg, Mode: 0644, ModTime: fileTime}, body: "tool"},
				{header: tar.Header{Name: "sdk/link", Typeflag: tar.TypeSymlink, Linkname: "tool", ModTime: fileTime.Add(time.Hour)}},
			})
			dest := filepath.Join(t.TempDir(), "dest")
			if err := NewDecompressor(archive, KeepModTimes).Decompress(dest); err != nil {
				t.Fatal(err)
			}
			if got := modTime(t, filepath.Join(dest, "tool")); !got.Equal(fileTime) {
				t.Errorf("tool has the time %v, want its own %v", got, fileTime)
			}
		})
	}
}

func modTime(t *testing.T, path string) time.Time {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime()
}

func writeZipTimes(t *testing.T, path string, headers []zip.FileHeader) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	for i := range headers {
		if _, err := zw.CreateHeader(&headers[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}
