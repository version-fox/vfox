// Copyright 2027 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package sdk

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
	"github.com/version-fox/vfox/internal/shared/util"
)

func TestValidateLockedChecksum(t *testing.T) {
	for _, valid := range []string{"", "sha256:abc", "sha512:DEF", "sha1:123", "md5:456"} {
		if err := ValidateLockedChecksum(valid); err != nil {
			t.Errorf("ValidateLockedChecksum(%q) = %v, want nil", valid, err)
		}
	}
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"sha256:", "invalid checksum"},
		{"deadbeef", "invalid checksum"},
		{"blake2b:1234", "unsupported checksum type"},
	} {
		if err := ValidateLockedChecksum(tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ValidateLockedChecksum(%q) = %v, want %q", tc.raw, err, tc.want)
		}
	}
}

func TestValidateLockedPreInstall(t *testing.T) {
	dir := t.TempDir()
	goodHash := strings.Repeat("a", 64)

	info := func(version, url string, additions ...*plugin.PreInstallPackageItem) *plugin.PreInstallHookResult {
		return &plugin.PreInstallHookResult{
			PreInstallPackageItem: &plugin.PreInstallPackageItem{
				Name:    "alpha",
				Version: version,
				Path:    url,
			},
			Addition: additions,
		}
	}

	t.Run("matches version and reordered additions", func(t *testing.T) {
		res := info("1.0.0", "https://mirror.example/a.tgz",
			&plugin.PreInstallPackageItem{Name: "extra-b", Version: "2", Path: "https://mirror.example/b.tgz"},
			&plugin.PreInstallPackageItem{Name: "extra-a", Version: "1", Path: "https://mirror.example/c.tgz"},
		)
		locked := &LockedInstall{
			Version: "1.0.0",
			Sources: []pathmeta.LockedSource{
				{Name: "alpha", Checksum: "sha256:" + goodHash},
				{Name: "extra-a", Checksum: ""},
				{Name: "extra-b", Checksum: "sha256:" + strings.Repeat("b", 64)},
			},
		}
		plan, err := validateLockedPreInstall("alpha@1.0.0", res, locked)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if plan.main == nil || plan.main.Type != "sha256" || plan.main.Value != goodHash {
			t.Fatalf("plan.main = %+v, want sha256:%s", plan.main, goodHash)
		}
		if plan.additionChecksum(0) == nil || plan.additionChecksum(0).Value != strings.Repeat("b", 64) {
			t.Fatalf("plan.additions[0] = %+v, want bbb...", plan.additionChecksum(0))
		}
		if plan.additionChecksum(1) != nil {
			t.Fatalf("plan.additions[1] = %+v, want nil", plan.additionChecksum(1))
		}
		if len(plan.notices) != 1 || !strings.Contains(plan.notices[0], "extra-a") {
			t.Fatalf("plan.notices = %v, want notice for extra-a", plan.notices)
		}
	})

	for _, tc := range []struct {
		name   string
		res    *plugin.PreInstallHookResult
		locked *LockedInstall
		want   string
	}{
		{
			name: "version mismatch",
			res:  info("1.0.1", "https://example.com/a.tgz"),
			locked: &LockedInstall{
				Version: "1.0.0",
				Sources: []pathmeta.LockedSource{{Name: "alpha", Checksum: "sha256:" + goodHash}},
			},
			want: "differs from the locked version 1.0.0",
		},
		{
			name:   "no locked sources",
			res:    info("1.0.0", "https://example.com/a.tgz"),
			locked: &LockedInstall{Version: "1.0.0"},
			want:   "has no sources recorded",
		},
		{
			name: "added addition",
			res: info("1.0.0", "https://example.com/a.tgz",
				&plugin.PreInstallPackageItem{Name: "surprise", Version: "1", Path: "https://example.com/s.tgz"}),
			locked: &LockedInstall{
				Version: "1.0.0",
				Sources: []pathmeta.LockedSource{{Name: "alpha", Checksum: "sha256:" + goodHash}},
			},
			want: `addition "surprise" which is not in vfox.lock`,
		},
		{
			name: "dropped addition",
			res:  info("1.0.0", "https://example.com/a.tgz"),
			locked: &LockedInstall{
				Version: "1.0.0",
				Sources: []pathmeta.LockedSource{
					{Name: "alpha", Checksum: "sha256:" + goodHash},
					{Name: "extra", Checksum: "sha256:" + goodHash},
				},
			},
			want: "did not return locked source(s) extra",
		},
		{
			name: "invalid checksum format",
			res:  info("1.0.0", "https://example.com/a.tgz"),
			locked: &LockedInstall{
				Version: "1.0.0",
				Sources: []pathmeta.LockedSource{{Name: "alpha", Checksum: "sha256:"}},
			},
			want: "invalid checksum",
		},
		{
			name: "unsupported checksum type",
			res:  info("1.0.0", "https://example.com/a.tgz"),
			locked: &LockedInstall{
				Version: "1.0.0",
				Sources: []pathmeta.LockedSource{{Name: "alpha", Checksum: "blake2b:1234"}},
			},
			want: "unsupported checksum type",
		},
		{
			name: "locked checksum without url",
			res:  info("1.0.0", ""),
			locked: &LockedInstall{
				Version: "1.0.0",
				Sources: []pathmeta.LockedSource{{Name: "alpha", Checksum: "sha256:" + goodHash}},
			},
			want: "returned no download url",
		},
		{
			name: "locked checksum against local directory",
			res:  info("1.0.0", dir),
			locked: &LockedInstall{
				Version: "1.0.0",
				Sources: []pathmeta.LockedSource{{Name: "alpha", Checksum: "sha256:" + goodHash}},
			},
			want: "cannot be verified against a directory",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateLockedPreInstall("alpha@1.0.0", tc.res, tc.locked); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func makeTestTarGz(t *testing.T, files map[string][]byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

func TestInstallLockedVerifiesBeforeUnpackAndPreservesExistingOnReinstall(t *testing.T) {
	goodArchive, goodSum := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("original\n")})
	badArchive, badSum := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("tampered\n")})

	var serveBad atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveBad.Load() {
			_, _ = w.Write(badArchive)
			return
		}
		_, _ = w.Write(goodArchive)
	}))
	defer srv.Close()

	var postCalls atomic.Int32
	var failPost atomic.Bool
	s := newTestSDK(t, &testPlugin{
		preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			// The plugin's checksum follows the current archive (simulating a rebuilt
			// release whose published checksum was updated too).
			sha := goodSum
			if serveBad.Load() {
				sha = badSum
			}
			return &plugin.PreInstallHookResult{
				PreInstallPackageItem: &plugin.PreInstallPackageItem{
					Version:      "1.0.0",
					Path:         srv.URL + "/pkg.tar.gz",
					CheckSumItem: &plugin.CheckSumItem{Sha256: sha},
				},
			}, nil
		},
		postInstall: func(ctx *plugin.PostInstallHookCtx) error {
			postCalls.Add(1)
			if failPost.Load() {
				return errors.New("post-install failed")
			}
			return nil
		},
	})
	s.envContext.UserConfig.Proxy = config.EmptyProxy

	locked := &LockedInstall{
		Version: "1.0.0",
		Sources: []pathmeta.LockedSource{
			{Name: "test-sdk", URL: srv.URL + "/pkg.tar.gz", Checksum: "sha256:" + goodSum},
		},
	}

	// 1. Fresh install with tampered archive fails before unpack and PostInstall.
	serveBad.Store(true)
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: locked}); err == nil {
		t.Fatal("expected locked install of tampered archive to fail")
	} else if !strings.Contains(err.Error(), goodSum) || !strings.Contains(err.Error(), badSum) {
		t.Errorf("error %q should name both locked and actual checksums", err.Error())
	}
	if postCalls.Load() != 0 {
		t.Fatalf("PostInstall ran %d times despite locked checksum mismatch", postCalls.Load())
	}
	sdkDir := s.Metadata().SdkInstalledPath
	if _, err := os.Lstat(filepath.Join(sdkDir, "v-1.0.0")); !os.IsNotExist(err) {
		t.Fatal("version directory was created or left behind")
	}
	if _, err := os.Lstat(filepath.Join(sdkDir, ".v-1.0.0.installing")); !os.IsNotExist(err) {
		t.Fatal("installation marker was left behind")
	}
	if downloads, _ := filepath.Glob(filepath.Join(sdkDir, ".download-*")); len(downloads) != 0 {
		t.Fatalf("download directories left behind: %v", downloads)
	}

	// 2. Fresh install with matching archive succeeds.
	serveBad.Store(false)
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: locked}); err != nil {
		t.Fatalf("locked install of valid archive failed: %v", err)
	}
	if postCalls.Load() != 1 {
		t.Fatalf("PostInstall ran %d times, want 1", postCalls.Load())
	}
	toolFile := filepath.Join(sdkDir, "v-1.0.0", "test-sdk-1.0.0", "tool.txt")
	if got, err := os.ReadFile(toolFile); err != nil || string(got) != "original\n" {
		t.Fatalf("installed file = %q, %v; want original", got, err)
	}

	// 3. Reinstall with tampered archive fails before unpack/PostInstall AND keeps
	// the existing installation intact.
	serveBad.Store(true)
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Reinstall: true, Locked: locked}); err == nil {
		t.Fatal("expected locked reinstall of tampered archive to fail")
	}
	if postCalls.Load() != 1 {
		t.Fatalf("PostInstall ran during failed locked reinstall (%d calls)", postCalls.Load())
	}
	if got, err := os.ReadFile(toolFile); err != nil || string(got) != "original\n" {
		t.Fatalf("existing installation was destroyed by failed locked reinstall: %q, %v", got, err)
	}

	// 3b. Reinstall whose download matches the lock but whose PostInstall fails
	// restores the previous installation cleanly.
	markerFile := filepath.Join(sdkDir, "v-1.0.0", "test-sdk-1.0.0", "keep.txt")
	if err := os.WriteFile(markerFile, []byte("keep\n"), 0644); err != nil {
		t.Fatal(err)
	}
	serveBad.Store(false)
	failPost.Store(true)
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Reinstall: true, Locked: locked}); err == nil {
		t.Fatal("expected locked reinstall with failing PostInstall to fail")
	}
	failPost.Store(false)
	if !s.CheckRuntimeExist("1.0.0") {
		t.Fatal("previous installation was lost after failing PostInstall in locked reinstall")
	}
	if got, err := os.ReadFile(markerFile); err != nil || string(got) != "keep\n" {
		t.Fatalf("previous installation files were not restored: %q, %v", got, err)
	}
	for _, leftover := range []string{".v-1.0.0.installing", ".v-1.0.0.previous"} {
		if _, err := os.Lstat(filepath.Join(sdkDir, leftover)); !os.IsNotExist(err) {
			t.Errorf("leftover %s remained after failed PostInstall in locked reinstall", leftover)
		}
	}

	// 4. --locked with --as Name is refused directly at SDK layer.
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Name: "copy-1", Locked: locked}); err == nil || !strings.Contains(err.Error(), "--as") {
		t.Fatalf("expected --as refusal, got %v", err)
	}

	// 5. Already-installed version with drifted receipt fails directly at SDK layer.
	drifted := `{"schema":1,"sdk":"test-sdk","version":"1.0.0","origin":"installed","sources":[{"name":"test-sdk","checksum":"sha256:drifted"}]}`
	if err := os.WriteFile(filepath.Join(sdkDir, "v-1.0.0", ".vfox-receipt.json"), []byte(drifted), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: locked}); err == nil || !strings.Contains(err.Error(), "vfox install --reinstall --locked") {
		t.Fatalf("expected drifted receipt error naming --reinstall --locked, got %v", err)
	}

	// 6. Already-installed version fails closed on malformed or unsupported locked checksums.
	for _, bad := range []struct {
		receipt  string
		checksum string
		want     string
	}{
		{`{"schema":1,"sdk":"test-sdk","version":"1.0.0","origin":"installed","sources":[{"name":"test-sdk","checksum":"sha256:aaa"}]}`, "sha256:", "invalid checksum"},
		{`{"schema":1,"sdk":"test-sdk","version":"1.0.0","origin":"installed","sources":[{"name":"test-sdk","checksum":"sha256:aaa"}]}`, "deadbeef", "invalid checksum"},
		{`{"schema":1,"sdk":"test-sdk","version":"1.0.0","origin":"installed","sources":[{"name":"test-sdk","checksum":"blake2b:1234"}]}`, "blake2b:1234", "unsupported checksum type"},
	} {
		if err := os.WriteFile(filepath.Join(sdkDir, "v-1.0.0", ".vfox-receipt.json"), []byte(bad.receipt), 0644); err != nil {
			t.Fatal(err)
		}
		badLock := &LockedInstall{
			Version: "1.0.0",
			Sources: []pathmeta.LockedSource{{Name: "test-sdk", Checksum: bad.checksum}},
		}
		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: badLock}); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("already-installed locked checksum %q: err = %v, want %q", bad.checksum, err, bad.want)
		}
	}
}

func TestInstallLockedLocalSourcesAndMixedAlgorithms(t *testing.T) {
	content := []byte("local-tool-bytes\n")
	sha := sha256.Sum256(content)
	goodSha := hex.EncodeToString(sha[:])

	t.Run("missing external local source preserves existing installation on reinstall", func(t *testing.T) {
		localPath := filepath.Join(t.TempDir(), "tool.bin")
		if err := os.WriteFile(localPath, content, 0644); err != nil {
			t.Fatal(err)
		}
		var postCalls atomic.Int32
		s := newTestSDK(t, &testPlugin{
			preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				return &plugin.PreInstallHookResult{
					PreInstallPackageItem: &plugin.PreInstallPackageItem{
						Version:      "1.0.0",
						Path:         localPath,
						CheckSumItem: &plugin.CheckSumItem{Sha256: goodSha},
					},
				}, nil
			},
			postInstall: func(ctx *plugin.PostInstallHookCtx) error {
				postCalls.Add(1)
				return nil
			},
		})
		s.envContext.UserConfig.Proxy = config.EmptyProxy
		locked := &LockedInstall{
			Version: "1.0.0",
			Sources: []pathmeta.LockedSource{{Name: "test-sdk", Checksum: "sha256:" + goodSha}},
		}

		// Initial install moves localPath into the version directory.
		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: locked}); err != nil {
			t.Fatalf("initial install failed: %v", err)
		}
		toolFile := filepath.Join(s.Metadata().SdkInstalledPath, "v-1.0.0", "test-sdk-1.0.0", "tool.bin")
		if got, err := os.ReadFile(toolFile); err != nil || string(got) != string(content) {
			t.Fatalf("installed file = %q, %v", got, err)
		}

		// Now localPath is gone: --reinstall --locked must fail before deleting v-1.0.0.
		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Reinstall: true, Locked: locked}); err == nil {
			t.Fatal("expected reinstall with missing external local source to fail")
		}
		if postCalls.Load() != 1 {
			t.Fatalf("PostInstall ran during failed reinstall (%d calls)", postCalls.Load())
		}
		if got, err := os.ReadFile(toolFile); err != nil || string(got) != string(content) {
			t.Fatalf("existing installation was lost when external local source was missing: %q, %v", got, err)
		}
	})

	t.Run("mixed algorithms enforce both plugin md5 and locked sha256", func(t *testing.T) {
		archive, archiveSha := makeTestTarGz(t, map[string][]byte{"pkg/tool.bin": content})
		archiveMd5Bytes := md5.Sum(archive)
		archiveMd5 := hex.EncodeToString(archiveMd5Bytes[:])
		badMd5 := strings.Repeat("0", 32)

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(archive)
		}))
		defer srv.Close()

		var useBadMd5 atomic.Bool
		var postCalls atomic.Int32
		s := newTestSDK(t, &testPlugin{
			preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				sum := archiveMd5
				if useBadMd5.Load() {
					sum = badMd5
				}
				return &plugin.PreInstallHookResult{
					PreInstallPackageItem: &plugin.PreInstallPackageItem{
						Version:      "1.0.0",
						Path:         srv.URL + "/pkg.tar.gz",
						CheckSumItem: &plugin.CheckSumItem{Md5: sum},
					},
				}, nil
			},
			postInstall: func(ctx *plugin.PostInstallHookCtx) error {
				postCalls.Add(1)
				return nil
			},
		})
		s.envContext.UserConfig.Proxy = config.EmptyProxy
		locked := &LockedInstall{
			Version: "1.0.0",
			Sources: []pathmeta.LockedSource{{Name: "test-sdk", URL: srv.URL + "/pkg.tar.gz", Checksum: "sha256:" + archiveSha}},
		}

		// Plugin md5 mismatch fails even though locked sha256 matches.
		useBadMd5.Store(true)
		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: locked}); err == nil {
			t.Fatal("expected plugin md5 mismatch to fail even when locked sha256 matches")
		}
		if postCalls.Load() != 0 {
			t.Fatalf("PostInstall ran %d times on plugin md5 mismatch", postCalls.Load())
		}

		// Both match -> succeeds and receipt records the verified locked sha256.
		useBadMd5.Store(false)
		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: locked}); err != nil {
			t.Fatalf("expected matching md5 + locked sha256 to succeed: %v", err)
		}
		inst, err := s.Installation("1.0.0")
		if err != nil || inst.Receipt == nil || len(inst.Receipt.Sources) != 1 || inst.Receipt.Sources[0].Checksum != "sha256:"+archiveSha {
			t.Fatalf("receipt = %+v, err = %v; want sha256:%s", inst, err, archiveSha)
		}
	})
}

func TestInstallLockedClaimsMarkerBeforeDownload(t *testing.T) {
	shortLockWait(t)
	archiveV1, sumV1 := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("v1\n")})
	archiveV2, sumV2 := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("v2\n")})
	badArchive, badSum := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("tampered\n")})

	t.Run("uninstall of only other version during locked download keeps SDK dir and prefix install waits", func(t *testing.T) {
		downloading := make(chan struct{})
		release := make(chan struct{})
		var once, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1.tar.gz":
				_, _ = w.Write(archiveV1)
			case "/v2.tar.gz":
				once.Do(func() { close(downloading) })
				<-release
				_, _ = w.Write(archiveV2)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		defer unblock()

		s := newTestSDK(t, &testPlugin{
			preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				switch ctx.Version {
				case "1.0.0":
					return &plugin.PreInstallHookResult{
						PreInstallPackageItem: &plugin.PreInstallPackageItem{
							Version:      "1.0.0",
							Path:         srv.URL + "/v1.tar.gz",
							CheckSumItem: &plugin.CheckSumItem{Sha256: sumV1},
						},
					}, nil
				case "2.0.0", "2":
					return &plugin.PreInstallHookResult{
						PreInstallPackageItem: &plugin.PreInstallPackageItem{
							Version:      "2.0.0",
							Path:         srv.URL + "/v2.tar.gz",
							CheckSumItem: &plugin.CheckSumItem{Sha256: sumV2},
						},
					}, nil
				default:
					return nil, nil
				}
			},
		})
		s.envContext.UserConfig.Proxy = config.EmptyProxy

		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{}); err != nil {
			t.Fatalf("initial install of 1.0.0 failed: %v", err)
		}

		lockedV2 := &LockedInstall{
			Version: "2.0.0",
			Sources: []pathmeta.LockedSource{{Name: "test-sdk", URL: srv.URL + "/v2.tar.gz", Checksum: "sha256:" + sumV2}},
		}
		installDone := make(chan error, 1)
		go func() {
			_, err := s.InstallResolvedWithOptions("2.0.0", InstallOptions{Locked: lockedV2})
			installDone <- err
		}()

		<-downloading

		// Marker must already exist while downloading.
		if !s.hasPendingInstall("2.0.0") {
			t.Error("expected .v-2.0.0.installing marker to exist during locked download")
		}

		// Concurrent uninstall of the only other version (1.0.0) must see the
		// installing marker via HasVersionDirs() and NOT remove the SDK dir.
		if err := s.Uninstall("1.0.0"); err != nil {
			t.Fatalf("Uninstall(1.0.0) during locked download of 2.0.0 failed: %v", err)
		}
		if !s.HasVersionDirs() {
			t.Error("HasVersionDirs() = false during locked download; uninstall would delete SDK dir")
			// Simulate uninstallResolved deleting the SDK dir when HasVersionDirs() is false.
			_ = util.RemoveTree(s.Metadata().SdkInstalledPath)
		}

		// A prefix install resolving to 2.0.0 must wait rather than fail on the lock.
		prefixDone := make(chan error, 1)
		go func() {
			_, err := s.InstallResolvedWithOptions("2", InstallOptions{})
			prefixDone <- err
		}()

		unblock()

		if err := <-installDone; err != nil {
			t.Fatalf("locked install of 2.0.0 failed: %v", err)
		}
		if err := <-prefixDone; err != nil {
			t.Fatalf("concurrent prefix install of 2 failed instead of waiting: %v", err)
		}
		if !s.CheckRuntimeExist("2.0.0") {
			t.Fatal("2.0.0 is not installed after locked download")
		}
	})

	t.Run("reinstall --locked keeps intact version visible without marker while blocking uninstall and prefix install", func(t *testing.T) {
		downloading := make(chan struct{})
		release := make(chan struct{})
		var serveBad atomic.Bool
		var once, releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1.tar.gz":
				if serveBad.Load() {
					once.Do(func() { close(downloading) })
					<-release
					_, _ = w.Write(badArchive)
					return
				}
				_, _ = w.Write(archiveV1)
			case "/v2.tar.gz":
				_, _ = w.Write(archiveV2)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		defer unblock()

		prefixStarted := make(chan struct{})
		var prefixOnce sync.Once
		s := newTestSDK(t, &testPlugin{
			preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
				switch ctx.Version {
				case "1.0.0", "1":
					if ctx.Version == "1" {
						prefixOnce.Do(func() { close(prefixStarted) })
					}
					sha := sumV1
					if serveBad.Load() {
						sha = badSum
					}
					return &plugin.PreInstallHookResult{
						PreInstallPackageItem: &plugin.PreInstallPackageItem{
							Version:      "1.0.0",
							Path:         srv.URL + "/v1.tar.gz",
							CheckSumItem: &plugin.CheckSumItem{Sha256: sha},
						},
					}, nil
				case "2.0.0":
					return &plugin.PreInstallHookResult{
						PreInstallPackageItem: &plugin.PreInstallPackageItem{
							Version:      "2.0.0",
							Path:         srv.URL + "/v2.tar.gz",
							CheckSumItem: &plugin.CheckSumItem{Sha256: sumV2},
						},
					}, nil
				default:
					return nil, nil
				}
			},
		})
		s.envContext.UserConfig.Proxy = config.EmptyProxy

		lockedV1 := &LockedInstall{
			Version: "1.0.0",
			Sources: []pathmeta.LockedSource{{Name: "test-sdk", URL: srv.URL + "/v1.tar.gz", Checksum: "sha256:" + sumV1}},
		}
		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: lockedV1}); err != nil {
			t.Fatalf("initial install of 1.0.0 failed: %v", err)
		}
		if _, err := s.InstallResolvedWithOptions("2.0.0", InstallOptions{}); err != nil {
			t.Fatalf("initial install of 2.0.0 failed: %v", err)
		}
		toolFile := filepath.Join(s.Metadata().SdkInstalledPath, "v-1.0.0", "test-sdk-1.0.0", "tool.txt")

		serveBad.Store(true)
		reinstallDone := make(chan error, 1)
		go func() {
			_, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Reinstall: true, Locked: lockedV1})
			reinstallDone <- err
		}()

		<-downloading

		// No .installing marker during download of --reinstall --locked on an intact
		// installation: an abrupt kill (SIGINT/SIGKILL) must leave 1.0.0 visible.
		if s.hasPendingInstall("1.0.0") {
			t.Error(".v-1.0.0.installing marker must not be written before replacement during --reinstall --locked")
		}
		if !s.installationRunning("1.0.0") {
			t.Error("expected version lock for 1.0.0 to be held during --reinstall --locked")
		}
		if !s.CheckRuntimeExist("1.0.0") {
			t.Error("intact 1.0.0 should stay visible to CheckRuntimeExist during --reinstall --locked download")
		}
		// Uninstall of the version being reinstalled must be refused.
		if err := s.Uninstall("1.0.0"); err == nil {
			t.Error("Uninstall(1.0.0) succeeded during --reinstall --locked; want refusal")
		}
		// Uninstall of a sibling version must keep the SDK dir alive (HasVersionDirs == true).
		if err := s.Uninstall("2.0.0"); err != nil {
			t.Fatalf("Uninstall(2.0.0) during --reinstall --locked of 1.0.0 failed: %v", err)
		}
		if !s.HasVersionDirs() {
			t.Error("HasVersionDirs() = false during --reinstall --locked; uninstall would delete SDK dir")
		}
		// A concurrent exact plain install must see the busy lock rather than racing.
		if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{}); err == nil {
			t.Error("concurrent plain Install(1.0.0) succeeded during --reinstall --locked; want lock refusal")
		}
		// A concurrent prefix install resolving to 1.0.0 must wait until the reinstall ends.
		prefixDone := make(chan error, 1)
		go func() {
			_, err := s.InstallResolvedWithOptions("1", InstallOptions{})
			prefixDone <- err
		}()
		<-prefixStarted
		select {
		case err := <-prefixDone:
			t.Fatalf("concurrent prefix install returned early (%v) before --reinstall --locked finished", err)
		case <-time.After(30 * time.Millisecond):
		}

		unblock()

		if err := <-reinstallDone; err == nil {
			t.Fatal("expected tampered --reinstall --locked to fail")
		}
		if err := <-prefixDone; err != nil {
			t.Fatalf("concurrent prefix install of 1 failed instead of waiting: %v", err)
		}
		if s.hasPendingInstall("1.0.0") {
			t.Error(".v-1.0.0.installing marker was left behind after failed --reinstall --locked")
		}
		if !s.CheckRuntimeExist("1.0.0") {
			t.Error("existing 1.0.0 installation is no longer recognized after failed --reinstall --locked")
		}
		if got, err := os.ReadFile(toolFile); err != nil || string(got) != "v1\n" {
			t.Fatalf("existing installation file = %q, %v; want v1", got, err)
		}
	})
}

func TestInstallLockedReinstallKeepsRecordedOptions(t *testing.T) {
	archive, sum := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("ok\n")})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	var seenFlavors []string
	s := newTestSDK(t, &testPlugin{
		preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			seenFlavors = append(seenFlavors, ctx.Options["flavor"])
			return &plugin.PreInstallHookResult{
				PreInstallPackageItem: &plugin.PreInstallPackageItem{
					Version:      "1.0.0",
					Path:         srv.URL + "/pkg.tar.gz",
					CheckSumItem: &plugin.CheckSumItem{Sha256: sum},
				},
			}, nil
		},
	})
	s.envContext.UserConfig.Proxy = config.EmptyProxy

	locked := &LockedInstall{
		Version: "1.0.0",
		Sources: []pathmeta.LockedSource{{Name: "test-sdk", URL: srv.URL + "/pkg.tar.gz", Checksum: "sha256:" + sum}},
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{
		ToolOptions: map[string]string{"flavor": "full"},
		Locked:      locked,
	}); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}
	// Reinstall with --locked while caller passes changed project options ("slim"):
	// recorded receipt options ("full") must win, just like plain --reinstall.
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{
		Reinstall:   true,
		ToolOptions: map[string]string{"flavor": "slim"},
		Locked:      locked,
	}); err != nil {
		t.Fatalf("reinstall --locked failed: %v", err)
	}
	if len(seenFlavors) != 2 || seenFlavors[0] != "full" || seenFlavors[1] != "full" {
		t.Fatalf("PreInstall saw flavors %v, want [full full]", seenFlavors)
	}
}

func TestInstallLockedReinstallTamperedAdditionPreservesExisting(t *testing.T) {
	mainArchive, mainSum := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("original-main\n")})
	goodExtra, goodExtraSum := makeTestTarGz(t, map[string][]byte{"extra/extra.txt": []byte("original-extra\n")})
	badExtra, badExtraSum := makeTestTarGz(t, map[string][]byte{"extra/extra.txt": []byte("tampered-extra\n")})

	var serveBadExtra atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/main.tar.gz":
			_, _ = w.Write(mainArchive)
		case "/extra.tar.gz":
			if serveBadExtra.Load() {
				_, _ = w.Write(badExtra)
				return
			}
			_, _ = w.Write(goodExtra)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var postCalls atomic.Int32
	s := newTestSDK(t, &testPlugin{
		preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			extraSha := goodExtraSum
			if serveBadExtra.Load() {
				extraSha = badExtraSum
			}
			return &plugin.PreInstallHookResult{
				PreInstallPackageItem: &plugin.PreInstallPackageItem{
					Version:      "1.0.0",
					Path:         srv.URL + "/main.tar.gz",
					CheckSumItem: &plugin.CheckSumItem{Sha256: mainSum},
				},
				Addition: []*plugin.PreInstallPackageItem{
					{
						Name:         "extra",
						Version:      "1.0.0",
						Path:         srv.URL + "/extra.tar.gz",
						CheckSumItem: &plugin.CheckSumItem{Sha256: extraSha},
					},
				},
			}, nil
		},
		postInstall: func(ctx *plugin.PostInstallHookCtx) error {
			postCalls.Add(1)
			return nil
		},
	})
	s.envContext.UserConfig.Proxy = config.EmptyProxy

	locked := &LockedInstall{
		Version: "1.0.0",
		Sources: []pathmeta.LockedSource{
			{Name: "test-sdk", URL: srv.URL + "/main.tar.gz", Checksum: "sha256:" + mainSum},
			{Name: "extra", URL: srv.URL + "/extra.tar.gz", Checksum: "sha256:" + goodExtraSum},
		},
	}

	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: locked}); err != nil {
		t.Fatalf("initial locked install failed: %v", err)
	}
	if postCalls.Load() != 1 {
		t.Fatalf("PostInstall ran %d times, want 1", postCalls.Load())
	}

	sdkDir := s.Metadata().SdkInstalledPath
	mainFile := filepath.Join(sdkDir, "v-1.0.0", "test-sdk-1.0.0", "tool.txt")
	extraFile := filepath.Join(sdkDir, "v-1.0.0", "add-extra-1.0.0", "extra.txt")
	sentinelFile := filepath.Join(sdkDir, "v-1.0.0", "test-sdk-1.0.0", "sentinel.txt")
	if err := os.WriteFile(sentinelFile, []byte("keep-me\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Main matches, addition is tampered -> must fail before removing v-1.0.0,
	// without unpacking main, without running PostInstall, and leave no marker.
	serveBadExtra.Store(true)
	_, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Reinstall: true, Locked: locked})
	if err == nil {
		t.Fatal("expected --reinstall --locked with tampered addition to fail")
	}
	if !strings.Contains(err.Error(), goodExtraSum) || !strings.Contains(err.Error(), badExtraSum) {
		t.Errorf("error %q should name locked and actual addition checksums", err.Error())
	}
	if postCalls.Load() != 1 {
		t.Fatalf("PostInstall ran during failed tampered-addition reinstall (%d calls)", postCalls.Load())
	}
	if s.hasPendingInstall("1.0.0") {
		t.Error(".v-1.0.0.installing marker was left behind")
	}
	if downloads, _ := filepath.Glob(filepath.Join(sdkDir, ".download-*")); len(downloads) != 0 {
		t.Errorf("download directories left behind: %v", downloads)
	}
	if got, err := os.ReadFile(mainFile); err != nil || string(got) != "original-main\n" {
		t.Fatalf("existing main file lost or altered: %q, %v", got, err)
	}
	if got, err := os.ReadFile(extraFile); err != nil || string(got) != "original-extra\n" {
		t.Fatalf("existing addition file lost or altered: %q, %v", got, err)
	}
	if got, err := os.ReadFile(sentinelFile); err != nil || string(got) != "keep-me\n" {
		t.Fatalf("existing installation sentinel lost (old directory was removed): %q, %v", got, err)
	}
}

func TestInstallLockedAlreadyInstalledFollowsLockCheckSemantics(t *testing.T) {
	archive, sum := makeTestTarGz(t, map[string][]byte{"pkg/tool.txt": []byte("ok\n")})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	defer srv.Close()

	s := newTestSDK(t, &testPlugin{
		preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			return &plugin.PreInstallHookResult{
				PreInstallPackageItem: &plugin.PreInstallPackageItem{
					Version:      "1.0.0",
					Path:         srv.URL + "/pkg.tar.gz",
					CheckSumItem: &plugin.CheckSumItem{Sha256: sum},
				},
			}, nil
		},
	})
	s.envContext.UserConfig.Proxy = config.EmptyProxy

	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{}); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	sdkDir := s.Metadata().SdkInstalledPath
	receiptFile := filepath.Join(sdkDir, "v-1.0.0", ".vfox-receipt.json")

	// 1. Different checksum algorithm (lock sha512, receipt sha256) -> notice + nil error.
	var notices bytes.Buffer
	diffAlgoLock := &LockedInstall{
		Version:      "1.0.0",
		Sources:      []pathmeta.LockedSource{{Name: "test-sdk", Checksum: "sha512:" + strings.Repeat("b", 128)}},
		NoticeWriter: &notices,
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: diffAlgoLock}); err != nil {
		t.Fatalf("different checksum algorithm should emit notice and succeed, got %v", err)
	}
	if !strings.Contains(notices.String(), "notice:") || !strings.Contains(notices.String(), "not compared") {
		t.Errorf("notices = %q, want notice about checksum not compared", notices.String())
	}

	// 2. Adopted receipt (no sources) -> notice + nil error.
	notices.Reset()
	if err := os.Remove(receiptFile); err != nil {
		t.Fatal(err)
	}
	if adopted, err := s.Adopt("1.0.0"); err != nil || !adopted {
		t.Fatalf("Adopt(1.0.0) = %v, %v", adopted, err)
	}
	validLock := &LockedInstall{
		Version:      "1.0.0",
		Sources:      []pathmeta.LockedSource{{Name: "test-sdk", Checksum: "sha256:" + sum}},
		NoticeWriter: &notices,
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: validLock}); err != nil {
		t.Fatalf("adopted receipt should emit notice and succeed, got %v", err)
	}
	if !strings.Contains(notices.String(), "notice:") || !strings.Contains(notices.String(), "not compared") {
		t.Errorf("notices = %q, want notice about adopted receipt not compared", notices.String())
	}

	// 3. Adopted receipt with NO sources in vfox.lock -> notice + nil error (parity with lock --check),
	//    while --reinstall --locked still refuses because a download is required.
	notices.Reset()
	emptyLock := &LockedInstall{
		Version:      "1.0.0",
		NoticeWriter: &notices,
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: emptyLock}); err != nil {
		t.Fatalf("adopted receipt with no lock sources should emit notice and succeed, got %v", err)
	}
	if !strings.Contains(notices.String(), "notice:") || !strings.Contains(notices.String(), "not compared") {
		t.Errorf("notices = %q, want notice about adopted receipt not compared", notices.String())
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Reinstall: true, Locked: emptyLock}); err == nil || !strings.Contains(err.Error(), "has no sources recorded") {
		t.Fatalf("reinstall --locked with no lock sources: err = %v, want has no sources recorded", err)
	}

	// 4. Adopted receipt STILL fails closed on malformed/unsupported checksum in vfox.lock.
	badLock := &LockedInstall{
		Version: "1.0.0",
		Sources: []pathmeta.LockedSource{{Name: "test-sdk", Checksum: "blake2b:1234"}},
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: badLock}); err == nil || !strings.Contains(err.Error(), "unsupported checksum type") {
		t.Fatalf("adopted receipt with unsupported lock checksum: err = %v, want unsupported checksum type", err)
	}

	// 5. Normal receipt (with sources) and empty locked.Sources -> notice + nil error (parity with lock --check).
	notices.Reset()
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Reinstall: true}); err != nil {
		t.Fatalf("reinstall failed: %v", err)
	}
	if _, err := s.InstallResolvedWithOptions("1.0.0", InstallOptions{Locked: emptyLock}); err != nil {
		t.Fatalf("normal receipt with no lock sources should emit notice and succeed, got %v", err)
	}
	if !strings.Contains(notices.String(), "notice:") || !strings.Contains(notices.String(), "no sources") {
		t.Errorf("notices = %q, want notice about lock having no sources", notices.String())
	}
}
