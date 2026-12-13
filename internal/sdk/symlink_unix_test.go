//go:build darwin || linux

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

package sdk

import (
	"os"
	"path/filepath"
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
