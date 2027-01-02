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

package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
)

func migrateManager(t *testing.T, installs string) *Manager {
	t.Helper()
	root := filepath.Dir(installs)
	user := filepath.Join(root, "home", ".vfox")
	if err := os.MkdirAll(user, 0755); err != nil {
		t.Fatal(err)
	}
	return &Manager{
		RuntimeEnvContext: &env.RuntimeEnvContext{
			PathMeta: &pathmeta.PathMeta{
				User: pathmeta.UserPaths{
					Home:   user,
					Temp:   filepath.Join(user, "tmp"),
					Config: filepath.Join(user, "config.yaml"),
				},
				Shared: pathmeta.SharedPaths{Installs: installs},
				Working: pathmeta.WorkingPaths{
					GlobalSdkDir:  filepath.Join(user, "sdks"),
					ProjectSdkDir: filepath.Join(root, "project", ".vfox", "sdks"),
				},
			},
		},
	}
}

func silenceInstallRootRewrite(t *testing.T) *int {
	t.Helper()
	calls := 0
	old := env.RewriteInstallRootInRegistry
	env.RewriteInstallRootInRegistry = func(string, string) error {
		calls++
		return nil
	}
	t.Cleanup(func() { env.RewriteInstallRootInRegistry = old })
	return &calls
}

func writeFakeSdkVersion(t *testing.T, installs, name, version, content string) string {
	t.Helper()
	dir := filepath.Join(installs, name, "v-"+version, name+"-"+version)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMigrateMissingSourceUpdatesConfig(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "missing-cache")
	dest := filepath.Join(root, "dest")
	var gotOld, gotNew string
	calls := 0
	old := env.RewriteInstallRootInRegistry
	env.RewriteInstallRootInRegistry = func(oldRoot, newRoot string) error {
		calls++
		gotOld, gotNew = oldRoot, newRoot
		return nil
	}
	t.Cleanup(func() { env.RewriteInstallRootInRegistry = old })

	m := migrateManager(t, installs)
	if err := m.MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dest)
	if err != nil || !info.IsDir() {
		t.Fatalf("destination: %v", err)
	}
	content, err := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config)
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	if err := yaml.Unmarshal(content, &cfg); err != nil {
		t.Fatal(err)
	}
	wantDest, err := filepath.Abs(dest)
	if err != nil {
		t.Fatal(err)
	}
	wantSource, err := filepath.Abs(installs)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage == nil || cfg.Storage.SdkPath != wantDest {
		t.Fatalf("storage.sdkPath = %+v, want %s", cfg.Storage, wantDest)
	}
	if calls != 1 || gotOld != wantSource || gotNew != wantDest {
		t.Fatalf("registry rewrite %q -> %q (%d), want %q -> %q", gotOld, gotNew, calls, wantSource, wantDest)
	}
}

func TestMigrateCopiesExternalLinkAcrossDevices(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	external := filepath.Join(root, "external")
	if err := os.MkdirAll(filepath.Join(external, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "bin", "tool"), []byte("tool"), 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(installs, "alpha", "v-hand", "alpha-hand")
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(link), "note.txt"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(external, link); err != nil {
		t.Fatal(err)
	}

	previous := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = previous })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dest, "alpha", "v-hand", "alpha-hand")
	info, err := os.Lstat(moved)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 && !env.IsDirSymlink(moved) {
		t.Fatalf("linked runtime copied as mode %v", info.Mode())
	}
	got, err := env.ReadDirSymlink(moved)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(got) != filepath.Clean(external) && (runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(got), filepath.Clean(external))) {
		t.Fatalf("link -> %q, want %q", got, external)
	}
	note, err := os.ReadFile(filepath.Join(dest, "alpha", "v-hand", "note.txt"))
	if err != nil || string(note) != "keep" {
		t.Fatalf("copied file %q, %v", note, err)
	}
	if _, err := os.Lstat(filepath.Join(installs, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("source entry still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(external, "bin", "tool")); err != nil {
		t.Fatalf("external target: %v", err)
	}
}

func TestMigrateRollsBackAFailedMove(t *testing.T) {
	setup := func(t *testing.T) (root, installs string, m *Manager, cfg string, calls *int) {
		t.Helper()
		root = t.TempDir()
		installs = filepath.Join(root, "cache")
		for _, name := range []string{"a", "b"} {
			writeFakeSdkVersion(t, installs, name, "1.0.0", name)
		}
		m = migrateManager(t, installs)
		cfg = "# keep\npath:\n  mode: legacy\n"
		if err := os.WriteFile(m.RuntimeEnvContext.PathMeta.User.Config, []byte(cfg), 0644); err != nil {
			t.Fatal(err)
		}
		previous := renameEntry
		renameEntry = func(src, dst string) error {
			if filepath.Base(src) == "b" {
				return os.ErrPermission
			}
			return os.Rename(src, dst)
		}
		t.Cleanup(func() { renameEntry = previous })
		calls = silenceInstallRootRewrite(t)
		return root, installs, m, cfg, calls
	}

	assertRolledBack := func(t *testing.T, installs, dest string, m *Manager, cfg string, calls *int) {
		t.Helper()
		for _, name := range []string{"a", "b"} {
			content, err := os.ReadFile(filepath.Join(installs, name, "v-1.0.0", name+"-1.0.0", "keep.txt"))
			if err != nil || string(content) != name {
				t.Fatalf("source %s: %q, %v", name, content, err)
			}
			if _, err := os.Lstat(filepath.Join(dest, name)); !os.IsNotExist(err) {
				t.Fatalf("destination still has %s: %v", name, err)
			}
		}
		got, err := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config)
		if err != nil || string(got) != cfg {
			t.Fatalf("config = %q, %v", got, err)
		}
		if *calls != 0 {
			t.Fatalf("registry rewrite ran %d times", *calls)
		}
	}

	t.Run("removes destination and parents created by the run", func(t *testing.T) {
		root, installs, m, cfg, calls := setup(t)
		parent := filepath.Join(root, "created-parent")
		dest := filepath.Join(parent, "moved")
		if err := m.MigrateSdkPath(dest); err == nil {
			t.Fatal("expected the move to fail")
		}
		assertRolledBack(t, installs, dest, m, cfg, calls)
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			t.Fatalf("created destination still exists: %v", err)
		}
		if _, err := os.Lstat(parent); !os.IsNotExist(err) {
			t.Fatalf("created parent directory still exists: %v", err)
		}
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			t.Fatalf("pre-existing ancestor removed: %v", err)
		}
	})

	t.Run("keeps pre-existing destination", func(t *testing.T) {
		root, installs, m, cfg, calls := setup(t)
		dest := filepath.Join(root, "existing-dest")
		if err := os.MkdirAll(dest, 0755); err != nil {
			t.Fatal(err)
		}
		if err := m.MigrateSdkPath(dest); err == nil {
			t.Fatal("expected the move to fail")
		}
		assertRolledBack(t, installs, dest, m, cfg, calls)
		if info, err := os.Stat(dest); err != nil || !info.IsDir() {
			t.Fatalf("pre-existing destination missing after failed migrate: %v", err)
		}
	})
}

func TestMigrateRefusesCaseVariantInsideInstallRoot(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	silenceInstallRootRewrite(t)
	dest := filepath.Join(root, "CACHE", "new")
	err := migrateManager(t, installs).MigrateSdkPath(dest)
	if !volumeFoldsCase(installs) {
		if err != nil {
			t.Fatalf("case-sensitive volume: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatal("expected a destination inside the install root to be refused")
	}
	content, readErr := os.ReadFile(filepath.Join(ver, "keep.txt"))
	if readErr != nil || string(content) != "stay" {
		t.Fatalf("source = %q, %v", content, readErr)
	}
	if _, statErr := os.Lstat(filepath.Join(installs, "new")); !os.IsNotExist(statErr) {
		t.Fatalf("created the destination inside the install root: %v", statErr)
	}
	outside := filepath.Join(root, "OTHER")
	if pathInside(installs, outside) {
		t.Fatalf("pathInside(%q, %q) = true", installs, outside)
	}
}

func TestMigrateKeepsCopyWhenSourceRemovalFails(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	entry := filepath.Join(installs, "alpha")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	m := migrateManager(t, installs)
	previousRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	previousRemove := removeAll
	removeAll = func(path string) error {
		if path == entry {
			return fmt.Errorf("remove %s: %w", path, os.ErrPermission)
		}
		return os.RemoveAll(path)
	}
	t.Cleanup(func() {
		renameEntry = previousRename
		removeAll = previousRemove
	})
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	err := m.MigrateSdkPath(dest)
	if err == nil {
		t.Fatal("expected source removal to fail")
	}
	if !strings.Contains(err.Error(), entry) || !strings.Contains(err.Error(), filepath.Join(dest, "alpha")) {
		t.Fatalf("error does not name the source and the surviving copy: %v", err)
	}
	for _, path := range []string{
		filepath.Join(entry, "v-1.0.0", "alpha-1.0.0", "keep.txt"),
		filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt"),
	} {
		content, readErr := os.ReadFile(path)
		if readErr != nil || string(content) != "stay" {
			t.Fatalf("%s = %q, %v", path, content, readErr)
		}
	}
	// Source removal now runs after config.yaml is saved pointing to dest, so
	// the migration commits and leaves the surviving copy active while reporting
	// the source that could not be removed.
	content, err := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config)
	if err != nil {
		t.Fatalf("config was not saved: %v", err)
	}
	var cfg config.Config
	if err := yaml.Unmarshal(content, &cfg); err != nil {
		t.Fatal(err)
	}
	wantDest, err := filepath.Abs(dest)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage == nil || cfg.Storage.SdkPath != wantDest {
		t.Fatalf("storage.sdkPath = %+v, want %q", cfg.Storage, wantDest)
	}
}

func TestMigrateRestoresLinkRemovedDuringRetarget(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	version := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	m := migrateManager(t, installs)
	linkDir := m.RuntimeEnvContext.PathMeta.Working.GlobalSdkDir
	if err := os.MkdirAll(linkDir, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, "alpha")
	if err := env.CreateDirSymlink(version, link); err != nil {
		t.Fatal(err)
	}

	calls := 0
	previous := createDirSymlink
	createDirSymlink = func(target, linkPath string) error {
		calls++
		if calls == 1 {
			if err := env.RemoveDirSymlink(linkPath); err != nil {
				return err
			}
			return errors.New("create failed")
		}
		return previous(target, linkPath)
	}
	t.Cleanup(func() { createDirSymlink = previous })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	err := m.MigrateSdkPath(dest)
	if err == nil {
		t.Fatal("expected retarget to fail")
	}
	if calls < 2 {
		t.Fatalf("undo did not restore the removed link (calls=%d): %v", calls, err)
	}
	got, readErr := env.ReadDirSymlink(link)
	if readErr != nil {
		t.Fatalf("link missing after rollback: %v (%v)", readErr, err)
	}
	if filepath.Clean(got) != filepath.Clean(version) && (runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(got), filepath.Clean(version))) {
		t.Fatalf("link -> %q, want %q", got, version)
	}
	content, readErr := os.ReadFile(filepath.Join(version, "keep.txt"))
	if readErr != nil || string(content) != "stay" {
		t.Fatalf("source = %q, %v", content, readErr)
	}
	if _, statErr := os.Lstat(filepath.Join(dest, "alpha")); !os.IsNotExist(statErr) {
		t.Fatalf("destination still has the moved entry: %v", statErr)
	}
}

func TestMigrateValidateFailureDoesNotRename(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
	}
	root := t.TempDir()
	installRoot := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installRoot, "alpha", "1.0.0", "stay")
	dest := filepath.Join(root, "ro-dest")
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dest, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dest, 0755) })

	renames := 0
	previous := renameEntry
	renameEntry = func(src, dst string) error {
		renames++
		return os.Rename(src, dst)
	}
	t.Cleanup(func() { renameEntry = previous })
	silenceInstallRootRewrite(t)

	m := migrateManager(t, installRoot)
	if err := m.MigrateSdkPath(dest); err == nil {
		t.Fatal("expected an unwritable destination to fail")
	}
	if renames != 0 {
		t.Fatalf("renamed %d entries before validation failed", renames)
	}
	content, err := os.ReadFile(filepath.Join(ver, "keep.txt"))
	if err != nil || string(content) != "stay" {
		t.Fatalf("source = %q, %v", content, err)
	}
	if _, err := os.Lstat(m.RuntimeEnvContext.PathMeta.User.Config); !os.IsNotExist(err) {
		t.Fatalf("config was written: %v", err)
	}
}

func TestMigrateRefusesExternalVfoxHomeWithoutUserSdkPath(t *testing.T) {
	root := t.TempDir()
	sharedRoot := filepath.Join(root, "shared")
	installs := filepath.Join(sharedRoot, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	dest := filepath.Join(root, "dest")
	manager := migrateManager(t, installs)
	meta := manager.RuntimeEnvContext.PathMeta
	meta.Shared.Root = sharedRoot
	meta.Shared.Config = filepath.Join(sharedRoot, "config.yaml")
	calls := silenceInstallRootRewrite(t)

	err := manager.MigrateSdkPath(dest)
	if err == nil {
		t.Fatal("expected refusal when VFOX_HOME differs from user home without storage.sdkPath")
	}
	for _, want := range []string{"VFOX_HOME", "storage.sdkPath", meta.User.Config, meta.Shared.Config} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %q, want substring %q", err.Error(), want)
		}
	}
	if strings.Contains(err.Error(), "every other user") {
		t.Fatalf("error should describe the VFOX_HOME/config rule rather than claiming sharing detection: %q", err.Error())
	}
	if _, err := os.Stat(filepath.Join(installs, "alpha", "v-1.0.0")); err != nil {
		t.Fatalf("install moved: %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("dest created: %v", err)
	}
	if *calls != 0 {
		t.Fatalf("registry rewritten %d times", *calls)
	}
}

func TestMigrateMovesUserChosenRootUnderExternalVfoxHome(t *testing.T) {
	root := t.TempDir()
	sharedRoot := filepath.Join(root, "shared")
	installs := filepath.Join(root, "mine")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	dest := filepath.Join(root, "dest")
	manager := migrateManager(t, installs)
	meta := manager.RuntimeEnvContext.PathMeta
	meta.Shared.Root = sharedRoot
	meta.Shared.Config = filepath.Join(sharedRoot, "config.yaml")
	if err := os.WriteFile(meta.User.Config, []byte("storage:\n  sdkPath: "+installs+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	silenceInstallRootRewrite(t)

	if err := manager.MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "alpha", "v-1.0.0")); err != nil {
		t.Fatalf("user install not moved: %v", err)
	}
}

// Regression test for review item 1: symlinks in source, dest, and the nearest
// existing ancestor of dest are resolved before sameFile/pathInside checks, and
// nothing is created on disk when validation fails.
func TestMigrateResolvesSymlinksBeforeValidationAndCreatesNothing(t *testing.T) {
	root := t.TempDir()
	realCache := filepath.Join(root, "real-cache")
	writeFakeSdkVersion(t, realCache, "alpha", "1.0.0", "stay")
	linkToCache := filepath.Join(root, "link-to-cache")
	if err := env.CreateDirSymlink(realCache, linkToCache); err != nil {
		t.Fatal(err)
	}
	linkToRoot := filepath.Join(root, "link-to-root")
	if err := env.CreateDirSymlink(root, linkToRoot); err != nil {
		t.Fatal(err)
	}
	silenceInstallRootRewrite(t)

	t.Run("nonexistent dest under symlink into install root", func(t *testing.T) {
		dest := filepath.Join(linkToCache, "nested", "deep")
		err := migrateManager(t, realCache).MigrateSdkPath(dest)
		if err == nil || !strings.Contains(err.Error(), "inside the install root") {
			t.Fatalf("err = %v, want inside-install-root refusal", err)
		}
		if _, statErr := os.Lstat(filepath.Join(realCache, "nested")); !os.IsNotExist(statErr) {
			t.Fatalf("MkdirAll created directory inside source: %v", statErr)
		}
	})

	t.Run("dest is symlink to install root", func(t *testing.T) {
		err := migrateManager(t, realCache).MigrateSdkPath(linkToCache)
		if err == nil || !strings.Contains(err.Error(), "already the install root") {
			t.Fatalf("err = %v, want same-root refusal", err)
		}
	})

	t.Run("source is symlink and nonexistent dest inside real target", func(t *testing.T) {
		dest := filepath.Join(realCache, "sub", "dir")
		err := migrateManager(t, linkToCache).MigrateSdkPath(dest)
		if err == nil || !strings.Contains(err.Error(), "inside the install root") {
			t.Fatalf("err = %v, want inside-install-root refusal", err)
		}
		if _, statErr := os.Lstat(filepath.Join(realCache, "sub")); !os.IsNotExist(statErr) {
			t.Fatalf("MkdirAll created directory inside real source: %v", statErr)
		}
	})

	t.Run("source is inside dest through symlink", func(t *testing.T) {
		err := migrateManager(t, realCache).MigrateSdkPath(linkToRoot)
		if err == nil || !strings.Contains(err.Error(), "is inside") {
			t.Fatalf("err = %v, want source-inside-dest refusal", err)
		}
	})

	t.Run("validation failure does not create dest", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(realCache, "stray.txt"), []byte("nope"), 0644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(filepath.Join(realCache, "stray.txt")) })
		dest := filepath.Join(root, "should-not-exist", "nested")
		if err := migrateManager(t, realCache).MigrateSdkPath(dest); err == nil {
			t.Fatal("expected unknown entry refusal")
		}
		if _, statErr := os.Lstat(filepath.Join(root, "should-not-exist")); !os.IsNotExist(statErr) {
			t.Fatalf("dest parent was created before validation passed: %v", statErr)
		}
	})
}

// Regression test for review item 2: absolute symlinks inside the moved payload
// pointing inside the old root are rewritten to the new root (and restored on
// rollback), on both rename and cross-device copy paths.
func TestMigrateRewritesAbsolutePayloadSymlinksAndRollsBack(t *testing.T) {
	for _, crossDevice := range []bool{false, true} {
		modeName := "rename"
		if crossDevice {
			modeName = "cross-device"
		}
		t.Run(modeName+"-success", func(t *testing.T) {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
			libexecDir := filepath.Join(ver, "libexec")
			binDir := filepath.Join(ver, "bin")
			if err := os.MkdirAll(libexecDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(binDir, 0755); err != nil {
				t.Fatal(err)
			}
			realTool := filepath.Join(libexecDir, "tool")
			if err := os.WriteFile(realTool, []byte("bin"), 0755); err != nil {
				t.Fatal(err)
			}
			extDir := filepath.Join(root, "external")
			if err := os.MkdirAll(extDir, 0755); err != nil {
				t.Fatal(err)
			}
			extFile := filepath.Join(extDir, "ext-tool")
			if err := os.WriteFile(extFile, []byte("ext"), 0755); err != nil {
				t.Fatal(err)
			}

			// Directory link inside payload pointing to another dir inside old root.
			internalDirLink := filepath.Join(ver, "libexec-link")
			if err := env.CreateDirSymlink(libexecDir, internalDirLink); err != nil {
				t.Fatal(err)
			}
			// File symlinks (skipped only if Windows lacks symlink privilege).
			absFileLink := filepath.Join(binDir, "abs-tool")
			relFileLink := filepath.Join(binDir, "rel-tool")
			extFileLink := filepath.Join(binDir, "ext-tool")
			fileSymlinks := true
			if err := os.Symlink(realTool, absFileLink); err != nil {
				if runtime.GOOS == "windows" {
					fileSymlinks = false
				} else {
					t.Fatal(err)
				}
			} else {
				if err := os.Symlink(filepath.Join("..", "libexec", "tool"), relFileLink); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(extFile, extFileLink); err != nil {
					t.Fatal(err)
				}
			}

			if crossDevice {
				prev := renameEntry
				renameEntry = func(oldPath, newPath string) error {
					return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
				}
				t.Cleanup(func() { renameEntry = prev })
			}
			silenceInstallRootRewrite(t)

			dest := filepath.Join(root, "moved")
			if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
				t.Fatal(err)
			}

			movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
			gotDirTarget, err := env.ReadDirSymlink(filepath.Join(movedVer, "libexec-link"))
			if err != nil {
				t.Fatal(err)
			}
			wantDirTarget := filepath.Join(movedVer, "libexec")
			if filepath.Clean(gotDirTarget) != filepath.Clean(wantDirTarget) &&
				(runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(gotDirTarget), filepath.Clean(wantDirTarget))) {
				t.Fatalf("dir link -> %q, want %q", gotDirTarget, wantDirTarget)
			}

			if fileSymlinks {
				gotAbs, err := os.Readlink(filepath.Join(movedVer, "bin", "abs-tool"))
				if err != nil {
					t.Fatal(err)
				}
				wantAbs := filepath.Join(movedVer, "libexec", "tool")
				if filepath.Clean(gotAbs) != filepath.Clean(wantAbs) {
					t.Fatalf("abs file link -> %q, want %q", gotAbs, wantAbs)
				}
				gotRel, err := os.Readlink(filepath.Join(movedVer, "bin", "rel-tool"))
				if err != nil {
					t.Fatal(err)
				}
				if gotRel != filepath.Join("..", "libexec", "tool") {
					t.Fatalf("relative symlink changed to %q", gotRel)
				}
				gotExt, err := os.Readlink(filepath.Join(movedVer, "bin", "ext-tool"))
				if err != nil {
					t.Fatal(err)
				}
				if filepath.Clean(gotExt) != filepath.Clean(extFile) {
					t.Fatalf("external symlink -> %q, want %q", gotExt, extFile)
				}
			}
		})

		t.Run(modeName+"-rollback", func(t *testing.T) {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
			libexecDir := filepath.Join(ver, "libexec")
			if err := os.MkdirAll(libexecDir, 0755); err != nil {
				t.Fatal(err)
			}
			realTool := filepath.Join(libexecDir, "tool")
			if err := os.WriteFile(realTool, []byte("bin"), 0755); err != nil {
				t.Fatal(err)
			}
			internalDirLink := filepath.Join(ver, "libexec-link")
			if err := env.CreateDirSymlink(libexecDir, internalDirLink); err != nil {
				t.Fatal(err)
			}
			absFileLink := filepath.Join(ver, "tool-link")
			fileSymlink := true
			if err := os.Symlink(realTool, absFileLink); err != nil {
				if runtime.GOOS == "windows" {
					fileSymlink = false
				} else {
					t.Fatal(err)
				}
			}

			m := migrateManager(t, installs)
			dest := filepath.Join(root, "moved")
			movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
			saveCalled := false
			prevSave := saveConfigFile
			saveConfigFile = func(*config.File) error {
				saveCalled = true
				// Confirm both moveEntry and rewritePayloadLinks ran before save fails.
				if got, err := env.ReadDirSymlink(filepath.Join(movedVer, "libexec-link")); err != nil {
					t.Errorf("moved dir link before rollback: %v", err)
				} else if want := filepath.Join(movedVer, "libexec"); filepath.Clean(got) != filepath.Clean(want) &&
					(runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(got), filepath.Clean(want))) {
					t.Errorf("moved dir link -> %q, want %q before rollback", got, want)
				}
				return errors.New("save failed")
			}
			t.Cleanup(func() { saveConfigFile = prevSave })
			if crossDevice {
				prev := renameEntry
				renameEntry = func(oldPath, newPath string) error {
					return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
				}
				t.Cleanup(func() { renameEntry = prev })
			}
			silenceInstallRootRewrite(t)

			if err := m.MigrateSdkPath(dest); err == nil {
				t.Fatal("expected migration to fail when config save fails")
			}
			if !saveCalled {
				t.Fatal("saveConfigFile was not reached")
			}
			if _, err := os.Lstat(dest); !os.IsNotExist(err) {
				t.Fatalf("created destination still exists after rollback: %v", err)
			}
			gotDirTarget, err := env.ReadDirSymlink(internalDirLink)
			if err != nil {
				t.Fatalf("dir link missing after rollback: %v", err)
			}
			if filepath.Clean(gotDirTarget) != filepath.Clean(libexecDir) &&
				(runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(gotDirTarget), filepath.Clean(libexecDir))) {
				t.Fatalf("rolled back dir link -> %q, want %q", gotDirTarget, libexecDir)
			}
			if fileSymlink {
				gotAbs, err := os.Readlink(absFileLink)
				if err != nil {
					t.Fatalf("file link missing after rollback: %v", err)
				}
				if filepath.Clean(gotAbs) != filepath.Clean(realTool) {
					t.Fatalf("rolled back file link -> %q, want %q", gotAbs, realTool)
				}
			}
		})
	}
}

// Regression test for review item 4: migrate refuses while any
// <sdk>/.v-<version>.lock is held, holds locks during the move (on Unix), and
// releases them afterwards.
func TestMigrateRefusesWhenInstallLockIsHeld(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	lockPath := filepath.Join(installs, "alpha", ".v-1.0.0.lock")
	held, err := sdk.AcquireInstallLock(lockPath, 0755)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if held != nil {
			_ = held.Close()
		}
	})

	silenceInstallRootRewrite(t)
	dest := filepath.Join(root, "moved")
	m := migrateManager(t, installs)
	err = m.MigrateSdkPath(dest)
	if err == nil || !strings.Contains(err.Error(), "installation is in progress") {
		t.Fatalf("MigrateSdkPath with held lock = %v, want installation-in-progress error", err)
	}
	if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("dest created despite held install lock: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(installs, "alpha", "v-1.0.0")); statErr != nil {
		t.Fatalf("source moved despite held lock: %v", statErr)
	}

	// Release the lock; migration should now succeed and hold the lock during the move on Unix.
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	held = nil

	sawLockHeldDuringMove := false
	prevRename := renameEntry
	renameEntry = func(src, dst string) error {
		if runtime.GOOS != "windows" && filepath.Base(src) == "alpha" {
			if f, lerr := sdk.AcquireInstallLock(lockPath, 0755); lerr == nil {
				_ = f.Close()
				t.Errorf("install lock was not held during move")
			} else if sdk.IsInstallLockHeld(lerr) {
				sawLockHeldDuringMove = true
			}
		}
		return os.Rename(src, dst)
	}
	t.Cleanup(func() { renameEntry = prevRename })

	if err := m.MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath after releasing lock: %v", err)
	}
	if runtime.GOOS != "windows" && !sawLockHeldDuringMove {
		t.Fatal("expected install lock to be held while moving")
	}
	// Verify the moved lock file is released after MigrateSdkPath returns.
	movedLock := filepath.Join(dest, "alpha", ".v-1.0.0.lock")
	after, err := sdk.AcquireInstallLock(movedLock, 0755)
	if err != nil {
		t.Fatalf("lock still held after migration completed: %v", err)
	}
	_ = after.Close()
}

// Regression test for the follow-up review: migrate takes the lock of the
// installation root, and holds it for the whole move and the config commit, on
// Windows too, because the lock file sits in the root itself and not inside
// any entry that moves. An installation or an uninstallation claims that lock
// to change the root, so one that starts during the move is refused instead of
// writing under a root that is moving; and a migration whose root lock is
// already held refuses before it creates or moves anything.
func TestMigrateHoldsTheRootLockForTheWholeMoveAndTheConfigCommit(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	rootLockPath := filepath.Join(installs, sdk.SdkRootLockName)

	held, err := sdk.AcquireInstallLock(rootLockPath, 0755)
	if err != nil {
		t.Fatal(err)
	}
	silenceInstallRootRewrite(t)
	dest := filepath.Join(root, "moved")
	m := migrateManager(t, installs)
	if err := m.MigrateSdkPath(dest); err == nil || !strings.Contains(err.Error(), "cannot migrate while the installation root") {
		t.Fatalf("MigrateSdkPath with the root lock held = %v, want the root-lock refusal", err)
	}
	if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("dest created despite the held root lock: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(installs, "alpha", "v-1.0.0")); statErr != nil {
		t.Fatalf("source moved despite the held root lock: %v", statErr)
	}

	// Release the lock and watch the migration hold it again, through the move
	// (renameEntry) and past the config commit (the registry rewrite runs
	// after the config is saved).
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	heldDuringMove := false
	heldAtTheEnd := false
	prevRename := renameEntry
	renameEntry = func(src, dst string) error {
		if filepath.Base(src) == "alpha" {
			if f, lerr := sdk.AcquireInstallLock(rootLockPath, 0755); lerr == nil {
				_ = f.Close()
				t.Errorf("the root lock was not held during the move")
			} else if sdk.IsInstallLockHeld(lerr) {
				heldDuringMove = true
			}
		}
		return os.Rename(src, dst)
	}
	prevRewrite := env.RewriteInstallRootInRegistry
	env.RewriteInstallRootInRegistry = func(string, string) error {
		if f, lerr := sdk.AcquireInstallLock(rootLockPath, 0755); lerr == nil {
			_ = f.Close()
			t.Errorf("the root lock was not held when the config was committed")
		} else if sdk.IsInstallLockHeld(lerr) {
			heldAtTheEnd = true
		}
		return nil
	}
	t.Cleanup(func() {
		renameEntry = prevRename
		env.RewriteInstallRootInRegistry = prevRewrite
	})

	if err := m.MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath after releasing the root lock: %v", err)
	}
	if !heldDuringMove {
		t.Fatal("expected the root lock to be held while moving")
	}
	if !heldAtTheEnd {
		t.Fatal("expected the root lock to be held through the config commit")
	}
	// The lock of the old root is free again once the migration has returned.
	after, err := sdk.AcquireInstallLock(rootLockPath, 0755)
	if err != nil {
		t.Fatalf("the root lock was still held after the migration: %v", err)
	}
	_ = after.Close()
}

// Regression test for review item 6: copyEntry creates directories with owner
// write access, copies children, then explicitly chmods to the exact source
// mode so read-only directories copy cleanly and umask does not narrow modes.
func TestMigrateCrossDevicePreservesReadOnlyAndExactDirModes(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX directory permission modes do not apply on Windows or root")
	}
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")

	roDir := filepath.Join(ver, "ro-dir")
	if err := os.MkdirAll(roDir, 0755); err != nil {
		t.Fatal(err)
	}
	nestedFile := filepath.Join(roDir, "nested.txt")
	if err := os.WriteFile(nestedFile, []byte("inside-ro"), 0444); err != nil {
		t.Fatal(err)
	}
	// Also place an absolute symlink inside the read-only dir to verify items 2 & 6 together.
	if err := os.Symlink(nestedFile, filepath.Join(roDir, "self-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0755) })

	groupDir := filepath.Join(ver, "group-writable")
	if err := os.MkdirAll(groupDir, 0775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(groupDir, 0775); err != nil {
		t.Fatal(err)
	}

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("cross-device migrate with 0555 dir: %v", err)
	}
	movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
	movedRoDir := filepath.Join(movedVer, "ro-dir")
	t.Cleanup(func() { _ = os.Chmod(movedRoDir, 0755) })

	roInfo, err := os.Stat(movedRoDir)
	if err != nil {
		t.Fatal(err)
	}
	if roInfo.Mode().Perm() != 0555 {
		t.Fatalf("ro-dir mode = %o, want 0555", roInfo.Mode().Perm())
	}
	gotContent, err := os.ReadFile(filepath.Join(movedRoDir, "nested.txt"))
	if err != nil || string(gotContent) != "inside-ro" {
		t.Fatalf("nested.txt = %q, %v", gotContent, err)
	}
	gotLink, err := os.Readlink(filepath.Join(movedRoDir, "self-link"))
	if err != nil {
		t.Fatal(err)
	}
	wantLink := filepath.Join(movedRoDir, "nested.txt")
	if filepath.Clean(gotLink) != filepath.Clean(wantLink) {
		t.Fatalf("symlink in ro-dir -> %q, want %q", gotLink, wantLink)
	}

	groupInfo, err := os.Stat(filepath.Join(movedVer, "group-writable"))
	if err != nil {
		t.Fatal(err)
	}
	if groupInfo.Mode().Perm() != 0775 {
		t.Fatalf("group-writable mode = %o, want 0775 (umask must not narrow it)", groupInfo.Mode().Perm())
	}
}

// Regression test for review item 7: only vfox-managed SDK directories move;
// any unknown files or directories in the install root are refused and listed.
func TestMigrateRefusesUnknownEntriesInInstallRoot(t *testing.T) {
	t.Run("lists all unknown entries and creates nothing", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		if err := os.WriteFile(filepath.Join(installs, "stray.txt"), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(installs, ".DS_Store"), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(installs, "random-dir"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(installs, "random-dir", "notes.txt"), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(installs, "empty-dir"), 0755); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		err := migrateManager(t, installs).MigrateSdkPath(dest)
		if err == nil {
			t.Fatal("expected refusal for unknown entries")
		}
		for _, unknown := range []string{".DS_Store", "empty-dir", "random-dir", "stray.txt"} {
			if !strings.Contains(err.Error(), unknown) {
				t.Fatalf("error %q does not list unknown entry %q", err.Error(), unknown)
			}
		}
		if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
			t.Fatalf("dest created despite unknown entries: %v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(installs, "alpha", "v-1.0.0")); statErr != nil {
			t.Fatalf("managed entry moved despite refusal: %v", statErr)
		}
	})

	t.Run("accepts legacy cache layout and lock-only sdk dirs, refuses stray in legacy cache", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "sdk-root")
		writeFakeSdkVersion(t, filepath.Join(installs, "cache"), "legacy", "1.0.0", "ok")
		lockOnly := filepath.Join(installs, "beta")
		if err := os.MkdirAll(lockOnly, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lockOnly, ".v-2.0.0.lock"), nil, 0644); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		// Add a stray file inside legacy cache first and verify refusal.
		strayInLegacy := filepath.Join(installs, "cache", "stray.txt")
		if err := os.WriteFile(strayInLegacy, []byte("nope"), 0644); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err == nil || !strings.Contains(err.Error(), filepath.Join("cache", "stray.txt")) {
			t.Fatalf("err = %v, want refusal listing cache/stray.txt", err)
		}
		if err := os.Remove(strayInLegacy); err != nil {
			t.Fatal(err)
		}

		// With the stray file removed, both legacy cache/<sdk> and lock-only sdk dir migrate cleanly.
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("migrate valid legacy + lock-only layout: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dest, "cache", "legacy", "v-1.0.0")); err != nil {
			t.Fatalf("legacy sdk not moved: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dest, "beta", ".v-2.0.0.lock")); err != nil {
			t.Fatalf("lock-only sdk dir not moved: %v", err)
		}
	})
}

// Regression test for review item 1: a migration leaves a marker in the root
// it moved naming the root that replaced it. An SDK that resolved the old root
// before the move (a process that read the config before the migration)
// refuses to install or link under the old root, naming the new root, and
// creates nothing there.
func TestInstallAndLinkRefuseUnderARootThatWasMigrated(t *testing.T) {
	f := newManagerFixture(t)
	installs := f.meta.Shared.Installs
	// The fixture's VFOX_HOME is not the user's home, so the migration needs
	// the user config to name the install root it moves.
	if err := os.WriteFile(f.meta.User.Config, []byte("storage:\n  sdkPath: "+installs+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// The SDK is resolved before the root moves, with the install root a
	// process that read the config before the migration resolves.
	s := f.addSDK(t, "alpha")
	silenceInstallRootRewrite(t)

	dest := filepath.Join(filepath.Dir(installs), "moved")
	if err := f.MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(filepath.Join(installs, sdk.SdkRootMigratedName))
	if err != nil {
		t.Fatalf("the old root has no marker: %v", err)
	}
	if got := strings.TrimSpace(string(marker)); got != dest {
		t.Fatalf("the marker names %q, want %q", got, dest)
	}

	if err := s.Install("2.0.0"); err == nil || !strings.Contains(err.Error(), dest) {
		t.Fatalf("Install after the migration = %v, want a refusal naming %s", err, dest)
	}
	target := filepath.Join(f.meta.User.Home, "elsewhere")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	command := "demo"
	if runtime.GOOS == "windows" {
		command += ".cmd"
	}
	if err := os.WriteFile(filepath.Join(target, "bin", command), []byte("echo"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := s.Link("3.0.0", target, sdk.LinkOptions{}); err == nil || !strings.Contains(err.Error(), dest) {
		t.Fatalf("Link after the migration = %v, want a refusal naming %s", err, dest)
	}

	// Nothing was created under the old root: it holds only its lock and the
	// marker naming the new root.
	entries, err := os.ReadDir(installs)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if !slices.Equal(got, []string{sdk.SdkRootLockName, sdk.SdkRootMigratedName}) {
		t.Fatalf("the old root holds %v, want only %s and %s", got, sdk.SdkRootLockName, sdk.SdkRootMigratedName)
	}
}

// The markers the migrations leave behind form a chain when a root is moved
// more than once: each names the root that replaced the one it is in, and
// MigratedSdkRoot follows the chain to the final root, the first one with no
// marker of its own. A chain that loops back on itself, which no migration
// writes, is refused rather than followed forever.
func TestMigratedSdkRootFollowsTheChainOfMarkers(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	c := filepath.Join(root, "c")
	for _, dir := range []string{a, b, c} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	leaveMarker := func(from, to string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(from, sdk.SdkRootMigratedName), []byte(to+"\n"), 0666); err != nil {
			t.Fatal(err)
		}
	}
	if migrated, err := sdk.MigratedSdkRoot(a); err != nil || migrated != "" {
		t.Fatalf("MigratedSdkRoot(%s) = %q, %v; want no marker", a, migrated, err)
	}
	// One migration: the marker names the root that replaced the first one.
	leaveMarker(a, b)
	if migrated, err := sdk.MigratedSdkRoot(a); err != nil || migrated != b {
		t.Fatalf("MigratedSdkRoot(%s) = %q, %v; want %q", a, migrated, err, b)
	}
	// A second migration moves that root on: the chain is followed to the
	// final root, not the root that replaced the first one directly.
	leaveMarker(b, c)
	if migrated, err := sdk.MigratedSdkRoot(a); err != nil || migrated != c {
		t.Fatalf("MigratedSdkRoot(%s) = %q, %v; want the final root %q", a, migrated, err, c)
	}
	leaveMarker(c, a)
	if _, err := sdk.MigratedSdkRoot(a); err == nil || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("MigratedSdkRoot(%s) around a loop = %v; want the loop refusal", a, err)
	}
}

// Regression test for the follow-up review: a root can be moved on after it
// replaced an older one, and the markers the migrations leave behind form a
// chain. An installation that still resolves the first root is refused
// naming the root at the end of the chain, the last root, not the one that
// replaced it directly.
func TestAnInstallOfATwiceMovedRootRefusesNamingTheLastRoot(t *testing.T) {
	f := newManagerFixture(t)
	installs := f.meta.Shared.Installs
	// The fixture's VFOX_HOME is not the user's home, so the migration needs
	// the user config to name the install root it moves.
	if err := os.WriteFile(f.meta.User.Config, []byte("storage:\n  sdkPath: "+installs+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.install(t, "alpha", "1.0.0")
	s := f.addSDK(t, "alpha")
	silenceInstallRootRewrite(t)

	second := filepath.Join(filepath.Dir(installs), "second")
	third := filepath.Join(filepath.Dir(installs), "third")
	if err := f.MigrateSdkPath(second); err != nil {
		t.Fatal(err)
	}
	// A second migration moves the new root on; it is the root the config
	// names now, so it is the one a migration may move.
	if err := migrateManager(t, second).MigrateSdkPath(third); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(third, "alpha", "v-1.0.0")); err != nil {
		t.Fatalf("the version did not reach %s: %v", third, err)
	}

	// The SDK was resolved before either migration, so it would write under
	// the first root only; the refusal has to name the last one.
	err := s.Install("2.0.0")
	if err == nil || !strings.Contains(err.Error(), third) {
		t.Fatalf("Install after two migrations = %v; want a refusal naming %s", err, third)
	}
	if strings.Contains(err.Error(), second) {
		t.Errorf("the refusal names the intermediate root %s instead of the last one: %v", second, err)
	}
}

// Regression test for the follow-up review: a config can still name a root
// that a migration moved away from, as one a migration does not update does
// (a user config of a VFOX_HOME shared by a group), so running vfox again
// resolves the same moved root and does not help. The refusal names the root
// storage.sdkPath points to and says storage.sdkPath has to name the root at
// the end of the chain, the final root.
func TestInstallRefusesWhenTheConfigNamesAMovedRoot(t *testing.T) {
	f := newManagerFixture(t)
	installs := f.meta.Shared.Installs
	// The fixture's VFOX_HOME is not the user's home, so the migration needs
	// the user config to name the install root it moves.
	if err := os.WriteFile(f.meta.User.Config, []byte("storage:\n  sdkPath: "+installs+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	silenceInstallRootRewrite(t)
	dest := filepath.Join(filepath.Dir(installs), "moved")
	if err := f.MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	// The config still names the moved root, as one vfox does not update: a
	// new run of vfox resolves it again.
	if err := os.WriteFile(f.meta.User.Config, []byte("storage:\n  sdkPath: "+installs+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	s := f.addSDK(t, "alpha")
	err := s.Install("2.0.0")
	if err == nil {
		t.Fatal("Install with the config naming a moved root = nil; want the refusal")
	}
	for _, want := range []string{installs, dest, "storage.sdkPath"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "run vfox again") {
		t.Errorf("the refusal tells the user to run vfox again, which resolves the same moved root: %v", err)
	}
}

// Regression test for review item 1, the uninstall half: an SDK resolved
// before the migration refuses to remove from under the old root too. The
// version here is laid out by hand, as whatever is still under the old root:
// Uninstall takes the root lock, reads the marker there and refuses naming
// the new root, so the version stays.
func TestUninstallRefusesUnderARootThatWasMigrated(t *testing.T) {
	f := newManagerFixture(t)
	installs := f.meta.Shared.Installs
	// The fixture's VFOX_HOME is not the user's home, so the migration needs
	// the user config to name the install root it moves.
	if err := os.WriteFile(f.meta.User.Config, []byte("storage:\n  sdkPath: "+installs+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	s := f.addSDK(t, "alpha")
	silenceInstallRootRewrite(t)

	dest := filepath.Join(filepath.Dir(installs), "moved")
	if err := f.MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	main := f.install(t, "alpha", "1.0.0")
	if err := s.Uninstall("1.0.0"); err == nil || !strings.Contains(err.Error(), dest) {
		t.Fatalf("Uninstall after the migration = %v, want a refusal naming %s", err, dest)
	}
	if _, err := os.Stat(main); err != nil {
		t.Fatalf("the version was removed from the old root: %v", err)
	}
}

// Regression test for review item 1: the marker a migration leaves names the
// root that replaced the one it moved, and moving back into a root that a
// migration moved away from earlier drops the stale marker the destination
// still carries, so installs into the restored root are not refused by it.
func TestMigrateIntoARootItWasMigratedFrom(t *testing.T) {
	root := t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	writeFakeSdkVersion(t, first, "alpha", "1.0.0", "alpha")
	silenceInstallRootRewrite(t)

	if err := migrateManager(t, first).MigrateSdkPath(second); err != nil {
		t.Fatal(err)
	}
	if err := migrateManager(t, second).MigrateSdkPath(first); err != nil {
		t.Fatalf("migrate back into %s: %v", first, err)
	}
	if _, err := os.Stat(filepath.Join(first, "alpha", "v-1.0.0")); err != nil {
		t.Fatalf("the version was not moved back: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(first, sdk.SdkRootMigratedName)); !os.IsNotExist(err) {
		t.Fatalf("the restored root still carries a marker: %v", err)
	}
	migrated, err := sdk.MigratedSdkRoot(first)
	if err != nil || migrated != "" {
		t.Fatalf("the restored root reports it was moved to %q, %v; want no marker", migrated, err)
	}
	got, err := os.ReadFile(filepath.Join(second, sdk.SdkRootMigratedName))
	if err != nil || strings.TrimSpace(string(got)) != first {
		t.Fatalf("the marker of %s = %q, %v; want %q", second, got, err, first)
	}
}

// Regression test for review item 2: the lock of the installation root is
// taken before the root is listed. A claim that takes the lock shared, as the
// claim of an installation does, cannot land while the migration holds it,
// and an SDK directory claimed in the root before the lock is taken is listed
// and moved, not left behind with its lock untaken.
func TestMigrateListsTheRootUnderItsLock(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha")
	silenceInstallRootRewrite(t)

	previous := afterMigrateRootLock
	afterMigrateRootLock = func() {
		if f, err := sdk.AcquireInstallLockShared(filepath.Join(installs, sdk.SdkRootLockName), 0755); err == nil {
			_ = f.Close()
			t.Error("a claim of the root succeeded while the migration held its lock")
		} else if !sdk.IsInstallLockHeld(err) {
			t.Errorf("a claim of the root while the migration holds it: %v", err)
		}
		// A directory claimed in the root at this point, where the listing
		// ran before the lock was taken, is still listed under the lock.
		writeFakeSdkVersion(t, installs, "late", "1.0.0", "late")
	}
	t.Cleanup(func() { afterMigrateRootLock = previous })

	dest := filepath.Join(root, "moved")
	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alpha", "late"} {
		content, err := os.ReadFile(filepath.Join(dest, name, "v-1.0.0", name+"-1.0.0", "keep.txt"))
		if err != nil || string(content) != name {
			t.Fatalf("%s under the new root: %q, %v", name, content, err)
		}
		if _, err := os.Lstat(filepath.Join(installs, name)); !os.IsNotExist(err) {
			t.Fatalf("%s is still under the old root: %v", name, err)
		}
	}
}

func TestMigrateChecksUserConfigBeforeMoving(t *testing.T) {
	t.Run("unwritable config directory fails before any move", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
		}
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		m := migrateManager(t, installs)
		cfg := "# keep\npath:\n  mode: legacy\n"
		if err := os.WriteFile(m.RuntimeEnvContext.PathMeta.User.Config, []byte(cfg), 0644); err != nil {
			t.Fatal(err)
		}
		linkDir := m.RuntimeEnvContext.PathMeta.Working.GlobalSdkDir
		if err := os.MkdirAll(linkDir, 0755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(linkDir, "alpha")
		if err := env.CreateDirSymlink(ver, link); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(m.RuntimeEnvContext.PathMeta.User.Home, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(m.RuntimeEnvContext.PathMeta.User.Home, 0755) })

		renames := 0
		prevRename := renameEntry
		renameEntry = func(src, dst string) error {
			renames++
			return os.Rename(src, dst)
		}
		t.Cleanup(func() { renameEntry = prevRename })
		calls := silenceInstallRootRewrite(t)

		parent := filepath.Join(root, "created-parent")
		dest := filepath.Join(parent, "moved")
		if err := m.MigrateSdkPath(dest); err == nil {
			t.Fatal("expected migration to fail when the user config directory is read-only")
		}
		if renames != 0 {
			t.Fatalf("renamed %d entries before the config directory check failed", renames)
		}
		if _, err := os.Lstat(parent); !os.IsNotExist(err) {
			t.Fatalf("destination parent was created despite read-only config dir: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(installs, sdk.SdkRootLockName)); !os.IsNotExist(err) {
			t.Fatalf("root lock file was created despite read-only config dir: %v", err)
		}
		content, err := os.ReadFile(filepath.Join(ver, "keep.txt"))
		if err != nil || string(content) != "stay" {
			t.Fatalf("source = %q, %v", content, err)
		}
		gotLink, err := env.ReadDirSymlink(link)
		if err != nil || filepath.Clean(gotLink) != filepath.Clean(ver) {
			t.Fatalf("global link -> %q (%v), want %q", gotLink, err, ver)
		}
		gotCfg, err := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config)
		if err != nil || string(gotCfg) != cfg {
			t.Fatalf("config = %q, %v", gotCfg, err)
		}
		if *calls != 0 {
			t.Fatalf("registry rewrite ran %d times", *calls)
		}
	})

	t.Run("malformed user config fails before any move", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		m := migrateManager(t, installs)
		cfg := ":\n  - [unclosed"
		if err := os.WriteFile(m.RuntimeEnvContext.PathMeta.User.Config, []byte(cfg), 0644); err != nil {
			t.Fatal(err)
		}

		renames := 0
		prevRename := renameEntry
		renameEntry = func(src, dst string) error {
			renames++
			return os.Rename(src, dst)
		}
		t.Cleanup(func() { renameEntry = prevRename })
		calls := silenceInstallRootRewrite(t)

		parent := filepath.Join(root, "created-parent")
		dest := filepath.Join(parent, "moved")
		if err := m.MigrateSdkPath(dest); err == nil {
			t.Fatal("expected migration to fail on malformed user config")
		}
		if renames != 0 {
			t.Fatalf("renamed %d entries before malformed config failed", renames)
		}
		if _, err := os.Lstat(parent); !os.IsNotExist(err) {
			t.Fatalf("destination parent was created despite malformed config: %v", err)
		}
		content, err := os.ReadFile(filepath.Join(ver, "keep.txt"))
		if err != nil || string(content) != "stay" {
			t.Fatalf("source = %q, %v", content, err)
		}
		if *calls != 0 {
			t.Fatalf("registry rewrite ran %d times", *calls)
		}
	})

	t.Run("read-only user config file fails before any move", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX chmod 0444 does not block owner writes on Windows or root")
		}
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		m := migrateManager(t, installs)
		cfg := "# keep\npath:\n  mode: legacy\n"
		if err := os.WriteFile(m.RuntimeEnvContext.PathMeta.User.Config, []byte(cfg), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(m.RuntimeEnvContext.PathMeta.User.Config, 0444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(m.RuntimeEnvContext.PathMeta.User.Config, 0644) })

		renames := 0
		prevRename := renameEntry
		renameEntry = func(src, dst string) error {
			renames++
			return os.Rename(src, dst)
		}
		t.Cleanup(func() { renameEntry = prevRename })
		calls := silenceInstallRootRewrite(t)

		parent := filepath.Join(root, "created-parent")
		dest := filepath.Join(parent, "moved")
		if err := m.MigrateSdkPath(dest); err == nil {
			t.Fatal("expected migration to fail when config.yaml is read-only")
		}
		if renames != 0 {
			t.Fatalf("renamed %d entries before read-only config.yaml check failed", renames)
		}
		if _, err := os.Lstat(parent); !os.IsNotExist(err) {
			t.Fatalf("destination parent was created despite read-only config.yaml: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(installs, sdk.SdkRootLockName)); !os.IsNotExist(err) {
			t.Fatalf("root lock file was created despite read-only config.yaml: %v", err)
		}
		content, err := os.ReadFile(filepath.Join(ver, "keep.txt"))
		if err != nil || string(content) != "stay" {
			t.Fatalf("source = %q, %v", content, err)
		}
		gotCfg, err := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config)
		if err != nil || string(gotCfg) != cfg {
			t.Fatalf("config = %q, %v", gotCfg, err)
		}
		if *calls != 0 {
			t.Fatalf("registry rewrite ran %d times", *calls)
		}
	})
}

func TestMigrateRollsBackWhenConfigSaveFails(t *testing.T) {
	setup := func(t *testing.T) (root, installs, ver, link string, m *Manager, calls *int) {
		t.Helper()
		root = t.TempDir()
		installs = filepath.Join(root, "cache")
		ver = writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		m = migrateManager(t, installs)
		linkDir := m.RuntimeEnvContext.PathMeta.Working.GlobalSdkDir
		if err := os.MkdirAll(linkDir, 0755); err != nil {
			t.Fatal(err)
		}
		link = filepath.Join(linkDir, "alpha")
		if err := env.CreateDirSymlink(ver, link); err != nil {
			t.Fatal(err)
		}
		calls = silenceInstallRootRewrite(t)
		return root, installs, ver, link, m, calls
	}

	assertRolledBack := func(t *testing.T, installs, ver, link, parent, dest string, calls *int) {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(ver, "keep.txt"))
		if err != nil || string(content) != "stay" {
			t.Fatalf("source = %q, %v", content, err)
		}
		if _, err := os.Lstat(dest); !os.IsNotExist(err) {
			t.Fatalf("created destination still exists: %v", err)
		}
		if _, err := os.Lstat(parent); !os.IsNotExist(err) {
			t.Fatalf("created destination parent still exists: %v", err)
		}
		gotLink, err := env.ReadDirSymlink(link)
		if err != nil {
			t.Fatalf("global link missing after rollback: %v", err)
		}
		if filepath.Clean(gotLink) != filepath.Clean(ver) &&
			(runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(gotLink), filepath.Clean(ver))) {
			t.Fatalf("global link -> %q, want %q", gotLink, ver)
		}
		if _, err := os.Lstat(filepath.Join(installs, sdk.SdkRootMigratedName)); !os.IsNotExist(err) {
			t.Fatalf("migrated marker left after failed save: %v", err)
		}
		if *calls != 0 {
			t.Fatalf("registry rewrite ran %d times", *calls)
		}
	}

	t.Run("save I/O failure rolls back moves, links, and created dirs", func(t *testing.T) {
		root, installs, ver, link, m, calls := setup(t)
		cfg := "# keep\npath:\n  mode: legacy\n"
		if err := os.WriteFile(m.RuntimeEnvContext.PathMeta.User.Config, []byte(cfg), 0644); err != nil {
			t.Fatal(err)
		}
		saveCalled := false
		prevSave := saveConfigFile
		saveConfigFile = func(*config.File) error {
			saveCalled = true
			return os.ErrPermission
		}
		t.Cleanup(func() { saveConfigFile = prevSave })

		parent := filepath.Join(root, "created-parent")
		dest := filepath.Join(parent, "moved")
		if err := m.MigrateSdkPath(dest); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("MigrateSdkPath = %v, want permission error", err)
		}
		if !saveCalled {
			t.Fatal("saveConfigFile was not called")
		}
		assertRolledBack(t, installs, ver, link, parent, dest, calls)
		gotCfg, err := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config)
		if err != nil || string(gotCfg) != cfg {
			t.Fatalf("config = %q, %v", gotCfg, err)
		}
	})

	t.Run("config rejected by file.Save rolls back moves, links, and created dirs", func(t *testing.T) {
		root, installs, ver, link, m, calls := setup(t)
		// Valid YAML so LoadFile and Set succeed, but file.Save refuses it
		// because cache.availableHookDuration does not decode as a Duration.
		cfg := "cache:\n  availableHookDuration: not-a-duration\n"
		if err := os.WriteFile(m.RuntimeEnvContext.PathMeta.User.Config, []byte(cfg), 0644); err != nil {
			t.Fatal(err)
		}

		parent := filepath.Join(root, "created-parent")
		dest := filepath.Join(parent, "moved")
		err := m.MigrateSdkPath(dest)
		if err == nil || !strings.Contains(err.Error(), "would not load") {
			t.Fatalf("MigrateSdkPath = %v, want file.Save decode refusal", err)
		}
		assertRolledBack(t, installs, ver, link, parent, dest, calls)
		gotCfg, err := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config)
		if err != nil || string(gotCfg) != cfg {
			t.Fatalf("config = %q, %v", gotCfg, err)
		}
	})
}

func TestMigrateKeepsConfigChangesMadeDuringTheMove(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	m := migrateManager(t, installs)
	configPath := m.RuntimeEnvContext.PathMeta.User.Config
	if err := os.WriteFile(configPath, []byte("path:\n  mode: baseline\n"), 0644); err != nil {
		t.Fatal(err)
	}

	wroteDuringMove := false
	prevRename := renameEntry
	renameEntry = func(src, dst string) error {
		if !wroteDuringMove {
			f, err := config.LoadFile(configPath)
			if err != nil {
				return err
			}
			if err := f.Set("path.mode", config.PathModeLegacy); err != nil {
				return err
			}
			if err := f.Save(); err != nil {
				return err
			}
			wroteDuringMove = true
		}
		return prevRename(src, dst)
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	if err := m.MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath: %v", err)
	}
	if !wroteDuringMove {
		t.Fatal("renameEntry hook did not run during migration")
	}

	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	if err := yaml.Unmarshal(content, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Path == nil || cfg.Path.Mode != config.PathModeLegacy {
		t.Fatalf("path.mode = %+v, want %q", cfg.Path, config.PathModeLegacy)
	}
	wantDest, err := filepath.Abs(dest)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage == nil || cfg.Storage.SdkPath != wantDest {
		t.Fatalf("storage.sdkPath = %+v, want %q", cfg.Storage, wantDest)
	}
}

// Point 1: across devices, no source SDK directory is removed until every SDK
// is copied and config.yaml is saved, and an in-progress marker exists in dest
// while the migration is running.
func TestMigrateKeepsSourcesUntilConfigIsSaved(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
	m := migrateManager(t, installs)
	dest := filepath.Join(root, "moved")

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })

	checkedAtSave := false
	prevSave := saveConfigFile
	saveConfigFile = func(f *config.File) error {
		checkedAtSave = true
		for _, tc := range []struct {
			name, version, want string
		}{
			{"alpha", "1.0.0", "alpha-data"},
			{"beta", "2.0.0", "beta-data"},
		} {
			srcFile := filepath.Join(installs, tc.name, "v-"+tc.version, tc.name+"-"+tc.version, "keep.txt")
			if got, err := os.ReadFile(srcFile); err != nil || string(got) != tc.want {
				t.Errorf("source %s removed before config save: %q, %v", tc.name, got, err)
			}
			dstFile := filepath.Join(dest, tc.name, "v-"+tc.version, tc.name+"-"+tc.version, "keep.txt")
			if got, err := os.ReadFile(dstFile); err != nil || string(got) != tc.want {
				t.Errorf("dest %s not copied before config save: %q, %v", tc.name, got, err)
			}
		}
		marker, found, merr := readMigratingMarker(dest)
		if merr != nil || !found {
			t.Errorf("in-progress marker missing during config save: found=%v err=%v", found, merr)
		} else {
			if len(marker.Renamed) != 0 {
				t.Errorf("in-progress marker Renamed = %v, want empty for cross-device copy", marker.Renamed)
			}
			if !slices.Equal(marker.Copied, []string{"alpha", "beta"}) {
				t.Errorf("in-progress marker Copied = %v, want [alpha beta]", marker.Copied)
			}
		}
		return prevSave(f)
	}
	t.Cleanup(func() { saveConfigFile = prevSave })
	silenceInstallRootRewrite(t)

	if err := m.MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath: %v", err)
	}
	if !checkedAtSave {
		t.Fatal("saveConfigFile hook did not run")
	}
	for _, name := range []string{"alpha", "beta"} {
		if _, err := os.Lstat(filepath.Join(installs, name)); !os.IsNotExist(err) {
			t.Fatalf("source %s still present after commit: %v", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dest, sdkRootMigratingName)); !os.IsNotExist(err) {
		t.Fatalf("in-progress marker still present after commit: %v", err)
	}
}

// Point 1: SIGINT/SIGTERM cancellation deletes partial copies in dest, removes
// the in-progress marker and created dirs, and leaves sources and config intact.
func TestMigrateUndoesPartialCopiesOnInterrupt(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
	m := migrateManager(t, installs)
	cfg := "# keep\npath:\n  mode: legacy\n"
	if err := os.WriteFile(m.RuntimeEnvContext.PathMeta.User.Config, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	prevNotify := migrateNotifyContext
	migrateNotifyContext = func() (context.Context, context.CancelFunc) {
		return ctx, cancel
	}
	t.Cleanup(func() { migrateNotifyContext = prevNotify })

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		if filepath.Base(oldPath) == "beta" {
			// Simulate SIGINT/SIGTERM arriving after alpha was copied.
			cancel()
		}
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	err := m.MigrateSdkPath(dest)
	if err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("MigrateSdkPath on interrupt = %v, want interruption error", err)
	}
	if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("created dest still exists after interrupt undo: %v", statErr)
	}
	for _, tc := range []struct {
		name, version, want string
	}{
		{"alpha", "1.0.0", "alpha-data"},
		{"beta", "2.0.0", "beta-data"},
	} {
		srcFile := filepath.Join(installs, tc.name, "v-"+tc.version, tc.name+"-"+tc.version, "keep.txt")
		if got, readErr := os.ReadFile(srcFile); readErr != nil || string(got) != tc.want {
			t.Fatalf("source %s damaged after interrupt: %q, %v", tc.name, got, readErr)
		}
	}
	if gotCfg, readErr := os.ReadFile(m.RuntimeEnvContext.PathMeta.User.Config); readErr != nil || string(gotCfg) != cfg {
		t.Fatalf("config changed after interrupt: %q, %v", gotCfg, readErr)
	}
}

// Point 1: a rerun after a killed migration recognizes the .vfox-migrating
// marker in dest and clears its leftover copies instead of failing with
// "already exists".
func TestMigrateClearsLeftoverMarkerAndCopiesOnRerun(t *testing.T) {
	t.Run("clears leftovers from same source", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "fresh-alpha")
		writeFakeSdkVersion(t, installs, "beta", "2.0.0", "fresh-beta")
		dest := filepath.Join(root, "moved")

		// Simulate partial leftovers from a SIGKILL'd run.
		staleDir := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
		if err := os.MkdirAll(staleDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(staleDir, "partial.tmp"), []byte("stale"), 0644); err != nil {
			t.Fatal(err)
		}
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{Source: resolvedSource, Copied: []string{"alpha", "beta"}}); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("rerun MigrateSdkPath with leftover marker: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(dest, sdkRootMigratingName)); !os.IsNotExist(err) {
			t.Fatalf("leftover migration marker was not cleared: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(staleDir, "partial.tmp")); !os.IsNotExist(err) {
			t.Fatalf("stale partial file survived rerun: %v", err)
		}
		for _, tc := range []struct {
			name, version, want string
		}{
			{"alpha", "1.0.0", "fresh-alpha"},
			{"beta", "2.0.0", "fresh-beta"},
		} {
			dstFile := filepath.Join(dest, tc.name, "v-"+tc.version, tc.name+"-"+tc.version, "keep.txt")
			if got, readErr := os.ReadFile(dstFile); readErr != nil || string(got) != tc.want {
				t.Fatalf("dest %s = %q, %v", tc.name, got, readErr)
			}
		}
	})

	t.Run("refuses marker left by a different source", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		otherSource := filepath.Join(root, "other-cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		if err := os.MkdirAll(otherSource, 0755); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(root, "moved")
		staleFile := filepath.Join(dest, "alpha", "keep.txt")
		if err := os.MkdirAll(filepath.Dir(staleFile), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(staleFile, []byte("from-other"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{Source: otherSource, Copied: []string{"alpha"}}); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		err := migrateManager(t, installs).MigrateSdkPath(dest)
		if err == nil || !strings.Contains(err.Error(), otherSource) {
			t.Fatalf("MigrateSdkPath with other source's marker = %v, want refusal naming %s", err, otherSource)
		}
		if got, readErr := os.ReadFile(staleFile); readErr != nil || string(got) != "from-other" {
			t.Fatalf("other source's files were removed: %q, %v", got, readErr)
		}
	})
}

// Point 3: Manager.Remove claims the installation root (root lock and migrated
// marker) before clearing global config or deleting the plugin or SDK directory.
func TestRemoveClaimsInstallRootBeforeDeletingPluginOrSdk(t *testing.T) {
	t.Run("refuses while root lock is held exclusively", func(t *testing.T) {
		f, s := setupGlobalAlphaForRemove(t)
		meta := s.Metadata()

		held, err := sdk.AcquireInstallLock(filepath.Join(f.meta.Shared.Installs, sdk.SdkRootLockName), f.meta.Shared.DirAuth())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = held.Close() }()

		err = f.Remove("alpha")
		if err == nil || !strings.Contains(err.Error(), "the installation root is locked") {
			t.Fatalf("Remove while root lock is held = %v, want root-lock refusal", err)
		}
		if _, err := os.Stat(meta.PluginInstalledPath); err != nil {
			t.Fatalf("plugin directory was deleted while root lock was held: %v", err)
		}
		if _, err := os.Stat(meta.SdkInstalledPath); err != nil {
			t.Fatalf("SDK directory was deleted while root lock was held: %v", err)
		}
		toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
		if err != nil {
			t.Fatal(err)
		}
		if ver, ok := toml.GetToolVersion("alpha"); !ok || ver != "1.0.0" {
			t.Fatalf("global version after refused Remove = (%q, %v), want (\"1.0.0\", true)", ver, ok)
		}
	})

	t.Run("refuses when root was migrated", func(t *testing.T) {
		f, s := setupGlobalAlphaForRemove(t)
		meta := s.Metadata()
		installs := f.meta.Shared.Installs
		if err := os.WriteFile(f.meta.User.Config, []byte("storage:\n  sdkPath: "+installs+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		dest := filepath.Join(filepath.Dir(installs), "moved")
		if err := f.MigrateSdkPath(dest); err != nil {
			t.Fatal(err)
		}
		// Recreate an SDK dir under the old root to verify Remove does not touch it either.
		f.install(t, "alpha", "1.0.0")

		err := f.Remove("alpha")
		if err == nil || !strings.Contains(err.Error(), dest) {
			t.Fatalf("Remove on migrated root = %v, want refusal naming %s", err, dest)
		}
		if _, err := os.Stat(meta.PluginInstalledPath); err != nil {
			t.Fatalf("plugin directory was deleted on migrated root: %v", err)
		}
		if _, err := os.Stat(meta.SdkInstalledPath); err != nil {
			t.Fatalf("SDK directory was deleted on migrated root: %v", err)
		}
	})

	t.Run("refuses removing SDK already moved by interrupted migration and allows removing SDK still in old root", func(t *testing.T) {
		stubRegistryForManagerTests(t)
		f := newManagerFixture(t)
		f.addSDK(t, "gadget")
		gizmoSdk := f.addSDK(t, "gizmo")
		widgetSdk := f.addSDK(t, "widget")
		f.install(t, "gadget", "1.0.0")
		f.install(t, "gizmo", "1.0.0")
		f.install(t, "widget", "1.0.0")
		gizmoMeta := gizmoSdk.Metadata()
		widgetMeta := widgetSdk.Metadata()

		if err := gizmoSdk.CreateSymlinksForScope("1.0.0", env.Global); err != nil {
			t.Fatalf("CreateSymlinksForScope: %v", err)
		}
		toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
		if err != nil {
			t.Fatal(err)
		}
		toml.SetTool("gizmo", "1.0.0")
		if err := toml.Save(); err != nil {
			t.Fatal(err)
		}

		// Simulate a killed same-filesystem migration that already renamed
		// gadget and gizmo into dest while leaving widget in the old root.
		installs := f.meta.Shared.Installs
		dest := filepath.Join(filepath.Dir(installs), "moved")
		if err := os.MkdirAll(dest, 0755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"gadget", "gizmo"} {
			if err := os.Rename(filepath.Join(installs, name), filepath.Join(dest, name)); err != nil {
				t.Fatal(err)
			}
		}
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{Dest: dest}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:  resolvedSource,
			Renamed: []string{"gadget", "gizmo"},
		}); err != nil {
			t.Fatal(err)
		}

		// Removing gizmo (already moved to dest) must refuse and name dest and
		// `vfox migrate <dest>`, leaving plugin, global config, and dest/gizmo intact.
		err = f.Remove("gizmo")
		if err == nil {
			t.Fatal("Remove(gizmo) succeeded after gizmo was moved by an interrupted migration, want refusal")
		}
		for _, want := range []string{dest, "vfox migrate " + dest} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Remove(gizmo) error %q does not contain %q", err.Error(), want)
			}
		}
		if _, statErr := os.Stat(gizmoMeta.PluginInstalledPath); statErr != nil {
			t.Fatalf("gizmo plugin directory was deleted despite refusal: %v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(dest, "gizmo", "v-1.0.0")); statErr != nil {
			t.Fatalf("moved gizmo installation missing in dest: %v", statErr)
		}
		toml, err = f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
		if err != nil {
			t.Fatal(err)
		}
		if ver, ok := toml.GetToolVersion("gizmo"); !ok || ver != "1.0.0" {
			t.Fatalf("global version for gizmo after refused Remove = (%q, %v), want (\"1.0.0\", true)", ver, ok)
		}

		// Removing widget (still in the old root) stays allowed while the marker exists.
		if err := f.Remove("widget"); err != nil {
			t.Fatalf("Remove(widget) while still in old root = %v, want nil", err)
		}
		if _, statErr := os.Stat(widgetMeta.PluginInstalledPath); !os.IsNotExist(statErr) {
			t.Fatalf("widget plugin directory still exists after Remove: %v", statErr)
		}
		if _, statErr := os.Stat(widgetMeta.SdkInstalledPath); !os.IsNotExist(statErr) {
			t.Fatalf("widget SDK directory still exists after Remove: %v", statErr)
		}
	})
}

// Point 4: copyEntry preserves setgid, sticky, and setuid mode bits on
// directories it creates, using Chmod after Mkdir so umask does not strip them.
func TestMigrateCrossDevicePreservesSpecialDirModeBits(t *testing.T) {
	// Verify copyMode retains all special bits independent of host filesystem/sandbox policy.
	wantAll := os.FileMode(0775) | os.ModeSetuid | os.ModeSetgid | os.ModeSticky
	if got := copyMode(os.ModeDir | wantAll); got != wantAll {
		t.Fatalf("copyMode(dir|setuid|setgid|sticky|0775) = %v (%o), want %v (%o)", got, got, wantAll, wantAll)
	}

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX special directory mode bits do not apply on Windows or root")
	}
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")

	cases := []struct {
		name string
		mode os.FileMode
		must os.FileMode
	}{
		{name: "sticky-dir", mode: 0755 | os.ModeSticky, must: os.ModeSticky},
		{name: "setgid-dir", mode: 0755 | os.ModeSetgid},
		{name: "setgid-sticky-ro-dir", mode: 0555 | os.ModeSetgid | os.ModeSticky, must: os.ModeSticky},
		{name: "setuid-dir", mode: 0755 | os.ModeSetuid},
	}
	wantModes := make(map[string]os.FileMode, len(cases))
	for _, tc := range cases {
		dir := filepath.Join(ver, tc.name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("ok"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, tc.mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
		srcInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		gotSrc := copyMode(srcInfo.Mode())
		if tc.must != 0 && gotSrc&tc.must != tc.must {
			t.Fatalf("source %s mode = %v, expected filesystem to retain %v", tc.name, gotSrc, tc.must)
		}
		wantModes[tc.name] = gotSrc
	}

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("cross-device migrate with special dir mode bits: %v", err)
	}
	movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
	for _, tc := range cases {
		movedDir := filepath.Join(movedVer, tc.name)
		t.Cleanup(func() { _ = os.Chmod(movedDir, 0755) })
		info, err := os.Stat(movedDir)
		if err != nil {
			t.Fatal(err)
		}
		got := copyMode(info.Mode())
		if want := wantModes[tc.name]; got != want {
			t.Errorf("%s mode = %v (%o), want %v (%o)", tc.name, got, got, want, want)
		}
	}
}

// Point 6: refuse destinations that are, are inside, or contain any directory
// vfox uses to hold links (global sdks, user tmp, session links, project links).
func TestMigrateRefusesLinkDirectoryDestinations(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	m := migrateManager(t, installs)
	meta := m.RuntimeEnvContext.PathMeta
	customSession := filepath.Join(root, "custom-session")
	meta.Working.SessionSdkDir = customSession
	for _, dir := range []string{meta.Working.GlobalSdkDir, meta.User.Temp, customSession, meta.Working.ProjectSdkDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	linkIntoGlobal := filepath.Join(root, "link-to-sdks")
	if err := env.CreateDirSymlink(meta.Working.GlobalSdkDir, linkIntoGlobal); err != nil {
		t.Fatal(err)
	}
	calls := silenceInstallRootRewrite(t)

	refused := []struct {
		name string
		dest string
	}{
		{"global links dir", meta.Working.GlobalSdkDir},
		{"inside global links dir", filepath.Join(meta.Working.GlobalSdkDir, "nested")},
		{"symlink into global links dir", filepath.Join(linkIntoGlobal, "nested")},
		{"user temp dir", meta.User.Temp},
		{"inside user temp dir", filepath.Join(meta.User.Temp, "nested")},
		{"session links dir", customSession},
		{"inside session links dir", filepath.Join(customSession, "nested")},
		{"project links dir", meta.Working.ProjectSdkDir},
		{"inside project links dir", filepath.Join(meta.Working.ProjectSdkDir, "nested")},
		{"vfox user home containing link dirs", meta.User.Home},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			if err := m.MigrateSdkPath(tc.dest); err == nil {
				t.Fatalf("MigrateSdkPath(%q) succeeded, want refusal", tc.dest)
			}
			if _, err := os.ReadFile(filepath.Join(ver, "keep.txt")); err != nil {
				t.Fatalf("source was touched: %v", err)
			}
			if _, err := os.Lstat(meta.User.Config); !os.IsNotExist(err) {
				t.Fatalf("config was written: %v", err)
			}
		})
	}
	if *calls != 0 {
		t.Fatalf("registry rewrite ran %d times", *calls)
	}
	if _, err := os.Lstat(filepath.Join(meta.Working.GlobalSdkDir, "nested")); !os.IsNotExist(err) {
		t.Fatalf("created directory inside global links dir: %v", err)
	}

	// A separate subdirectory inside ~/.vfox outside link directories is still allowed.
	allowed := filepath.Join(meta.User.Home, "custom-installs")
	if err := m.MigrateSdkPath(allowed); err != nil {
		t.Fatalf("MigrateSdkPath(%q) failed: %v", allowed, err)
	}
}

// Regression test for review point 1: a rerun after a killed same-filesystem
// migration must never delete an entry that was renamed into dest; if that
// entry also exists in source again (for example, after reinstalling into the
// old root), migrate refuses with a clear error and deletes nothing.
func TestMigrateRefusesRenamedEntryPresentInBothRoots(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	dest := filepath.Join(root, "moved")

	// Earlier same-FS run renamed gadget@1.0.0 into dest, then was SIGKILL'd
	// before saving config.yaml. User then installed gadget@2.0.0 into old root.
	writeFakeSdkVersion(t, dest, "gadget", "1.0.0", "only-copy-in-dest")
	writeFakeSdkVersion(t, installs, "gadget", "2.0.0", "reinstalled-in-source")
	// Also place a copied leftover in dest to confirm nothing is deleted on refusal.
	writeFakeSdkVersion(t, dest, "gizmo", "1.0.0", "copied-leftover")
	resolvedSource, _, err := resolvePath(installs)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeMigratingMarker(dest, migratingMarker{
		Source:  resolvedSource,
		Renamed: []string{"gadget"},
		Copied:  []string{"gizmo"},
	}); err != nil {
		t.Fatal(err)
	}
	silenceInstallRootRewrite(t)

	m := migrateManager(t, installs)
	err = m.MigrateSdkPath(dest)
	if err == nil {
		t.Fatal("MigrateSdkPath succeeded when a renamed entry exists in both roots, want refusal")
	}
	for _, want := range []string{
		"gadget",
		installs,
		dest,
		"gadget@2.0.0",
		"vfox uninstall gadget@2.0.0",
		filepath.Join(installs, "gadget"),
		"vfox migrate " + dest,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err.Error(), want)
		}
	}
	if got, readErr := os.ReadFile(filepath.Join(dest, "gadget", "v-1.0.0", "gadget-1.0.0", "keep.txt")); readErr != nil || string(got) != "only-copy-in-dest" {
		t.Fatalf("dest gadget was deleted or modified: %q, %v", got, readErr)
	}
	if got, readErr := os.ReadFile(filepath.Join(installs, "gadget", "v-2.0.0", "gadget-2.0.0", "keep.txt")); readErr != nil || string(got) != "reinstalled-in-source" {
		t.Fatalf("source gadget was modified: %q, %v", got, readErr)
	}
	if got, readErr := os.ReadFile(filepath.Join(dest, "gizmo", "v-1.0.0", "gizmo-1.0.0", "keep.txt")); readErr != nil || string(got) != "copied-leftover" {
		t.Fatalf("dest gizmo was deleted despite refusal: %q, %v", got, readErr)
	}
	if _, statErr := os.Lstat(m.RuntimeEnvContext.PathMeta.User.Config); !os.IsNotExist(statErr) {
		t.Fatalf("config was written despite refusal: %v", statErr)
	}
}

// Regression test for review point 1: a same-FS migration records moved entries
// under Renamed (not Copied) in .vfox-migrating while in progress.
func TestMigrateRecordsRenamedEntriesInMarker(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
	dest := filepath.Join(root, "moved")

	checked := false
	prevSave := saveConfigFile
	saveConfigFile = func(f *config.File) error {
		checked = true
		marker, found, err := readMigratingMarker(dest)
		if err != nil || !found {
			t.Errorf("in-progress marker missing: found=%v err=%v", found, err)
		} else {
			if !slices.Equal(marker.Renamed, []string{"alpha", "beta"}) {
				t.Errorf("marker.Renamed = %v, want [alpha beta]", marker.Renamed)
			}
			if len(marker.Copied) != 0 {
				t.Errorf("marker.Copied = %v, want empty", marker.Copied)
			}
		}
		return prevSave(f)
	}
	t.Cleanup(func() { saveConfigFile = prevSave })
	silenceInstallRootRewrite(t)

	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath: %v", err)
	}
	if !checked {
		t.Fatal("saveConfigFile hook did not run")
	}
}

// Regression test for review point 2a: on a rerun after a killed same-FS
// migration, absolute symlinks inside entries already renamed into dest by the
// earlier run are rewritten from the old root to dest (and restored on rollback).
func TestMigrateRewritesPayloadSymlinksInPreviouslyRenamedEntries(t *testing.T) {
	for _, tc := range []struct {
		name          string
		withRemaining bool
	}{
		{name: "with remaining source entry", withRemaining: true},
		{name: "all entries already renamed", withRemaining: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			dest := filepath.Join(root, "moved")
			if err := os.MkdirAll(installs, 0755); err != nil {
				t.Fatal(err)
			}

			// Simulate alpha already renamed into dest, with absolute symlinks
			// still pointing into the old root.
			destAlphaVer := writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha")
			destLibexec := filepath.Join(destAlphaVer, "libexec")
			if err := os.MkdirAll(destLibexec, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(destLibexec, "tool"), []byte("bin"), 0755); err != nil {
				t.Fatal(err)
			}
			oldAlphaLibexec := filepath.Join(installs, "alpha", "v-1.0.0", "alpha-1.0.0", "libexec")
			dirLink := filepath.Join(destAlphaVer, "libexec-link")
			if err := env.CreateDirSymlink(oldAlphaLibexec, dirLink); err != nil {
				t.Fatal(err)
			}
			fileLink := filepath.Join(destAlphaVer, "tool-link")
			hasFileSymlink := true
			if err := os.Symlink(filepath.Join(oldAlphaLibexec, "tool"), fileLink); err != nil {
				if runtime.GOOS == "windows" {
					hasFileSymlink = false
				} else {
					t.Fatal(err)
				}
			}

			if tc.withRemaining {
				writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta")
			}

			resolvedSource, _, err := resolvePath(installs)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeMigratingMarker(dest, migratingMarker{
				Source:  resolvedSource,
				Renamed: []string{"alpha"},
			}); err != nil {
				t.Fatal(err)
			}
			silenceInstallRootRewrite(t)

			if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
				t.Fatalf("rerun MigrateSdkPath: %v", err)
			}

			gotDir, err := env.ReadDirSymlink(dirLink)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Clean(gotDir) != filepath.Clean(destLibexec) &&
				(runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(gotDir), filepath.Clean(destLibexec))) {
				t.Fatalf("previously renamed dir link -> %q, want %q", gotDir, destLibexec)
			}
			if hasFileSymlink {
				gotFile, err := os.Readlink(fileLink)
				if err != nil {
					t.Fatal(err)
				}
				wantFile := filepath.Join(destLibexec, "tool")
				if filepath.Clean(gotFile) != filepath.Clean(wantFile) {
					t.Fatalf("previously renamed file link -> %q, want %q", gotFile, wantFile)
				}
			}
			if tc.withRemaining {
				if _, err := os.Stat(filepath.Join(dest, "beta", "v-2.0.0", "beta-2.0.0", "keep.txt")); err != nil {
					t.Fatalf("remaining beta not moved: %v", err)
				}
			}
			if _, err := os.Lstat(filepath.Join(dest, sdkRootMigratingName)); !os.IsNotExist(err) {
				t.Fatalf("marker survived successful rerun: %v", err)
			}
		})
	}

	t.Run("rollback restores previously renamed symlinks and keeps marker", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		dest := filepath.Join(root, "moved")
		writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta")
		destAlphaVer := writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha")
		oldAlphaLibexec := filepath.Join(installs, "alpha", "v-1.0.0", "alpha-1.0.0", "libexec")
		dirLink := filepath.Join(destAlphaVer, "libexec-link")
		if err := env.CreateDirSymlink(oldAlphaLibexec, dirLink); err != nil {
			t.Fatal(err)
		}
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:  resolvedSource,
			Renamed: []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		prevSave := saveConfigFile
		saveConfigFile = func(*config.File) error { return errors.New("save failed") }
		t.Cleanup(func() { saveConfigFile = prevSave })
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err == nil {
			t.Fatal("expected rerun to fail when config save fails")
		}
		gotDir, err := env.ReadDirSymlink(dirLink)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Clean(gotDir) != filepath.Clean(oldAlphaLibexec) &&
			(runtime.GOOS != "windows" || !strings.EqualFold(filepath.Clean(gotDir), filepath.Clean(oldAlphaLibexec))) {
			t.Fatalf("rolled back dir link -> %q, want %q", gotDir, oldAlphaLibexec)
		}
		if _, err := os.Stat(filepath.Join(installs, "beta", "v-2.0.0", "beta-2.0.0", "keep.txt")); err != nil {
			t.Fatalf("beta was not rolled back to source: %v", err)
		}
		marker, found, err := readMigratingMarker(dest)
		if err != nil || !found || !slices.Equal(marker.Renamed, []string{"alpha"}) {
			t.Fatalf("marker after rollback = (%+v, %v, %v), want Renamed=[alpha]", marker, found, err)
		}
	})
}

// Regression test for review point 2b: a partial copy recorded in
// .vfox-migrating is removed from dest on rerun even when its source entry has
// since been deleted (for example, after removing the plugin).
func TestMigrateRemovesCopiedLeftoverEvenWhenSourceIsGone(t *testing.T) {
	for _, withRemaining := range []bool{false, true} {
		name := "source empty"
		if withRemaining {
			name = "with other sdk in source"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			dest := filepath.Join(root, "moved")
			if err := os.MkdirAll(installs, 0755); err != nil {
				t.Fatal(err)
			}
			if withRemaining {
				writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha")
			}

			// Partial copy of gizmo left in dest from a killed cross-FS run;
			// gizmo was removed from installs afterwards.
			writeFakeSdkVersion(t, dest, "gizmo", "1.0.0", "partial-gizmo")
			resolvedSource, _, err := resolvePath(installs)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeMigratingMarker(dest, migratingMarker{
				Source: resolvedSource,
				Copied: []string{"gizmo"},
			}); err != nil {
				t.Fatal(err)
			}
			silenceInstallRootRewrite(t)

			if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
				t.Fatalf("rerun MigrateSdkPath: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(dest, "gizmo")); !os.IsNotExist(err) {
				t.Fatalf("partial copy of removed gizmo survived rerun: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(dest, sdkRootMigratingName)); !os.IsNotExist(err) {
				t.Fatalf("migration marker survived rerun: %v", err)
			}
			if withRemaining {
				if _, err := os.Stat(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")); err != nil {
					t.Fatalf("alpha not migrated: %v", err)
				}
			}
		})
	}
}

// Regression test for review point 3: cross-device copies preserve owner and
// group via Lchown on Unix for directories, files, and symlinks, and strip
// setuid/setgid when ownership cannot be preserved.
func TestMigrateCrossDevicePreservesOwnerAndDropsSetuidOnChownFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX ownership and setuid/setgid bits do not apply on Windows")
	}

	t.Run("lchowns dirs, files, and symlinks with source uid and gid before chmod", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		binDir := filepath.Join(ver, "bin")
		if err := os.MkdirAll(binDir, 0755); err != nil {
			t.Fatal(err)
		}
		prog := filepath.Join(binDir, "prog")
		if err := os.WriteFile(prog, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(prog, 0755|os.ModeSetuid); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(binDir, "prog-link")
		if err := os.Symlink("prog", link); err != nil {
			t.Fatal(err)
		}

		srcProgInfo, err := os.Lstat(prog)
		if err != nil {
			t.Fatal(err)
		}
		srcUID, srcGID, ok := ownerOf(srcProgInfo)
		if !ok {
			t.Fatal("ownerOf(prog) = false on Unix")
		}
		srcProgMode := copyMode(srcProgInfo.Mode())

		type chownCall struct {
			path     string
			uid, gid int
		}
		var calls []chownCall
		prevChown := chownEntry
		chownEntry = func(path string, uid, gid int) error {
			calls = append(calls, chownCall{path: path, uid: uid, gid: gid})
			return prevChown(path, uid, gid)
		}
		t.Cleanup(func() { chownEntry = prevChown })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath: %v", err)
		}

		movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
		movedBin := filepath.Join(movedVer, "bin")
		movedProg := filepath.Join(movedBin, "prog")
		movedLink := filepath.Join(movedBin, "prog-link")

		seen := map[string]chownCall{}
		for _, c := range calls {
			seen[c.path] = c
		}
		for kind, wantPath := range map[string]string{
			"dir":     movedBin,
			"file":    movedProg,
			"symlink": movedLink,
		} {
			got, found := seen[wantPath]
			if !found {
				t.Errorf("chownEntry was not called for %s %s", kind, wantPath)
				continue
			}
			if got.uid != srcUID || got.gid != srcGID {
				t.Errorf("chownEntry(%s) = (%d, %d), want (%d, %d)", wantPath, got.uid, got.gid, srcUID, srcGID)
			}
		}

		dstProgInfo, err := os.Lstat(movedProg)
		if err != nil {
			t.Fatal(err)
		}
		if got := copyMode(dstProgInfo.Mode()); got != srcProgMode {
			t.Errorf("copied prog mode = %v (%o), want %v (%o) (chmod must run after chown)", got, got, srcProgMode, srcProgMode)
		}
	})

	t.Run("strips setuid and setgid when chown fails", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		binDir := filepath.Join(ver, "bin")
		if err := os.MkdirAll(binDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(binDir, 0755|os.ModeSetgid|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
		prog := filepath.Join(binDir, "prog")
		if err := os.WriteFile(prog, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(prog, 0755|os.ModeSetuid|os.ModeSetgid); err != nil {
			t.Fatal(err)
		}

		prevChown := chownEntry
		chownEntry = func(string, int, int) error { return os.ErrPermission }
		t.Cleanup(func() { chownEntry = prevChown })

		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		dest := filepath.Join(root, "moved")
		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath when chown fails: %v", err)
		}

		movedVer := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
		dstProgInfo, err := os.Lstat(filepath.Join(movedVer, "bin", "prog"))
		if err != nil {
			t.Fatal(err)
		}
		if dstProgInfo.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
			t.Fatalf("copied prog kept setuid/setgid after chown failure: %v (%o)", dstProgInfo.Mode(), dstProgInfo.Mode())
		}
		if dstProgInfo.Mode().Perm() != 0755 {
			t.Fatalf("copied prog perm = %o, want 0755", dstProgInfo.Mode().Perm())
		}

		dstDirInfo, err := os.Lstat(filepath.Join(movedVer, "bin"))
		if err != nil {
			t.Fatal(err)
		}
		if dstDirInfo.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
			t.Fatalf("copied dir kept setuid/setgid after chown failure: %v (%o)", dstDirInfo.Mode(), dstDirInfo.Mode())
		}
		if dstDirInfo.Mode()&os.ModeSticky == 0 {
			t.Fatalf("copied dir lost sticky bit after chown failure: %v", dstDirInfo.Mode())
		}
	})
}

// Regression test for review point 4: ProjectSdkDir is always <cwd>/.vfox/sdks,
// so a destination equal to or containing cwd is allowed when that directory
// does not exist, while destinations that are/inside ProjectSdkDir, contain an
// existing ProjectSdkDir, or contain global/session link dirs remain refused.
func TestMigrateAllowsDestinationContainingNonexistentProjectLinkDir(t *testing.T) {
	t.Run("allows destination equal to cwd when .vfox/sdks does not exist", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		dest := filepath.Join(root, "new")
		if err := os.MkdirAll(dest, 0755); err != nil {
			t.Fatal(err)
		}
		m := migrateManager(t, installs)
		m.RuntimeEnvContext.PathMeta.Working.ProjectSdkDir = filepath.Join(dest, ".vfox", "sdks")
		silenceInstallRootRewrite(t)

		if err := m.MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath(%q) with nonexistent ProjectSdkDir: %v", dest, err)
		}
		if _, err := os.Stat(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")); err != nil {
			t.Fatalf("alpha not moved to %s: %v", dest, err)
		}
	})

	t.Run("allows destination containing cwd ancestor when .vfox/sdks does not exist", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		dest := filepath.Join(root, "third")
		work := filepath.Join(dest, "work")
		if err := os.MkdirAll(work, 0755); err != nil {
			t.Fatal(err)
		}
		m := migrateManager(t, installs)
		m.RuntimeEnvContext.PathMeta.Working.ProjectSdkDir = filepath.Join(work, ".vfox", "sdks")
		silenceInstallRootRewrite(t)

		if err := m.MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath(%q) from %q with nonexistent ProjectSdkDir: %v", dest, work, err)
		}
		if _, err := os.Stat(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")); err != nil {
			t.Fatalf("alpha not moved to %s: %v", dest, err)
		}
	})

	t.Run("still refuses destination that is/inside nonexistent ProjectSdkDir or contains existing one", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
		m := migrateManager(t, installs)
		meta := m.RuntimeEnvContext.PathMeta
		projectDir := filepath.Join(root, "proj")
		meta.Working.ProjectSdkDir = filepath.Join(projectDir, ".vfox", "sdks")
		silenceInstallRootRewrite(t)

		// Even before .vfox/sdks exists, migrating directly to or inside it is refused.
		for _, dest := range []string{meta.Working.ProjectSdkDir, filepath.Join(meta.Working.ProjectSdkDir, "nested")} {
			if err := m.MigrateSdkPath(dest); err == nil {
				t.Fatalf("MigrateSdkPath(%q) succeeded, want refusal", dest)
			}
		}
		// Global/session link dirs are still refused for contains even when absent.
		if err := m.MigrateSdkPath(meta.User.Home); err == nil {
			t.Fatalf("MigrateSdkPath(%q) containing absent GlobalSdkDir succeeded, want refusal", meta.User.Home)
		}
		// Once ProjectSdkDir exists, containing it is refused.
		if err := os.MkdirAll(meta.Working.ProjectSdkDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := m.MigrateSdkPath(projectDir); err == nil || !strings.Contains(err.Error(), "contains the project links directory") {
			t.Fatalf("MigrateSdkPath(%q) with existing ProjectSdkDir = %v, want contains refusal", projectDir, err)
		}
	})
}

// Regression tests for review point 1: the source root records the destination
// before the first entry moves, refusing any other destination while that
// record exists (naming the destination to rerun with), resuming on a rerun to
// the same destination, and clearing the record once config is committed.
func TestMigrateSourceMarkerRefusesOtherDestAndResumesSameDest(t *testing.T) {
	t.Run("writes source marker before moving the first entry and clears it on commit", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		dest := filepath.Join(root, "moved")

		checked := false
		prevRename := renameEntry
		renameEntry = func(oldPath, newPath string) error {
			if !checked {
				checked = true
				marker, found, err := readMigratingToMarker(installs)
				if err != nil || !found {
					t.Errorf("source marker before first move = (%+v, %v, %v), want present", marker, found, err)
				} else if filepath.Clean(marker.Dest) != filepath.Clean(dest) {
					t.Errorf("source marker Dest = %q, want %q", marker.Dest, dest)
				}
			}
			return prevRename(oldPath, newPath)
		}
		t.Cleanup(func() { renameEntry = prevRename })
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("MigrateSdkPath: %v", err)
		}
		if !checked {
			t.Fatal("renameEntry was never called")
		}
		if _, err := os.Lstat(filepath.Join(installs, sdkRootMigratingToName)); !os.IsNotExist(err) {
			t.Fatalf("source marker %s survived commit: %v", sdkRootMigratingToName, err)
		}
	})

	t.Run("refuses a different destination after a killed rename migration even when source is empty and resumes on same dest", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		dest := filepath.Join(root, "new")
		other := filepath.Join(root, "other")

		// Simulate a killed rename-migration from installs -> dest where the
		// only SDK entry already moved to dest, leaving installs empty except
		// for its source marker.
		if err := os.MkdirAll(installs, 0755); err != nil {
			t.Fatal(err)
		}
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha-data")
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{Dest: dest}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:  resolvedSource,
			Renamed: []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		m := migrateManager(t, installs)
		err = m.MigrateSdkPath(other)
		if err == nil || !strings.Contains(err.Error(), dest) {
			t.Fatalf("MigrateSdkPath(%q) = %v, want refusal naming %q", other, err, dest)
		}
		for _, want := range []string{filepath.Join(installs, sdkRootMigratingToName), "abandon"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("MigrateSdkPath(%q) error %q does not mention %q", other, err.Error(), want)
			}
		}
		if _, statErr := os.Lstat(other); !os.IsNotExist(statErr) {
			t.Fatalf("other dest %s was created despite refusal: %v", other, statErr)
		}
		if _, statErr := os.Lstat(m.RuntimeEnvContext.PathMeta.User.Config); !os.IsNotExist(statErr) {
			t.Fatalf("config was written despite refusal: %v", statErr)
		}
		if _, statErr := os.Lstat(filepath.Join(installs, sdkRootMigratingToName)); statErr != nil {
			t.Fatalf("source marker missing after refusal: %v", statErr)
		}

		// Rerunning with the recorded destination succeeds, commits config, and
		// clears both markers.
		if err := m.MigrateSdkPath(dest); err != nil {
			t.Fatalf("rerun MigrateSdkPath(%q): %v", dest, err)
		}
		if _, statErr := os.Lstat(filepath.Join(installs, sdkRootMigratingToName)); !os.IsNotExist(statErr) {
			t.Fatalf("source marker survived resume: %v", statErr)
		}
		if _, statErr := os.Lstat(filepath.Join(dest, sdkRootMigratingName)); !os.IsNotExist(statErr) {
			t.Fatalf("dest marker survived resume: %v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")); statErr != nil {
			t.Fatalf("alpha missing in dest after resume: %v", statErr)
		}
		gotCfg, err := config.NewConfigWithPath(m.RuntimeEnvContext.PathMeta.User.Config)
		if err != nil {
			t.Fatal(err)
		}
		if gotCfg.Storage == nil || filepath.Clean(gotCfg.Storage.SdkPath) != filepath.Clean(dest) {
			t.Fatalf("storage.sdkPath = %+v, want %q", gotCfg.Storage, dest)
		}
	})

	t.Run("refuses other dest with remaining entries and resumes via symlinked dest path", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		dest := filepath.Join(root, "new")
		other := filepath.Join(root, "other")

		writeFakeSdkVersion(t, installs, "beta", "2.0.0", "beta-data")
		writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "alpha-data")
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{Dest: dest}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{
			Source:  resolvedSource,
			Renamed: []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		m := migrateManager(t, installs)
		if err := m.MigrateSdkPath(other); err == nil || !strings.Contains(err.Error(), dest) {
			t.Fatalf("MigrateSdkPath(%q) = %v, want refusal naming %q", other, err, dest)
		}
		if _, statErr := os.Stat(filepath.Join(installs, "beta", "v-2.0.0", "beta-2.0.0", "keep.txt")); statErr != nil {
			t.Fatalf("beta did not stay in source after refusal: %v", statErr)
		}

		resumeDest := dest
		if runtime.GOOS != "windows" {
			linkDest := filepath.Join(root, "new-link")
			if err := os.Symlink(dest, linkDest); err != nil {
				t.Fatal(err)
			}
			resumeDest = linkDest
		}
		if err := m.MigrateSdkPath(resumeDest); err != nil {
			t.Fatalf("rerun MigrateSdkPath(%q): %v", resumeDest, err)
		}
		for _, sdkName := range []string{"alpha", "beta"} {
			if _, statErr := os.Stat(filepath.Join(dest, sdkName)); statErr != nil {
				t.Fatalf("%s missing in dest after resume: %v", sdkName, statErr)
			}
		}
		if _, statErr := os.Lstat(filepath.Join(installs, sdkRootMigratingToName)); !os.IsNotExist(statErr) {
			t.Fatalf("source marker survived resume: %v", statErr)
		}
	})

	t.Run("rollback clears source marker on fresh run and keeps it when entries remain in dest", func(t *testing.T) {
		// Fresh migration failing at saveConfigFile must clear the source marker.
		root1 := t.TempDir()
		installs1 := filepath.Join(root1, "cache")
		writeFakeSdkVersion(t, installs1, "alpha", "1.0.0", "alpha-data")
		dest1 := filepath.Join(root1, "first")
		other1 := filepath.Join(root1, "second")

		prevSave := saveConfigFile
		saveConfigFile = func(*config.File) error { return errors.New("save failed") }
		silenceInstallRootRewrite(t)
		if err := migrateManager(t, installs1).MigrateSdkPath(dest1); err == nil {
			saveConfigFile = prevSave
			t.Fatal("expected fresh migration to fail on saveConfigFile")
		}
		saveConfigFile = prevSave

		if _, err := os.Lstat(filepath.Join(installs1, sdkRootMigratingToName)); !os.IsNotExist(err) {
			t.Fatalf("source marker survived clean rollback: %v", err)
		}
		if err := migrateManager(t, installs1).MigrateSdkPath(other1); err != nil {
			t.Fatalf("MigrateSdkPath(%q) after clean rollback: %v", other1, err)
		}

		// Resumed migration with previously-renamed entries failing at
		// saveConfigFile must keep the source marker so another destination is
		// still refused.
		root2 := t.TempDir()
		installs2 := filepath.Join(root2, "cache")
		dest2 := filepath.Join(root2, "first")
		other2 := filepath.Join(root2, "second")
		writeFakeSdkVersion(t, installs2, "beta", "2.0.0", "beta-data")
		writeFakeSdkVersion(t, dest2, "alpha", "1.0.0", "alpha-data")
		resolvedSource2, _, err := resolvePath(installs2)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs2, migratingToMarker{Dest: dest2}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest2, migratingMarker{
			Source:  resolvedSource2,
			Renamed: []string{"alpha"},
		}); err != nil {
			t.Fatal(err)
		}

		saveConfigFile = func(*config.File) error { return errors.New("save failed") }
		if err := migrateManager(t, installs2).MigrateSdkPath(dest2); err == nil {
			saveConfigFile = prevSave
			t.Fatal("expected resumed migration to fail on saveConfigFile")
		}
		saveConfigFile = prevSave

		if err := migrateManager(t, installs2).MigrateSdkPath(other2); err == nil || !strings.Contains(err.Error(), dest2) {
			t.Fatalf("MigrateSdkPath(%q) after resumed rollback = %v, want refusal naming %q", other2, err, dest2)
		}
	})
}

// Regression test for review point 3 (cross-platform): cross-device copies
// preserve modification and access times on regular files (including read-only
// files) and directories (set after copying children).
func TestMigrateCrossDevicePreservesModificationAndAccessTimes(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
	subDir := filepath.Join(ver, "nested")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	regFile := filepath.Join(subDir, "regular.txt")
	if err := os.WriteFile(regFile, []byte("regular"), 0644); err != nil {
		t.Fatal(err)
	}
	roFile := filepath.Join(subDir, "readonly.txt")
	if err := os.WriteFile(roFile, []byte("readonly"), 0644); err != nil {
		t.Fatal(err)
	}

	regAtime := time.Date(2022, 5, 10, 9, 8, 7, 0, time.UTC)
	regMtime := time.Date(2022, 5, 10, 11, 22, 33, 0, time.UTC)
	roAtime := time.Date(2021, 4, 9, 6, 5, 4, 0, time.UTC)
	roMtime := time.Date(2021, 4, 9, 8, 7, 6, 0, time.UTC)
	dirAtime := time.Date(2020, 3, 8, 2, 3, 4, 0, time.UTC)
	dirMtime := time.Date(2020, 3, 8, 5, 4, 3, 0, time.UTC)

	if err := os.Chtimes(regFile, regAtime, regMtime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(roFile, roAtime, roMtime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roFile, 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roFile, 0644) })
	// Set directory times last so they reflect a known past timestamp before copy.
	if err := os.Chtimes(subDir, dirAtime, dirMtime); err != nil {
		t.Fatal(err)
	}

	prevRename := renameEntry
	renameEntry = func(oldPath, newPath string) error {
		return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: syscall.EXDEV}
	}
	t.Cleanup(func() { renameEntry = prevRename })
	silenceInstallRootRewrite(t)

	dest := filepath.Join(root, "moved")
	if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
		t.Fatalf("MigrateSdkPath: %v", err)
	}

	movedSub := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "nested")
	movedReg := filepath.Join(movedSub, "regular.txt")
	movedRO := filepath.Join(movedSub, "readonly.txt")
	t.Cleanup(func() { _ = os.Chmod(movedRO, 0644) })

	for _, tc := range []struct {
		name      string
		path      string
		wantAtime time.Time
		wantMtime time.Time
	}{
		{name: "regular file", path: movedReg, wantAtime: regAtime, wantMtime: regMtime},
		{name: "read-only file", path: movedRO, wantAtime: roAtime, wantMtime: roMtime},
		{name: "nested dir", path: movedSub, wantAtime: dirAtime, wantMtime: dirMtime},
	} {
		info, err := os.Lstat(tc.path)
		if err != nil {
			t.Fatalf("Lstat(%s): %v", tc.name, err)
		}
		if gotMtime := info.ModTime().UTC().Truncate(time.Second); !gotMtime.Equal(tc.wantMtime) {
			t.Errorf("%s mtime = %v, want %v", tc.name, gotMtime, tc.wantMtime)
		}
		if gotAtime := fileAtime(info).UTC().Truncate(time.Second); !gotAtime.Equal(tc.wantAtime) {
			t.Errorf("%s atime = %v, want %v", tc.name, gotAtime, tc.wantAtime)
		}
	}
}

// Regression test for review point 4: leftover temporary marker files
// (.vfox-migrating-NNNN / .vfox-migrating-to-NNNN) are removed from source and
// dest on a rerun, and skipped when listing a root for entries not managed by
// vfox so migrating to a new destination is not refused.
func TestMigrateCleansAndSkipsLeftoverMigratingTempFiles(t *testing.T) {
	t.Run("removes leftover temp marker files from source and dest on rerun", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		dest := filepath.Join(root, "moved")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		if err := os.MkdirAll(dest, 0755); err != nil {
			t.Fatal(err)
		}
		resolvedSource, _, err := resolvePath(installs)
		if err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingToMarker(installs, migratingToMarker{Dest: dest}); err != nil {
			t.Fatal(err)
		}
		if err := writeMigratingMarker(dest, migratingMarker{Source: resolvedSource}); err != nil {
			t.Fatal(err)
		}
		srcTemp := filepath.Join(installs, ".vfox-migrating-to-12345")
		dstTemp := filepath.Join(dest, ".vfox-migrating-67890")
		if err := os.WriteFile(srcTemp, []byte("{partial"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dstTemp, []byte("{partial"), 0600); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, installs).MigrateSdkPath(dest); err != nil {
			t.Fatalf("rerun MigrateSdkPath: %v", err)
		}
		for _, p := range []string{srcTemp, dstTemp} {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Fatalf("leftover temp marker %s survived rerun: %v", p, err)
			}
		}
	})

	t.Run("skips leftover temp marker files when migrating root to a new destination", func(t *testing.T) {
		root := t.TempDir()
		rootB := filepath.Join(root, "b")
		rootC := filepath.Join(root, "c")
		writeFakeSdkVersion(t, rootB, "alpha", "1.0.0", "alpha-data")

		// Leftovers from an earlier killed migration from a -> b (or b -> elsewhere).
		tempDestMarker := filepath.Join(rootB, ".vfox-migrating-98765")
		tempSrcMarker := filepath.Join(rootB, ".vfox-migrating-to-54321")
		if err := os.WriteFile(tempDestMarker, []byte("{partial"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tempSrcMarker, []byte("{partial"), 0600); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		if err := migrateManager(t, rootB).MigrateSdkPath(rootC); err != nil {
			t.Fatalf("MigrateSdkPath(%q) with leftover temp marker files: %v", rootC, err)
		}
		if _, err := os.Stat(filepath.Join(rootC, "alpha", "v-1.0.0", "alpha-1.0.0", "keep.txt")); err != nil {
			t.Fatalf("alpha not moved to %s: %v", rootC, err)
		}
		for _, p := range []string{
			tempDestMarker,
			tempSrcMarker,
			filepath.Join(rootC, ".vfox-migrating-98765"),
			filepath.Join(rootC, ".vfox-migrating-to-54321"),
		} {
			if _, err := os.Lstat(p); !os.IsNotExist(err) {
				t.Fatalf("temp marker %s should not exist after migration: %v", p, err)
			}
		}
	})

	t.Run("still refuses non-regular entries with migrating temp prefix", func(t *testing.T) {
		root := t.TempDir()
		installs := filepath.Join(root, "cache")
		writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "alpha-data")
		if err := os.MkdirAll(filepath.Join(installs, ".vfox-migrating-userdir"), 0755); err != nil {
			t.Fatal(err)
		}
		silenceInstallRootRewrite(t)

		err := migrateManager(t, installs).MigrateSdkPath(filepath.Join(root, "moved"))
		if err == nil || !strings.Contains(err.Error(), ".vfox-migrating-userdir") {
			t.Fatalf("MigrateSdkPath with directory .vfox-migrating-userdir = %v, want unmanaged entry refusal", err)
		}
	})
}

func TestFormatMigrateValidateError(t *testing.T) {
	cases := []struct {
		name     string
		dest     string
		probeDir string
		err      error
		want     string
	}{
		{
			name:     "unwritable ancestor for nonexistent destination",
			dest:     "/nonexistent/dir/x",
			probeDir: "/",
			err:      &fs.PathError{Op: "open", Path: "/.vfox-write-check-123", Err: syscall.EACCES},
			want:     "cannot create /nonexistent/dir/x: / is not writable (" + syscall.EACCES.Error() + ")",
		},
		{
			name:     "unwritable existing destination",
			dest:     "/ro-dest",
			probeDir: "/ro-dest",
			err:      &fs.PathError{Op: "open", Path: "/ro-dest/.vfox-write-check-999", Err: fs.ErrPermission},
			want:     "/ro-dest is not writable (permission denied)",
		},
		{
			name:     "other path error on ancestor",
			dest:     "/mnt/x",
			probeDir: "/mnt",
			err:      &fs.PathError{Op: "open", Path: "/mnt/.vfox-write-check-1", Err: syscall.EROFS},
			want:     "cannot create /mnt/x: " + syscall.EROFS.Error(),
		},
		{
			name:     "other path error on destination",
			dest:     "/ro-dest",
			probeDir: "/ro-dest",
			err:      &fs.PathError{Op: "open", Path: "/ro-dest/.vfox-write-check-1", Err: syscall.EROFS},
			want:     "/ro-dest: " + syscall.EROFS.Error(),
		},
		{
			name:     "non-path error kept as is",
			dest:     "/some/file",
			probeDir: "/some/file",
			err:      errors.New("/some/file is not a directory"),
			want:     "/some/file is not a directory",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatMigrateValidateError(tc.dest, tc.probeDir, tc.err)
			if got == nil {
				t.Fatal("expected error, got nil")
			}
			if strings.Contains(got.Error(), ".vfox-write-check-") {
				t.Fatalf("error leaked probe filename: %q", got.Error())
			}
			if got.Error() != tc.want {
				t.Fatalf("got %q, want %q", got.Error(), tc.want)
			}
		})
	}
}

// The last step of migrate waits for a command that is changing config.yaml,
// such as `vfox config`, and keeps its change. The test is that command: it loads
// the file, and saves it once migrate had the time to do so as well.
func TestCommitSdkPathWaitsForAChangeOfTheConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	dest := t.TempDir()
	lock, err := config.LockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := config.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	committed := make(chan error, 1)
	go func() { committed <- commitSdkPath(path, dest) }()
	select {
	case err := <-committed:
		t.Errorf("commitSdkPath returned (%v) while another command was changing the config", err)
		committed <- err
	case <-time.After(300 * time.Millisecond):
	}

	if err := file.Set("path.mode", "legacy"); err != nil {
		t.Fatal(err)
	}
	if err := file.Save(); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-committed; err != nil {
		t.Fatal(err)
	}
	saved, err := config.LoadConfigWithFallback(path, path)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Storage.SdkPath != dest {
		t.Errorf("storage.sdkPath = %q, want %q", saved.Storage.SdkPath, dest)
	}
	if saved.Path == nil || saved.Path.Mode != "legacy" {
		t.Errorf("path = %+v, want the mode that the other command set", saved.Path)
	}
}

func TestMigratePostMigrateNeverRunsOnConfigRollback(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	ver := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "stay")
	m := migrateManager(t, installs)
	plugins := filepath.Join(root, "plugins")
	m.RuntimeEnvContext.PathMeta.Shared.Plugins = plugins
	m.RuntimeEnvContext.UserConfig = config.DefaultConfig.Clone()
	pluginDir := filepath.Join(plugins, "alpha")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	hook := `PLUGIN={name="alpha",version="1.0.0",description="test"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:PostMigrate(ctx)
  local f=assert(io.open(ctx.rootPath.."/called","w"))
  assert(f:close())
end
`
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(hook), 0644); err != nil {
		t.Fatal(err)
	}
	prevSave := saveConfigFile
	saveConfigFile = func(*config.File) error { return os.ErrPermission }
	t.Cleanup(func() { saveConfigFile = prevSave })
	silenceInstallRootRewrite(t)
	dest := filepath.Join(root, "moved")
	if err := m.MigrateSdkPath(dest); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("migration error = %v; expected save failure", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(ver), "called")); !os.IsNotExist(err) {
		t.Fatalf("hook ran despite rollback: %v", err)
	}
	if _, err := os.Stat(ver); err != nil {
		t.Fatalf("source was not restored: %v", err)
	}
}

// A resumed migration must repair versions already renamed by an interrupted
// run as well as versions still in the source. Do not repair unrelated entries.
func TestMigratePostMigrateRepairsPreviouslyRenamedEntries(t *testing.T) {
	for _, withRemaining := range []bool{false, true} {
		t.Run(fmt.Sprintf("remaining=%t", withRemaining), func(t *testing.T) {
			root := t.TempDir()
			installs := filepath.Join(root, "cache")
			dest := filepath.Join(root, "moved")
			original := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "original")
			if err := os.MkdirAll(dest, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(installs, "alpha"), filepath.Join(dest, "alpha")); err != nil {
				t.Fatal(err)
			}
			if withRemaining {
				writeFakeSdkVersion(t, installs, "beta", "2.0.0", "remaining")
			}
			unrelated := writeFakeSdkVersion(t, dest, "plain", "3.0.0", "unrelated")
			m := migrateManager(t, installs)
			plugins := filepath.Join(root, "plugins")
			m.RuntimeEnvContext.PathMeta.Shared.Plugins = plugins
			m.RuntimeEnvContext.UserConfig = config.DefaultConfig.Clone()
			for _, name := range []string{"alpha", "beta", "plain"} {
				pluginDir := filepath.Join(plugins, name)
				if err := os.MkdirAll(pluginDir, 0755); err != nil {
					t.Fatal(err)
				}
				hook := fmt.Sprintf(`PLUGIN={name=%q,version="1.0.0",description="test"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:PostMigrate(ctx)
  local f=assert(io.open(ctx.rootPath.."/called","a"))
  assert(f:write(ctx.oldRootPath.."\n"))
  assert(f:close())
end
`, name)
				if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(hook), 0644); err != nil {
					t.Fatal(err)
				}
			}
			resolvedSource, _, err := resolvePath(installs)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeMigratingMarker(dest, migratingMarker{Source: resolvedSource, Renamed: []string{"alpha"}}); err != nil {
				t.Fatal(err)
			}
			silenceInstallRootRewrite(t)
			if err := m.MigrateSdkPath(dest); err != nil {
				t.Fatal(err)
			}
			assertCall := func(name, version, oldVersionRoot string) {
				t.Helper()
				got, err := os.ReadFile(filepath.Join(dest, name, "v-"+version, "called"))
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != oldVersionRoot+"\n" {
					t.Fatalf("hook for %s called with %q, want exactly %q", name, got, oldVersionRoot+"\n")
				}
			}
			assertCall("alpha", "1.0.0", filepath.Dir(original))
			if withRemaining {
				assertCall("beta", "2.0.0", filepath.Join(installs, "beta", "v-2.0.0"))
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(unrelated), "called")); !os.IsNotExist(err) {
				t.Fatalf("unrelated SDK repaired: %v", err)
			}
		})
	}
}

// Exercise the manager's actual pre-move snapshot and previous-installation
// handling in its own package, in addition to the CLI regressions.
func TestMigrateFingerprintsAndPreviousInstallation(t *testing.T) {
	root := t.TempDir()
	installs := filepath.Join(root, "cache")
	dest := filepath.Join(root, "moved")
	old := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "original")
	previous := writeFakeSdkVersion(t, installs, "alpha", "2.0.0", "previous")
	m := migrateManager(t, installs)
	plugins := filepath.Join(root, "plugins")
	m.RuntimeEnvContext.PathMeta.Shared.Plugins = plugins
	m.RuntimeEnvContext.UserConfig = config.DefaultConfig.Clone()
	dir := filepath.Join(plugins, "alpha")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	hook := `PLUGIN={name="alpha",version="1.0.0",description="test"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:Fingerprint(ctx)
  local f=assert(io.open(ctx.path.."/keep.txt","r"))
  local fact=f:read("*a")
  f:close()
  return {facts={launcher=fact}}
end
function PLUGIN:PostMigrate(ctx)
  local item=ctx.sdkInfo.alpha
  local f=assert(io.open(item.path.."/keep.txt","w"))
  assert(f:write("repaired"))
  assert(f:close())
end
`
	if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(hook), 0644); err != nil {
		t.Fatal(err)
	}
	for _, main := range []string{old, previous} {
		fact, err := os.ReadFile(filepath.Join(main, "keep.txt"))
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(filepath.Dir(main))
		receipt := map[string]any{"schema": 1, "sdk": "alpha", "version": strings.TrimPrefix(name, "v-"), "origin": "installed", "facts": map[string]string{"launcher": string(fact)}}
		data, err := json.Marshal(receipt)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(main), ".vfox-receipt.json"), data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	prevDir := filepath.Dir(previous)
	if err := os.Rename(prevDir, filepath.Join(filepath.Dir(prevDir), ".v-2.0.0.previous")); err != nil {
		t.Fatal(err)
	}
	snapshots := m.migrationFingerprints(dest)
	if snapshots[filepath.Join("alpha", "v-1.0.0")] == nil {
		t.Fatal("source fingerprint not captured")
	}
	silenceInstallRootRewrite(t)
	if err := m.MigrateSdkPath(dest); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.0.0", "2.0.0"} {
		main := filepath.Join(dest, "alpha", "v-"+v, "alpha-"+v)
		content, err := os.ReadFile(filepath.Join(main, "keep.txt"))
		if err != nil || string(content) != "repaired" {
			t.Fatalf("%s not repaired: %s %v", v, content, err)
		}
		data, err := os.ReadFile(filepath.Join(filepath.Dir(main), ".vfox-receipt.json"))
		if err != nil {
			t.Fatal(err)
		}
		var receipt struct {
			Facts map[string]string `json:"facts"`
		}
		if err := json.Unmarshal(data, &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.Facts["launcher"] != "repaired" {
			t.Fatalf("%s receipt not refreshed: %v", v, receipt)
		}
	}
}

// A replacement can have the same receipt but different facts. Only the facts
// of the installation that actually moves may be used to refresh its receipt.
func TestMigrateRechecksFingerprintAfterRootLock(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replace bool
		want    string
	}{
		{name: "unchanged installation", want: "repaired"},
		{name: "replacement with identical receipt", replace: true, want: "original"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			installs, dest := filepath.Join(root, "cache"), filepath.Join(root, "moved")
			main := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "original")
			pkg := filepath.Dir(main)
			receipt := []byte(`{"schema":1,"sdk":"alpha","version":"1.0.0","origin":"installed","facts":{"launcher":"original"}}`)
			if err := os.WriteFile(filepath.Join(pkg, ".vfox-receipt.json"), receipt, 0644); err != nil {
				t.Fatal(err)
			}
			m := migrateManager(t, installs)
			plugins := filepath.Join(root, "plugins")
			m.RuntimeEnvContext.PathMeta.Shared.Plugins = plugins
			m.RuntimeEnvContext.UserConfig = config.DefaultConfig.Clone()
			dir := filepath.Join(plugins, "alpha")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			hook := `PLUGIN={name="alpha",version="1.0.0",description="test"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:Fingerprint(ctx)
  local f=assert(io.open(ctx.path.."/keep.txt","r"))
  local fact=f:read("*a")
  f:close()
  return {facts={launcher=fact}}
end
function PLUGIN:PostMigrate(ctx)
  local f=assert(io.open(ctx.sdkInfo.alpha.path.."/keep.txt","w"))
  assert(f:write("repaired"))
  assert(f:close())
end
`
			if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(hook), 0644); err != nil {
				t.Fatal(err)
			}
			if tc.replace {
				previous := afterMigrateRootLock
				afterMigrateRootLock = func() {
					// Keep the old directory alive so the filesystem cannot reuse
					// its identity for the replacement installed at the same path.
					if err := os.Rename(pkg, filepath.Join(root, "replaced")); err != nil {
						t.Fatal(err)
					}
					writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "preexisting drift")
					if err := os.WriteFile(filepath.Join(pkg, ".vfox-receipt.json"), receipt, 0644); err != nil {
						t.Fatal(err)
					}
				}
				t.Cleanup(func() { afterMigrateRootLock = previous })
			}
			silenceInstallRootRewrite(t)
			if err := m.MigrateSdkPath(dest); err != nil {
				t.Fatal(err)
			}
			moved := filepath.Join(dest, "alpha", "v-1.0.0")
			if got, err := os.ReadFile(filepath.Join(moved, "alpha-1.0.0", "keep.txt")); err != nil || string(got) != "repaired" {
				t.Fatalf("hook did not repair the moved installation: %q, %v", got, err)
			}
			data, err := os.ReadFile(filepath.Join(moved, ".vfox-receipt.json"))
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Facts map[string]string `json:"facts"`
			}
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if got.Facts["launcher"] != tc.want {
				t.Fatalf("receipt launcher = %q, want %q", got.Facts["launcher"], tc.want)
			}
			t.Logf("repaired runtime; receipt launcher = %q", got.Facts["launcher"])
		})
	}
}
func TestMigrateSnapshotDoesNotIdentifyReplacementDirectory(t *testing.T) {
	dest := t.TempDir()
	main := writeFakeSdkVersion(t, dest, "alpha", "1.0.0", "original")
	pkg := filepath.Dir(main)
	outcome := collectMigratedVersions(dest, dest, []string{"alpha"}, true)
	if len(outcome.sdks) != 1 || len(outcome.sdks[0].versions) != 1 {
		t.Fatal("missing version snapshot")
	}
	if err := os.Rename(pkg, pkg+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(pkg, 0755); err != nil {
		t.Fatal(err)
	}
	replacement, err := os.Lstat(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(outcome.sdks[0].versions[0].info, replacement) {
		t.Fatal("replacement directory matched original snapshot")
	}
}

// Without Fingerprint, recovery is deferred until after the move. This also
// exercises the manager package's version.previous branch directly.
func TestMigratePostMigrateWithoutFingerprintRecoversPrevious(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprintf("partial=%t", partial), func(t *testing.T) {
			root := t.TempDir()
			installs, dest := filepath.Join(root, "cache"), filepath.Join(root, "moved")
			old := writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "previous")
			versionDir := filepath.Dir(old)
			sdkDir := filepath.Dir(versionDir)
			previous := filepath.Join(sdkDir, ".v-1.0.0.previous")
			if err := os.Rename(versionDir, previous); err != nil {
				t.Fatal(err)
			}
			if partial {
				writeFakeSdkVersion(t, installs, "alpha", "1.0.0", "partial")
				if err := os.WriteFile(filepath.Join(sdkDir, ".v-1.0.0.installing"), nil, 0644); err != nil {
					t.Fatal(err)
				}
			}
			m := migrateManager(t, installs)
			plugins := filepath.Join(root, "plugins")
			m.RuntimeEnvContext.PathMeta.Shared.Plugins = plugins
			m.RuntimeEnvContext.UserConfig = config.DefaultConfig.Clone()
			pluginDir := filepath.Join(plugins, "alpha")
			if err := os.MkdirAll(pluginDir, 0755); err != nil {
				t.Fatal(err)
			}
			hook := `PLUGIN={name="alpha",version="1.0.0",description="test"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:PostMigrate(ctx)
  local path=ctx.sdkInfo.alpha.path.."/keep.txt"
  local f=assert(io.open(path,"r"))
  assert(f:read("*a")=="previous")
  assert(f:close())
  f=assert(io.open(path,"w"))
  assert(f:write("repaired"))
  assert(f:close())
end
`
			if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(hook), 0644); err != nil {
				t.Fatal(err)
			}
			silenceInstallRootRewrite(t)
			if err := m.MigrateSdkPath(dest); err != nil {
				t.Fatal(err)
			}
			newSDK := filepath.Join(dest, "alpha")
			got, err := os.ReadFile(filepath.Join(newSDK, "v-1.0.0", "alpha-1.0.0", "keep.txt"))
			if err != nil || string(got) != "repaired" {
				t.Fatalf("previous installation was not restored and repaired: %q, %v", got, err)
			}
			for _, name := range []string{".v-1.0.0.previous", ".v-1.0.0.installing"} {
				if _, err := os.Lstat(filepath.Join(newSDK, name)); !os.IsNotExist(err) {
					t.Errorf("%s still exists or cannot be inspected: %v", name, err)
				}
			}
		})
	}
}
