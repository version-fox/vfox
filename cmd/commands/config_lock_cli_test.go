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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/pathmeta"
)

// runAtOnce runs one vfox process for each of commands at the same time, and
// fails the test when one of them fails.
func (f *cliFixture) runAtOnce(t *testing.T, commands ...[]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	failures := make([]string, len(commands))
	var wg sync.WaitGroup
	for i, args := range commands {
		cmd := f.command(ctx, os.Args[0], append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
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
