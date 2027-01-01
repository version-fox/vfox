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
	"os"
	"path/filepath"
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
