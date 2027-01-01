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

package internal

import (
	"archive/zip"
	"bytes"
	"fmt"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/shared/util"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/version-fox/vfox/internal/config"
)

func TestAddAndInstallSharedDirectoriesRespectUmask(t *testing.T) {
	old := syscall.Umask(002)
	defer syscall.Umask(old)

	localSource := filepath.Join(t.TempDir(), "local-sdk")
	if err := os.MkdirAll(filepath.Join(localSource, "bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localSource, "bin", "local-tool"), []byte("local"), 0644); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	writer, err := zw.Create("runtime/bin/remote-tool")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("remote")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/multi.lua":
			_, _ = fmt.Fprintf(w, `
PLUGIN = {name="multi", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}, {version="2.0.0"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.version == "1.0.0" then return {version=ctx.version, url=%q} end
  return {version=ctx.version, url=%q}
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`, localSource, server.URL+"/runtime.zip")
		case "/runtime.zip":
			_, _ = w.Write(archive.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	f := newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{Proxy: config.EmptyProxy}
	if !f.meta.Shared.Separate {
		t.Fatal("fixture shared root must be separate from the user directory")
	}
	if _, err := f.Add("multi", server.URL+"/multi.lua", ""); err != nil {
		t.Fatalf("Add: %v", err)
	}
	s, err := f.LookupSdk("multi")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Install("1.0.0"); err != nil {
		t.Fatalf("Install(local): %v", err)
	}
	if err := s.Install("2.0.0"); err != nil {
		t.Fatalf("Install(archive): %v", err)
	}

	sharedDirs := []string{
		f.meta.Shared.Installs,
		f.meta.Shared.Plugins,
		filepath.Join(f.meta.Shared.Plugins, "multi"),
		filepath.Join(f.meta.Shared.Installs, "multi"),
		filepath.Join(f.meta.Shared.Installs, "multi", "v-1.0.0"),
		filepath.Join(f.meta.Shared.Installs, "multi", "v-1.0.0", "multi-1.0.0"),
		filepath.Join(f.meta.Shared.Installs, "multi", "v-2.0.0"),
		filepath.Join(f.meta.Shared.Installs, "multi", "v-2.0.0", "multi-2.0.0"),
		filepath.Join(f.meta.Shared.Installs, "multi", "v-2.0.0", "multi-2.0.0", "bin"),
	}
	for _, dir := range sharedDirs {
		info, err := os.Stat(dir)
		if err != nil {
			t.Errorf("stat %s: %v", dir, err)
			continue
		}
		if got := info.Mode().Perm(); got != 0775 {
			t.Errorf("%s mode = %04o, want 0775", dir, got)
		}
	}
}

func TestInstallPluginInheritsSharedGroup(t *testing.T) {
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

	f := newManagerFixture(t)
	plugins := f.meta.Shared.Plugins
	if err := os.Chown(plugins, -1, group); err != nil {
		t.Skipf("cannot set shared plugin group: %v", err)
	}
	if err := os.Chmod(plugins, 0775|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "plugin.lua")
	if err := os.WriteFile(source, []byte(fmt.Sprintf(fixturePlugin, "multi", "0.0.0")), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Add("multi", source, ""); err != nil {
		t.Fatalf("Add: %v", err)
	}

	wantGID := uint32(group)
	for _, path := range []string{
		filepath.Join(plugins, "multi"),
		filepath.Join(plugins, "multi", "main.lua"),
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Sys().(*syscall.Stat_t).Gid; got != wantGID {
			t.Errorf("%s gid = %d, want shared plugin gid %d", path, got, wantGID)
		}
	}
}

func supplementaryGroupID(t *testing.T) int {
	t.Helper()
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, gid := range groups {
		if gid != os.Getgid() {
			return gid
		}
	}
	t.Skip("no supplementary group available")
	return 0
}

func TestMatchPluginsDirModeInheritsEveryEntry(t *testing.T) {
	suppGID := supplementaryGroupID(t)
	root := t.TempDir()
	pluginsDir := filepath.Join(root, "plugins")
	pluginDir := filepath.Join(pluginsDir, "demo")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(pluginsDir, -1, suppGID); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pluginsDir, 0o775); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(pluginDir, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := util.CurrentGroupIDs
	defer func() { util.CurrentGroupIDs = orig }()
	util.CurrentGroupIDs = func() (map[int]struct{}, error) {
		return map[int]struct{}{suppGID: {}}, nil
	}
	m := &Manager{RuntimeEnvContext: &env.RuntimeEnvContext{PathMeta: &pathmeta.PathMeta{Shared: pathmeta.SharedPaths{Plugins: pluginsDir}}}}
	m.matchPluginsDirMode(pluginDir)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Sys().(*syscall.Stat_t).Gid; got != uint32(suppGID) {
		t.Fatalf("plugin file gid = %d, want inherited %d", got, suppGID)
	}
}
