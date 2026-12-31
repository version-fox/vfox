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

package commands

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/env"
)

const storagePathNotAbsolute = "storage.sdkPath must be an absolute path"

// runCLIInDir runs `vfox <args>` in a fresh process in dir, with the fixture's
// environment. The fixture's own helper always runs in f.work.
func runCLIInDir(t *testing.T, f *cliFixture, dir string, args ...string) cliResult {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := f.command(ctx, exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	return runCommand(t, cmd)
}

func workEntries(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestConfigRejectsRelativeStorageSdkPath(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	userConfig := filepath.Join(f.userHome, "config.yaml")
	f.writeUserConfig(t, "# keep\nproxy:\n    enable: true\n")
	before := readFile(t, userConfig)
	workBefore := workEntries(t, f.work)

	for _, sdkPath := range []string{"sdks", "./sdks", "../sdks", "~/vfox-sdks", "~"} {
		t.Run(sdkPath, func(t *testing.T) {
			res := f.run(t, "config", "storage.sdkPath", sdkPath).mustFail(t, "config storage.sdkPath "+sdkPath)
			mustContain(t, "config error", res.output(), storagePathNotAbsolute)
			if got := readFile(t, userConfig); got != before {
				t.Fatalf("config file changed after refusal:\n%s", got)
			}
			if got := workEntries(t, f.work); len(got) != len(workBefore) {
				t.Fatalf("refused config created entries in the working directory: %v", got)
			}
		})
	}

	store := filepath.Join(f.root, "sdk-store")
	f.run(t, "config", "storage.sdkPath", store).mustSucceed(t, "config storage.sdkPath <absolute>")
	if got := strings.TrimSpace(f.run(t, "config", "storage.sdkPath").mustSucceed(t, "config storage.sdkPath").stdout); got != store {
		t.Fatalf("storage.sdkPath = %q, want %q", got, store)
	}
	user := readFile(t, userConfig)
	mustContain(t, "user config", user, "# keep", "storage:", "sdkPath: "+store)
	mustContain(t, "config list", f.run(t, "config", "--list").mustSucceed(t, "config --list").stdout, "storage.sdkPath = "+store)
	if got := workEntries(t, f.work); len(got) != len(workBefore) {
		t.Fatalf("setting an absolute sdkPath created entries in the working directory: %v", got)
	}
}

func TestConfigLoadRejectsRelativeStorageSdkPath(t *testing.T) {
	for name, value := range map[string]string{
		"relative":        "sdks",
		"dot relative":    "./sdks",
		"parent relative": "../sdks",
		"quoted tilde":    "'~/vfox-sdks'",
		"unquoted tilde":  "~/vfox-sdks",
		"tilde only":      "'~'",
		"numeric text":    "'21'",
	} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, true)
			userConfig := filepath.Join(f.userHome, "config.yaml")
			content := "storage:\n    sdkPath: " + value + "\n"
			f.writeUserConfig(t, content)

			res := f.run(t, "list").mustFail(t, "list with sdkPath "+value)
			mustContain(t, "load error", res.output(), storagePathNotAbsolute, userConfig)
			mustContain(t, "repair guidance", res.output(), "set storage.sdkPath to an absolute path or remove the key", "vfox config --unset storage.sdkPath")
			if got := readFile(t, userConfig); got != content {
				t.Fatalf("config file changed after load refusal:\n%s", got)
			}
			if entries := workEntries(t, f.work); len(entries) != 0 {
				t.Fatalf("loading sdkPath %q created entries in the working directory: %v", value, entries)
			}
		})
	}

	t.Run("every command reports the config error", func(t *testing.T) {
		f := newCLIFixtureWithoutRegistryGuard(t, true)
		userConfig := filepath.Join(f.userHome, "config.yaml")
		f.writeUserConfig(t, "storage:\n    sdkPath: sdks\n")
		for _, args := range [][]string{
			{"list"},
			{"current", "alpha"},
			{"doctor", "--json"},
			{"config", "storage.sdkPath"},
			{"env", "-s", "bash"},
		} {
			res := f.run(t, args...).mustFail(t, strings.Join(args, " "))
			mustContain(t, strings.Join(args, " ")+" error", res.output(), storagePathNotAbsolute, userConfig)
			mustContain(t, strings.Join(args, " ")+" error", res.output(), "set storage.sdkPath to an absolute path or remove the key", "vfox config --unset storage.sdkPath")
			if entries := workEntries(t, f.work); len(entries) != 0 {
				t.Fatalf("%s created entries in the working directory: %v", strings.Join(args, " "), entries)
			}
		}
	})
}

func TestConfigUnsetRepairsRelativeStorageSdkPath(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.run(t, "install", "alpha@1.0.0").mustSucceed(t, "install alpha before breaking config")
	userConfig := filepath.Join(f.userHome, "config.yaml")
	f.writeUserConfig(t, "storage:\n    sdkPath: sdks\n# keep me\nproxy:\n    enable: true\n")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))

	bad := f.run(t, "list", "alpha").mustFail(t, "list with relative sdkPath")
	mustContain(t, "load error", bad.output(), storagePathNotAbsolute, userConfig, "vfox config --unset storage.sdkPath")
	mustNotContain(t, "load error", bad.output(), "failed to load shared config")

	f.run(t, "config", "--unset", "storage.sdkPath").mustSucceed(t, "config --unset storage.sdkPath")
	user := readFile(t, userConfig)
	mustContain(t, "repaired user config", user, "# keep me", "proxy:", "enable: true")
	mustNotContain(t, "repaired user config", user, "storage:", "sdkPath")

	listed := f.run(t, "list", "alpha").mustSucceed(t, "list after unset repair")
	mustContain(t, "list after unset repair", listed.output(), "1.0.0")
	act := f.run(t, "activate", "bash").mustSucceed(t, "activate after unset repair")
	wantBin := shellPath(filepath.Join(f.work, ".vfox", "sdks", "alpha", "bin"))
	if indexOf(pathOf(t, act), wantBin) < 0 {
		t.Fatalf("activate after unset repair does not put %s on PATH:\n%s\nstderr: %s", wantBin, act.stdout, act.stderr)
	}
	for _, stray := range []string{"sdks", "~"} {
		if exists(filepath.Join(f.work, stray)) {
			t.Fatalf("config repair created a stray %q directory", stray)
		}
	}
}

// newRelativeStorageRepairFixture installs alpha under the default root,
// points VFOX_HOME as the test asks, and then breaks storage.sdkPath in the
// user's config.
func newRelativeStorageRepairFixture(t *testing.T, setVfoxHome func(*testing.T, *cliFixture)) (*cliFixture, string) {
	t.Helper()
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.run(t, "install", "alpha@1.0.0").mustSucceed(t, "install alpha before breaking config")
	setVfoxHome(t, f)
	f.writeUserConfig(t, "storage:\n    sdkPath: sdks\nproxy:\n    enable: true\n")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	return f, filepath.Join(f.userHome, "config.yaml")
}

func assertRelativeStorageConfigRepairs(t *testing.T, f *cliFixture, userConfig string) {
	t.Helper()
	bad := f.run(t, "list", "alpha").mustFail(t, "list with relative sdkPath")
	mustContain(t, "load error", bad.output(), storagePathNotAbsolute, userConfig, "vfox config --unset storage.sdkPath")
	mustNotContain(t, "load error", bad.output(), "failed to load shared config")

	f.run(t, "config", "--unset", "storage.sdkPath").mustSucceed(t, "config --unset storage.sdkPath")
	user := readFile(t, userConfig)
	mustContain(t, "repaired user config", user, "proxy:", "enable: true")
	mustNotContain(t, "repaired user config", user, "storage:", "sdkPath")

	listed := f.run(t, "list", "alpha").mustSucceed(t, "list after unset repair")
	mustContain(t, "list after unset repair", listed.output(), "1.0.0")
	act := f.run(t, "activate", "bash").mustSucceed(t, "activate after unset repair")
	wantBin := shellPath(filepath.Join(f.work, ".vfox", "sdks", "alpha", "bin"))
	if indexOf(pathOf(t, act), wantBin) < 0 {
		t.Fatalf("activate after unset repair does not put %s on PATH:\n%s\nstderr: %s", wantBin, act.stdout, act.stderr)
	}
	for _, stray := range []string{"sdks", "~"} {
		if exists(filepath.Join(f.work, stray)) {
			t.Fatalf("config repair created a stray %q directory", stray)
		}
	}
}

func TestConfigUnsetRepairsRelativeStorageSdkPathThroughLinkedVFOXHome(t *testing.T) {
	f, userConfig := newRelativeStorageRepairFixture(t, func(t *testing.T, f *cliFixture) {
		linkedHome := filepath.Join(f.root, "vfox-home-link")
		if err := env.CreateDirSymlink(f.userHome, linkedHome); err != nil {
			t.Skipf("cannot create a directory symlink to the user root: %v", err)
		}
		f.env["VFOX_HOME"] = linkedHome
	})
	assertRelativeStorageConfigRepairs(t, f, userConfig)
}

func TestConfigUnsetRepairsRelativeStorageSdkPathThroughRelativeVFOXHome(t *testing.T) {
	f, userConfig := newRelativeStorageRepairFixture(t, func(t *testing.T, f *cliFixture) {
		rel, err := filepath.Rel(f.work, f.userHome)
		must(t, err)
		if filepath.IsAbs(rel) {
			t.Fatalf("VFOX_HOME fixture needs a relative path, got %q", rel)
		}
		f.env["VFOX_HOME"] = rel
	})
	assertRelativeStorageConfigRepairs(t, f, userConfig)
}

func TestConfigAbsoluteSdkPathRepairsRelativeStorageSdkPath(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	userConfig := filepath.Join(f.userHome, "config.yaml")
	f.writeUserConfig(t, "# keep me\nstorage:\n    sdkPath: '~/vfox-sdks'\nproxy:\n    enable: true\n")

	bad := f.run(t, "config", "storage.sdkPath").mustFail(t, "get sdkPath with relative config")
	mustContain(t, "load error", bad.output(), storagePathNotAbsolute, userConfig, "vfox config storage.sdkPath <absolute path>")

	store := filepath.Join(f.root, "repaired-store")
	f.run(t, "config", "storage.sdkPath", store).mustSucceed(t, "config storage.sdkPath <absolute path>")
	user := readFile(t, userConfig)
	mustContain(t, "repaired user config", user, "# keep me", "proxy:", "enable: true", "storage:", "sdkPath: "+store)
	mustNotContain(t, "repaired user config", user, "~/vfox-sdks")

	f.run(t, "install", "alpha@1.0.0").mustSucceed(t, "install alpha after setting absolute sdkPath")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	listed := f.run(t, "list", "alpha").mustSucceed(t, "list after setting absolute sdkPath")
	mustContain(t, "list after setting absolute sdkPath", listed.output(), "1.0.0")
	if !exists(filepath.Join(store, "alpha", "v-1.0.0")) {
		t.Fatalf("install after repair did not use %s", store)
	}
	act := f.run(t, "activate", "bash").mustSucceed(t, "activate after setting absolute sdkPath")
	wantBin := shellPath(filepath.Join(f.work, ".vfox", "sdks", "alpha", "bin"))
	if indexOf(pathOf(t, act), wantBin) < 0 {
		t.Fatalf("activate after setting an absolute sdkPath does not put %s on PATH:\n%s\nstderr: %s", wantBin, act.stdout, act.stderr)
	}
	if got := strings.TrimSpace(f.run(t, "config", "storage.sdkPath").mustSucceed(t, "get repaired sdkPath").stdout); got != store {
		t.Fatalf("storage.sdkPath = %q, want %q", got, store)
	}
	for _, stray := range []string{"sdks", "~"} {
		if exists(filepath.Join(f.work, stray)) {
			t.Fatalf("setting an absolute sdkPath after a relative one created a stray %q directory", stray)
		}
	}
}

func TestConfigCannotRepairRelativeStorageSdkPathInSharedConfig(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	sharedConfig := filepath.Join(f.shared, "config.yaml")
	must(t, os.WriteFile(sharedConfig, []byte("storage:\n    sdkPath: sdks\n"), 0644))

	for _, c := range []struct {
		name string
		args []string
	}{
		{"unset", []string{"config", "--unset", "storage.sdkPath"}},
		{"set absolute", []string{"config", "storage.sdkPath", filepath.Join(f.root, "repaired-store")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := f.run(t, c.args...).mustFail(t, c.name+" with a shared relative path")
			mustContain(t, "shared config error", res.output(), storagePathNotAbsolute, sharedConfig, "remove the key in that file by hand")
			mustNotContain(t, "shared config error", res.output(), "vfox config")
			if exists(filepath.Join(f.userHome, "config.yaml")) {
				t.Fatal("vfox config wrote a user config while the shared config still prevented loading")
			}
		})
	}
}

func TestConfigDoesNotWriteUnrelatedKeyWhileStoragePathIsInvalid(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, true)
	userConfig := filepath.Join(f.userHome, "config.yaml")
	content := "storage:\n    sdkPath: sdks\nproxy:\n    enable: false\n"
	f.writeUserConfig(t, content)

	for _, args := range [][]string{
		{"config", "proxy.enable", "true"},
		{"config", "--unset", "proxy.enable"},
		{"config", "--unset", "proxy.url"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			res := f.run(t, args...).mustFail(t, strings.Join(args, " ")+" with relative sdkPath")
			mustContain(t, "load error", res.output(), storagePathNotAbsolute, userConfig, "vfox config --unset storage.sdkPath")
			if got := readFile(t, userConfig); got != content {
				t.Fatalf("unrelated config change was written while storage.sdkPath stayed invalid:\n%s", got)
			}
		})
	}
}

func TestAbsoluteStorageSdkPathRemainsFoundAcrossDirectories(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	store := filepath.Join(f.root, "sdk-store")
	f.run(t, "config", "storage.sdkPath", store).mustSucceed(t, "config storage.sdkPath <absolute>")

	dirA, dirB := filepath.Join(f.root, "dirA"), filepath.Join(f.root, "dirB")
	for _, dir := range []string{dirA, dirB} {
		must(t, os.MkdirAll(dir, 0755))
		if err := os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	runCLIInDir(t, f, dirA, "install", "alpha@1.0.0").mustSucceed(t, "install alpha@1.0.0 from dirA")
	bin := filepath.Join(store, "alpha", "v-1.0.0", "alpha-1.0.0", "bin")
	must(t, os.MkdirAll(bin, 0755))
	writeCommand(t, bin, "alphatool")

	for _, dir := range []string{dirA, dirB} {
		list := runCLIInDir(t, f, dir, "list", "alpha").mustSucceed(t, "list alpha from "+filepath.Base(dir))
		mustContain(t, "list alpha from "+filepath.Base(dir), list.output(), "1.0.0")
		envRes := runCLIInDir(t, f, dir, "env", "-s", "bash").mustSucceed(t, "env from "+filepath.Base(dir))
		wantBin := filepath.Join(dir, ".vfox", "sdks", "alpha", "bin")
		mustContain(t, "env from "+filepath.Base(dir), envRes.stdout, shellPath(wantBin))
		if _, err := os.Stat(filepath.Join(wantBin, commandFile("alphatool"))); err != nil {
			t.Fatalf("env from %s points at %s, which does not reach the installed SDK: %v", filepath.Base(dir), wantBin, err)
		}
	}

	for _, dir := range []string{dirA, dirB} {
		for _, stray := range []string{"sdks", "~"} {
			if exists(filepath.Join(dir, stray)) {
				t.Fatalf("%s created a stray %q directory", filepath.Base(dir), stray)
			}
		}
	}
}
