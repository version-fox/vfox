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

package sdk

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
)

// installedProjectUseSDK is an SDK whose test context can use the project
// scope: it has the gitignore setting the project branch reads, and a shell
// with the hook, so `use` does not hand over to a new shell.
func installedProjectUseSDK(t *testing.T) *impl {
	t.Helper()
	s := installedSDK(t)
	s.envContext.UserConfig.Gitignore = config.EmptyGitignore
	t.Setenv(env.HookFlag, "bash")
	return s
}

// `use -p` changes only the version and the unlink flag of a project's entry:
// the attributes the user gave the entry and the rest of the file stay as they
// are written, and a selection that changes nothing leaves the file alone.
func TestUseProjectKeepsTheAttributesOfAnEntry(t *testing.T) {
	s := installedProjectUseSDK(t)
	mustInstall(t, s, "1.1.0")
	path := filepath.Join(s.envContext.PathMeta.Working.Directory, ".vfox.toml")

	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	use := func(version string, unlink bool) {
		t.Helper()
		if err := s.UseWithConfig(Version(version), env.Project, unlink); err != nil {
			t.Fatalf("UseWithConfig(%s, project, %v): %v", version, unlink, err)
		}
	}
	expect := func(step, want string) {
		t.Helper()
		if got := read(); got != want {
			t.Errorf("after %s, .vfox.toml = %q, want %q", step, got, want)
		}
	}

	written := "# pinned by the team\n[tools]\ntest-sdk = { version = \"1.0.0\", vendor = \"acme\", flag = true } # vendor: see the build guide\nother = { version = \"2.0\", vendor = \"zeta\" }\n"
	write(written)

	use("1.0.0", false)
	expect("use -p test-sdk@1.0.0 (same version)", written)

	use("1.1.0", false)
	withoutUnlink := "# pinned by the team\n[tools]\ntest-sdk = { version = \"1.1.0\", vendor = \"acme\", flag = true } # vendor: see the build guide\nother = { version = \"2.0\", vendor = \"zeta\" }\n"
	expect("use -p test-sdk@1.1.0", withoutUnlink)

	use("1.1.0", true)
	expect("use -p --unlink test-sdk@1.1.0", "# pinned by the team\n[tools]\ntest-sdk = { version = \"1.1.0\", vendor = \"acme\", flag = true, unlink = true } # vendor: see the build guide\nother = { version = \"2.0\", vendor = \"zeta\" }\n")

	use("1.1.0", false)
	expect("use -p test-sdk@1.1.0 without --unlink", withoutUnlink)
	use("1.1.0", false)
	expect("use -p test-sdk@1.1.0 again", withoutUnlink)
}

// A plain entry stays a plain entry unless --unlink needs the table, and an
// explicit unlink attribute is cleared by a selection without --unlink.
func TestUseProjectChangesOnlyTheUnlinkFlagOfAPlainEntry(t *testing.T) {
	s := installedProjectUseSDK(t)
	mustInstall(t, s, "1.1.0")
	path := filepath.Join(s.envContext.PathMeta.Working.Directory, ".vfox.toml")

	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	use := func(version string, unlink bool) {
		t.Helper()
		if err := s.UseWithConfig(Version(version), env.Project, unlink); err != nil {
			t.Fatalf("UseWithConfig(%s, project, %v): %v", version, unlink, err)
		}
	}

	write("[tools]\ntest-sdk = \"1.0.0\"\n")
	use("1.0.0", true)
	if got, want := read(), "[tools]\ntest-sdk = {version = \"1.0.0\", unlink = true}\n"; got != want {
		t.Errorf("a plain entry with --unlink = %q, want %q", got, want)
	}
	use("1.0.0", false)
	if got, want := read(), "[tools]\ntest-sdk = \"1.0.0\"\n"; got != want {
		t.Errorf("the plain entry after --unlink is cleared = %q, want %q", got, want)
	}
	use("1.1.0", false)
	if got, want := read(), "[tools]\ntest-sdk = \"1.1.0\"\n"; got != want {
		t.Errorf("the plain entry after a version change = %q, want %q", got, want)
	}

	write("[tools]\ntest-sdk = {version = \"1.0.0\", vendor = \"acme\", unlink = false}\n")
	use("1.0.0", false)
	if got, want := read(), "[tools]\ntest-sdk = {version = \"1.0.0\", vendor = \"acme\"}\n"; got != want {
		t.Errorf("an explicit unlink = false entry after use = %q, want %q", got, want)
	}
}

// `use -p <sdk>@system` writes the system version without losing the other
// attributes of the entry either.
func TestUseSystemKeepsTheAttributesOfAnEntry(t *testing.T) {
	s := installedProjectUseSDK(t)
	path := filepath.Join(s.envContext.PathMeta.Working.Directory, ".vfox.toml")
	if err := os.WriteFile(path, []byte("[tools]\ntest-sdk = { version = \"1.0.0\", vendor = \"acme\" }\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := s.UseWithConfig(SystemVersion, env.Project, false); err != nil {
		t.Fatalf("UseWithConfig(system, project, false): %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "[tools]\ntest-sdk = { version = \"system\", vendor = \"acme\" }\n"; got != want {
		t.Errorf(".vfox.toml after use -p test-sdk@system = %q, want %q", got, want)
	}
}

func TestUseProjectUnlinkUsesSessionLink(t *testing.T) {
	s := installedProjectUseSDK(t)
	gitignore := filepath.Join(s.envContext.PathMeta.Working.Directory, ".gitignore")
	if err := os.WriteFile(gitignore, []byte("*.log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	projectLink := filepath.Join(s.envContext.PathMeta.Working.ProjectSdkDir, "test-sdk")
	sessionLink := filepath.Join(s.envContext.PathMeta.Working.SessionSdkDir, "test-sdk")
	for i, unlink := range []bool{true, false, true} {
		if err := s.UseWithConfig("1.0.0", env.Project, unlink); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(projectLink); unlink && (!os.IsNotExist(err) || !env.IsDirSymlink(sessionLink)) {
			t.Errorf("step %d: project=%v session=%v", i, err, env.IsDirSymlink(sessionLink))
		}
		if got, _ := os.ReadFile(gitignore); i == 0 && string(got) != "*.log\n" {
			t.Errorf(".gitignore = %q, want unchanged", got)
		}
	}
}

// In the home directory the project scope links into the session directory, so
// removing the old project links must not take the session link just made.
func TestUseProjectUnlinkInHomeKeepsTheSessionLink(t *testing.T) {
	s := installedProjectUseSDK(t)
	working := &s.envContext.PathMeta.Working
	working.ProjectSdkDir = working.GlobalSdkDir

	if err := s.UseWithConfig("1.0.0", env.Project, true); err != nil {
		t.Fatal(err)
	}
	linkPointsAt(t, working.SessionSdkDir, "test-sdk", "1.0.0")
}

// use -p --unlink of an alias takes the session links an older vfox made under
// the plugin's names away, as use -s does.
func TestUseProjectUnlinkOfAnAliasRemovesTheOldSessionLinks(t *testing.T) {
	s := installedProjectUseSDK(t)
	dev := aliasOf(t, s, "test-sdk-dev")
	mustInstall(t, dev, "2.0.0")
	mustInstall(t, dev, "3.0.0")
	plantOldLinks(t, dev, "2.0.0", env.Session)
	dir := s.envContext.PathMeta.Working.SessionSdkDir
	linkPointsAt(t, dir, "test-sdk", "2.0.0")

	if err := dev.UseWithConfig("3.0.0", env.Project, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "test-sdk")); !os.IsNotExist(err) {
		t.Errorf("the old link test-sdk is still there (err %v)", err)
	}
	linkPointsAt(t, dir, "test-sdk-dev", "3.0.0")
}
