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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// countingPlugin is a plugin that counts in the file <name>.loads of the
// directory vfox runs in how often it is loaded, and whose EnvKeys hook fails
// while there is a file <name>.broken.
func countingPlugin(name string) string {
	return fmt.Sprintf(`PLUGIN = {name=%[1]q, version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local log = assert(io.open(os.getenv("COUNT_DIR") .. "/%[1]s.loads", "a"))
log:write("x")
log:close()
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx)
  local broken = io.open(os.getenv("COUNT_DIR") .. "/%[1]s.broken", "r")
  if broken then broken:close() error("broken for now") end
  return {{key="PATH", value=ctx.path .. "/bin"}, {key=%[2]q, value=ctx.main.version}}
end
`, name, strings.ToUpper(name)+"_VERSION")
}

// startupFixture is a project that selects version 1.0.0 of count tools, named
// tool0, tool1 and so on, in a shell that has not activated vfox yet.
type startupFixture struct {
	*cliFixture
	names []string
}

func newStartupFixture(t testing.TB, count int) startupFixture {
	t.Helper()
	f := startupFixture{cliFixture: newEmptyCLIFixture(t, false)}
	f.env["__VFOX_SHELL"] = "-"
	f.env["COUNT_DIR"] = f.root
	tools := "[tools]\n"
	for i := range count {
		name := fmt.Sprintf("tool%d", i)
		f.names = append(f.names, name)
		f.writePlugin(t, name, countingPlugin(name))
		for _, version := range []string{"1.0.0", "2.0.0"} {
			must(t, os.MkdirAll(filepath.Join(f.shared, "cache", name, "v-"+version, name+"-"+version, "bin"), 0755))
		}
		tools += name + " = \"1.0.0\"\n"
	}
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte(tools), 0644))
	return f
}

// evaluate gives the shell what the output of `vfox activate` or `vfox env`
// exports, as far as vfox reads it again.
func (f startupFixture) evaluate(t *testing.T, r cliResult) {
	t.Helper()
	var dirs []string
	for _, entry := range pathOf(t, r) {
		dirs = append(dirs, fromShellPath(entry))
	}
	f.env["PATH"] = pathList(dirs...)
	if baseline, ok := exportedBaseline(r.stdout); ok {
		f.env["__VFOX_ORIG_PATH"] = baseline
	}
	f.env["__VFOX_SHELL"] = "bash"
}

func (f startupFixture) activate(t *testing.T) cliResult {
	t.Helper()
	r := f.run(t, "activate", "bash").mustSucceed(t, "activate")
	f.evaluate(t, r)
	return r
}

func (f startupFixture) prompt(t *testing.T) cliResult {
	t.Helper()
	return f.run(t, "env", "-s", "bash").mustSucceed(t, "env")
}

// loads is how often the plugin of each tool was loaded since the last call.
func (f startupFixture) loads(t *testing.T) []int {
	t.Helper()
	counts := make([]int, len(f.names))
	for i, name := range f.names {
		file := filepath.Join(f.root, name+".loads")
		if exists(file) {
			counts[i] = len(readFile(t, file))
			must(t, os.Remove(file))
		}
	}
	return counts
}

func (f startupFixture) stateFile() string {
	return filepath.Join(f.userHome, "tmp", "test-session", "env-state.json")
}

// Activation resolves the tools already, so the prompts after it have nothing
// left to ask the plugins, and print what they would have without its result.
func TestFirstPromptUsesWhatActivationResolved(t *testing.T) {
	f := newStartupFixture(t, 4)
	f.activate(t)
	if got := f.loads(t); fmt.Sprint(got) != "[1 1 1 1]" {
		t.Fatalf("activate loaded the plugins %v times, want once each", got)
	}
	first := f.prompt(t)
	f.evaluate(t, first)
	second := f.prompt(t)
	if got := f.loads(t); fmt.Sprint(got) != "[0 0 0 0]" {
		t.Errorf("the prompts after activation loaded the plugins %v times, want none", got)
	}

	must(t, os.Remove(f.stateFile()))
	resolved := f.prompt(t)
	if got := f.loads(t); fmt.Sprint(got) != "[1 1 1 1]" {
		t.Fatalf("without the stored output env loaded the plugins %v times, want once each", got)
	}
	if first.stdout != resolved.stdout || second.stdout != resolved.stdout {
		t.Errorf("prompts printed\n%s\n%s\nwant what env resolves\n%s", first.stdout, second.stdout, resolved.stdout)
	}
	mustContain(t, "env", resolved.stdout, "export TOOL0_VERSION=1.0.0;", "export TOOL3_VERSION=1.0.0;")
}

// The tools are resolved concurrently. In the order they finish, PATH would
// differ from one shell to the next, and from what the first prompt exports.
func TestActivateExportsTheToolsInAStableOrder(t *testing.T) {
	f := newStartupFixture(t, 4)
	var want []string
	for _, name := range f.names {
		want = append(want, shellPath(filepath.Join(f.work, ".vfox", "sdks", name, "bin")))
	}
	want = append(want, shellPath(f.system))
	for range 10 {
		if got := pathOf(t, f.run(t, "activate", "bash").mustSucceed(t, "activate")); strings.Join(got, ":") != strings.Join(want, ":") {
			t.Fatalf("PATH = %v, want %v", got, want)
		}
	}
}

// What changes between activation and the first prompt, such as in the rest of
// .bashrc, counts as it did when the prompt resolved everything again.
func TestFirstPromptSeesChangesMadeSinceActivation(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(t *testing.T, f startupFixture)
		want   string
	}{
		{"a session version", func(t *testing.T, f startupFixture) {
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), nil, 0644))
			must(t, os.WriteFile(filepath.Join(filepath.Dir(f.stateFile()), ".vfox.toml"), []byte("[tools]\ntool0 = \"2.0.0\"\n"), 0644))
		}, "export TOOL0_VERSION=2.0.0;"},
		{"the project version", func(t *testing.T, f startupFixture) {
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\ntool0 = \"2.0.0\"\n"), 0644))
		}, "export TOOL0_VERSION=2.0.0;"},
		{"PATH", func(t *testing.T, f startupFixture) {
			f.env["PATH"] = pathList(filepath.Join(f.root, "added"), f.env["PATH"])
		}, "added:"},
		{"the path mode", func(t *testing.T, f startupFixture) {
			f.env["PATH"] = pathList(filepath.Join(f.root, "added"), f.env["PATH"])
			f.writeUserConfig(t, "path:\n  mode: aggressive\n")
		}, "added:"},
		{"a removed link", func(t *testing.T, f startupFixture) {
			must(t, os.RemoveAll(filepath.Join(f.work, ".vfox")))
		}, "export TOOL0_VERSION=1.0.0;"},
		{"the plugin", func(t *testing.T, f startupFixture) {
			f.writePlugin(t, "tool0", strings.Replace(countingPlugin("tool0"), "ctx.main.version", `"3.0.0"`, 1))
		}, "export TOOL0_VERSION=3.0.0;"},
		{"an uninstalled version", func(t *testing.T, f startupFixture) {
			must(t, os.RemoveAll(filepath.Join(f.shared, "cache", "tool0", "v-1.0.0")))
			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\ntool0 = \"2.0.0\"\n"), 0644))
		}, "export TOOL0_VERSION=2.0.0;"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newStartupFixture(t, 1)
			f.activate(t)
			f.loads(t)
			tt.change(t, f)

			got := f.prompt(t)
			if loads := f.loads(t); loads[0] != 1 {
				t.Errorf("the plugin was loaded %d times, want once: the stored output is stale", loads[0])
			}
			mustContain(t, "env", got.stdout, tt.want)
			if link := filepath.Join(f.work, ".vfox", "sdks", "tool0"); tt.name == "a removed link" && !exists(link) {
				t.Errorf("%s was not made again", link)
			}
		})
	}
}

// Activation does not read the session version file, so a shell that activates
// vfox again must not get the project version back at its next prompt.
func TestActivatingAgainKeepsTheSessionVersion(t *testing.T) {
	f := newStartupFixture(t, 1)
	must(t, os.Rename(filepath.Join(f.work, ".vfox.toml"), filepath.Join(f.userHome, ".vfox.toml")))
	f.activate(t)
	must(t, os.WriteFile(filepath.Join(filepath.Dir(f.stateFile()), ".vfox.toml"), []byte("[tools]\ntool0 = \"2.0.0\"\n"), 0644))
	f.evaluate(t, f.prompt(t))

	f.activate(t)
	mustContain(t, "env after activating again", f.prompt(t).stdout, "export TOOL0_VERSION=2.0.0;")
}

// A hook that failed during activation is asked again at the first prompt.
func TestFirstPromptRetriesAHookThatFailedInActivation(t *testing.T) {
	f := newStartupFixture(t, 2)
	broken := filepath.Join(f.root, "tool0.broken")
	must(t, os.WriteFile(broken, nil, 0644))
	mustNotContain(t, "activate", f.activate(t).stdout, "TOOL0_VERSION")

	must(t, os.Remove(broken))
	mustContain(t, "env", f.prompt(t).stdout, "export TOOL0_VERSION=1.0.0;", "export TOOL1_VERSION=1.0.0;")
}

// A shell an IDE starts to read the environment has no prompt and no session.
func TestActivateInAnIDEStoresNoPrompt(t *testing.T) {
	f := newStartupFixture(t, 1)
	f.env["VSCODE_RESOLVING_ENVIRONMENT"] = "1"
	f.run(t, "activate", "bash").mustSucceed(t, "activate")
	if exists(f.stateFile()) {
		t.Errorf("%s was written for a shell without a prompt", f.stateFile())
	}
}

// BenchmarkActivate measures what vfox adds to the start of a shell, each
// command in a process of its own: the activation, the first prompt, which
// finds a new session, and a later prompt, which finds its output cached.
func BenchmarkActivate(b *testing.B) {
	exe, err := os.Executable()
	must(b, err)
	for _, count := range []int{0, 1, 16, 32, 64} {
		f := newStartupFixture(b, count)
		run := func(b *testing.B, args ...string) string {
			cmd := f.command(context.Background(), exe, append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
			cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
			out, err := cmd.Output()
			must(b, err)
			return string(out)
		}
		evaluate := func(b *testing.B, output string) {
			match := exportedPath.FindStringSubmatch(output)
			if match == nil {
				b.Fatalf("no PATH export in:\n%s", output)
			}
			var dirs []string
			for _, entry := range strings.Split(match[1], ":") {
				dirs = append(dirs, fromShellPath(entry))
			}
			f.env["PATH"] = pathList(dirs...)
		}
		b.Run(fmt.Sprintf("tools=%d/activate", count), func(b *testing.B) {
			for b.Loop() {
				run(b, "activate", "bash")
			}
		})
		b.Run(fmt.Sprintf("tools=%d/first-prompt", count), func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				f.env["PATH"] = f.system
				must(b, os.RemoveAll(f.stateFile()))
				evaluate(b, run(b, "activate", "bash"))
				b.StartTimer()
				run(b, "env", "-s", "bash")
			}
		})
		b.Run(fmt.Sprintf("tools=%d/later-prompt", count), func(b *testing.B) {
			for range 2 {
				evaluate(b, run(b, "env", "-s", "bash"))
			}
			for b.Loop() {
				run(b, "env", "-s", "bash")
			}
		})
	}
}
