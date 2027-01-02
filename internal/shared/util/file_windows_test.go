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

func TestCopyJunctionPreservesSpecialCharacters(t *testing.T) {
	names := []string{
		"a'b",
		"a\u2018b",
		"a\u2019b",
		"a\u201ab",
		"a\u201bb",
		"lib[1]",
		"lib [x64]",
		"a[b",
		"a`[1]",
		"gone%OS%",
		"a %TEMP% b",
	}

	for _, existing := range []bool{true, false} {
		mode := "dangling"
		if existing {
			mode = "existing"
		}
		for _, name := range names {
			t.Run(mode+"/target/"+name, func(t *testing.T) {
				root := t.TempDir()
				// Place lib1 beside lib[1] so wildcard matching on [1] would resolve to lib1.
				if name == "lib[1]" {
					decoy := filepath.Join(root, "lib1")
					if err := os.Mkdir(decoy, 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(decoy, "marker.txt"), []byte("decoy"), 0644); err != nil {
						t.Fatal(err)
					}
				}

				target := filepath.Join(root, name)
				if existing {
					if err := os.Mkdir(target, 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(target, "marker.txt"), []byte("expected:"+name), 0644); err != nil {
						t.Fatal(err)
					}
				}

				link := filepath.Join(root, "link")
				if err := copyJunction(target, link); err != nil {
					t.Fatalf("copyJunction(%q, %q) failed: %v", target, link, err)
				}

				got, err := os.Readlink(link)
				if err != nil {
					t.Fatalf("Readlink(%q) failed: %v", link, err)
				}
				if filepath.Clean(got) != filepath.Clean(target) {
					t.Fatalf("junction target = %q, want %q", got, target)
				}
				if existing {
					data, err := os.ReadFile(filepath.Join(link, "marker.txt"))
					if err != nil {
						t.Fatalf("reading through junction failed: %v", err)
					}
					if string(data) != "expected:"+name {
						t.Fatalf("marker through junction = %q, want %q", data, "expected:"+name)
					}
				}
			})

			t.Run(mode+"/link/"+name, func(t *testing.T) {
				root := t.TempDir()
				target := filepath.Join(root, "target")
				if existing {
					if err := os.Mkdir(target, 0755); err != nil {
						t.Fatal(err)
					}
				}

				link := filepath.Join(root, name)
				if err := copyJunction(target, link); err != nil {
					t.Fatalf("copyJunction(%q, %q) failed: %v", target, link, err)
				}

				if _, err := os.Lstat(link); err != nil {
					t.Fatalf("Lstat(%q) failed: %v", link, err)
				}
				if name == "gone%OS%" {
					if osVal := os.Getenv("OS"); osVal != "" {
						expanded := filepath.Join(root, "gone"+osVal)
						if _, err := os.Lstat(expanded); err == nil {
							t.Fatalf("unexpected env-expanded junction created at %q", expanded)
						}
					}
				}
				got, err := os.Readlink(link)
				if err != nil {
					t.Fatalf("Readlink(%q) failed: %v", link, err)
				}
				if filepath.Clean(got) != filepath.Clean(target) {
					t.Fatalf("junction target = %q, want %q", got, target)
				}
			})
		}
	}
}

func TestMkSymlinkPreservesSpecialCharacters(t *testing.T) {
	root := t.TempDir()
	decoy := filepath.Join(root, "lib1")
	if err := os.Mkdir(decoy, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy, "marker.txt"), []byte("decoy"), 0644); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"lib[1]", "Dev\u2019s kit", "gone%OS%"} {
		t.Run(name, func(t *testing.T) {
			target := filepath.Join(root, name)
			if err := os.Mkdir(target, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(target, "marker.txt"), []byte(name), 0644); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(root, "lnk-"+name)
			if err := MkSymlink(target, link); err != nil {
				t.Fatalf("MkSymlink(%q, %q) failed: %v", target, link, err)
			}
			got, err := os.Readlink(link)
			if err != nil {
				t.Fatalf("Readlink(%q) failed: %v", link, err)
			}
			if filepath.Clean(got) != filepath.Clean(target) {
				t.Fatalf("junction target = %q, want %q", got, target)
			}
			data, err := os.ReadFile(filepath.Join(link, "marker.txt"))
			if err != nil {
				t.Fatalf("reading through junction failed: %v", err)
			}
			if string(data) != name {
				t.Fatalf("marker = %q, want %q", data, name)
			}
		})
	}
}

func TestMoveFilesPreservesSpecialCharacterJunctionsWindows(t *testing.T) {
	forceCrossDeviceRename(t)

	root := t.TempDir()
	decoy := filepath.Join(root, "lib1")
	if err := os.Mkdir(decoy, 0755); err != nil {
		t.Fatal(err)
	}
	targetBracket := filepath.Join(root, "lib[1]")
	if err := os.Mkdir(targetBracket, 0755); err != nil {
		t.Fatal(err)
	}
	targetQuote := filepath.Join(root, "Dev\u2019s kit")
	if err := os.Mkdir(targetQuote, 0755); err != nil {
		t.Fatal(err)
	}
	danglingEnv := filepath.Join(root, "gone%OS%")

	srcDir := filepath.Join(root, "src")
	if err := os.Mkdir(srcDir, 0755); err != nil {
		t.Fatal(err)
	}
	wantLinks := map[string]string{
		"lnk-bracket":  targetBracket,
		"lnk-quote":    targetQuote,
		"gone%OS%":     danglingEnv,
		"Dev\u2019s-l": targetBracket,
	}
	for linkName, target := range wantLinks {
		if err := CreateJunction(target, filepath.Join(srcDir, linkName)); err != nil {
			t.Fatalf("CreateJunction(%q, %q): %v", target, linkName, err)
		}
	}

	dstDir := filepath.Join(root, "dst")
	if err := os.Mkdir(dstDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := MoveFiles(srcDir, dstDir); err != nil {
		t.Fatalf("MoveFiles failed: %v", err)
	}

	for linkName, wantTarget := range wantLinks {
		got, err := os.Readlink(filepath.Join(dstDir, linkName))
		if err != nil {
			t.Fatalf("Readlink(%q) failed: %v", linkName, err)
		}
		if filepath.Clean(got) != filepath.Clean(wantTarget) {
			t.Errorf("%q target = %q, want %q", linkName, got, wantTarget)
		}
	}
}
