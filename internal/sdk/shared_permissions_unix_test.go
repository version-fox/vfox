//go:build !windows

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

package sdk

import (
	"archive/zip"
	"fmt"
	"github.com/version-fox/vfox/internal/shared/util"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/plugin"
)

func TestSharedInstallTempDirectoriesRespectUmask(t *testing.T) {
	old := syscall.Umask(002)
	defer syscall.Umask(old)

	s := newTestSDK(t, &testPlugin{})
	s.envContext.PathMeta.Shared.Separate = true
	if got := s.envContext.PathMeta.Shared.DirAuth(); got != 0777 {
		t.Fatalf("shared directory mode = %04o, want 0777", got)
	}

	installs := filepath.Join(t.TempDir(), "installs")
	s.envContext.PathMeta.Shared.Installs = installs
	if _, err := os.Lstat(installs); !os.IsNotExist(err) {
		t.Fatalf("install root must be absent before acquiring its lock: %v", err)
	}
	parent := filepath.Dir(installs)
	control := filepath.Join(parent, "control-0777")
	if err := os.Mkdir(control, s.envContext.PathMeta.Shared.DirAuth()); err != nil {
		t.Fatal(err)
	}
	controlInfo, err := os.Stat(control)
	if err != nil {
		t.Fatal(err)
	}
	restricted := filepath.Join(parent, "control-0755")
	if err := os.Mkdir(restricted, 0755); err != nil {
		t.Fatal(err)
	}
	restrictedInfo, err := os.Stat(restricted)
	if err != nil {
		t.Fatal(err)
	}
	if controlInfo.Mode().Perm() == restrictedInfo.Mode().Perm() {
		t.Fatalf("filesystem mode %04o does not distinguish shared 0777 from owner-only 0755 creation", controlInfo.Mode().Perm())
	}

	lock, err := AcquireInstallLock(s.rootLockPath(), s.envContext.PathMeta.Shared.DirAuth())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lock.Close(); err != nil {
			t.Errorf("close install-root lock: %v", err)
		}
	}()
	info, err := os.Stat(installs)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != controlInfo.Mode().Perm() {
		t.Fatalf("install-root lock parent mode = %04o, want mode produced by shared 0777 creation (%04o)", got, controlInfo.Mode().Perm())
	}
	if got := info.Mode().Perm(); got == restrictedInfo.Mode().Perm() {
		t.Fatalf("install-root lock parent mode = %04o, same as owner-only 0755 creation", got)
	}
	u, err := url.Parse("https://example.com/sdk.zip")
	if err != nil {
		t.Fatal(err)
	}
	d := &archiveDownload{installPath: s.InstallPath, dirMode: s.envContext.PathMeta.Shared.DirAuth(), url: u}
	if err := d.start(&http.Response{ContentLength: 1}); err != nil {
		t.Fatal(err)
	}
	defer d.discard()
	info, err = os.Stat(filepath.Dir(d.path))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0775 {
		t.Errorf("shared download directory mode = %04o, want 0775", got)
	}
	packagePath := s.packagePath("kept")
	if err := os.MkdirAll(packagePath, 0775); err != nil {
		t.Fatal(err)
	}
	keptPath, err := s.keepLocalFiles("kept")
	if err != nil {
		t.Fatal(err)
	}
	keptInfo, err := os.Stat(filepath.Dir(keptPath))
	if err != nil {
		t.Fatal(err)
	}
	if got := keptInfo.Mode().Perm(); got != 0775 {
		t.Errorf("shared kept-files directory mode = %04o, want 0775", got)
	}
}

func TestSingleUserTempDirectoriesStayPrivate(t *testing.T) {
	old := syscall.Umask(002)
	defer syscall.Umask(old)

	s := newTestSDK(t, &testPlugin{})
	u, err := url.Parse("https://example.com/sdk.zip")
	if err != nil {
		t.Fatal(err)
	}
	d := &archiveDownload{installPath: s.InstallPath, dirMode: s.temporaryDirectoryMode(), url: u}
	if err := d.start(&http.Response{ContentLength: 1}); err != nil {
		t.Fatal(err)
	}
	defer d.discard()
	info, err := os.Stat(filepath.Dir(d.path))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0700 {
		t.Errorf("single-user download directory mode = %04o, want 0700", got)
	}

	packagePath := s.packagePath("kept")
	if err := os.MkdirAll(packagePath, 0755); err != nil {
		t.Fatal(err)
	}
	keptPath, err := s.keepLocalFiles("kept")
	if err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(filepath.Dir(keptPath))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0700 {
		t.Errorf("single-user kept-files directory mode = %04o, want 0700", got)
	}
}

func TestSharedMarkerModesRespectUmask(t *testing.T) {
	old := syscall.Umask(077)
	defer syscall.Umask(old)
	path := filepath.Join(t.TempDir(), ".v-1.0.receipt")
	if err := writeFileReplacing(path, []byte("receipt"), 0644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0600 {
		t.Errorf("shared marker mode = %04o, want 0600 after umask 077", got)
	}
}

func TestReceiptModeRespectsUmask022(t *testing.T) {
	old := syscall.Umask(022)
	defer syscall.Umask(old)

	dir := t.TempDir()
	controlPath := filepath.Join(dir, "control")
	if err := os.WriteFile(controlPath, nil, 0666); err != nil {
		t.Fatal(err)
	}
	controlInfo, err := os.Stat(controlPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeReceipt(dir, &Receipt{Schema: receiptSchema}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(receiptPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0644 {
		t.Errorf("receipt mode = %04o, want 0644", got)
	}
	if got, want := controlInfo.Mode().Perm(), os.FileMode(0644); got != want {
		t.Errorf("control mode = %04o, want 0644 under umask 022", got)
	}
}

func TestInstallInheritsSharedGroupForMovedLocalPayload(t *testing.T) {
	groups, err := os.Getgroups()
	if err != nil {
		t.Skipf("Getgroups: %v", err)
	}
	group := -1
	for _, gid := range groups {
		if gid != os.Getgid() {
			group = gid
			break
		}
	}
	if group < 0 {
		t.Skip("no supplementary group different from the primary group")
	}

	source := filepath.Join(t.TempDir(), "source")
	if err := os.MkdirAll(filepath.Join(source, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "bin", "tool"), []byte("tool"), 0644); err != nil {
		t.Fatal(err)
	}
	p := &testPlugin{preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{
			Version: ctx.Version,
			Path:    source,
		}}, nil
	}}
	s := newTestSDK(t, p)
	s.envContext.UserConfig.Proxy = config.EmptyProxy
	s.envContext.PathMeta.Shared.Separate = true
	installs := s.envContext.PathMeta.Shared.Installs
	if err := os.MkdirAll(installs, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(installs, -1, group); err != nil {
		t.Skipf("cannot set shared install group: %v", err)
	}
	if err := os.Chmod(installs, 0775|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.InstallPath, 0775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.InstallPath, 0775|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(s.InstallPath, -1, group); err != nil {
		t.Skipf("cannot set SDK install directory group: %v", err)
	}
	installRoot, err := os.Stat(installs)
	if err != nil {
		t.Fatal(err)
	}
	wantGID := installRoot.Sys().(*syscall.Stat_t).Gid

	old := syscall.Umask(002)
	defer syscall.Umask(old)
	receiptDir := filepath.Join(t.TempDir(), "version")
	if err := os.Mkdir(receiptDir, 0775); err != nil {
		t.Fatal(err)
	}
	controlPath := filepath.Join(receiptDir, "control")
	if err := os.WriteFile(controlPath, nil, 0666); err != nil {
		t.Fatal(err)
	}
	controlInfo, err := os.Stat(controlPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeReceipt(receiptDir, &Receipt{Schema: receiptSchema}); err != nil {
		t.Fatal(err)
	}
	receiptInfo, err := os.Stat(receiptPath(receiptDir))
	if err != nil {
		t.Fatal(err)
	}
	if got := receiptInfo.Mode().Perm(); got != 0644 {
		t.Errorf("shared receipt mode = %04o, want 0644", got)
	}
	if got, want := controlInfo.Mode().Perm(), os.FileMode(0664); got != want {
		t.Errorf("control mode = %04o, want 0664 under umask 002", got)
	}
	additionChecked := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		payloadInfo, err := os.Stat(filepath.Join(s.mainRuntimePath("1.0"), "bin", "tool"))
		if err == nil {
			if got := payloadInfo.Sys().(*syscall.Stat_t).Gid; got != wantGID {
				err = fmt.Errorf("main payload gid before addition download = %d, want %d", got, wantGID)
			}
		}
		additionChecked <- err
		_, _ = w.Write([]byte("addition"))
	}))
	defer server.Close()
	p.preInstall = func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		return &plugin.PreInstallHookResult{
			PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ctx.Version, Path: source},
			Addition: []*plugin.PreInstallPackageItem{{
				Name: "extra", Version: "1", Path: server.URL + "/addition.bin",
			}},
		}, nil
	}
	origCurrentGroupIDs := util.CurrentGroupIDs
	defer func() { util.CurrentGroupIDs = origCurrentGroupIDs }()
	p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
		rootInfo, err := os.Stat(ctx.RootPath)
		if err != nil {
			return err
		}
		if runtime.GOOS == "linux" && rootInfo.Mode()&os.ModeSetgid == 0 {
			t.Errorf("installation root mode = %v, want setgid before PostInstall", rootInfo.Mode())
		}
		if runtime.GOOS == "darwin" && rootInfo.Mode().Perm()&0020 == 0 {
			t.Errorf("installation root mode = %v, want group-writable before PostInstall", rootInfo.Mode())
		}
		if got := rootInfo.Sys().(*syscall.Stat_t).Gid; got != wantGID {
			t.Errorf("installation root gid during PostInstall = %d, want %d", got, wantGID)
		}
		payloadInfo, err := os.Stat(filepath.Join(s.mainRuntimePath("1.0"), "bin", "tool"))
		if err != nil {
			return err
		}
		if got := payloadInfo.Sys().(*syscall.Stat_t).Gid; got != wantGID {
			t.Errorf("moved payload gid during PostInstall = %d, want %d", got, wantGID)
		}
		postInstallFile := filepath.Join(ctx.RootPath, "post-install-file")
		if err := os.WriteFile(postInstallFile, []byte("post install"), 0644); err != nil {
			return err
		}
		if err := os.Chown(postInstallFile, -1, os.Getgid()); err != nil {
			return err
		}
		// Exclude the primary gid from membership for the post-PostInstall pass:
		// it must inherit every entry, including this file, even though the
		// skipping variants would leave it unchanged.
		util.CurrentGroupIDs = func() (map[int]struct{}, error) {
			return map[int]struct{}{int(wantGID): {}}, nil
		}
		built := filepath.Join(s.mainRuntimePath("1.0"), "bin", "built")
		if err := os.MkdirAll(filepath.Join(built, "module"), 0777); err != nil {
			return err
		}
		for _, path := range []string{built, filepath.Join(built, "module")} {
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			if got := info.Sys().(*syscall.Stat_t).Gid; got != wantGID {
				t.Errorf("%s gid during PostInstall = %d, want inherited shared gid %d", path, got, wantGID)
			}
			if runtime.GOOS == "linux" && info.Mode()&os.ModeSetgid == 0 {
				t.Errorf("%s mode during PostInstall = %v, want inherited setgid", path, info.Mode())
			}
		}
		return nil
	}
	mustInstall(t, s, "1.0")
	if err := <-additionChecked; err != nil {
		t.Fatal(err)
	}

	parentInfo, err := os.Stat(s.InstallPath)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(s.mainRuntimePath("1.0"), "bin", "tool")
	payloadInfo, err := os.Stat(payload)
	if err != nil {
		t.Fatal(err)
	}
	parentGID := parentInfo.Sys().(*syscall.Stat_t).Gid
	if got := payloadInfo.Sys().(*syscall.Stat_t).Gid; got != parentGID {
		t.Errorf("moved payload gid = %d, want shared install gid %d", got, parentGID)
	}
	for _, path := range []string{
		filepath.Join(s.packagePath("1.0"), "add-extra-1", "addition.bin"),
		filepath.Join(s.packagePath("1.0"), "post-install-file"),
		filepath.Join(s.mainRuntimePath("1.0"), "bin", "built", "module"),
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Sys().(*syscall.Stat_t).Gid; got != parentGID {
			t.Errorf("%s gid = %d, want shared install gid %d", path, got, parentGID)
		}
	}
}

func TestFailedInstallRestoresMovedLocalPayloadGroup(t *testing.T) {
	groups, err := os.Getgroups()
	if err != nil {
		t.Skipf("Getgroups: %v", err)
	}
	group := -1
	for _, gid := range groups {
		if gid != os.Getgid() {
			group = gid
			break
		}
	}
	if group < 0 {
		t.Skip("no supplementary group different from the primary group")
	}

	source := filepath.Join(t.TempDir(), "source")
	bin := filepath.Join(source, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(bin, "tool")
	if err := os.WriteFile(payload, []byte("tool"), 0644); err != nil {
		t.Fatal(err)
	}
	p := &testPlugin{
		preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
			return &plugin.PreInstallHookResult{
				PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ctx.Version, Path: source},
			}, nil
		},
	}
	s := newTestSDK(t, p)
	p.postInstall = func(*plugin.PostInstallHookCtx) error {
		path := filepath.Join(s.mainRuntimePath("1.0"), "bin", "tool")
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if got := info.Sys().(*syscall.Stat_t).Gid; got != uint32(group) {
			t.Errorf("moved payload gid during failed PostInstall = %d, want shared gid %d", got, group)
		}
		if runtime.GOOS == "linux" {
			binInfo, err := os.Stat(filepath.Join(s.mainRuntimePath("1.0"), "bin"))
			if err != nil {
				return err
			}
			if binInfo.Mode()&os.ModeSetgid == 0 {
				t.Errorf("moved payload bin mode during failed PostInstall = %v, want setgid", binInfo.Mode())
			}
		}
		return fmt.Errorf("intentional PostInstall failure")
	}
	s.envContext.UserConfig.Proxy = config.EmptyProxy
	s.envContext.PathMeta.Shared.Separate = true
	installs := s.envContext.PathMeta.Shared.Installs
	if err := os.MkdirAll(installs, 0777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(installs, -1, group); err != nil {
		t.Skipf("cannot set shared install group: %v", err)
	}
	if err := os.Chmod(installs, 0775|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.InstallPath, 0775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(s.InstallPath, -1, group); err != nil {
		t.Skipf("cannot set SDK install directory group: %v", err)
	}
	if err := os.Chmod(s.InstallPath, 0775|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}

	if err := s.Install("1.0"); err == nil {
		t.Fatal("Install() error = nil, want PostInstall failure")
	}
	for _, path := range []string{source, bin, payload} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Sys().(*syscall.Stat_t).Gid; got != uint32(os.Getgid()) {
			t.Errorf("%s gid after rollback = %d, want original gid %d", path, got, os.Getgid())
		}
		if info.IsDir() && info.Mode()&os.ModeSetgid != 0 {
			t.Errorf("%s mode after rollback = %v, want original mode without setgid", path, info.Mode())
		}
	}
}

func TestUnpackStagedSDKMakesExistingDirectoriesGroupWritable(t *testing.T) {
	old := syscall.Umask(002)
	defer syscall.Umask(old)

	s := newTestSDK(t, &testPlugin{})
	s.envContext.PathMeta.Shared.Separate = true
	if err := os.MkdirAll(s.InstallPath, s.envContext.PathMeta.Shared.DirAuth()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.InstallPath, 0775); err != nil {
		t.Fatal(err)
	}
	dest := s.mainRuntimePath("1.0")
	bin := filepath.Join(dest, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(bin, 0700); err != nil {
		t.Fatal(err)
	}

	stageDir := t.TempDir()
	staged := filepath.Join(stageDir, "stage.zip")
	archive, err := os.Create(staged)
	if err != nil {
		t.Fatal(err)
	}
	zipWriter := zip.NewWriter(archive)
	entry, err := zipWriter.Create("bin/tool")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte("tool")); err != nil {
		t.Fatal(err)
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := s.unpackStagedSdk(&plugin.PreInstallPackageItem{Name: "test-sdk", Version: "1.0"}, staged, dest); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dest, bin} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm() & 0020; got == 0 {
			t.Errorf("%s mode = %04o, want group-write permission", path, info.Mode().Perm())
		}
	}
}
