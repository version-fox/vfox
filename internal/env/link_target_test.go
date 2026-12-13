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

package env

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAbsDirLinkTargetResolvesRelativeToLinkDir(t *testing.T) {
	root := t.TempDir()
	linkDir := filepath.Join(root, "links")
	cwd := filepath.Join(root, "cwd")
	for _, dir := range []string{linkDir, cwd, filepath.Join(linkDir, "decoy"), filepath.Join(cwd, "decoy")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(linkDir, "extra")
	if err := os.Symlink("decoy", link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	t.Chdir(cwd)

	got, err := AbsDirLinkTarget(link, "decoy")
	if err != nil {
		t.Fatal(err)
	}
	want, err := EvalDirLinks(filepath.Join(linkDir, "decoy"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("AbsDirLinkTarget = %q, want %q (link-dir decoy)", got, want)
	}
	cwdDecoy, err := EvalDirLinks(filepath.Join(cwd, "decoy"))
	if err != nil {
		t.Fatal(err)
	}
	if got == cwdDecoy {
		t.Fatalf("AbsDirLinkTarget followed cwd (%q), not the link directory", cwdDecoy)
	}
}

func TestAbsDirLinkTargetRejectsFileAndMissing(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "link")
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := AbsDirLinkTarget(link, file); err == nil {
		t.Fatal("AbsDirLinkTarget on a file: want error, got nil")
	}
	if _, err := AbsDirLinkTarget(link, filepath.Join(root, "missing")); err == nil {
		t.Fatal("AbsDirLinkTarget on a missing path: want error, got nil")
	}
}

// A "missing/.." chain must not resolve: the kernel cannot traverse a
// directory that does not exist, however Clean would collapse it away.
func TestAbsDirLinkTargetRejectsMissingDotDot(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "links")
	if err := os.MkdirAll(linkDir, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "link")
	sep := string(filepath.Separator)
	// Built by hand: filepath.Join would Clean the ".." away before the call.
	rel := "missing" + sep + ".." + sep + ".." + sep + "real"
	if _, err := AbsDirLinkTarget(link, rel); err == nil {
		t.Fatalf("AbsDirLinkTarget(%q from %s): want error for missing/.., got nil", rel, linkDir)
	}
	abs := root + sep + "missing" + sep + ".." + sep + "real"
	if _, err := AbsDirLinkTarget(link, abs); err == nil {
		t.Fatalf("AbsDirLinkTarget(%q): want error for missing/.., got nil", abs)
	}
	// The same chain through existing directories still resolves.
	got, err := AbsDirLinkTarget(link, ".."+sep+"real")
	if err != nil {
		t.Fatal(err)
	}
	want, err := EvalDirLinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("AbsDirLinkTarget = %q, want %q", got, want)
	}
}

func TestAbsDirLinkTargetCleansDotDot(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(linkDir, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "link")
	got, err := AbsDirLinkTarget(link, filepath.Join("..", "..", "real"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := EvalDirLinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("AbsDirLinkTarget = %q, want %q", got, want)
	}
}

// A hop symlink must be traversed before ".." is applied: with x/hop ->
// y/sub, x/hop/../real is physically y/real, not the lexically Clean'ed
// x/real. Resolution must evaluate the uncleaned path component by
// component instead of Cleaning it first.
//
// This does not hold on Windows: the Win32 path layer lexically removes
// hop\.. components before following any junction or symlink, so the
// physical hop-first resolution is not valid there. The code's Windows
// behaviour is the platform's normalisation, not a bug, so this test is
// skipped on Windows.
func TestAbsDirTargetHopSymlinkBeforeDotDot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Win32 normalizes hop\\.. lexically before traversal")
	}
	root := t.TempDir()
	x := filepath.Join(root, "x")
	ySub := filepath.Join(root, "y", "sub")
	yReal := filepath.Join(root, "y", "real")
	for _, dir := range []string{x, ySub, yReal, filepath.Join(x, "real")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(ySub, filepath.Join(x, "hop")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	sep := string(filepath.Separator)
	raw := x + sep + "hop" + sep + ".." + sep + "real"
	got, err := AbsDirTargetFromCwd(raw)
	if err != nil {
		t.Fatal(err)
	}
	want, err := EvalDirLinks(yReal)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("AbsDirTargetFromCwd(%q) = %q, want %q (through hop -> y/sub)", raw, got, want)
	}
}

// checkDotDotPrefixes must require every prefix before a ".." to be a real
// directory reachable by Stat: a missing component, a file, or a dangling
// link cannot be traversed by the kernel, however Clean would collapse it.
// '/' separates segments on every platform (forward slashes are separators
// on Windows too); '\\' separates segments only on Windows.
func TestCheckDotDotPrefixesRequiresTraversablePrefixes(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "afile")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "no-such-target"), filepath.Join(root, "dangling")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	bad := []string{
		root + "/missing/../real",
		root + "/afile/../real",
		root + "/dangling/../real",
	}
	good := []string{root + "/real/../real"}
	if runtime.GOOS == "windows" {
		bad = append(bad,
			root+`\missing\..\real`,
			root+`\afile\..\real`,
			root+`/afile\..\real`,
		)
		good = append(good, root+`\real\..\real`)
	}
	for _, raw := range bad {
		if err := checkDotDotPrefixes(raw); err == nil {
			t.Errorf("checkDotDotPrefixes(%q): want error, got nil", raw)
		}
	}
	// Existing directories before ".." still pass, in either separator.
	for _, raw := range good {
		if err := checkDotDotPrefixes(raw); err != nil {
			t.Errorf("checkDotDotPrefixes(%q): want nil, got %v", raw, err)
		}
	}
	// On Unix '\\' is an ordinary filename character, not a separator: a
	// real directory named `a\b` is one segment and must not be split (or
	// rejected) as if it were `a`/`b`.
	if runtime.GOOS != "windows" {
		backslashes := filepath.Join(root, `a\b`)
		if err := os.Mkdir(backslashes, 0755); err != nil {
			t.Fatal(err)
		}
		raw := root + "/" + `a\b` + "/../real"
		if err := checkDotDotPrefixes(raw); err != nil {
			t.Errorf("checkDotDotPrefixes(%q) on Unix: want nil ('\\' is not a separator), got %v", raw, err)
		}
		got, err := AbsDirTargetFromCwd(raw)
		if err != nil {
			t.Fatal(err)
		}
		want, err := EvalDirLinks(real)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("AbsDirTargetFromCwd(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestAbsDirTargetFromCwdResolvesAgainstCwd(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0755); err != nil {
		t.Fatal(err)
	}
	cwd := filepath.Join(root, "cwd")
	if err := os.MkdirAll(filepath.Join(cwd, "real"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	got, err := AbsDirTargetFromCwd("real")
	if err != nil {
		t.Fatal(err)
	}
	want, err := EvalDirLinks(filepath.Join(cwd, "real"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("AbsDirTargetFromCwd = %q, want %q (cwd-relative)", got, want)
	}
	sep := string(filepath.Separator)
	rel := "missing" + sep + ".." + sep + "real"
	if _, err := AbsDirTargetFromCwd(rel); err == nil {
		t.Fatalf("AbsDirTargetFromCwd(%q): want error for missing/.., got nil", rel)
	}
}
