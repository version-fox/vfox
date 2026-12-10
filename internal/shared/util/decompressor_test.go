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
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
