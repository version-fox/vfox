// Copyright 2026 Han Li and contributors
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

package commands

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/shared/filelock"
)

// runAtOnce runs one vfox process for each of commands at the same time, and
// fails the test when one of them fails.
func (f *cliFixture) runAtOnce(t *testing.T, commands ...[]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	exe, err := os.Executable()
	must(t, err)
	failures := make([]string, len(commands))
	var wg sync.WaitGroup
	for i, args := range commands {
		cmd := f.command(ctx, exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
		cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, err := cmd.CombinedOutput(); err != nil {
				failures[i] = fmt.Sprintf("vfox %s: %v\n%s", strings.Join(args, " "), err, out)
			}
		}()
	}
	wg.Wait()
	for _, failure := range failures {
		if failure != "" {
			t.Error(failure)
		}
	}
}

// toolsIn returns the versions that the .vfox.toml in dir asks for.
func toolsIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	config, err := pathmeta.LoadConfig(dir)
	must(t, err)
	return config.GetAllTools()
}

// Processes that select different SDKs at the same time all change the same
// .vfox.toml. Each has to keep what the others wrote, and unuse has to as well.
func TestUseAndUnuseAtOnceKeepEveryChange(t *testing.T) {
	const n = 8
	for _, scope := range []string{"-g", "-p"} {
		t.Run(scope, func(t *testing.T) {
			f := newCLIFixture(t, false)
			dir := f.userHome
			if scope == "-p" {
				dir = f.work
			}
			var uses, unuses [][]string
			for i := range n {
				name := fmt.Sprintf("tool%d", i)
				f.writePlugin(t, name, strings.ReplaceAll(plainPlugin, "plain", name))
				f.installOnDisk(t, name, "1.0.0", name)
				uses = append(uses, []string{"use", scope, name + "@1.0.0"})
				if i%2 == 0 {
					unuses = append(unuses, []string{"unuse", scope, name})
				}
			}

			for round := range 3 {
				must(t, os.RemoveAll(filepath.Join(dir, ".vfox.toml")))
				f.runAtOnce(t, uses...)
				if tools := toolsIn(t, dir); len(tools) != n {
					t.Fatalf("round %d: %d of %d selections are left: %v", round, len(tools), n, tools)
				}
				f.runAtOnce(t, unuses...)
				tools := toolsIn(t, dir)
				if len(tools) != n-len(unuses) {
					t.Fatalf("round %d: after unuse %d selections are left, want %d: %v", round, len(tools), n-len(unuses), tools)
				}
			}
			if exists(filepath.Join(f.work, ".vfox.toml.lock")) {
				t.Error("the lock file is next to the project's .vfox.toml, where it would be committed")
			}
		})
	}
}

// start starts `vfox <args>` in a process of its own. wait waits for its end and
// fails the test when it failed; ended is closed at its end.
func (f *cliFixture) start(t *testing.T, args ...string) (ended <-chan struct{}, wait func()) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	cmd := f.command(ctx, exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	done := make(chan struct{})
	var out []byte
	go func() {
		defer close(done)
		defer cancel()
		out, err = cmd.CombinedOutput()
	}()
	return done, func() {
		t.Helper()
		<-done
		if err != nil {
			t.Errorf("vfox %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

// The commands that make the global config stop naming a version wait for another
// command that is changing it, and keep its change. The test is that command: it
// loads the config, and saves it once the other had the time to do so as well.
func TestCommandsWaitForAChangeOfTheGlobalConfig(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"use", "-g", "alpha@system"}, "system"},
		{[]string{"remove", "-y", "alpha"}, ""},
		{[]string{"uninstall", "alpha@1.0.0"}, ""},
		{[]string{"uninstall", "alpha@2.0.0"}, "1.0.0"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			if runtime.GOOS != "windows" {
				t.Parallel() // there they share the registry of the user
			}
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			selected := "1.0.0"
			if tc.want == "1.0.0" {
				selected = "2.0.0"
				f.installOnDisk(t, "alpha", selected, "alphatool")
			}
			f.runProcess(t, "use", "-g", "alpha@"+selected).mustSucceed(t, "use")

			lock, err := filelock.Acquire(filepath.Join(f.userHome, ".vfox.toml.lock"))
			must(t, err)
			config, err := pathmeta.LoadConfig(f.userHome)
			must(t, err)
			ended, wait := f.start(t, tc.args...)
			select {
			case <-ended:
				t.Error("the command did not wait for the lock")
			case <-time.After(time.Second):
			}
			config.SetTool("other", "9.9.9")
			must(t, config.Save())
			must(t, lock.Close())
			wait()

			if tools := toolsIn(t, f.userHome); tools["other"] != "9.9.9" || tools["alpha"] != tc.want {
				t.Errorf("the config asks for %v, want other 9.9.9 and alpha %q", tools, tc.want)
			}
		})
	}
}

// A version selected while uninstall asks the plugin about a fallback stays
// selected.
func TestUninstallKeepsAVersionSelectedMeanwhile(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PreUse(ctx)
  if ctx.version == "3.0.0" then
    assert(io.open("asked", "w")):close()
    local limit = os.time() + 30
    while os.time() < limit do
      local f = io.open("answer", "r")
      if f ~= nil then f:close() break end
    end
  end
  return {version=ctx.version}
end
`)
	for _, version := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		f.installOnDisk(t, "alpha", version, "alphatool")
	}
	f.runProcess(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use")

	ended, wait := f.start(t, "uninstall", "alpha@1.0.0")
	for !exists(filepath.Join(f.work, "asked")) {
		select {
		case <-ended:
			wait()
			t.Fatal("uninstall did not ask the plugin about 3.0.0")
		case <-time.After(10 * time.Millisecond):
		}
	}
	f.runProcess(t, "use", "-g", "alpha@2.0.0").mustSucceed(t, "use")
	must(t, os.WriteFile(filepath.Join(f.work, "answer"), nil, 0644))
	wait()

	if got := toolsIn(t, f.userHome)["alpha"]; got != "2.0.0" {
		t.Errorf("the global version is %q, want 2.0.0, which was selected meanwhile", got)
	}
	if out := f.runProcess(t, "list", "alpha").output(); strings.Contains(out, "1.0.0") {
		t.Errorf("1.0.0 is still installed: %s", out)
	}
}

// Processes that set different keys at the same time all change the same
// config.yaml, and on a first run each of them may be the one that creates it.
func TestConfigAtOnceKeepsEveryKey(t *testing.T) {
	want := map[string]string{
		"path.mode":                "legacy",
		"legacyVersionFile.enable": "false",
		"gitignore.enable":         "false",
		"diagnostics.onUse":        "false",
		"registry.address":         "https://example.invalid/r",
		"github.baseUrl":           "https://example.invalid/gh",
		"aliases.alpha.lts":        "1.0.0",
	}
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	commands := [][]string{{"alias", "set", "alpha", "lts", "1.0.0"}}
	for key, value := range want {
		if !strings.HasPrefix(key, "aliases.") {
			commands = append(commands, []string{"config", key, value})
		}
	}
	for round := range 5 {
		must(t, os.RemoveAll(filepath.Join(f.userHome, "config.yaml")))
		f.runAtOnce(t, commands...)
		for key, value := range want {
			if got := strings.TrimSpace(f.runProcess(t, "config", key).stdout); got != value {
				t.Errorf("round %d: %s = %q, want %q", round, key, got, value)
			}
		}
	}
}

// Unsetting an SDK that the project does not name leaves the project as it is.
func TestUnuseCreatesNothingInAnUnrelatedProject(t *testing.T) {
	f := newCLIFixture(t, false)
	f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse")
	entries, err := os.ReadDir(f.work)
	must(t, err)
	if len(entries) != 0 {
		t.Errorf("unuse created %v in the project", entries)
	}
}

// The lock file cannot be created in a read-only project. An SDK that the project
// does not name is still unset there without an error, as nothing has to change.
func TestUnuseInAReadOnlyProjectWithNothingToChange(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the write here")
	}
	f := newCLIFixture(t, false)
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nplain = \"1.0.0\"\n"), 0644))
	must(t, os.Chmod(f.work, 0555))
	t.Cleanup(func() { _ = os.Chmod(f.work, 0755) })

	f.run(t, "unuse", "-p", "alpha").mustSucceed(t, "unuse")
	if tools := toolsIn(t, f.work); tools["plain"] != "1.0.0" {
		t.Errorf("the project asks for %v, want plain 1.0.0 as before", tools)
	}
}

// The lock of a project that has no .vfox directory yet does not show up in the
// project's git status, and the commands that only need the lock do not change its
// .gitignore, which is a tracked file.
func TestTheProjectLockLeavesNothingForGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	const ignored = "*.log\n.vfox.toml\n"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"unuse", "-p", "alpha"}, ""},
		{[]string{"use", "-p", "alpha@system"}, "system"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newCLIFixture(t, false)
			status := func() string {
				out, err := exec.Command(git, "-C", f.work, "status", "--porcelain").CombinedOutput()
				if err != nil {
					t.Fatalf("git status: %v\n%s", err, out)
				}
				return string(out)
			}
			if out, err := exec.Command(git, "init", "-q", f.work).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v\n%s", err, out)
			}
			must(t, os.WriteFile(filepath.Join(f.work, ".gitignore"), []byte(ignored), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
			before := status()

			f.run(t, tc.args...).mustSucceed(t, tc.args[0])
			if got := toolsIn(t, f.work)["alpha"]; got != tc.want {
				t.Errorf("the project asks for alpha %q, want %q", got, tc.want)
			}
			if after := status(); after != before {
				t.Errorf("git status = %q, want %q as before", after, before)
			}
			content, err := os.ReadFile(filepath.Join(f.work, ".gitignore"))
			must(t, err)
			if string(content) != ignored {
				t.Errorf(".gitignore = %q, want it unchanged", content)
			}
		})
	}
}
