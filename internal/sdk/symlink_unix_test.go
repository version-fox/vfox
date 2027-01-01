//go:build darwin || linux

/*
 *    Copyright 2027 Han Li and contributors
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

package sdk

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// createDirSymlinks must not treat a relative link text as intact when Abs from
// the process cwd matches the expected directory but the kernel would resolve
// the text from the link directory to somewhere else.
func TestCreateDirSymlinksRepairsRelativeTargetResolvedFromCwd(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "installed")
	linkDir := filepath.Join(root, "sdks")
	for _, dir := range []string{target, linkDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(linkDir, "test-sdk")
	// From cwd=root, Abs("installed") equals target; from linkDir it does not.
	if err := os.Symlink("installed", link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	sdk := &impl{}
	rt := &Runtime{Name: "test-sdk", Version: "1.0.0", Path: target}
	if err := sdk.createDirSymlinks(rt, linkDir); err != nil {
		t.Fatal(err)
	}
	got, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatal(err)
	}
	gotAbs, err := env.AbsDirLinkTarget(link, got)
	if err != nil {
		t.Fatal(err)
	}
	want, err := env.AbsDirLinkTarget(link, target)
	if err != nil {
		t.Fatal(err)
	}
	if gotAbs != want {
		t.Fatalf("link still points at %s (%s), want %s", got, gotAbs, want)
	}
}

// Two version paths that are symlinks to the same physical directory are
// physically equal, but switching versions must still move the link text to
// the new version's path: physical equality alone must not skip recreation.
func TestCreateDirSymlinksMovesLinkWhenVersionPathsShareTarget(t *testing.T) {
	root := t.TempDir()
	external := filepath.Join(root, "external")
	linkDir := filepath.Join(root, "sdks")
	v1 := filepath.Join(root, "v1", "test-sdk-1.0.0")
	v2 := filepath.Join(root, "v2", "test-sdk-2.0.0")
	for _, dir := range []string{external, linkDir, filepath.Dir(v1), filepath.Dir(v2)} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(external, v1); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, v2); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "test-sdk")
	if err := os.Symlink(v1, link); err != nil {
		t.Fatal(err)
	}

	sdk := &impl{}
	rt := &Runtime{Name: "test-sdk", Version: "2.0.0", Path: v2}
	if err := sdk.createDirSymlinks(rt, linkDir); err != nil {
		t.Fatal(err)
	}
	got, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if got != v2 {
		t.Fatalf("link text = %q, want %q (new version path), even though both resolve to %s", got, v2, external)
	}
}

// createDirSymlinks must skip remaking when the expected path and the link text
// differ only by a parent-directory symlink (macOS /var vs /private/var stand-in).
// Without AbsDirPathText the text check fails and the link is recreated (#958).
func TestCreateDirSymlinksKeepsInodeThroughSymlinkParent(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(realRoot, "cache", "extra", "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	aliasRoot := filepath.Join(base, "via-link")
	if err := os.Symlink(realRoot, aliasRoot); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	realTarget := filepath.Join(realRoot, "cache", "extra")
	aliasTarget := filepath.Join(aliasRoot, "cache", "extra")
	linkDir := filepath.Join(base, "sdks")
	if err := os.MkdirAll(linkDir, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "extra")

	sdk := &impl{}
	// First write with the fully-resolved path (what AbsDirTargetFromCwd stores).
	rt := &Runtime{Name: "extra", Version: "1.0.0", Path: realTarget}
	if err := sdk.createDirSymlinks(rt, linkDir); err != nil {
		t.Fatal(err)
	}
	info1, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	stat1, ok := info1.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("Lstat Sys is not *syscall.Stat_t")
	}

	// Second call with the alias spelling: must skip recreation.
	rt.Path = aliasTarget
	if err := sdk.createDirSymlinks(rt, linkDir); err != nil {
		t.Fatal(err)
	}
	info2, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	stat2, ok := info2.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("Lstat Sys is not *syscall.Stat_t")
	}
	if stat1.Ino != stat2.Ino {
		t.Fatalf("createDirSymlinks remade the link (inode %d -> %d); AbsDirPathText should have kept it", stat1.Ino, stat2.Ino)
	}
	got, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatal(err)
	}
	if got != realTarget {
		t.Fatalf("link text = %q, want the original %q (skip must not rewrite)", got, realTarget)
	}
}

// A ".." after a symlink leads out of the directory the symlink points to, not out
// of the one it is in. The working directory of a shell can be such a symlink.
func TestLinkFollowsSymlinksBeforeDotDot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "work")
	writeTestCommand(t, filepath.Join(work, "1.0", "tool", "bin"), "tool")
	// SDKs of the same names beside the symlink to the project.
	writeTestCommand(t, filepath.Join(root, "1.0", "tool", "bin"), "tool")
	writeTestCommand(t, filepath.Join(root, "current", "tool", "bin"), "tool")
	disk := filepath.Join(root, "disk")
	writeTestCommand(t, filepath.Join(disk, "1.0", "tool", "bin"), "tool")
	project, alias := filepath.Join(work, "project"), filepath.Join(root, "alias")
	for _, dir := range []string{project, filepath.Join(disk, "sub")} {
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		alias:                            project,
		filepath.Join(work, "current"):   "1.0",
		filepath.Join(work, "elsewhere"): filepath.Join(disk, "sub"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(alias)

	for _, c := range []struct{ name, target, want string }{
		{"relative", "../1.0/tool", "1.0/tool"},
		{"absolute", alias + "/../1.0/tool", "1.0/tool"},
		{"ends in dots", "../1.0/tool/bin/..", "1.0/tool"},
		{"later symlink is kept", "../current/tool", "current/tool"},
		{"symlink before the second dots", "../elsewhere/../1.0/tool", "../disk/1.0/tool"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newTestSDK(t, &testPlugin{})
			mustLink(t, s, "1.0.0", c.target)
			inst, err := s.Installation("1.0.0")
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(work, c.want); inst.Receipt.Target != want {
				t.Errorf("Link(%q) leads to %s, want %s", c.target, inst.Receipt.Target, want)
			}
		})
	}

	t.Run("missing directory before the dots", func(t *testing.T) {
		s := newTestSDK(t, &testPlugin{})
		// Without "missing/.." this would be an SDK.
		if err := s.Link("1.0.0", "../missing/../1.0/tool", LinkOptions{}); err == nil {
			t.Error("Link accepted a path that the system cannot open")
		}
	})
}
