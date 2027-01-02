//go:build windows

// Copyright 2026 vfox project contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMkSymlinkWithSpaces verifies that MkSymlink creates a junction
// correctly when both source and destination paths contain spaces. This
// is the regression test for the Windows path-with-spaces bug: the old
// implementation shelled out to `cmd.exe /c mklink /j`, which Go's
// exec.Command escapes in a way cmd.exe misinterprets.
func TestMkSymlinkWithSpaces(t *testing.T) {
	src, err := os.MkdirTemp("", "vfox src*")
	if err != nil {
		t.Fatalf("failed to create source dir: %v", err)
	}
	defer os.RemoveAll(src)

	dstDir, err := os.MkdirTemp("", "vfox dst*")
	if err != nil {
		t.Fatalf("failed to create dest dir: %v", err)
	}
	defer os.RemoveAll(dstDir)

	// Insert spaces into both paths to reproduce the bug scenario.
	srcPath := filepath.Join(dstDir, "sdk with spaces")
	if err := os.Mkdir(srcPath, 0755); err != nil {
		t.Fatalf("failed to create source with spaces: %v", err)
	}
	defer os.RemoveAll(srcPath)

	dstPath := filepath.Join(dstDir, "link with spaces")

	if err := MkSymlink(srcPath, dstPath); err != nil {
		t.Fatalf("MkSymlink with spaces failed: %v", err)
	}

	// Verify the junction was created and points to the correct target.
	info, err := os.Stat(dstPath)
	if err != nil {
		t.Fatalf("failed to stat junction: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("junction is not a directory")
	}
}

func TestMoveFilesCopiesDanglingJunctionWindows(t *testing.T) {
	forceCrossDeviceRename(t)

	srcDir := filepath.Join(t.TempDir(), "payload")
	if err := os.MkdirAll(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	missingTarget := filepath.Join(t.TempDir(), "does not exist")
	juncSrc := filepath.Join(srcDir, "dangling-junction")
	if err := copyJunction(missingTarget, juncSrc); err != nil {
		t.Fatalf("failed to create test dangling junction: %v", err)
	}

	targetDir := t.TempDir()
	if err := MoveFiles(srcDir, targetDir); err != nil {
		t.Fatalf("MoveFiles failed on dangling junction: %v", err)
	}

	got, err := os.Readlink(filepath.Join(targetDir, "dangling-junction"))
	if err != nil {
		t.Fatalf("copied dangling junction missing: %v", err)
	}
	if filepath.Clean(got) != filepath.Clean(missingTarget) {
		t.Errorf("copied junction target = %q, want %q", got, missingTarget)
	}
}

// An install root may be reached through a junction, which Go reports neither
// as a directory nor as a symbolic link. An archive must unpack below one,
// whether or not the destination exists yet, and the checks must still run.
func TestDecompressorsBelowAJunctionWindows(t *testing.T) {
	for _, format := range []string{"tar.gz", "zip"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			mustMkdirDest(t, filepath.Join(base, "real", "existing"))
			junction := filepath.Join(base, "junction")
			if err := MkSymlink(filepath.Join(base, "real"), junction); err != nil {
				t.Fatalf("failed to create the junction: %v", err)
			}
			plain := filepath.Join(base, "plain."+format)
			if format == "zip" {
				writeZipPlainFile(t, plain, "root/file", "body")
			} else {
				writeTarPlainFile(t, plain, "root/file", "body")
			}
			for _, name := range []string{"existing", "missing"} {
				if err := NewDecompressor(plain).Decompress(filepath.Join(junction, name)); err != nil {
					t.Errorf("%s destination: %v", name, err)
				}
				if body, err := os.ReadFile(filepath.Join(base, "real", name, "file")); err != nil || string(body) != "body" {
					t.Errorf("%s destination: expected the file, got %q, %v", name, body, err)
				}
			}

			skipWithoutSymlinks(t)
			inside := filepath.Join(base, "inside."+format)
			outside := filepath.Join(base, "outside."+format)
			for archive, target := range map[string]string{inside: "file", outside: "../../outside"} {
				entries := []struct{ name, target string }{{"root/link", target}}
				if format == "zip" {
					writeZipLinks(t, archive, entries)
				} else {
					writeTarLinks(t, archive, entries)
				}
			}
			if err := NewDecompressor(inside).Decompress(filepath.Join(junction, "inside")); err != nil {
				t.Errorf("link inside the destination: %v", err)
			}
			if err := NewDecompressor(outside).Decompress(filepath.Join(junction, "outside")); err == nil {
				t.Error("expected a link outside the destination to be refused, got nil")
			}
		})
	}
}

// A destination that is itself a junction is checked as the tree it points at,
// so a link that leads out only once every entry is in place is found there too.
func TestDecompressorsIntoAJunctionWindows(t *testing.T) {
	skipWithoutSymlinks(t)
	for _, format := range []string{"tar.gz", "zip"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "junction")
			realDir := filepath.Join(base, "real")
			mustMkdirDest(t, realDir)
			existingTarget := filepath.Join("..", "outside")
			mustSymlink(t, existingTarget, filepath.Join(realDir, "existing"))
			if err := MkSymlink(realDir, dest); err != nil {
				t.Fatalf("failed to create the junction: %v", err)
			}
			inside := filepath.Join(base, "inside."+format)
			outside := filepath.Join(base, "outside."+format)
			insideLinks := []struct{ name, target string }{
				{"root/relative", "file"},
				{"root/absolute", filepath.Join(dest, "file")},
				{"root/absolute-slash", filepath.ToSlash(filepath.Join(dest, "file"))},
			}
			if format == "zip" {
				writeZipLinks(t, inside, insideLinks)
				writeZipLinks(t, outside, []struct{ name, target string }{{"root/b", "a/.."}, {"root/a", "."}})
			} else {
				writeTarLinks(t, inside, insideLinks)
				// The hard link is the same link, read from another directory.
				writeTar(t, outside, func(w io.Writer) (io.WriteCloser, error) { return gzip.NewWriter(w), nil }, []tarEntry{
					{header: tar.Header{Name: "root/file", Mode: 0o644, Typeflag: tar.TypeReg}, body: "body"},
					{header: tar.Header{Name: "root/sub/l", Mode: 0o777, Typeflag: tar.TypeSymlink, Linkname: "../file"}},
					{header: tar.Header{Name: "root/l2", Mode: 0o777, Typeflag: tar.TypeLink, Linkname: "root/sub/l"}},
				})
			}

			if err := NewDecompressor(outside).Decompress(dest); err == nil || !strings.Contains(err.Error(), "outside destination") {
				t.Errorf("expected a link outside the destination to be refused, got %v", err)
			}
			for _, name := range []string{"a", "b", "l2", filepath.Join("sub", "l")} {
				if _, err := os.Lstat(filepath.Join(realDir, name)); !os.IsNotExist(err) {
					t.Errorf("expected no link %q after the refusal, got err %v", name, err)
				}
			}
			if got, err := os.Readlink(filepath.Join(realDir, "existing")); err != nil || got != existingTarget {
				t.Errorf("expected pre-existing link to remain %q, got %q, %v", existingTarget, got, err)
			}
			if err := NewDecompressor(inside).Decompress(dest); err != nil {
				t.Errorf("links inside the destination: %v", err)
			}
		})
	}
}

// A pre-existing junction inside dest that points outside is left alone by
// plain archives, while an archive link through it is still refused.
func TestDecompressorsWithExistingJunctionInsideDestWindows(t *testing.T) {
	for _, format := range []string{"tar.gz", "zip"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			dest := filepath.Join(base, "dest")
			outsideDir := filepath.Join(base, "outside")
			mustMkdirDest(t, dest)
			mustMkdirDest(t, outsideDir)
			ext := filepath.Join(dest, "ext")
			if err := MkSymlink(outsideDir, ext); err != nil {
				t.Fatalf("failed to create the junction: %v", err)
			}

			plain := filepath.Join(base, "plain."+format)
			if format == "zip" {
				writeZipPlainFile(t, plain, "root/file", "body")
			} else {
				writeTarPlainFile(t, plain, "root/file", "body")
			}
			if err := NewDecompressor(plain).Decompress(dest); err != nil {
				t.Fatalf("plain archive next to existing junction: %v", err)
			}
			if body, err := os.ReadFile(filepath.Join(dest, "file")); err != nil || string(body) != "body" {
				t.Errorf("expected file, got %q, %v", body, err)
			}
			if _, err := os.Readlink(ext); err != nil {
				t.Errorf("expected existing junction to remain readable: %v", err)
			}

			skipWithoutSymlinks(t)
			escape := filepath.Join(base, "escape."+format)
			entries := []struct{ name, target string }{{"root/escape", "ext/secret"}}
			if format == "zip" {
				writeZipLinks(t, escape, entries)
			} else {
				writeTarLinks(t, escape, entries)
			}
			if err := NewDecompressor(escape).Decompress(dest); err == nil || !strings.Contains(err.Error(), "outside destination") {
				t.Errorf("expected link through existing junction to be refused, got %v", err)
			}
			if _, err := os.Lstat(filepath.Join(dest, "escape")); !os.IsNotExist(err) {
				t.Errorf("expected no link escape after refusal, got err %v", err)
			}
			if _, err := os.Readlink(ext); err != nil {
				t.Errorf("expected existing junction to remain after refusal: %v", err)
			}

			mustSymlink(t, filepath.Join("ext", "secret"), filepath.Join(dest, "pre"))
			plain2 := filepath.Join(base, "plain2."+format)
			if format == "zip" {
				writeZipPlainFile(t, plain2, "root/file2", "body2")
			} else {
				writeTarPlainFile(t, plain2, "root/file2", "body2")
			}
			if err := NewDecompressor(plain2).Decompress(dest); err != nil {
				t.Fatalf("plain archive next to untouched pre-existing link through junction: %v", err)
			}
			if body, err := os.ReadFile(filepath.Join(dest, "file2")); err != nil || string(body) != "body2" {
				t.Errorf("expected file2, got %q, %v", body, err)
			}
		})
	}
}

func TestEnsureSymlinkTargetWithinDestForwardSlashWindows(t *testing.T) {
	skipWithoutSymlinks(t)
	dest := t.TempDir()
	mustSymlink(t, ".", filepath.Join(dest, "a"))
	err := ensureSymlinkTargetWithinDest(dest, filepath.Join(dest, "b"), "a/..")
	if err == nil || !strings.Contains(err.Error(), "outside destination") {
		t.Fatalf("expected forward-slash target a/.. through link a to be refused, got %v", err)
	}
	for _, target := range []string{`\etc`, `/etc`} {
		if err := ensureSymlinkTargetWithinDest(dest, filepath.Join(dest, "r"), target); err == nil || !strings.Contains(err.Error(), "outside destination") {
			t.Errorf("expected drive-less rooted target %q to be refused as outside destination, got %v", target, err)
		}
	}
	if _, err := resolveEntryPath(`\etc`); err == nil {
		t.Error("expected resolveEntryPath on drive-less rooted path to return an error, got nil")
	}
}

// A link above the destination may have a rooted target without a drive. It is
// on the volume of the link, so the destination below it still resolves.
func TestResolveDestBelowADriveLessRootedLinkWindows(t *testing.T) {
	skipWithoutSymlinks(t)
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	mustMkdirDest(t, realDir)
	alias := filepath.Join(base, "alias")
	mustSymlink(t, strings.TrimPrefix(realDir, filepath.VolumeName(realDir)), alias)

	got, err := resolveDest(filepath.Join(alias, "new"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(realDir, "new"); got != want {
		t.Errorf("resolveDest = %q, want %q", got, want)
	}
}
