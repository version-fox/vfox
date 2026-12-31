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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"testing"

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
}

func TestSharedMarkerModesAreNotRestrictedByUmask(t *testing.T) {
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
	if got := info.Mode().Perm(); got != 0644 {
		t.Errorf("shared marker mode = %04o, want 0644", got)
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
	if got, want := info.Mode().Perm(), controlInfo.Mode().Perm(); got != want {
		t.Errorf("receipt mode = %04o, want mode of a regular file created under the same umask and ACL (%04o)", got, want)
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
	if got, want := receiptInfo.Mode().Perm(), controlInfo.Mode().Perm(); got != want {
		t.Errorf("shared receipt mode = %04o, want mode of a regular file created under the same umask and ACL (%04o)", got, want)
	}
	p.postInstall = func(*plugin.PostInstallHookCtx) error {
		rootInfo, err := os.Stat(s.packagePath("1.0"))
		if err != nil {
			return err
		}
		if rootInfo.Mode()&os.ModeSetgid == 0 {
			t.Errorf("installation root mode = %v, want setgid before PostInstall", rootInfo.Mode())
		}
		payloadInfo, err := os.Stat(filepath.Join(s.mainRuntimePath("1.0"), "bin", "tool"))
		if err != nil {
			return err
		}
		if got := payloadInfo.Sys().(*syscall.Stat_t).Gid; got != wantGID {
			t.Errorf("moved payload gid during PostInstall = %d, want %d", got, wantGID)
		}
		return nil
	}
	mustInstall(t, s, "1.0")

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
}
