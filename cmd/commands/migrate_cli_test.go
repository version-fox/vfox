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

package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/env"
)

// installRootRewrite records the roots passed to RewriteInstallRootInRegistry.
type installRootRewrite struct {
	calls            int
	oldRoot, newRoot string
	err              error
}

func stubInstallRootRewrite(t *testing.T) *installRootRewrite {
	t.Helper()
	rec := &installRootRewrite{}
	previous := env.RewriteInstallRootInRegistry
	env.RewriteInstallRootInRegistry = func(oldRoot, newRoot string) error {
		rec.calls++
		rec.oldRoot, rec.newRoot = oldRoot, newRoot
		return rec.err
	}
	t.Cleanup(func() { env.RewriteInstallRootInRegistry = previous })
	return rec
}

func sameLinkTarget(got, want string) bool {
	clean := func(p string) string {
		p = strings.TrimPrefix(p, `\\?\`)
		p = strings.TrimPrefix(p, `\??\`)
		return filepath.Clean(p)
	}
	got, want = clean(got), clean(want)
	if got == want {
		return true
	}
	return runtime.GOOS == "windows" && strings.EqualFold(got, want)
}

func linkTarget(t *testing.T, link string) string {
	t.Helper()
	got, err := env.ReadDirSymlink(link)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestMigrateMovesInstallRoot moves the default install root, records it, and
// points an existing global link at the moved runtime.
func TestMigrateMovesInstallRoot(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	rec := stubInstallRootRewrite(t)
	runtime := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	link := filepath.Join(f.userHome, "sdks", "alpha")
	must(t, os.MkdirAll(filepath.Dir(link), 0755))
	linkDirectory(t, runtime, link)

	dest := filepath.Join(f.root, "sdks-store")
	f.run(t, "migrate", dest).mustSucceed(t, "migrate")

	moved := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
	if !exists(filepath.Join(moved, "bin")) {
		t.Fatalf("bin missing at %s", moved)
	}
	if exists(filepath.Join(f.shared, "cache", "alpha")) {
		t.Fatal("install still under the old root")
	}
	if !exists(filepath.Join(f.shared, "plugin", "alpha", "main.lua")) {
		t.Fatal("plugin was moved")
	}
	if got := strings.TrimSpace(f.run(t, "config", "storage.sdkPath").mustSucceed(t, "config storage.sdkPath").stdout); got != dest {
		t.Fatalf("storage.sdkPath = %q, want %q", got, dest)
	}
	if got := linkTarget(t, link); !sameLinkTarget(got, moved) {
		t.Fatalf("global link -> %q, want %q", got, moved)
	}
	oldRoot := filepath.Join(f.shared, "cache")
	if rec.calls != 1 || rec.oldRoot != oldRoot || rec.newRoot != dest {
		t.Fatalf("registry rewrite %q -> %q (%d calls), want %q -> %q once", rec.oldRoot, rec.newRoot, rec.calls, oldRoot, dest)
	}
}

// A custom install root is what moves, and the user's other settings stay.
func TestMigrateCustomRootKeepsOtherSettings(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	custom := filepath.Join(f.root, "custom-sdks")
	main := filepath.Join(custom, "alpha", "v-1.0.0", "alpha-1.0.0")
	must(t, os.MkdirAll(filepath.Join(main, "bin"), 0755))
	writeCommand(t, filepath.Join(main, "bin"), "alphatool")
	f.writeUserConfig(t, "# keep me\npath:\n  mode: legacy\nstorage:\n  sdkPath: "+strconv.Quote(custom)+"\n")

	dest := filepath.Join(f.root, "other-sdks")
	f.run(t, "migrate", dest).mustSucceed(t, "migrate")

	if !exists(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "bin")) {
		t.Fatal("install was not moved out of the custom root")
	}
	if exists(filepath.Join(custom, "alpha")) {
		t.Fatal("custom root still holds the install")
	}
	out := f.run(t, "list", "alpha").mustSucceed(t, "list alpha").output()
	mustContain(t, "list alpha", out, "1.0.0")
	user := readFile(t, filepath.Join(f.userHome, "config.yaml"))
	mustContain(t, "user config", user, "# keep me", "legacy", "other-sdks")
	mustNotContain(t, "user config", user, "custom-sdks")
	if got := strings.TrimSpace(f.run(t, "config", "storage.sdkPath").mustSucceed(t, "config").stdout); got != dest {
		t.Fatalf("storage.sdkPath = %q, want %q", got, dest)
	}
}

func TestMigrateEmptyInstallRoot(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	dest := filepath.Join(f.root, "empty-dest")

	f.run(t, "migrate", dest).mustSucceed(t, "migrate empty root")

	info, err := os.Stat(dest)
	if err != nil || !info.IsDir() {
		t.Fatalf("destination: %v", err)
	}
	if got := strings.TrimSpace(f.run(t, "config", "storage.sdkPath").mustSucceed(t, "config").stdout); got != dest {
		t.Fatalf("storage.sdkPath = %q, want %q", got, dest)
	}
}

// A vfox link version is a symlink inside the install tree and stays one.
func TestMigrateKeepsExternalLink(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	external := f.external(t, "alphatool")
	link := filepath.Join(f.shared, "cache", "alpha", "v-hand", "alpha-hand")
	must(t, os.MkdirAll(filepath.Dir(link), 0755))
	linkDirectory(t, external, link)

	dest := filepath.Join(f.root, "linked-store")
	f.run(t, "migrate", dest).mustSucceed(t, "migrate")

	moved := filepath.Join(dest, "alpha", "v-hand", "alpha-hand")
	info, err := os.Lstat(moved)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 && !env.IsDirSymlink(moved) {
		t.Fatalf("moved runtime is not a link: mode %v", info.Mode())
	}
	if got := linkTarget(t, moved); !sameLinkTarget(got, external) {
		t.Fatalf("link -> %q, want %q", got, external)
	}
	if !exists(filepath.Join(external, "bin", commandFile("alphatool"))) {
		t.Fatal("external target was removed")
	}
}

func TestMigrateRetargetsScopeLinks(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	runtime := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	moved := filepath.Join(f.root, "scope-store", "alpha", "v-1.0.0", "alpha-1.0.0")

	session := filepath.Join(f.userHome, "tmp", "test-session")
	must(t, os.MkdirAll(session, 0755))
	inside := filepath.Join(session, "alpha")
	linkDirectory(t, runtime, inside)
	outsideDir := filepath.Join(f.root, "outside")
	must(t, os.MkdirAll(outsideDir, 0755))
	outside := filepath.Join(session, "other")
	linkDirectory(t, outsideDir, outside)
	outsideBefore := linkTarget(t, outside)

	project := filepath.Join(f.work, ".vfox", "sdks", "alpha")
	must(t, os.MkdirAll(filepath.Dir(project), 0755))
	linkDirectory(t, runtime, project)

	otherProject := filepath.Join(f.root, "other-project", ".vfox", "sdks", "alpha")
	must(t, os.MkdirAll(filepath.Dir(otherProject), 0755))
	linkDirectory(t, runtime, otherProject)
	otherBefore := linkTarget(t, otherProject)

	res := f.run(t, "migrate", filepath.Join(f.root, "scope-store")).mustSucceed(t, "migrate")
	mustContain(t, "migrate output", res.output(), "global", "current project", "session", "other projects", "vfox use")

	if got := linkTarget(t, inside); !sameLinkTarget(got, moved) {
		t.Fatalf("session link -> %q, want %q", got, moved)
	}
	if got := linkTarget(t, outside); got != outsideBefore {
		t.Fatalf("outside link -> %q, want it left as %q", got, outsideBefore)
	}
	if got := linkTarget(t, project); !sameLinkTarget(got, moved) {
		t.Fatalf("project link -> %q, want %q", got, moved)
	}
	if got := linkTarget(t, otherProject); got != otherBefore {
		t.Fatalf("other project link -> %q, want it left untouched as %q", got, otherBefore)
	}
	if env.IsDirSymlink(filepath.Join(f.shared, "cache")) {
		t.Fatal("old install root must not be replaced by a redirect symlink")
	}
}

// A session directory that `__VFOX_CURTMPPATH` names outside the tmp directory
// of the vfox home holds the current session's links too; they are retargeted
// with the others, as the success message says they were, and the links that
// point elsewhere are left alone.
func TestMigrateRetargetsSessionOutsideTheTempDir(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	runtime := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	session := filepath.Join(f.root, "elsewhere", "session")
	must(t, os.MkdirAll(session, 0755))
	f.env["__VFOX_CURTMPPATH"] = session
	inside := filepath.Join(session, "alpha")
	linkDirectory(t, runtime, inside)
	unrelatedDir := filepath.Join(f.root, "unrelated")
	must(t, os.MkdirAll(unrelatedDir, 0755))
	unrelated := filepath.Join(session, "other")
	linkDirectory(t, unrelatedDir, unrelated)
	unrelatedBefore := linkTarget(t, unrelated)

	dest := filepath.Join(f.root, "session-store")
	res := f.run(t, "migrate", dest).mustSucceed(t, "migrate with the session outside the tmp directory")
	mustContain(t, "migrate output", res.output(), "Retargeted global, current project, and session links.")

	moved := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
	if got := linkTarget(t, inside); !sameLinkTarget(got, moved) {
		t.Fatalf("session link -> %q, want %q", got, moved)
	}
	if got := linkTarget(t, unrelated); got != unrelatedBefore {
		t.Fatalf("unrelated session link -> %q, want it left as %q", got, unrelatedBefore)
	}
}

// Moving the install root changes nothing the cached `vfox env` output of
// another project is keyed on: a moved directory keeps its modification time,
// the config files of that project stay as they were, and its link still
// exists, pointing at the old root. The key names the install root as well, so
// the next `vfox env` there drops the cached output and relinks.
func TestMigrateInvalidatesTheEnvCacheOfOtherProjects(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	runtime := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")

	projectA := f.work
	projectB := filepath.Join(f.root, "project-b")
	must(t, os.MkdirAll(projectB, 0755))
	for _, dir := range []string{projectA, projectB} {
		must(t, os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	}

	// Cache the env output for project B; the run makes its project link.
	f.work = projectB
	f.runProcess(t, "env", "-s", "bash").mustSucceed(t, "env in project B")
	link := filepath.Join(projectB, ".vfox", "sdks", "alpha")
	if got := linkTarget(t, link); !sameLinkTarget(got, runtime) {
		t.Fatalf("project link of B -> %q, want %q", got, runtime)
	}

	// The next run in B hits the cache, so the state file is not rewritten.
	state := filepath.Join(f.userHome, "tmp", "test-session", "env-state.json")
	stamp := time.Unix(1234567890, 0)
	must(t, os.Chtimes(state, stamp, stamp))
	f.runProcess(t, "env", "-s", "bash").mustSucceed(t, "second env in project B")
	info, err := os.Stat(state)
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("the second run in B was not a cache hit: mtime %v, err %v", info.ModTime(), err)
	}

	// A migration invoked from project A moves the root. It retargets the
	// links of the invoking project, so B's keeps pointing at the old root.
	f.work = projectA
	dest := filepath.Join(f.root, "moved-store")
	f.run(t, "migrate", dest).mustSucceed(t, "migrate from project A")

	// env in B runs against the cached state and relinks to the new root.
	f.work = projectB
	f.runProcess(t, "env", "-s", "bash").mustSucceed(t, "env in B after the migration")
	moved := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
	if got := linkTarget(t, link); !sameLinkTarget(got, moved) {
		t.Fatalf("project link of B -> %q, want %q", got, moved)
	}
}

func TestMigrateRejectsUnsafeDestinations(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	rec := stubInstallRootRewrite(t)
	runtime := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	marker := filepath.Join(runtime, "MARKER")
	must(t, os.WriteFile(marker, []byte("stay"), 0644))
	cfg := "# keep\npath:\n  mode: legacy\n"
	f.writeUserConfig(t, cfg)
	configPath := filepath.Join(f.userHome, "config.yaml")
	source := filepath.Join(f.shared, "cache")

	unchanged := func(t *testing.T) {
		t.Helper()
		if readFile(t, marker) != "stay" {
			t.Fatal("source tree changed")
		}
		if readFile(t, configPath) != cfg {
			t.Fatalf("config changed:\n%s", readFile(t, configPath))
		}
	}

	t.Run("same path", func(t *testing.T) {
		res := f.run(t, "migrate", source).mustFail(t, "same path")
		mustContain(t, "same path", res.output(), "already the install root")
		unchanged(t)
	})
	t.Run("destination inside source", func(t *testing.T) {
		nested := filepath.Join(source, "nested")
		res := f.run(t, "migrate", nested).mustFail(t, "destination inside source")
		mustContain(t, "destination inside source", res.output(), "inside the install root")
		unchanged(t)
		if exists(nested) {
			t.Fatal("created a directory inside the install root")
		}
	})
	t.Run("source inside destination", func(t *testing.T) {
		res := f.run(t, "migrate", filepath.Dir(source)).mustFail(t, "source inside destination")
		mustContain(t, "source inside destination", res.output(), "is inside")
		unchanged(t)
	})
	t.Run("destination is a file", func(t *testing.T) {
		file := filepath.Join(f.root, "not-a-dir")
		must(t, os.WriteFile(file, []byte("file"), 0644))
		res := f.run(t, "migrate", file).mustFail(t, "destination file")
		mustContain(t, "destination file", res.output(), "not a directory")
		unchanged(t)
		if readFile(t, file) != "file" {
			t.Fatal("destination file changed")
		}
	})
	t.Run("name already exists", func(t *testing.T) {
		dest := filepath.Join(f.root, "taken")
		must(t, os.MkdirAll(filepath.Join(dest, "alpha"), 0755))
		res := f.run(t, "migrate", dest).mustFail(t, "name collision")
		mustContain(t, "name collision", res.output(), "already exists")
		unchanged(t)
		if exists(filepath.Join(dest, "alpha", "v-1.0.0")) {
			t.Fatal("source entry was moved into the destination")
		}
	})
	if rec.calls != 0 {
		t.Fatalf("registry rewrite ran %d times", rec.calls)
	}
}

func TestMigrateRejectsUnwritableDestination(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
	}
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	runtime := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	cfg := "# keep\n"
	f.writeUserConfig(t, cfg)
	dest := filepath.Join(f.root, "ro-dest")
	must(t, os.MkdirAll(dest, 0755))
	must(t, os.Chmod(dest, 0555))
	t.Cleanup(func() { _ = os.Chmod(dest, 0755) })

	res := f.run(t, "migrate", dest).mustFail(t, "unwritable destination")
	mustContain(t, "unwritable destination", res.output(), "permission denied")
	mustNotContain(t, "unwritable destination", res.output(), ".vfox-write-check-")

	nested := filepath.Join(dest, "sub", "deeper")
	nestedRes := f.run(t, "migrate", nested).mustFail(t, "unwritable ancestor")
	mustContain(t, "unwritable ancestor", nestedRes.output(), "cannot create "+nested)
	mustContain(t, "unwritable ancestor", nestedRes.output(), "permission denied")
	mustNotContain(t, "unwritable ancestor", nestedRes.output(), ".vfox-write-check-")
	if !exists(runtime) {
		t.Fatal("source install was moved")
	}
	if readFile(t, filepath.Join(f.userHome, "config.yaml")) != cfg {
		t.Fatal("config changed")
	}
}

func TestMigrateRejectsReadOnlyUserHome(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX chmod 0555 does not block owner writes on Windows or root")
	}
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	installed := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	link := filepath.Join(f.userHome, "sdks", "alpha")
	must(t, os.MkdirAll(filepath.Dir(link), 0755))
	linkDirectory(t, installed, link)
	cfg := "# keep\npath:\n  mode: legacy\n"
	f.writeUserConfig(t, cfg)
	must(t, os.Chmod(f.userHome, 0555))
	t.Cleanup(func() { _ = os.Chmod(f.userHome, 0755) })

	parent := filepath.Join(f.root, "created-parent")
	dest := filepath.Join(parent, "moved")
	res := f.run(t, "migrate", dest).mustFail(t, "read-only user home")
	mustContain(t, "read-only user home", res.output(), "permission denied")
	if !exists(installed) {
		t.Fatal("source install was moved")
	}
	if exists(parent) {
		t.Fatal("destination parent directory was created")
	}
	if got := linkTarget(t, link); !sameLinkTarget(got, installed) {
		t.Fatalf("global link -> %q, want %q", got, installed)
	}
	if readFile(t, filepath.Join(f.userHome, "config.yaml")) != cfg {
		t.Fatal("config changed")
	}
}

func TestMigrateSucceedsWhenRegistryRewriteFails(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	rec := stubInstallRootRewrite(t)
	rec.err = os.ErrPermission
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	dest := filepath.Join(f.root, "despite-registry")

	res := f.run(t, "migrate", dest).mustSucceed(t, "migrate despite registry")
	mustContain(t, "registry warning", res.output(), "permission denied")
	if !exists(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "bin")) {
		t.Fatal("install was not moved")
	}
	if rec.calls != 1 {
		t.Fatalf("registry rewrite calls = %d, want 1", rec.calls)
	}
}

func TestMigrateRejectsUnknownEntriesCLI(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.shared, "cache", "notes.txt"), []byte("keep"), 0644))
	dest := filepath.Join(f.root, "never-created")

	res := f.run(t, "migrate", dest).mustFail(t, "unknown entry in install root")
	mustContain(t, "unknown entry refusal", res.output(), "notes.txt")
	if exists(dest) {
		t.Fatal("destination directory was created despite refusal")
	}
}

// Regression test for review point 4: migrating to the current working
// directory or an ancestor of it succeeds when no .vfox/sdks project links
// directory exists there, and still refuses when one does exist.
func TestMigrateAllowsCurrentDirectoryWhenNotAProject(t *testing.T) {
	t.Run("destination is current directory without .vfox/sdks", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		stubInstallRootRewrite(t)
		f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		dest := filepath.Join(f.root, "new-dir")
		must(t, os.MkdirAll(dest, 0755))
		f.work = dest

		f.run(t, "migrate", dest).mustSucceed(t, "migrate into cwd without project links")
		if !exists(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "bin")) {
			t.Fatal("install was not moved into cwd destination")
		}
	})

	t.Run("destination contains current directory without .vfox/sdks", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		stubInstallRootRewrite(t)
		f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		dest := filepath.Join(f.root, "third")
		work := filepath.Join(dest, "work")
		must(t, os.MkdirAll(work, 0755))
		f.work = work

		f.run(t, "migrate", dest).mustSucceed(t, "migrate into ancestor of cwd without project links")
		if !exists(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0", "bin")) {
			t.Fatal("install was not moved into ancestor destination")
		}
	})

	t.Run("destination containing existing .vfox/sdks is still refused", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, false)
		stubInstallRootRewrite(t)
		f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		dest := filepath.Join(f.root, "real-project")
		must(t, os.MkdirAll(filepath.Join(dest, ".vfox", "sdks"), 0755))
		f.work = dest

		res := f.run(t, "migrate", dest).mustFail(t, "migrate into directory containing .vfox/sdks")
		mustContain(t, "project links dir refusal", res.output(), "contains the project links directory")
	})
}

// The moved launchers still name the old directory until the plugin repairs
// them. A successful hook also refreshes the facts of the original receipt.
func TestMigratePostMigrateRepairsInstalledVersions(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	oldMain := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	oldCopy := f.installOnDisk(t, "alpha", "copy", "alphatool")
	for _, main := range []string{oldMain, oldCopy} {
		must(t, os.WriteFile(filepath.Join(main, "VERSION"), []byte(main), 0644))
	}
	f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "adopt before migration")
	f.run(t, "doctor", "--adopt", "alpha@copy").mustSucceed(t, "adopt copy")
	copyReceiptPath := filepath.Join(filepath.Dir(oldCopy), ".vfox-receipt.json")
	var receipt map[string]any
	must(t, json.Unmarshal([]byte(readFile(t, copyReceiptPath)), &receipt))
	receipt["requested"], receipt["resolved"] = "stable", "1.0.0"
	data, err := json.Marshal(receipt)
	must(t, err)
	must(t, os.WriteFile(copyReceiptPath, data, 0644))
	pending := f.installOnDisk(t, "alpha", "pending", "alphatool")
	must(t, os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(pending)), ".v-pending.installing"), nil, 0644))

	linked := f.external(t, "alphatool")
	link := filepath.Join(f.shared, "cache", "alpha", "v-linked", "alpha-linked")
	must(t, os.MkdirAll(filepath.Dir(link), 0755))
	linkDirectory(t, linked, link)
	must(t, os.WriteFile(filepath.Join(linked, "VERSION"), []byte(link), 0644))
	// A version directory itself can also be a junction or symlink. It
	// must not make the hook write outside the installation root.
	externalVersion := filepath.Join(f.root, "external-version")
	must(t, os.MkdirAll(filepath.Join(externalVersion, "alpha-outside", "bin"), 0755))
	linkDirectory(t, externalVersion, filepath.Join(f.shared, "cache", "alpha", "v-outside"))
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PostMigrate(ctx)
  local main = ctx.sdkInfo.alpha
  local oldFile = assert(io.open(main.path .. "/VERSION", "r"))
  local previous = oldFile:read("*a")
  oldFile:close()
  assert(previous:find(ctx.oldRootPath, 1, true))
  assert(main.path:find(ctx.rootPath, 1, true))
  local file = assert(io.open(main.path .. "/VERSION", "w"))
  assert(file:write(main.path))
  assert(file:close())
  local call = assert(io.open(main.path .. "/migrated", "a"))
  assert(call:write("once\n"))
  assert(call:close())
end
`)
	dest := filepath.Join(f.root, "SDKs after move")
	migrationOut := f.run(t, "migrate", dest).mustSucceed(t, "post-migration repair").output()
	mustNotContain(t, "linked SDK must not run the hook", migrationOut, "alpha@linked")
	for _, version := range []string{"1.0.0", "copy"} {
		main := filepath.Join(dest, "alpha", "v-"+version, "alpha-"+version)
		if got := readFile(t, filepath.Join(main, "VERSION")); got != main {
			t.Errorf("launcher for %s = %q, want %q", version, got, main)
		}
		if got := readFile(t, filepath.Join(main, "migrated")); got != "once\n" {
			t.Errorf("hook calls for %s = %q", version, got)
		}
		out := f.run(t, "doctor", "alpha@"+version).mustSucceed(t, "doctor after repair").output()
		mustNotContain(t, "doctor after repair", out, "sdk.drift")
	}
	copyAfter := receiptWithoutTime(t, filepath.Join(dest, "alpha", "v-copy", ".vfox-receipt.json"))
	if copyAfter["requested"] != "stable" || copyAfter["resolved"] != "1.0.0" {
		t.Errorf("copy receipt lost provenance: %v", copyAfter)
	}
	if exists(filepath.Join(dest, "alpha", "v-pending", "alpha-pending", "migrated")) {
		t.Fatal("hook ran for an unfinished installation")
	}
	if exists(filepath.Join(linked, "migrated")) {
		t.Fatal("hook modified linked SDK")
	}
	if exists(filepath.Join(externalVersion, "alpha-outside", "migrated")) {
		t.Fatal("hook followed a version directory link")
	}
}

func TestMigratePostMigrateFailureDoesNotRollBackOrStopOthers(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PostMigrate(ctx)
  if ctx.sdkInfo.alpha.version == "1.0.0" then error("cannot repair") end
  local file = assert(io.open(ctx.rootPath .. "/repaired", "w"))
  assert(file:close())
end
`)
	dest := filepath.Join(f.root, "new-root")
	out := f.run(t, "migrate", dest).mustSucceed(t, "migrate despite hook failure").output()
	mustContain(t, "warning", out, "alpha@1.0.0", "cannot repair", "vfox install --reinstall alpha@1.0.0")
	if !exists(filepath.Join(dest, "alpha", "v-2.0.0", "repaired")) {
		t.Fatal("other version was not repaired")
	}
	if !exists(filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")) {
		t.Fatal("failed hook rolled back the move")
	}
	if got := strings.TrimSpace(f.run(t, "config", "storage.sdkPath").mustSucceed(t, "config").stdout); got != dest {
		t.Fatalf("storage.sdkPath = %q, want %q", got, dest)
	}
}

func TestMigratePostMigrateDoesNotRunOnFailedMove(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	main := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PostMigrate(ctx)
  local file = assert(io.open(ctx.rootPath .. "/called", "w"))
  assert(file:close())
end
`)
	f.run(t, "migrate", filepath.Join(f.shared, "cache")).mustFail(t, "same root")
	if exists(filepath.Join(filepath.Dir(main), "called")) {
		t.Fatal("hook ran before a successful move")
	}
}

func TestMigratePostMigrateRunsAfterCommitAndLockRelease(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.env["VFOX_MIGRATE_TEST_BINARY"] = buildVfox(t)
	f.env["VFOX_MIGRATE_TEST_EXTERNAL"] = f.external(t, "plaintool")
	dest := filepath.Join(f.root, "new root")
	f.env["VFOX_MIGRATE_TEST_DEST"] = dest
	f.writePlugin(t, "alpha", alphaPlugin+`
local process = require("vfox.process")
function PLUGIN:PostMigrate(ctx)
  local binary = os.getenv("VFOX_MIGRATE_TEST_BINARY")
  local config = assert(process.run({program=binary, args={"config", "storage.sdkPath"}, timeout=10}))
  assert(config.ok, config.stderr)
  assert(config.stdout:find(os.getenv("VFOX_MIGRATE_TEST_DEST"), 1, true), config.stdout)
  local result = assert(process.run({program=binary, args={"link", "plain@nested", os.getenv("VFOX_MIGRATE_TEST_EXTERNAL")}, timeout=10}))
  assert(result.ok, result.stderr)
end
`)
	out := f.run(t, "migrate", dest).mustSucceed(t, "migrate and run a nested command").output()
	mustNotContain(t, "nested command", out, "could not be repaired")
	if !exists(filepath.Join(dest, "plain", "v-nested", "plain-nested")) {
		t.Fatal("nested command could not write into the committed root")
	}
}

func TestMigratePostMigratePreservesPreexistingDrift(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	main := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(main, "VERSION"), []byte("original"), 0644))
	must(t, os.WriteFile(filepath.Join(main, "unrelated"), []byte("original"), 0644))
	must(t, os.WriteFile(filepath.Join(main, "clean"), []byte("original"), 0644))
	f.writePlugin(t, "alpha", alphaPlugin+`
local function read(path)
  local f = assert(io.open(path, "r"))
  local value = f:read("*a")
  f:close()
  return value
end
function PLUGIN:Fingerprint(ctx)
  return {facts={version=read(ctx.path .. "/VERSION"), unrelated=read(ctx.path .. "/unrelated"), clean=read(ctx.path .. "/clean")}}
end
function PLUGIN:PostMigrate(ctx)
  local f = assert(io.open(ctx.sdkInfo.alpha.path .. "/VERSION", "w"))
  assert(f:write("repaired"))
  assert(f:close())
  local clean = assert(io.open(ctx.sdkInfo.alpha.path .. "/clean", "w"))
  assert(clean:write("repaired"))
  assert(clean:close())
end
`)
	f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "adopt")
	must(t, os.WriteFile(filepath.Join(main, "unrelated"), []byte("changed before repair"), 0644))
	// Drift a fact the hook actually rewrites as well as an independent fact.
	must(t, os.WriteFile(filepath.Join(main, "VERSION"), []byte("changed before repair"), 0644))
	dest := filepath.Join(f.root, "moved")
	f.run(t, "migrate", dest).mustSucceed(t, "migrate")
	receipt := receiptWithoutTime(t, filepath.Join(dest, "alpha", "v-1.0.0", ".vfox-receipt.json"))
	facts := receipt["facts"].(map[string]any)
	if facts["version"] != "original" || facts["unrelated"] != "original" || facts["clean"] != "repaired" {
		t.Fatalf("facts = %v; expected preexisting drift preserved and clean repaired fact refreshed", facts)
	}
	out := f.run(t, "doctor", "alpha@1.0.0").mustSucceed(t, "doctor").output()
	mustContain(t, "preexisting drift remains visible", out, "sdk.drift", "unrelated", "version")
}

func TestMigratePostMigrateRepairsLegacyLayoutAndIgnoresUnmovedSDK(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	source := filepath.Join(f.shared, "cache")
	legacy := filepath.Join(source, "cache", "alpha", "v-1.0.0", "alpha-1.0.0")
	must(t, os.MkdirAll(filepath.Join(legacy, "bin"), 0755))
	writeCommand(t, filepath.Join(legacy, "bin"), "alphatool")
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PostMigrate(ctx)
  local f = assert(io.open(ctx.rootPath .. "/repaired", "w"))
  assert(f:close())
end
`)
	f.writePlugin(t, "plain", plainPlugin+`
function PLUGIN:PostMigrate(ctx)
  error("must not run for an unrelated destination version")
end
`)
	dest := filepath.Join(f.root, "new-root")
	unmoved := filepath.Join(dest, "plain", "v-1.0.0", "plain-1.0.0")
	must(t, os.MkdirAll(filepath.Join(unmoved, "bin"), 0755))
	writeCommand(t, filepath.Join(unmoved, "bin"), "plaintool")
	out := f.run(t, "migrate", dest).mustSucceed(t, "migrate legacy layout").output()
	mustNotContain(t, "unmoved SDK", out, "must not run")
	if !exists(filepath.Join(dest, "cache", "alpha", "v-1.0.0", "repaired")) {
		t.Fatal("legacy installation was not repaired")
	}
}

// A receipt that cannot be refreshed must not turn a successful repair into a
// reinstall recommendation. Exercise failures before and after the hook.
func TestMigratePostMigrateReceiptRefreshFailure(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		destinationAlias       string
		invalidReceipt         bool
		fingerprintBeforeFails bool
		constantFact           bool
		interruptedReinstall   bool
		fingerprintAfterFails  bool
		receiptChange          string
	}{
		{name: "changed fact needs old path", fingerprintBeforeFails: true},
		{name: "physical destination lexically equals source", fingerprintBeforeFails: true, destinationAlias: "/cache"},
		{name: "physical destination lexically inside source", fingerprintBeforeFails: true, destinationAlias: "/cache/nested"},
		{name: "physical destination lexically contains source", fingerprintBeforeFails: true, destinationAlias: "/"},
		{name: "unchanged fact needs old path", fingerprintBeforeFails: true, constantFact: true},
		{name: "interrupted reinstall needs old path", fingerprintBeforeFails: true, interruptedReinstall: true},
		{name: "invalid receipt", invalidReceipt: true},
		{name: "after fingerprint fails", fingerprintAfterFails: true},
		{name: "receipt removed by hook", receiptChange: "remove"},
		{name: "receipt replaced by hook", receiptChange: "replace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.destinationAlias != "" && runtime.GOOS == "windows" {
				t.Skip("Windows resolves .. lexically even after a directory link")
			}
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			stubInstallRootRewrite(t)
			main := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			pointer := filepath.Join(main, "launcher-path")
			target := filepath.Join(main, "payload")
			must(t, os.WriteFile(target, []byte("payload"), 0644))
			must(t, os.WriteFile(pointer, []byte(target), 0644))
			launcher := "#!/bin/sh\nset -eu\ntarget=\"\"\nIFS= read -r target < \"${0%/*}/../launcher-path\" || [ -n \"$target\" ]\nvalue=\"\"\nIFS= read -r value < \"$target\" || [ -n \"$value\" ]\nprintf \"%s\\n\" \"$value\"\n"
			if runtime.GOOS == "windows" {
				launcher = "@echo off\r\nsetlocal\r\nset /p \"target=\"<\"%~dp0..\\launcher-path\"\r\nset \"target=%target:/=\\%\"\r\ntype \"%target%\"\r\nif errorlevel 1 exit /b 1\r\n"
			}
			must(t, os.WriteFile(filepath.Join(main, "bin", commandFile("alphatool")), []byte(launcher), 0755))
			f.env["VFOX_FAIL_BEFORE_FINGERPRINT"] = strconv.FormatBool(tc.fingerprintBeforeFails)
			f.env["VFOX_FAIL_AFTER_FINGERPRINT"] = strconv.FormatBool(tc.fingerprintAfterFails)
			f.env["VFOX_CONSTANT_FACT"] = strconv.FormatBool(tc.constantFact)
			f.env["VFOX_RECEIPT_CHANGE"] = tc.receiptChange
			f.writePlugin(t, "alpha", alphaPlugin+`
local function read(path)
  local f = assert(io.open(path, "r"))
  local value = f:read("*a")
  f:close()
  return value
end
function PLUGIN:Fingerprint(ctx)
  local launcherPath = read(ctx.path .. "/launcher-path")
  local repaired = io.open(ctx.path .. "/repaired", "r")
  if repaired ~= nil then
    repaired:close()
    if os.getenv("VFOX_FAIL_AFTER_FINGERPRINT") == "true" then error("after fingerprint failed") end
  end
  if os.getenv("VFOX_FAIL_BEFORE_FINGERPRINT") == "true" then read(launcherPath) end
  if os.getenv("VFOX_CONSTANT_FACT") == "true" then return {facts={version="1.0.0"}} end
  return {facts={launcher=launcherPath}}
end
function PLUGIN:PostMigrate(ctx)
  local main = ctx.sdkInfo.alpha.path
  local f = assert(io.open(main .. "/launcher-path", "w"))
  assert(f:write(main .. "/payload"))
  assert(f:close())
  local marker = assert(io.open(main .. "/repaired", "w"))
  assert(marker:close())
  local action = os.getenv("VFOX_RECEIPT_CHANGE")
  if action == "remove" then
    assert(os.remove(ctx.rootPath .. "/.vfox-receipt.json"))
  elseif action == "replace" then
    local receipt = assert(io.open(ctx.rootPath .. "/.vfox-receipt.json", "w"))
    assert(receipt:write('{"schema":1,"sdk":"alpha","version":"1.0.0","origin":"installed","facts":{"replacement":"kept"}}'))
    assert(receipt:close())
  end
end
`)
			f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "adopt")
			receiptPath := filepath.Join(filepath.Dir(main), ".vfox-receipt.json")
			if tc.invalidReceipt {
				must(t, os.WriteFile(receiptPath, []byte("{invalid json"), 0644))
			}
			originalReceipt := readFile(t, receiptPath)
			before := f.run(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "SDK executable before migration").output()
			mustContain(t, "original launcher output", before, "payload")
			if tc.interruptedReinstall {
				versionDir := filepath.Dir(main)
				sdkDir := filepath.Dir(versionDir)
				must(t, os.Rename(versionDir, filepath.Join(sdkDir, ".v-1.0.0.previous")))
				must(t, os.Mkdir(versionDir, 0755))
				must(t, os.WriteFile(filepath.Join(sdkDir, ".v-1.0.0.installing"), nil, 0644))
			}
			dest := filepath.Join(f.root, "moved")
			arg := dest
			if tc.destinationAlias != "" {
				external := filepath.Join(f.root, "external")
				must(t, os.MkdirAll(filepath.Join(external, "sub"), 0755))
				hop := filepath.Join(f.shared, "hop")
				linkDirectory(t, filepath.Join(external, "sub"), hop)
				// Preserve the typed path so the system follows hop before processing "..".
				arg = hop + "/.." + tc.destinationAlias
				dest = filepath.Join(external, strings.TrimPrefix(tc.destinationAlias, "/"))
			}
			out := f.run(t, "migrate", arg).mustSucceed(t, "repair with receipt warning").output()
			moved := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
			if !exists(filepath.Join(moved, "repaired")) {
				t.Fatal("repair did not finish")
			}
			if got := readFile(t, filepath.Join(moved, "launcher-path")); !sameLinkTarget(got, filepath.Join(moved, "payload")) {
				t.Fatalf("repaired launcher = %q", got)
			}
			movedReceipt := filepath.Join(filepath.Dir(moved), ".vfox-receipt.json")
			switch tc.receiptChange {
			case "remove":
				if exists(movedReceipt) {
					t.Fatal("refresh recreated a receipt removed by the hook")
				}
			case "replace":
				facts := receiptWithoutTime(t, movedReceipt)["facts"].(map[string]any)
				if len(facts) != 1 || facts["replacement"] != "kept" {
					t.Fatalf("replacement receipt was overwritten: %v", facts)
				}
			default:
				if tc.fingerprintBeforeFails && !tc.constantFact {
					facts := receiptWithoutTime(t, movedReceipt)["facts"].(map[string]any)
					if got, ok := facts["launcher"].(string); !ok || !sameLinkTarget(got, filepath.Join(moved, "payload")) {
						t.Errorf("launcher fact was not refreshed: %v", facts)
					}
				} else if got := readFile(t, movedReceipt); got != originalReceipt {
					t.Fatal("receipt changed when no refresh was needed or possible")
				}
			}
			if tc.fingerprintBeforeFails {
				mustNotContain(t, "successful refresh", out, "receipt could not be refreshed")
				doctor := f.run(t, "doctor", "alpha@1.0.0").mustSucceed(t, "doctor after repair").output()
				mustNotContain(t, "no repair-induced drift", doctor, "sdk.drift")
				t.Logf("doctor after repair:\n%s", doctor)
			} else {
				mustContain(t, "receipt-only warning", out, "alpha@1.0.0", "receipt could not be refreshed")
			}
			mustNotContain(t, "successful repair", out, "could not be repaired", "vfox install --reinstall alpha@1.0.0")
			after := f.run(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "SDK remains executable").output()
			mustContain(t, "repaired launcher output", after, "payload")
			t.Logf("migration output:\n%s", out)
			t.Logf("launcher output before=%q after=%q", strings.TrimSpace(before), strings.TrimSpace(after))
		})
	}
}

// The previous installation left by a killed reinstall needs the same repair
// as an ordinary version, even if a partial replacement directory also moved.
func TestMigratePostMigrateInterruptedReinstall(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprintf("partial=%t", partial), func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			stubInstallRootRewrite(t)
			old := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			must(t, os.WriteFile(filepath.Join(old, "VERSION"), []byte(old), 0644))
			f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "adopt")
			versionDir := filepath.Dir(old)
			sdkDir := filepath.Dir(versionDir)
			must(t, os.Rename(versionDir, filepath.Join(sdkDir, ".v-1.0.0.previous")))
			if partial {
				must(t, os.MkdirAll(versionDir, 0755))
				must(t, os.WriteFile(filepath.Join(sdkDir, ".v-1.0.0.installing"), nil, 0644))
			}
			f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PostMigrate(ctx)
  local main = ctx.sdkInfo.alpha.path
  local file = assert(io.open(main .. "/VERSION", "w"))
  assert(file:write(main))
  assert(file:close())
end
`)
			dest := filepath.Join(f.root, "moved")
			out := f.run(t, "migrate", dest).mustSucceed(t, "migrate interrupted reinstall").output()
			newMain := filepath.Join(dest, "alpha", "v-1.0.0", "alpha-1.0.0")
			if !exists(filepath.Join(newMain, "VERSION")) {
				t.Fatalf("previous installation was not restored: %s", out)
			}
			if got := readFile(t, filepath.Join(newMain, "VERSION")); got != newMain {
				t.Errorf("restored installation was not repaired: %q, want %q", got, newMain)
			}
			doctor := f.run(t, "doctor", "alpha@1.0.0").mustSucceed(t, "doctor restored version").output()
			mustNotContain(t, "restored version", doctor, "sdk.drift")
			mustNotContain(t, "repair warning", out, "could not be repaired", "receipt could not be refreshed")
		})
	}
}

// The unlocked fingerprint scan is best effort; only the actual migration
// should report inaccessible source entries, without claiming they were moved.
func TestMigrateUnreadableSourceDoesNotReportMovedEntries(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("POSIX permissions do not prevent root or Windows from reading the directory")
	}
	for _, unreadable := range []string{"root", "sdk", "unknown", "legacy sdk"} {
		t.Run(unreadable, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			stubInstallRootRewrite(t)
			installed := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			cfg := "# keep\n"
			f.writeUserConfig(t, cfg)
			sdkDir := filepath.Dir(filepath.Dir(installed))
			dir := sdkDir
			switch unreadable {
			case "root":
				dir = filepath.Dir(sdkDir)
			case "unknown":
				dir = filepath.Join(filepath.Dir(sdkDir), "lost+found")
				must(t, os.Mkdir(dir, 0755))
			case "legacy sdk":
				dir = filepath.Join(filepath.Dir(sdkDir), "cache", "legacy")
				must(t, os.MkdirAll(filepath.Join(dir, "v-1.0.0"), 0755))
			}
			must(t, os.Chmod(dir, 0000))
			t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
			dest := filepath.Join(f.root, "moved")
			out := f.run(t, "migrate", dest).mustFail(t, "unreadable source").output()
			mustContain(t, "migration error", out, "permission denied")
			mustNotContain(t, "preflight is quiet", out, "Cannot inspect moved", "Cannot restore access time")
			must(t, os.Chmod(dir, 0755))
			if !exists(installed) || exists(dest) {
				t.Fatal("refused migration changed the installation or created the destination")
			}
			if got := readFile(t, filepath.Join(f.userHome, "config.yaml")); got != cfg {
				t.Fatalf("config changed: %q", got)
			}
			t.Logf("migration output:\n%s", out)
		})
	}
}

// Pre-move recovery with Fingerprint is independent of whether the migration
// is subsequently refused. It must not run PostMigrate or change the config.
func TestMigrateRestoresPreviousEvenWhenMoveRefused(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	stubInstallRootRewrite(t)
	old := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(old, "VERSION"), []byte("previous"), 0644))
	f.run(t, "doctor", "--adopt", "alpha@1.0.0").mustSucceed(t, "adopt")
	versionDir := filepath.Dir(old)
	sdkDir := filepath.Dir(versionDir)
	previous := filepath.Join(sdkDir, ".v-1.0.0.previous")
	must(t, os.Rename(versionDir, previous))
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PostMigrate(ctx)
  local f=assert(io.open(ctx.sdkInfo.alpha.path.."/VERSION","w"))
  assert(f:write("unexpected repair"))
  assert(f:close())
end
`)
	root := filepath.Dir(sdkDir)
	must(t, os.Mkdir(filepath.Join(root, "unmanaged"), 0755))
	cfg := "# keep\n"
	f.writeUserConfig(t, cfg)
	dest := filepath.Join(f.root, "moved")
	out := f.run(t, "migrate", dest).mustFail(t, "refused migration").output()
	mustContain(t, "previous installation recovered", out, "Kept the previous installation")
	if got := readFile(t, filepath.Join(old, "VERSION")); got != "previous" {
		t.Fatalf("previous version was not restored, or PostMigrate ran: %q", got)
	}
	if exists(previous) || exists(dest) || readFile(t, filepath.Join(f.userHome, "config.yaml")) != cfg {
		t.Fatal("refused migration changed config or destination, or left the previous directory")
	}
}
