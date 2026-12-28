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
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/sdk"
)

// Note: In these tests, Manager instances are created without explicitly
// initializing the mu field. This is intentional and valid in Go, as the
// zero-value of sync.RWMutex is ready to use.

// TestLookupSdk_ConcurrentAccess tests that concurrent calls to LookupSdk
// do not cause race conditions or panics
func TestLookupSdk_ConcurrentAccess(t *testing.T) {
	// Create a temporary directory structure for testing
	tmpDir := t.TempDir()
	userHome := filepath.Join(tmpDir, "user_home")
	vfoxHome := filepath.Join(tmpDir, "vfox_home")
	currentDir := tmpDir

	// Create necessary directories
	os.MkdirAll(userHome, 0755)
	os.MkdirAll(vfoxHome, 0755)

	// Create PathMeta
	meta := pathmeta.NewPathMeta(userHome, vfoxHome, currentDir, 12345)

	// Create plugins directory
	pluginsDir := meta.Shared.Plugins
	os.MkdirAll(pluginsDir, 0755)

	// Create Manager
	manager := &Manager{
		RuntimeEnvContext: &env.RuntimeEnvContext{
			UserConfig:        &config.Config{},
			CurrentWorkingDir: currentDir,
			PathMeta:          meta,
			RuntimeVersion:    "test",
		},
		openSdks: make(map[string]sdk.Sdk),
	}

	// Test concurrent access with non-existent SDK
	// This should not cause race conditions or panics
	const numGoroutines = 10
	var wg sync.WaitGroup
	wg.Add(numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			defer wg.Done()
			// Try to lookup a non-existent SDK
			_, err := manager.LookupSdk("nonexistent")
			// We expect an error since the SDK doesn't exist
			if err == nil {
				t.Errorf("Expected error for non-existent SDK, got nil")
			}
		}(i)
	}

	wg.Wait()
}

// TestLookupSdk_ConcurrentCacheHits tests that concurrent cache hits
// do not cause race conditions
func TestLookupSdk_ConcurrentCacheHits(t *testing.T) {
	// Create a temporary directory structure for testing
	tmpDir := t.TempDir()
	userHome := filepath.Join(tmpDir, "user_home")
	vfoxHome := filepath.Join(tmpDir, "vfox_home")
	currentDir := tmpDir

	// Create necessary directories
	os.MkdirAll(userHome, 0755)
	os.MkdirAll(vfoxHome, 0755)

	// Create PathMeta
	meta := pathmeta.NewPathMeta(userHome, vfoxHome, currentDir, 12345)

	// Create Manager
	manager := &Manager{
		RuntimeEnvContext: &env.RuntimeEnvContext{
			UserConfig:        &config.Config{},
			CurrentWorkingDir: currentDir,
			PathMeta:          meta,
			RuntimeVersion:    "test",
		},
		openSdks: make(map[string]sdk.Sdk),
	}

	// Pre-populate the cache with a nil SDK (for testing purposes)
	// In real usage, this would be a valid SDK object
	// Use proper locking to avoid race conditions in the test itself
	manager.mu.Lock()
	manager.openSdks["test"] = nil
	manager.mu.Unlock()

	// Test concurrent cache reads
	const numGoroutines = 20
	var wg sync.WaitGroup
	wg.Add(numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			defer wg.Done()
			// Try to lookup the cached SDK. An error is expected since we
			// stored nil, but it must not panic or race.
			_, _ = manager.LookupSdk("test")
		}(i)
	}

	wg.Wait()
}

// TestLoadAllSdk_NoRaceCondition verifies that LoadAllSdk
// can safely populate the cache
func TestLoadAllSdk_NoRaceCondition(t *testing.T) {
	// Create a temporary directory structure for testing
	tmpDir := t.TempDir()
	userHome := filepath.Join(tmpDir, "user_home")
	vfoxHome := filepath.Join(tmpDir, "vfox_home")
	currentDir := tmpDir

	// Create necessary directories
	os.MkdirAll(userHome, 0755)
	os.MkdirAll(vfoxHome, 0755)

	// Create PathMeta
	meta := pathmeta.NewPathMeta(userHome, vfoxHome, currentDir, 12345)

	// Create plugins directory
	pluginsDir := meta.Shared.Plugins
	os.MkdirAll(pluginsDir, 0755)

	// Create Manager
	manager := &Manager{
		RuntimeEnvContext: &env.RuntimeEnvContext{
			UserConfig:        &config.Config{},
			CurrentWorkingDir: currentDir,
			PathMeta:          meta,
			RuntimeVersion:    "test",
		},
		openSdks: make(map[string]sdk.Sdk),
	}

	// Call LoadAllSdk (will return empty list but shouldn't panic)
	sdks, err := manager.LoadAllSdk()
	if err != nil {
		t.Fatalf("LoadAllSdk failed: %v", err)
	}

	// Should return empty list for empty plugins directory
	if len(sdks) != 0 {
		t.Errorf("Expected 0 SDKs, got %d", len(sdks))
	}
}

// TestClose_NoRaceCondition verifies that Close
// can safely iterate over the cache
func TestClose_NoRaceCondition(t *testing.T) {
	// Create a temporary directory structure for testing
	tmpDir := t.TempDir()
	userHome := filepath.Join(tmpDir, "user_home")
	vfoxHome := filepath.Join(tmpDir, "vfox_home")
	currentDir := tmpDir

	// Create necessary directories
	os.MkdirAll(userHome, 0755)
	os.MkdirAll(vfoxHome, 0755)

	// Create PathMeta
	meta := pathmeta.NewPathMeta(userHome, vfoxHome, currentDir, 12345)

	// Create Manager
	manager := &Manager{
		RuntimeEnvContext: &env.RuntimeEnvContext{
			UserConfig:        &config.Config{},
			CurrentWorkingDir: currentDir,
			PathMeta:          meta,
			RuntimeVersion:    "test",
		},
		openSdks: make(map[string]sdk.Sdk),
	}

	// Call Close (should not panic even with empty cache)
	manager.Close()
}

// TestLookupSdk_SimulateActivateScenario simulates the exact scenario from activate.go
// where multiple goroutines lookup different SDKs concurrently
func TestLookupSdk_SimulateActivateScenario(t *testing.T) {
	// Create a temporary directory structure for testing
	tmpDir := t.TempDir()
	userHome := filepath.Join(tmpDir, "user_home")
	vfoxHome := filepath.Join(tmpDir, "vfox_home")
	currentDir := tmpDir

	// Create necessary directories
	os.MkdirAll(userHome, 0755)
	os.MkdirAll(vfoxHome, 0755)

	// Create PathMeta
	meta := pathmeta.NewPathMeta(userHome, vfoxHome, currentDir, 12345)

	// Create plugins directory
	pluginsDir := meta.Shared.Plugins
	os.MkdirAll(pluginsDir, 0755)

	// Create Manager
	manager := &Manager{
		RuntimeEnvContext: &env.RuntimeEnvContext{
			UserConfig:        &config.Config{},
			CurrentWorkingDir: currentDir,
			PathMeta:          meta,
			RuntimeVersion:    "test",
		},
		openSdks: make(map[string]sdk.Sdk),
	}

	// Simulate the activate.go scenario with multiple SDKs being looked up concurrently
	// This is what was causing the concurrent map writes error
	sdkNames := []string{"nodejs", "python", "java", "go", "ruby", "rust"}

	var wg sync.WaitGroup
	wg.Add(len(sdkNames))

	for _, sdkName := range sdkNames {
		sdkName := sdkName // Capture loop variable
		go func() {
			defer wg.Done()
			// Each goroutine tries to lookup a different SDK
			// This simulates the errgroup in activate.go
			_, err := manager.LookupSdk(sdkName)
			// We expect errors since these SDKs don't exist
			// But we should not panic or race
			if err == nil {
				t.Errorf("Expected error for non-existent SDK %s, got nil", sdkName)
			}
		}()
	}

	wg.Wait()
}

func TestDownloadPluginRejectsUnexpectedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html>refused</html>"))
	}))
	defer srv.Close()

	userTemp := t.TempDir()
	pluginsDir := t.TempDir()
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: userTemp},
			Shared: pathmeta.SharedPaths{Plugins: pluginsDir},
		},
	}}

	if _, err := m.downloadPlugin(srv.URL + "/plugin.zip"); err == nil || !strings.Contains(err.Error(), "unexpected HTTP status 403 Forbidden") {
		t.Fatalf("downloadPlugin() error = %v, want unexpected HTTP status 403 Forbidden", err)
	}

	for name, dir := range map[string]string{"plugins": pluginsDir, "temp": userTemp} {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil && !os.IsNotExist(readErr) {
			t.Fatalf("read %s dir: %v", name, readErr)
		}
		if len(entries) != 0 {
			t.Fatalf("downloadPlugin() left %d file(s) in %s dir for an HTTP 403 response, want none", len(entries), name)
		}
	}
}

func TestDownloadPluginKeepsNotFoundMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: t.TempDir()},
			Shared: pathmeta.SharedPaths{Plugins: t.TempDir()},
		},
	}}

	if _, err := m.downloadPlugin(srv.URL + "/plugin.zip"); err == nil || !strings.Contains(err.Error(), "plugin not found") {
		t.Fatalf("downloadPlugin() error = %v, want plugin not found", err)
	}
}

func TestDownloadPluginNotFoundRedactsPassword(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: t.TempDir()},
			Shared: pathmeta.SharedPaths{Plugins: t.TempDir()},
		},
	}}

	u, err := url.Parse(srv.URL + "/plugin.zip")
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	u.User = url.UserPassword("user", "s3cret")

	_, err = m.downloadPlugin(u.String())
	if err == nil || !strings.Contains(err.Error(), "plugin not found") {
		t.Fatalf("downloadPlugin() error = %v, want plugin not found", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("downloadPlugin() error = %v, want the URL password redacted", err)
	}
	if !strings.Contains(err.Error(), "user:xxxxx@") {
		t.Fatalf("downloadPlugin() error = %v, want the redacted userinfo in the URL", err)
	}
}

func TestFetchPluginManifestRedactsConnectionError(t *testing.T) {
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
	}}

	_, err := m.fetchPluginManifest("http://user:s3cret@127.0.0.1:1/manifest.json?token=abc123")
	if err == nil {
		t.Fatal("fetchPluginManifest() error = nil, want a connection error")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("fetchPluginManifest() error = %q, want the password and the query token redacted", msg)
	}
	if !strings.Contains(msg, "user:xxxxx@") || !strings.Contains(msg, "token=xxxxx") {
		t.Fatalf("fetchPluginManifest() error = %q, want the redacted userinfo and query", msg)
	}
}

func TestDownloadPluginRedactsRequestError(t *testing.T) {
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: t.TempDir()},
			Shared: pathmeta.SharedPaths{Plugins: t.TempDir()},
		},
	}}

	_, err := m.downloadPlugin("http://user:Zq9%ss@127.0.0.1/plugin.zip")
	if err == nil {
		t.Fatal("downloadPlugin() error = nil, want a parse error")
	}
	if msg := err.Error(); strings.Contains(msg, "Zq9") || strings.Contains(msg, "%ss") {
		t.Fatalf("downloadPlugin() error = %q, want the rejected URL credentials hidden", msg)
	}
}

func TestDownloadPluginRedactsConnectionError(t *testing.T) {
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: t.TempDir()},
			Shared: pathmeta.SharedPaths{Plugins: t.TempDir()},
		},
	}}

	_, err := m.downloadPlugin("http://user:s3cret@127.0.0.1:1/plugin.zip?token=abc123")
	if err == nil {
		t.Fatal("downloadPlugin() error = nil, want a connection error")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("downloadPlugin() error = %q, want the password and the query token redacted", msg)
	}
}

func TestAvailableRedactsConnectionError(t *testing.T) {
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{
			Proxy:    config.EmptyProxy,
			Registry: &config.Registry{Address: "http://user:s3cret@127.0.0.1:1/registry?token=abc123"},
		},
	}}

	_, err := m.Available()
	if err == nil {
		t.Fatal("Available() error = nil, want a connection error")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("Available() error = %q, want the registry credentials redacted", msg)
	}
}

func TestInstallPluginToTempRedactsUnsupportedExtension(t *testing.T) {
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
	}}

	_, err := m.installPluginToTemp("http://user:s3cret@example.com/plugin.txt?token=abc123")
	if err == nil {
		t.Fatal("installPluginToTemp() error = nil, want an unsupported type error")
	}
	msg := err.Error()
	if strings.Contains(msg, "s3cret") || strings.Contains(msg, "abc123") {
		t.Fatalf("installPluginToTemp() error = %q, want the password and the query token redacted", msg)
	}
	if !strings.Contains(msg, "token=xxxxx") {
		t.Fatalf("installPluginToTemp() error = %q, want the masked query in the extension", msg)
	}
}

func TestDownloadPluginNamesFileFromURLPath(t *testing.T) {
	const body = "plugin bytes"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: t.TempDir()},
			Shared: pathmeta.SharedPaths{Plugins: t.TempDir()},
		},
	}}

	// The saved name has to end with the extension the whole URL was accepted
	// by: the base of the URL path does not, so the name falls back to
	// "plugin" plus the extension.
	path, err := m.downloadPlugin(srv.URL + "/dl?token=abc123&file=plugin.zip")
	if err != nil {
		t.Fatalf("downloadPlugin() error = %v", err)
	}
	if base := filepath.Base(path); base != "plugin.zip" {
		t.Fatalf("downloadPlugin() file name = %q, want plugin.zip", base)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != body {
		t.Fatalf("downloaded content = %q, err = %v", got, err)
	}

	// A URL whose path has no file name falls back to "plugin" plus the extension.
	path, err = m.downloadPlugin(srv.URL + "/?file=plugin.zip")
	if err != nil {
		t.Fatalf("downloadPlugin() error = %v", err)
	}
	if base := filepath.Base(path); base != "plugin.zip" {
		t.Fatalf("downloadPlugin() file name = %q, want plugin.zip", base)
	}
}

func TestDownloadPluginKeepsBackslashPathsInDownloadTempDir(t *testing.T) {
	const body = "plugin bytes"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	userTemp := t.TempDir()
	plugins := t.TempDir()
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: userTemp},
			Shared: pathmeta.SharedPaths{Plugins: plugins},
		},
	}}

	// A backslash in the URL path, literal or as %5C, must resolve to the
	// trailing path segment so the download stays inside the private directory
	// with a plain filename across Windows and POSIX.
	for _, p := range []string{"/..\\evil.zip", "/..%5Cevil.zip", "/sub/..%5C..%5Cevil.zip"} {
		saved, err := m.downloadPlugin(srv.URL + p)
		if err != nil {
			t.Fatalf("downloadPlugin(%q) error = %v", p, err)
		}
		if filepath.Dir(filepath.Dir(saved)) != userTemp || filepath.Base(saved) != "evil.zip" {
			t.Fatalf("downloadPlugin() saved %q, want a file inside a direct subdir of %q", saved, userTemp)
		}
		_ = os.RemoveAll(filepath.Dir(saved))
	}
}

func TestDownloadPluginSanitizesInvalidFilenameCharacters(t *testing.T) {
	const body = "plugin bytes"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	userTemp := t.TempDir()
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: userTemp},
			Shared: pathmeta.SharedPaths{Plugins: t.TempDir()},
		},
	}}

	for _, p := range []string{
		"/a%3Fb.zip",
		"/a%22b.zip",
		"/a%3Ab.zip",
		"/a%3Cb.zip",
		"/a%3Eb.zip",
		"/a%7Cb.zip",
		"/a%2Ab.zip",
		"/a%0Ab.zip",
		"/a%7Fb.zip",
	} {
		saved, err := m.downloadPlugin(srv.URL + p)
		if err != nil {
			t.Fatalf("downloadPlugin(%q) error = %v", p, err)
		}
		if filepath.Dir(filepath.Dir(saved)) != userTemp || filepath.Base(saved) != "plugin.zip" {
			t.Fatalf("downloadPlugin(%q) saved %q, want plugin.zip inside %q", p, saved, userTemp)
		}
		_ = os.RemoveAll(filepath.Dir(saved))
	}
}

func TestAddFromMirroredManifest(t *testing.T) {
	var (
		mu              sync.Mutex
		mirrorPaths     []string
		thirdPartyPaths []string
		registryPaths   []string
	)
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		mirrorPaths = append(mirrorPaths, r.URL.Path)
		mu.Unlock()
		if r.URL.Path != "/plugins/demo.lua" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, updateTestPlugin, "1.0.0", "")
	}))
	defer mirror.Close()

	thirdParty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		thirdPartyPaths = append(thirdPartyPaths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/plugins/other.lua":
			fmt.Fprintf(w, fixturePlugin, "other", "")
		case "/plugins/explicit.lua":
			fmt.Fprintf(w, fixturePlugin, "explicit", "")
		default:
			http.NotFound(w, r)
		}
	}))
	defer thirdParty.Close()

	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		registryPaths = append(registryPaths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/demo.json":
			fmt.Fprint(w, `{"name":"demo","downloadUrl":"https://github.com/plugins/demo.lua"}`)
		case "/other.json":
			fmt.Fprintf(w, `{"name":"other","downloadUrl":%q}`, thirdParty.URL+"/plugins/other.lua")
		default:
			http.NotFound(w, r)
		}
	}))
	defer registry.Close()

	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		Proxy:    config.EmptyProxy,
		Registry: &config.Registry{Address: registry.URL},
		GitHub:   &config.GitHub{BaseURL: mirror.URL},
	}

	if err := f.Add("demo", "", ""); err != nil {
		t.Fatalf("Add(demo) error = %v", err)
	}
	if err := f.Add("other", "", ""); err != nil {
		t.Fatalf("Add(other) error = %v", err)
	}
	if err := f.Add("explicit", thirdParty.URL+"/plugins/explicit.lua", ""); err != nil {
		t.Fatalf("Add(explicit) error = %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(registryPaths, ","); got != "/demo.json,/other.json" {
		t.Fatalf("registry requests = %q, want /demo.json,/other.json", got)
	}
	if got := strings.Join(mirrorPaths, ","); got != "/plugins/demo.lua" {
		t.Fatalf("mirror requests = %q, want /plugins/demo.lua", got)
	}
	if got := strings.Join(thirdPartyPaths, ","); got != "/plugins/other.lua,/plugins/explicit.lua" {
		t.Fatalf("third-party requests = %q, want /plugins/other.lua,/plugins/explicit.lua", got)
	}
}

func TestEnsureManageableDir(t *testing.T) {
	t.Run("creates missing parents and removes probe file", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "missing", "plugin")
		if err := ensureManageableDir(target); err != nil {
			t.Fatalf("ensureManageableDir(%q) error = %v", target, err)
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			t.Fatalf("ReadDir(%q) error = %v", target, err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected %q to be empty after probe cleanup, got %d entries", target, len(entries))
		}
	})

	t.Run("fails when a regular file blocks directory creation", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("file"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := ensureManageableDir(filepath.Join(blocker, "plugin")); err == nil {
			t.Fatal("expected error when parent is a regular file")
		}
	})

	t.Run("fails when existing directory is read-only", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
		}
		dir := filepath.Join(t.TempDir(), "plugin")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

		if err := ensureManageableDir(dir); err == nil {
			t.Fatal("expected error when directory is 0555")
		}
	})

	t.Run("fails when existing directory is not readable", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX chmod 0311 does not block reads on Windows or root")
		}
		dir := filepath.Join(t.TempDir(), "plugin")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0311); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

		err := ensureManageableDir(dir)
		if err == nil {
			t.Fatal("expected error when directory is 0311")
		}
		var notReadable *dirNotReadableError
		if !errors.As(err, &notReadable) {
			t.Fatalf("ensureManageableDir(%q) error = %v, want dirNotReadableError", dir, err)
		}
	})
}

// TestAddRefusesPluginHomeThatCannotBeListed covers a plugin home the user
// running vfox can write to but cannot list (mode 0311). os.RemoveAll opens
// the plugin home read-only before unlinking a plugin directory, and vfox
// list reads the home directly, so a plugin installed there could never be
// listed or removed. Add must refuse before it installs anything.
func TestAddRefusesPluginHomeThatCannotBeListed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file permission bits are not enforced on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root bypasses chmod permission checks")
	}
	f := newManagerFixture(t)
	pluginsDir := f.meta.Shared.Plugins
	if err := os.MkdirAll(pluginsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pluginsDir, 0311); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pluginsDir, 0755) })

	source := filepath.Join(t.TempDir(), "ninja.lua")
	if err := os.WriteFile(source, []byte(fmt.Sprintf(fixturePlugin, "ninja", "0.0.0")), 0644); err != nil {
		t.Fatal(err)
	}

	err := f.Add("ninja", source, "")
	if err == nil {
		t.Fatal("Add succeeded with a plugin home the user running vfox cannot read")
	}
	if !strings.Contains(err.Error(), "is not readable") {
		t.Fatalf("Add error = %v, want it to report an unreadable plugin home", err)
	}
	if _, statErr := os.Stat(filepath.Join(pluginsDir, "ninja")); !os.IsNotExist(statErr) {
		t.Fatalf("plugin directory exists after refused Add: %v", statErr)
	}
}

func TestPreparePluginDirErrorWithoutVfoxHome(t *testing.T) {
	t.Setenv(env.HomeFromEnv, "")
	pluginsDir := filepath.Join(t.TempDir(), "plugin")
	probeErr := &fs.PathError{
		Op:   "open",
		Path: filepath.Join(pluginsDir, ".vfox-write-check-123"),
		Err:  fs.ErrPermission,
	}

	err := preparePluginDirError(pluginsDir, probeErr)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("expected errors.Is(err, fs.ErrPermission), got %v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "prepare plugin directory "+pluginsDir+" is not writable") {
		t.Fatalf("unexpected error format: %q", msg)
	}
	if strings.Contains(msg, env.HomeFromEnv) {
		t.Fatalf("expected %s to be omitted when unset, got %q", env.HomeFromEnv, msg)
	}
	if strings.Contains(msg, ".vfox-write-check-") {
		t.Fatalf("expected probe filename to be unwrapped, got %q", msg)
	}

	blocker := filepath.Join(t.TempDir(), "file-blocker")
	dirErr := preparePluginDirError(filepath.Join(blocker, "plugin"), &fs.PathError{
		Op:   "mkdir",
		Path: filepath.Join(blocker, "plugin"),
		Err:  errors.New("not a directory"),
	})
	if strings.Contains(dirErr.Error(), "is not writable") || !strings.Contains(dirErr.Error(), "failed: not a directory") {
		t.Fatalf("unexpected non-permission error wording: %q", dirErr.Error())
	}
}

func TestPreparePluginDirErrorReadabilityWording(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "plugin")

	permissionErr := &dirNotReadableError{err: &fs.PathError{
		Op:   "open",
		Path: dir,
		Err:  fs.ErrPermission,
	}}
	err := preparePluginDirError(dir, permissionErr)
	if !strings.Contains(err.Error(), "is not readable") {
		t.Fatalf("permission read error = %q, want \"is not readable\"", err)
	}
	if strings.Contains(err.Error(), "by its owner") {
		t.Fatalf("permission read error should not blame the owner: %q", err)
	}

	ioErr := &dirNotReadableError{err: &fs.PathError{
		Op:   "readdirent",
		Path: dir,
		Err:  errors.New("input/output error"),
	}}
	err = preparePluginDirError(dir, ioErr)
	if !strings.Contains(err.Error(), "failed: input/output error") {
		t.Fatalf("non-permission read error = %q, want the generic wording", err)
	}
	if strings.Contains(err.Error(), "is not readable") {
		t.Fatalf("non-permission read error must not claim unreadability: %q", err)
	}
}

func TestDownloadPluginSavesToPrivateTemp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("small-payload"))
	}))
	defer srv.Close()

	root := t.TempDir()
	userTemp := filepath.Join(root, "tmp")
	pluginsDir := filepath.Join(root, "plugin")
	if err := os.MkdirAll(pluginsDir, 0755); err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(pluginsDir, "demo.zip")
	if err := os.WriteFile(leftover, []byte(strings.Repeat("LATE", 1024)), 0644); err != nil {
		t.Fatal(err)
	}

	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		UserConfig: &config.Config{Proxy: config.EmptyProxy},
		PathMeta: &pathmeta.PathMeta{
			User:   pathmeta.UserPaths{Temp: userTemp},
			Shared: pathmeta.SharedPaths{Plugins: pluginsDir},
		},
	}}

	gotPath, err := m.downloadPlugin(srv.URL + "/demo.zip")
	if err != nil {
		t.Fatalf("downloadPlugin() error = %v", err)
	}
	defer os.RemoveAll(filepath.Dir(gotPath))

	if !strings.HasPrefix(gotPath, userTemp+string(filepath.Separator)) {
		t.Fatalf("downloaded archive %q should live under User.Temp %q", gotPath, userTemp)
	}
	content, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "small-payload" {
		t.Fatalf("downloaded content = %q, want small-payload", string(content))
	}
	// Shared plugins/ must not be written by downloadPlugin and leftover in plugin/ stays untouched.
	leftoverBytes, err := os.ReadFile(leftover)
	if err != nil || len(leftoverBytes) != 4096 {
		t.Fatalf("expected leftover file in pluginsDir to stay untouched (err=%v, len=%d)", err, len(leftoverBytes))
	}
}

func TestPluginFileNameRejectsWindowsReservedNames(t *testing.T) {
	tests := []struct {
		url  string
		want string
	}{
		{url: "https://example.com/nul.zip", want: "plugin.zip"},
		{url: "https://example.com/CON.zip", want: "plugin.zip"},
		{url: "https://example.com/prn.zip", want: "plugin.zip"},
		{url: "https://example.com/aux.lua", want: "plugin.lua"},
		{url: "https://example.com/com0.zip", want: "plugin.zip"},
		{url: "https://example.com/com1.zip", want: "plugin.zip"},
		{url: "https://example.com/COM9.tar.xz", want: "plugin.xz"},
		{url: "https://example.com/com\u00b9.zip", want: "plugin.zip"},
		{url: "https://example.com/COM\u00b2.zip", want: "plugin.zip"},
		{url: "https://example.com/COM\u00b3.tar.xz", want: "plugin.xz"},
		{url: "https://example.com/lpt0.zip", want: "plugin.zip"},
		{url: "https://example.com/lpt9.tar.gz", want: "plugin.gz"},
		{url: "https://example.com/lpt\u00b9.lua", want: "plugin.lua"},
		{url: "https://example.com/lpt\u00b2.zip", want: "plugin.zip"},
		{url: "https://example.com/lpt\u00b3.zip", want: "plugin.zip"},
		{url: "https://example.com/nul", want: "plugin"},
		{url: "https://example.com/console.zip", want: "console.zip"},
		{url: "https://example.com/my-nul.zip", want: "my-nul.zip"},
		{url: "https://example.com/demo.zip", want: "demo.zip"},
		{url: "https://example.com/demo.zip?raw=true", want: "demo.zip"},
		{url: "https://example.com/nul.zip?raw=true", want: "plugin.zip"},
	}
	for _, tc := range tests {
		if got := pluginFileName(tc.url); got != tc.want {
			t.Errorf("pluginFileName(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestCleanTmpSweepsStaleDownloadDirs(t *testing.T) {
	userTemp := t.TempDir()
	staleDir := filepath.Join(userTemp, "vfox-dl-stale")
	freshDir := filepath.Join(userTemp, "vfox-dl-fresh")
	for _, dir := range []string{staleDir, freshDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "partial.zip"), []byte("partial"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	staleTime := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(staleDir, staleTime, staleTime); err != nil {
		t.Fatal(err)
	}

	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{
		PathMeta: &pathmeta.PathMeta{
			User: pathmeta.UserPaths{Temp: userTemp},
		},
	}}
	m.CleanTmp()

	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Fatalf("expected stale download dir %q to be removed, stat err = %v", staleDir, err)
	}
	if info, err := os.Stat(freshDir); err != nil || !info.IsDir() {
		t.Fatalf("expected fresh download dir %q to be kept (info=%v, err=%v)", freshDir, info, err)
	}
}

func TestAddRejectsInvalidAliasBeforeDownload(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	f := newManagerFixture(t)
	outside := filepath.Join(filepath.Dir(f.meta.Shared.Root), "outside")
	for _, alias := range []string{"../../../outside", "..\\outside", "sub/dir", ".hidden", "1leadingdigit"} {
		err := f.Add("demo", srv.URL+"/demo.zip", alias)
		if err == nil {
			t.Fatalf("Add(..., alias=%q) = nil, want error", alias)
		}
		if _, statErr := os.Stat(outside); !os.IsNotExist(statErr) {
			t.Fatalf("alias %q created path outside VFOX_HOME: %v", alias, statErr)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("expected invalid alias to fail before downloading, got %d HTTP requests", n)
	}
}

func TestAddFromSourceURLWithQueryString(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("main.lua")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(w, fixturePlugin, "demozip", ""); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipBytes := buf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/demo.lua":
			fmt.Fprintf(w, fixturePlugin, "demolua", "")
		case "/demo.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{Proxy: config.EmptyProxy}
	if err := f.Add("demolua", srv.URL+"/demo.lua?raw=true&token=abc123", ""); err != nil {
		t.Fatalf("Add(.lua?raw=true) error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.meta.Shared.Plugins, "demolua", "main.lua")); err != nil {
		t.Fatalf("expected demolua plugin to be installed: %v", err)
	}

	if err := f.Add("", srv.URL+"/demo.zip?raw=true", ""); err != nil {
		t.Fatalf("Add(.zip?raw=true) error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.meta.Shared.Plugins, "demozip", "main.lua")); err != nil {
		t.Fatalf("expected demozip plugin to be installed: %v", err)
	}
}

func TestAddMultiSlashLegacyNameKeepsMiddleSegment(t *testing.T) {
	var requested []string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Path)
		switch r.URL.Path {
		case "/b.json":
			fmt.Fprintf(w, `{"name":"b","downloadUrl":%q}`, srv.URL+"/plugins/b.lua")
		case "/plugins/b.lua":
			fmt.Fprintf(w, fixturePlugin, "b", "")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		Proxy:    config.EmptyProxy,
		Registry: &config.Registry{Address: srv.URL},
	}

	if err := f.Add("a/b/c", "", ""); err != nil {
		t.Fatalf("Add(a/b/c) error = %v", err)
	}
	if got := strings.Join(requested, ","); got != "/b.json,/plugins/b.lua" {
		t.Fatalf("requests = %q, want /b.json,/plugins/b.lua", got)
	}
	if _, err := os.Stat(filepath.Join(f.meta.Shared.Plugins, "b", "main.lua")); err != nil {
		t.Fatalf("expected plugin b to be installed: %v", err)
	}
}

func TestLookupSdkRejectsTraversalAndInvalidNames(t *testing.T) {
	f := newManagerFixture(t)
	outsideDir := filepath.Join(filepath.Dir(f.meta.Shared.Root), "outside")
	if err := os.MkdirAll(outsideDir, 0755); err != nil {
		t.Fatalf("mkdir outside dir: %v", err)
	}
	markerPath := filepath.Join(outsideDir, "loaded.marker")
	luaSource := fmt.Sprintf(`PLUGIN = {name="outside", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local fh = io.open(%q, "w")
if fh ~= nil then fh:write("loaded"); fh:close() end
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {} end
function PLUGIN:EnvKeys(ctx) return {} end
`, filepath.ToSlash(markerPath))
	if err := os.WriteFile(filepath.Join(outsideDir, "main.lua"), []byte(luaSource), 0644); err != nil {
		t.Fatalf("write outside plugin: %v", err)
	}

	var srvRequests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvRequests++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	f.RuntimeEnvContext.UserConfig = &config.Config{
		Proxy:    config.EmptyProxy,
		Registry: &config.Registry{Address: srv.URL},
	}

	for _, badName := range []string{
		"../../outside",
		"../outside",
		`..\..\outside`,
		"cat/outside",
		"..",
		".",
		"",
		"1invalid",
	} {
		t.Run(fmt.Sprintf("%q", badName), func(t *testing.T) {
			if _, err := f.LookupSdk(badName); err == nil {
				t.Fatalf("LookupSdk(%q) succeeded, want error", badName)
			} else if errors.As(err, &NotFoundError{}) {
				t.Fatalf("LookupSdk(%q) returned NotFoundError %v, want invalid name error", badName, err)
			}
			if _, err := f.LookupSdkWithInstall(badName, true); err == nil {
				t.Fatalf("LookupSdkWithInstall(%q) succeeded, want error", badName)
			}
			if err := f.Remove(badName); err == nil {
				t.Fatalf("Remove(%q) succeeded, want error", badName)
			}
			if err := f.Update(badName); err == nil {
				t.Fatalf("Update(%q) succeeded, want error", badName)
			}
		})
	}

	if srvRequests != 0 {
		t.Fatalf("registry received %d request(s) for invalid SDK names, want 0", srvRequests)
	}
	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatalf("outside plugin was executed on LookupSdk traversal, marker stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "main.lua")); err != nil {
		t.Fatalf("Remove deleted or damaged outside directory: %v", err)
	}
}

func stubRegistryForManagerTests(t *testing.T) {
	t.Helper()
	oldApply, oldRemove := env.ApplyEnvsToRegistry, env.RemoveEnvsFromRegistry
	env.ApplyEnvsToRegistry = func(*env.Envs) error { return nil }
	env.RemoveEnvsFromRegistry = func(*env.Envs) error { return nil }
	t.Cleanup(func() {
		env.ApplyEnvsToRegistry = oldApply
		env.RemoveEnvsFromRegistry = oldRemove
	})
}

func setupGlobalAlphaForRemove(t *testing.T) (*managerFixture, sdk.Sdk) {
	t.Helper()
	stubRegistryForManagerTests(t)
	f := newManagerFixture(t)
	s := f.addSDK(t, "alpha")
	f.install(t, "alpha", "1.0.0")
	if err := s.CreateSymlinksForScope("1.0.0", env.Global); err != nil {
		t.Fatalf("CreateSymlinksForScope: %v", err)
	}
	toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatalf("LoadVfoxTomlByScope: %v", err)
	}
	toml.SetTool("alpha", "1.0.0")
	if err := toml.Save(); err != nil {
		t.Fatalf("Save global vfox.toml: %v", err)
	}
	return f, s
}

func TestRemoveKeepsGlobalVersionWhenRemovalFails(t *testing.T) {
	f, s := setupGlobalAlphaForRemove(t)
	meta := s.Metadata()

	if runtime.GOOS == "windows" {
		// On Windows, holding the working directory open inside pluginDir prevents RemoveAll from deleting it.
		t.Chdir(meta.PluginInstalledPath)
	} else {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses chmod permission checks")
		}
		if err := os.Chmod(f.meta.Shared.Plugins, 0o311); err != nil {
			t.Fatalf("Chmod plugins dir: %v", err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(f.meta.Shared.Plugins, 0o755)
		})
	}

	if err := f.Remove("alpha"); err == nil {
		t.Fatal("Remove(\"alpha\") succeeded, want error when plugin directory cannot be removed")
	}

	if _, err := os.Stat(meta.PluginInstalledPath); err != nil {
		t.Fatalf("plugin directory should remain after failed Remove: %v", err)
	}
	toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatalf("LoadVfoxTomlByScope: %v", err)
	}
	if ver, ok := toml.GetToolVersion("alpha"); !ok || ver != "1.0.0" {
		t.Fatalf("global version after failed Remove = (%q, %v), want (\"1.0.0\", true)", ver, ok)
	}
	globalLink := filepath.Join(f.meta.Working.GlobalSdkDir, "alpha")
	if !env.IsDirSymlink(globalLink) {
		t.Fatalf("global symlink %q was removed despite failed Remove", globalLink)
	}
}

func TestRemoveUnsetsGlobalVersionAndCleansLinksWhenRemoved(t *testing.T) {
	f, s := setupGlobalAlphaForRemove(t)
	meta := s.Metadata()

	if err := f.Remove("alpha"); err != nil {
		t.Fatalf("Remove(\"alpha\"): %v", err)
	}

	if _, err := os.Stat(meta.PluginInstalledPath); !os.IsNotExist(err) {
		t.Fatalf("plugin directory still exists after Remove: %v", err)
	}
	if _, err := os.Stat(meta.SdkInstalledPath); !os.IsNotExist(err) {
		t.Fatalf("SDK directory still exists after Remove: %v", err)
	}
	toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatalf("LoadVfoxTomlByScope: %v", err)
	}
	if ver, ok := toml.GetToolVersion("alpha"); ok {
		t.Fatalf("global version still set after Remove: (%q, %v)", ver, ok)
	}
	globalLink := filepath.Join(f.meta.Working.GlobalSdkDir, "alpha")
	if env.IsDirSymlink(globalLink) {
		t.Fatalf("global symlink %q still exists after Remove", globalLink)
	}
}

func TestRemoveKeepsPluginAndSdkWhenConfigSaveFails(t *testing.T) {
	f, s := setupGlobalAlphaForRemove(t)
	meta := s.Metadata()

	toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatalf("LoadVfoxTomlByScope: %v", err)
	}
	if err := os.Chmod(toml.Path, 0o444); err != nil {
		t.Fatalf("Chmod global vfox.toml: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(toml.Path, 0o644)
	})
	if runtime.GOOS != "windows" && os.Geteuid() == 0 {
		t.Skip("root bypasses read-only file permissions")
	}

	if err := f.Remove("alpha"); err == nil {
		t.Fatal("Remove(\"alpha\") succeeded, want error when global config save fails")
	}

	if _, err := os.Stat(meta.PluginInstalledPath); err != nil {
		t.Fatalf("plugin directory should remain after failed config save: %v", err)
	}
	if _, err := os.Stat(meta.SdkInstalledPath); err != nil {
		t.Fatalf("SDK directory should remain after failed config save: %v", err)
	}
	tomlAfter, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatalf("LoadVfoxTomlByScope after failed Remove: %v", err)
	}
	if ver, ok := tomlAfter.GetToolVersion("alpha"); !ok || ver != "1.0.0" {
		t.Fatalf("global version after failed config save = (%q, %v), want (\"1.0.0\", true)", ver, ok)
	}
	globalLink := filepath.Join(f.meta.Working.GlobalSdkDir, "alpha")
	if !env.IsDirSymlink(globalLink) {
		t.Fatalf("global symlink %q was removed despite failed config save", globalLink)
	}
}

func TestRemoveUnsetsGlobalVersionWhenSdkRemovalFails(t *testing.T) {
	f, s := setupGlobalAlphaForRemove(t)
	meta := s.Metadata()

	if runtime.GOOS == "windows" {
		// Hold the working directory inside SdkInstalledPath so RemoveAll fails on Windows.
		t.Chdir(meta.SdkInstalledPath)
	} else {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses chmod permission checks")
		}
		sdkParent := filepath.Dir(meta.SdkInstalledPath)
		if err := os.Chmod(sdkParent, 0o311); err != nil {
			t.Fatalf("Chmod sdk cache dir: %v", err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(sdkParent, 0o755)
		})
	}

	if err := f.Remove("alpha"); err == nil {
		t.Fatal("Remove(\"alpha\") succeeded, want error when SDK directory cannot be removed")
	}

	if _, err := os.Stat(meta.PluginInstalledPath); !os.IsNotExist(err) {
		t.Fatalf("plugin directory should be removed before SDK removal fails: %v", err)
	}
	if _, err := os.Stat(meta.SdkInstalledPath); err != nil {
		t.Fatalf("SDK directory should remain after failed SDK removal: %v", err)
	}
	toml, err := f.RuntimeEnvContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		t.Fatalf("LoadVfoxTomlByScope: %v", err)
	}
	if ver, ok := toml.GetToolVersion("alpha"); ok {
		t.Fatalf("global version still set after plugin removal + failed SDK removal: (%q, %v)", ver, ok)
	}
	globalLink := filepath.Join(f.meta.Working.GlobalSdkDir, "alpha")
	if env.IsDirSymlink(globalLink) {
		t.Fatalf("global symlink %q still exists after failed SDK removal", globalLink)
	}
}

// TestAddStoresPluginUnderLowerCaseName covers a plugin added under a name
// with capital letters, from the argument, from --alias or from PLUGIN.name.
// LookupSdk lowers the name before it looks for the plugin directory, so on
// a case-sensitive file system a directory kept with the capitals could not
// be used or removed.
func TestAddStoresPluginUnderLowerCaseName(t *testing.T) {
	tests := []struct {
		name, arg, alias, pluginName, want string
	}{
		{name: "argument", arg: "Demo", pluginName: "demo", want: "demo"},
		{name: "alias", arg: "demo", alias: "Sample", pluginName: "demo", want: "sample"},
		{name: "plugin name", pluginName: "MyTool", want: "mytool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newManagerFixture(t)
			source := filepath.Join(t.TempDir(), "p.lua")
			if err := os.WriteFile(source, []byte(fmt.Sprintf(fixturePlugin, tt.pluginName, "")), 0644); err != nil {
				t.Fatal(err)
			}
			if err := f.Add(tt.arg, source, tt.alias); err != nil {
				t.Fatalf("Add(%q, %q) error = %v", tt.arg, tt.alias, err)
			}

			entries, err := os.ReadDir(f.meta.Shared.Plugins)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if len(names) != 1 || names[0] != tt.want {
				t.Fatalf("plugin directories = %q, want [%q]", names, tt.want)
			}
			s, err := f.LookupSdk(tt.want)
			if err != nil {
				t.Fatalf("LookupSdk(%q) error = %v", tt.want, err)
			}
			if got := s.Metadata().Name; got != tt.want {
				t.Fatalf("LookupSdk(%q).Metadata().Name = %q, want %q", tt.want, got, tt.want)
			}
		})
	}
}

// A plugin added by an older vfox can be in a directory with capital letters, e.g. Sample. It must
// still be found, not added a second time, and removed.
func TestPluginInDirectoryWithCapitalLetters(t *testing.T) {
	f := newManagerFixture(t)
	source := filepath.Join(t.TempDir(), "p.lua")
	if err := os.WriteFile(source, []byte(fmt.Sprintf(fixturePlugin, "sample", "")), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.Add("sample", source, ""); err != nil {
		t.Fatalf("Add error = %v", err)
	}
	plugins := f.meta.Shared.Plugins
	if err := os.Rename(filepath.Join(plugins, "sample"), filepath.Join(plugins, "Sample")); err != nil {
		t.Fatal(err)
	}
	dirs := func() []string {
		entries, err := os.ReadDir(plugins)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}

	for _, name := range []string{"Sample", "sample"} {
		if _, err := f.LookupSdk(name); err != nil {
			t.Fatalf("LookupSdk(%q) error = %v", name, err)
		}
	}

	if err := f.Add("sample", source, ""); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("Add of an existing plugin error = %v, want already exists", err)
	}
	if got := dirs(); len(got) != 1 || got[0] != "Sample" {
		t.Fatalf("plugin directories = %q, want [\"Sample\"]", got)
	}

	if err := f.Remove("Sample"); err != nil {
		t.Fatalf("Remove error = %v", err)
	}
	if got := dirs(); len(got) != 0 {
		t.Fatalf("plugin directories after Remove = %q, want none", got)
	}
}

const caseVariantLegacyPlugin = `PLUGIN = {name="sample", version="0.0.1", description="test", author="test", minRuntimeVersion="", legacyFilenames={".samplerc"}}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  return {version=content:gsub("%s+", "")}
end
`

// An older vfox stored a plugin added as Sample in a Sample directory and
// recorded its legacy file under Sample. The SDK answers to its lower case
// name, as the keys in .vfox.toml do: in its metadata, the legacy file, doctor
// and remove.
func TestPluginInCaseVariantDirectoryHasLowerCaseName(t *testing.T) {
	f := newManagerFixture(t)
	source := filepath.Join(t.TempDir(), "p.lua")
	if err := os.WriteFile(source, []byte(caseVariantLegacyPlugin), 0644); err != nil {
		t.Fatal(err)
	}
	if err := f.Add("sample", source, ""); err != nil {
		t.Fatalf("Add error = %v", err)
	}
	plugins := f.meta.Shared.Plugins
	if err := os.Rename(filepath.Join(plugins, "sample"), filepath.Join(plugins, "Sample")); err != nil {
		t.Fatal(err)
	}
	// A new vfox process, which has not loaded the plugin yet
	f.openSdks = map[string]sdk.Sdk{}
	record, err := f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	record.Record = map[string]string{"Sample": "true"}
	if err := record.Save(); err != nil {
		t.Fatal(err)
	}

	s, err := f.LookupSdk("sample")
	if err != nil {
		t.Fatalf("LookupSdk error = %v", err)
	}
	if got := s.Metadata().Name; got != "sample" {
		t.Errorf("Metadata().Name = %q, want \"sample\"", got)
	}

	f.RuntimeEnvContext.UserConfig.LegacyVersionFile = &config.LegacyVersionFile{Enable: true}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".samplerc"), []byte("1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	if err := f.ParseLegacyFile(project, func(name, version string) { found[name] = version }); err != nil {
		t.Fatalf("ParseLegacyFile error = %v", err)
	}
	if len(found) != 1 || found["sample"] != "1.0.0" {
		t.Errorf("ParseLegacyFile reported %v, want sample 1.0.0", found)
	}

	if err := os.MkdirAll(filepath.Join(f.meta.Shared.Installs, "sample", "v-1.0.0"), 0755); err != nil {
		t.Fatal(err)
	}
	if findings := f.orphanedInstallFindings(); len(findings) != 0 {
		t.Errorf("orphanedInstallFindings = %+v, want none: the plugin is added, in Sample", findings)
	}

	if err := f.Remove("sample"); err != nil {
		t.Fatalf("Remove error = %v", err)
	}
	if record, err = f.loadLegacyFileRecord(); err != nil {
		t.Fatal(err)
	}
	if len(record.Record) != 0 {
		t.Errorf("legacy file record after Remove = %v, want empty", record.Record)
	}
}
