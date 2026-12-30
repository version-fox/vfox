/*
 *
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
 *
 */

package sdk

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

func TestCreateDirSymlinksConcurrentSameTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "installed")
	linkDir := filepath.Join(root, "sdks")
	for _, dir := range []string{target, linkDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(linkDir, "test-sdk")
	sdk := &impl{}
	rt := &Runtime{Name: "test-sdk", Version: "1.0.0", Path: target}

	const workers = 8
	failures := 0
	for round := 0; round < 50; round++ {
		if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		start := make(chan struct{})
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				errs[i] = sdk.createDirSymlinks(rt, linkDir)
			}(i)
		}
		close(start)
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				failures++
				if failures <= 5 {
					t.Errorf("round %d: concurrent link creation failed: %v", round, err)
				}
			}
		}
		got, err := env.ReadDirSymlink(link)
		if err != nil {
			t.Fatalf("round %d: read link: %v", round, err)
		}
		if got != target && !(runtime.GOOS == "windows" && strings.EqualFold(got, target)) {
			t.Fatalf("round %d: link points to %q, want %q", round, got, target)
		}
	}
	if failures > 5 {
		t.Errorf("%d concurrent link creations failed in total", failures)
	}
}

func TestCreateDirSymlinksKeepsNonEmptyDirectory(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "installed")
	if runtime.GOOS == "windows" {
		t.Skip("Windows replaces existing directories when creating a junction")
	}
	linkDir := filepath.Join(root, "sdks")
	link := filepath.Join(linkDir, "test-sdk")
	for _, dir := range []string{target, link} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(link, "keep")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	sdk := &impl{}
	rt := &Runtime{Name: "test-sdk", Version: "1.0.0", Path: target}
	if err := sdk.createDirSymlinks(rt, linkDir); err == nil {
		t.Fatal("expected an error when a non-empty directory occupies the link path")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatalf("existing file changed: data=%q, err=%v", data, err)
	}
}
