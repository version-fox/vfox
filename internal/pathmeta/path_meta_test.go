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

package pathmeta

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/shared/logger"
)

func TestIsVfoxRelatedPath(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{
			name:     "absolute path with .vfox directory",
			path:     "/home/user/project/.vfox/sdks/nodejs/bin",
			expected: true,
		},
		{
			name:     "absolute path with .version-fox directory",
			path:     "/home/user/project/.version-fox/sdks/nodejs/bin",
			expected: true,
		},
		{
			name:     "relative path with .vfox directory",
			path:     "project/.vfox/sdks/nodejs/bin",
			expected: true,
		},
		{
			name:     "absolute path without .vfox",
			path:     "/usr/local/bin",
			expected: false,
		},
		{
			name:     "path with similar but not .vfox name",
			path:     "/home/user/project/myvfox/bin",
			expected: false,
		},
		{
			name:     "path ending with .vfox",
			path:     "/home/user/project/.vfox",
			expected: true,
		},
		{
			name:     "path starting with .vfox",
			path:     ".vfox/sdks/nodejs/bin",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsVfoxRelatedPath(tt.path)
			if result != tt.expected {
				t.Errorf("IsVfoxRelatedPath(%q) = %v, want %v", tt.path, result, tt.expected)
			}
		})
	}
}

func TestIsVfoxRelatedPath_Windows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Skipping Windows-specific test on non-Windows platform")
	}

	tests := []struct {
		name     string
		path     string
		expected bool
	}{
		{
			name:     "Windows path with .vfox directory",
			path:     "C:\\Users\\user\\project\\.vfox\\sdks\\nodejs\\bin",
			expected: true,
		},
		{
			name:     "Windows path without .vfox",
			path:     "C:\\Program Files\\Nodejs",
			expected: false,
		},
		{
			name:     "Windows path with .version-fox",
			path:     "C:\\Users\\user\\project\\.version-fox\\sdks",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsVfoxRelatedPath(tt.path)
			if result != tt.expected {
				t.Errorf("IsVfoxRelatedPath(%q) = %v, want %v", tt.path, result, tt.expected)
			}
		})
	}
}

func TestContainsPathSegment(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		part     string
		expected bool
	}{
		{
			name:     "path contains segment",
			path:     "/home/user/.vfox/sdks",
			part:     ".vfox",
			expected: true,
		},
		{
			name:     "path does not contain segment",
			path:     "/home/user/project/sdks",
			part:     ".vfox",
			expected: false,
		},
		{
			name:     "exact match",
			path:     ".vfox",
			part:     ".vfox",
			expected: true,
		},
		{
			name:     "relative path contains segment",
			path:     "project/.vfox/sdks",
			part:     ".vfox",
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := containsPathSegment(tt.path, tt.part)
			if result != tt.expected {
				t.Errorf("containsPathSegment(%q, %q) = %v, want %v", tt.path, tt.part, result, tt.expected)
			}
		})
	}
}

func TestApplyStoragePath(t *testing.T) {
	// Create a temporary directory for testing
	tmpDir := t.TempDir()

	// Create a PathMeta instance with default paths
	meta := &PathMeta{
		Shared: SharedPaths{
			Root:     tmpDir,
			Installs: filepath.Join(tmpDir, "default", "cache"),
		},
	}

	t.Run("Empty storage path does not change Installs", func(t *testing.T) {
		originalInstalls := meta.Shared.Installs
		err := meta.ApplyStoragePath("")
		if err != nil {
			t.Errorf("ApplyStoragePath with empty path should not error: %v", err)
		}
		if meta.Shared.Installs != originalInstalls {
			t.Errorf("Installs path changed when it shouldn't: got %q, want %q", meta.Shared.Installs, originalInstalls)
		}
	})

	t.Run("Valid storage path updates Installs", func(t *testing.T) {
		customPath := filepath.Join(tmpDir, "custom")

		// Now test ApplyStoragePath
		err := meta.ApplyStoragePath(customPath)
		if err != nil {
			t.Errorf("ApplyStoragePath with valid path should not error: %v", err)
		}
		expectedPath := customPath
		if meta.Shared.Installs != expectedPath {
			t.Errorf("Installs path not updated correctly: got %q, want %q", meta.Shared.Installs, expectedPath)
		}
	})
}

func TestSameDirForNonexistentPaths(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")

	meta := ReadPathMeta(home, "", root, 42)
	if meta.Shared.Separate {
		t.Fatal("a missing default shared root was detected as separate from the missing user root")
	}

	parent := filepath.Join(root, "parent")
	if err := os.MkdirAll(parent, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(parent, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if !sameDir(filepath.Join(parent, "new", "..", "new"), filepath.Join(link, "new/")) {
		t.Fatal("equivalent missing paths through a symlink and trailing separator were not recognized")
	}
	if sameDir(filepath.Join(root, "one"), filepath.Join(root, "two")) {
		t.Fatal("different missing directories were detected as the same directory")
	}
}

func TestSameDirCaseInsensitivePathsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows path comparison")
	}
	root := t.TempDir()
	path := filepath.Join(root, "Shared", "Root")
	if !sameDir(path, filepath.Join(root, "shared", "root")) {
		t.Fatal("case-insensitive equivalent missing paths were not recognized")
	}
}

func TestApplyStoragePathRejectsNonAbsoluteWithoutSideEffects(t *testing.T) {
	for _, storagePath := range []string{"sdks", "./sdks", "../sdks", "~/vfox-sdks", "~", "C:sdks"} {
		t.Run(storagePath, func(t *testing.T) {
			cwd := t.TempDir()
			t.Chdir(cwd)
			original := filepath.Join(t.TempDir(), "default-installs")
			meta := &PathMeta{
				Shared: SharedPaths{
					Root:     t.TempDir(),
					Installs: original,
				},
			}

			err := meta.ApplyStoragePath(storagePath)
			if err == nil || err.Error() != "storage.sdkPath must be an absolute path" {
				t.Fatalf("ApplyStoragePath(%q) = %v, want %q", storagePath, err, "storage.sdkPath must be an absolute path")
			}
			if meta.Shared.Installs != original {
				t.Fatalf("Installs = %q, want it unchanged at %q", meta.Shared.Installs, original)
			}
			entries, err := os.ReadDir(cwd)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("ApplyStoragePath(%q) created entries in the working directory: %v", storagePath, entries)
			}
		})
	}
}

func TestNewPathMetaSharedDirectories(t *testing.T) {
	t.Run("creates immediate shared subdirs only when shared root already exists", func(t *testing.T) {
		root := t.TempDir()
		existingRoot := filepath.Join(root, "existing")
		if err := os.MkdirAll(existingRoot, 0755); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(filepath.Join(root, "home"), existingRoot, root, 4242)
		for _, dir := range []string{meta.Shared.Installs, meta.Shared.Plugins} {
			info, statErr := os.Stat(dir)
			if statErr != nil || !info.IsDir() {
				t.Fatalf("expected directory %q to exist under existing root (stat err=%v)", dir, statErr)
			}
		}
	})

	t.Run("does not log failures at debug level when shared subdirectories already exist", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		existingRoot := filepath.Join(root, "existing")
		for _, dir := range []string{
			filepath.Join(existingRoot, installedDirPrefix),
			filepath.Join(existingRoot, pluginDirPrefix),
		} {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv(HookCurTmpPath, t.TempDir())

		logger.SetLevel(logger.DebugLevel)
		t.Cleanup(func() { logger.SetLevel(logger.InfoLevel) })

		origStdout := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		NewPathMeta(home, existingRoot, root, 4242)
		_ = w.Close()
		os.Stdout = origStdout

		var out bytes.Buffer
		_, _ = io.Copy(&out, r)
		_ = r.Close()

		if strings.Contains(out.String(), "failed") {
			t.Fatalf("unexpected failure log at debug level when shared subdirs exist: %q", out.String())
		}
	})

	t.Run("does not log shared directory failure at debug level when shared root does not exist", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		missingShared := filepath.Join(root, "no-such-dir", "vfox-home")
		t.Setenv(HookCurTmpPath, t.TempDir())

		logger.SetLevel(logger.DebugLevel)
		t.Cleanup(func() { logger.SetLevel(logger.InfoLevel) })

		origStdout, origStderr := os.Stdout, os.Stderr
		rOut, wOut, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		rErr, wErr, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout, os.Stderr = wOut, wErr
		NewPathMeta(home, missingShared, root, 4242)
		_ = wOut.Close()
		_ = wErr.Close()
		os.Stdout, os.Stderr = origStdout, origStderr

		var out, errBuf bytes.Buffer
		_, _ = io.Copy(&out, rOut)
		_, _ = io.Copy(&errBuf, rErr)
		_ = rOut.Close()
		_ = rErr.Close()

		if errBuf.Len() != 0 {
			t.Fatalf("NewPathMeta wrote unexpected stderr at debug level: %q", errBuf.String())
		}
		if strings.Contains(out.String(), "create shared directory") || strings.Contains(out.String(), "failed") {
			t.Fatalf("unexpected failure log at debug level for missing Shared.Root: %q", out.String())
		}
		if _, statErr := os.Stat(filepath.Join(root, "no-such-dir")); !os.IsNotExist(statErr) {
			t.Fatalf("expected missing Shared.Root parent not to be created, stat err = %v", statErr)
		}
	})

	t.Run("does not create missing shared root or parent trees on read paths", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			rel       []string
			checkPath string
		}{
			{name: "missing directory", rel: []string{"vfox-home"}, checkPath: "vfox-home"},
			{name: "missing parent directories", rel: []string{"no-such-dir", "vfox-home"}, checkPath: "no-such-dir"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				shared := filepath.Join(append([]string{root}, tc.rel...)...)

				meta := NewPathMeta(filepath.Join(root, "home"), shared, root, 4242)
				if meta == nil || meta.Shared.Root != shared {
					t.Fatalf("unexpected PathMeta: %+v", meta)
				}
				if _, statErr := os.Stat(filepath.Join(root, tc.checkPath)); !os.IsNotExist(statErr) {
					t.Fatalf("expected %q not to be created on read path, stat err = %v", tc.checkPath, statErr)
				}
			})
		}
	})

	t.Run("keeps stdout and stderr clean on normal runs and logs diagnostics only at debug level", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			blockTemp   bool
			activated   bool
			failExe     bool
			wantDebug   string
			wantInitErr bool
		}{
			{name: "blocked GlobalSdkDir and missing SharedRoot", wantDebug: "create global sdk dir failed:", wantInitErr: true},
			{name: "blocked session temp directory", blockTemp: true, wantDebug: "create temp dir failed:", wantInitErr: true},
			{name: "blocked session temp directory in activated shell", blockTemp: true, activated: true, wantDebug: "create temp dir failed:", wantInitErr: true},
			{name: "executable lookup failure", failExe: true, wantDebug: "get executable path failed:", wantInitErr: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				home := filepath.Join(root, "home")
				userVfox := filepath.Join(home, ".vfox")
				if err := os.MkdirAll(userVfox, 0755); err != nil {
					t.Fatal(err)
				}
				if tc.failExe {
					origExe := Executable
					Executable = func() (string, error) {
						return "", errors.New("readlink /proc/self/exe: no such file or directory")
					}
					t.Cleanup(func() { Executable = origExe })
				}
				// Block GlobalSdkDir and SharedRoot parent with regular files so directory creation fails.
				if err := os.WriteFile(filepath.Join(userVfox, "sdks"), []byte("file"), 0644); err != nil {
					t.Fatal(err)
				}
				if tc.blockTemp {
					if err := os.WriteFile(filepath.Join(userVfox, "tmp"), []byte("file"), 0644); err != nil {
						t.Fatal(err)
					}
					if tc.activated {
						t.Setenv(HookCurTmpPath, filepath.Join(userVfox, "tmp", "20261124-4242"))
					} else {
						t.Setenv(HookCurTmpPath, "")
					}
				} else {
					t.Setenv(HookCurTmpPath, t.TempDir())
				}
				blocker := filepath.Join(root, "not-a-dir")
				if err := os.WriteFile(blocker, []byte("file"), 0644); err != nil {
					t.Fatal(err)
				}
				shared := filepath.Join(blocker, "vfox-home")

				captureNewPathMeta := func(level logger.LoggerLevel) (meta *PathMeta, stdout, stderr string) {
					logger.SetLevel(level)
					t.Cleanup(func() { logger.SetLevel(logger.InfoLevel) })

					origStdout, origStderr := os.Stdout, os.Stderr
					rOut, wOut, err := os.Pipe()
					if err != nil {
						t.Fatal(err)
					}
					rErr, wErr, err := os.Pipe()
					if err != nil {
						t.Fatal(err)
					}
					os.Stdout, os.Stderr = wOut, wErr
					meta = NewPathMeta(home, shared, root, 4242)
					_ = wOut.Close()
					_ = wErr.Close()
					os.Stdout, os.Stderr = origStdout, origStderr

					var out, errBuf bytes.Buffer
					_, _ = io.Copy(&out, rOut)
					_, _ = io.Copy(&errBuf, rErr)
					_ = rOut.Close()
					_ = rErr.Close()
					return meta, out.String(), errBuf.String()
				}

				meta, outNormal, errNormal := captureNewPathMeta(logger.InfoLevel)
				if meta == nil || meta.Shared.Root != shared {
					t.Fatalf("unexpected PathMeta: %+v", meta)
				}
				if tc.failExe && meta.Executable != "" {
					t.Fatalf("expected empty Executable on error, got %q", meta.Executable)
				}
				if tc.wantInitErr && len(meta.InitErrors) == 0 {
					t.Fatalf("expected InitErrors to record %s", tc.name)
				}
				if outNormal != "" {
					t.Fatalf("NewPathMeta wrote to stdout at InfoLevel: %q", outNormal)
				}
				if errNormal != "" {
					t.Fatalf("NewPathMeta wrote to stderr at InfoLevel: %q", errNormal)
				}

				_, outDebug, errDebug := captureNewPathMeta(logger.DebugLevel)
				if outDebug != "" {
					t.Fatalf("NewPathMeta wrote unexpected stdout at DebugLevel: %q", outDebug)
				}
				if !strings.Contains(errDebug, tc.wantDebug) {
					t.Fatalf("NewPathMeta debug output = %q, want substring %q", errDebug, tc.wantDebug)
				}
				if tc.blockTemp && strings.Count(errDebug, tc.wantDebug) != 1 {
					t.Fatalf("NewPathMeta logged duplicate temp dir failure at DebugLevel: %q", errDebug)
				}
				if strings.Contains(errDebug, "create shared directory") {
					t.Fatalf("NewPathMeta logged shared directory failure when Shared.Root does not exist: %q", errDebug)
				}
			})
		}
	})

	t.Run("does not record InitErrors when shared root is read-only and plugin dir is missing", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
		}
		root := t.TempDir()
		home := filepath.Join(root, "home")
		userVfox := filepath.Join(home, ".vfox")
		if err := os.MkdirAll(userVfox, 0755); err != nil {
			t.Fatal(err)
		}
		shared := filepath.Join(root, "shared")
		if err := os.MkdirAll(filepath.Join(shared, installedDirPrefix), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(shared, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(shared, 0755) })
		t.Setenv(HookCurTmpPath, t.TempDir())

		meta := NewPathMeta(home, shared, root, 4242)
		if len(meta.InitErrors) != 0 {
			t.Fatalf("expected no InitErrors on read-only shared root without plugin/, got %+v", meta.InitErrors)
		}
		if _, err := os.Stat(meta.Shared.Plugins); !os.IsNotExist(err) {
			t.Fatalf("expected missing %q not to be created on read-only root, stat err = %v", meta.Shared.Plugins, err)
		}
	})
}

func TestNewPathMetaLegacyUserDir(t *testing.T) {
	t.Run("uses .vfox when neither directory exists", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		if err := os.MkdirAll(home, 0755); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		want := filepath.Join(home, vfoxDirPrefix)
		if meta.User.Home != want {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, want)
		}
	})

	t.Run("uses .vfox when only .vfox exists", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		vfoxDir := filepath.Join(home, vfoxDirPrefix)
		if err := os.MkdirAll(filepath.Join(vfoxDir, pluginDirPrefix), 0755); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		if meta.User.Home != vfoxDir {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, vfoxDir)
		}
	})

	t.Run("ignores empty .version-fox and keeps .vfox", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		vfoxDir := filepath.Join(home, vfoxDirPrefix)
		legacyDir := filepath.Join(home, oldVfoxDirPrefix)
		if err := os.MkdirAll(filepath.Join(vfoxDir, pluginDirPrefix), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(legacyDir, 0755); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		if meta.User.Home != vfoxDir {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, vfoxDir)
		}
		if entries, err := os.ReadDir(legacyDir); err != nil || len(entries) != 0 {
			t.Fatalf("expected empty legacy dir to remain untouched, entries=%v err=%v", entries, err)
		}
	})

	t.Run("ignores .version-fox containing only plugin cache", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		legacyCache := filepath.Join(home, oldVfoxDirPrefix, installedDirPrefix)
		if err := os.MkdirAll(legacyCache, 0755); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		want := filepath.Join(home, vfoxDirPrefix)
		if meta.User.Home != want {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, want)
		}
	})

	expectedLegacyEntries := []struct {
		name  string
		isDir bool
	}{
		{name: "plugin", isDir: true},
		{name: "temp", isDir: true},
		{name: "tmp", isDir: true},
		{name: "sdks", isDir: true},
		{name: "config.yaml", isDir: false},
		{name: "projects", isDir: false},
		{name: ".vfox.toml", isDir: false},
		{name: "vfox.toml", isDir: false},
		{name: ".tool-versions", isDir: false},
	}

	for _, entry := range expectedLegacyEntries {
		t.Run("uses .version-fox when it contains "+entry.name, func(t *testing.T) {
			root := t.TempDir()
			home := filepath.Join(root, "home")
			legacyDir := filepath.Join(home, oldVfoxDirPrefix)
			if err := os.MkdirAll(legacyDir, 0755); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(legacyDir, entry.name)
			if entry.isDir {
				if err := os.MkdirAll(target, 0755); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(target, []byte{}, 0644); err != nil {
					t.Fatal(err)
				}
			}
			meta := NewPathMeta(home, "", root, 1234)
			if meta.User.Home != legacyDir {
				t.Fatalf("User.Home = %q, want %q", meta.User.Home, legacyDir)
			}
		})
	}

	t.Run("prefers .version-fox when both .version-fox and .vfox have entries", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		legacyDir := filepath.Join(home, oldVfoxDirPrefix)
		modernDir := filepath.Join(home, vfoxDirPrefix)
		if err := os.MkdirAll(legacyDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(modernDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(legacyDir, "vfox.toml"), []byte{}, 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(modernDir, "config.yaml"), []byte{}, 0644); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		if meta.User.Home != legacyDir {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, legacyDir)
		}
	})

	t.Run("preserves .version-fox when directory search permission is denied", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("chmod 0600 does not block directory traversal on Windows or as root")
		}
		root := t.TempDir()
		home := filepath.Join(root, "home")
		legacyDir := filepath.Join(home, oldVfoxDirPrefix)
		if err := os.MkdirAll(legacyDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(legacyDir, 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(legacyDir, 0755)
		})
		meta := NewPathMeta(home, "", root, 1234)
		if meta.User.Home != legacyDir {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, legacyDir)
		}
	})

	t.Run("ignores .version-fox when it is a self-referencing symlink", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		if err := os.MkdirAll(home, 0755); err != nil {
			t.Fatal(err)
		}
		legacyDir := filepath.Join(home, oldVfoxDirPrefix)
		if err := os.Symlink(legacyDir, legacyDir); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		want := filepath.Join(home, vfoxDirPrefix)
		if meta.User.Home != want {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, want)
		}
	})

	t.Run("ignores .version-fox when it is a regular file", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		if err := os.MkdirAll(home, 0755); err != nil {
			t.Fatal(err)
		}
		legacyPath := filepath.Join(home, oldVfoxDirPrefix)
		if err := os.WriteFile(legacyPath, []byte("not a dir"), 0644); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		want := filepath.Join(home, vfoxDirPrefix)
		if meta.User.Home != want {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, want)
		}
	})

	t.Run("follows .version-fox symlink to directory containing entries", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		target := filepath.Join(root, "dotfiles-vfox")
		if err := os.MkdirAll(home, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(target, pluginDirPrefix), 0755); err != nil {
			t.Fatal(err)
		}
		legacyDir := filepath.Join(home, oldVfoxDirPrefix)
		if err := os.Symlink(target, legacyDir); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		if meta.User.Home != legacyDir {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, legacyDir)
		}
	})

	t.Run("keeps empty .version-fox stable when configured as shared root", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		legacyDir := filepath.Join(home, oldVfoxDirPrefix)
		if err := os.MkdirAll(legacyDir, 0755); err != nil {
			t.Fatal(err)
		}
		first := NewPathMeta(home, legacyDir, root, 1234)
		second := NewPathMeta(home, legacyDir, root, 1234)
		if first.User.Home != legacyDir {
			t.Fatalf("first User.Home = %q, want %q", first.User.Home, legacyDir)
		}
		if second.User.Home != first.User.Home {
			t.Fatalf("second User.Home = %q, want %q", second.User.Home, first.User.Home)
		}
	})

	t.Run("ignores .version-fox whose only entry is a link to nothing", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		legacyDir := filepath.Join(home, oldVfoxDirPrefix)
		if err := os.MkdirAll(legacyDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(legacyDir, symlinkSdkDirPrefix)); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		meta := NewPathMeta(home, "", root, 1234)
		want := filepath.Join(home, vfoxDirPrefix)
		if meta.User.Home != want {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, want)
		}
	})

	t.Run("ignores an empty .version-fox when the shared root is another directory", func(t *testing.T) {
		root := t.TempDir()
		home := filepath.Join(root, "home")
		shared := filepath.Join(root, "shared")
		if err := os.MkdirAll(filepath.Join(home, oldVfoxDirPrefix), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(shared, 0755); err != nil {
			t.Fatal(err)
		}
		meta := NewPathMeta(home, shared, root, 1234)
		want := filepath.Join(home, vfoxDirPrefix)
		if meta.User.Home != want {
			t.Fatalf("User.Home = %q, want %q", meta.User.Home, want)
		}
	})
}
