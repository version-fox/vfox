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
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// newUseListFixture installs alpha 1.0.0 and 2.0.0 and plain 1.0.0.
func newUseListFixture(t *testing.T) *cliFixture {
	t.Helper()
	f := newScopeFixture(t, "")
	f.installOnDisk(t, "plain", "1.0.0", "plaintool")
	return f
}

// scopeConfig is the .vfox.toml that a scope flag of use writes.
func (f *cliFixture) scopeConfig(flag string) string {
	return filepath.Join(map[string]string{
		"-g": f.userHome,
		"-p": f.work,
		"-s": f.environ()["__VFOX_CURTMPPATH"],
	}[flag], ".vfox.toml")
}

func TestUseListWritesEverySDKToTheScope(t *testing.T) {
	for _, flag := range []string{"-g", "-p", "-s"} {
		t.Run(flag, func(t *testing.T) {
			f := newUseListFixture(t)
			out := useOutput(t, f, flag, "alpha@2.0.0", "plain@1.0.0")
			if first, second := strings.Index(out, "Now using alpha@2.0.0."), strings.Index(out, "Now using plain@1.0.0."); first < 0 || second < first {
				t.Errorf("use printed %q, want alpha and then plain", out)
			}
			for _, scope := range []string{"-g", "-p", "-s"} {
				config := f.scopeConfig(scope)
				if scope == flag {
					mustContain(t, config, readFile(t, config), `alpha = "2.0.0"`, `plain = "1.0.0"`)
				} else if exists(config) {
					t.Errorf("use %s wrote %s", flag, config)
				}
			}
		})
	}
}

func TestUseListGoesOnAfterAFailure(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		wantStderr string
	}{
		{
			[]string{"alpha@9.9.9", "plain@1.0.0"},
			"Could not use alpha@9.9.9: alpha@9.9.9 is not installed\nfailed to use: alpha@9.9.9\n",
		},
		{
			[]string{"plain@1.0.0", "missing@1", "alpha@9.9.9"},
			"Could not use missing@1: missing not supported, error: missing not installed\n" +
				"Could not use alpha@9.9.9: alpha@9.9.9 is not installed\nfailed to use: missing@1, alpha@9.9.9\n",
		},
		{
			// After an SDK with a version, a bare name is not a version typed apart.
			[]string{"plain@1.0.0", "missing"},
			"Could not use missing: missing not supported, error: missing not installed\nfailed to use: missing\n",
		},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newUseListFixture(t)
			r := f.run(t, append([]string{"use", "-p"}, tc.args...)...).mustFail(t, "use")
			if r.code != 1 {
				t.Errorf("exit code = %d, want 1", r.code)
			}
			if got := colorSequence.ReplaceAllString(r.stderr, ""); got != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", got, tc.wantStderr)
			}
			config := readFile(t, f.scopeConfig("-p"))
			mustContain(t, "project config", config, `plain = "1.0.0"`)
			mustNotContain(t, "project config", config, "alpha", "missing")
			// The project selects plain now, so prune has to know it.
			mustKnow(t, f, f.work)
		})
	}
}

// One failing argument is reported as before, without the report of a list.
func TestUseSingleArgumentReportsOriginalError(t *testing.T) {
	for arg, want := range map[string]string{
		"alpha@9.9.9": "alpha@9.9.9 is not installed\n",
		"alpha":       "Please specify a version to use in non-interactive environments\n",
		"3.2.0":       "3.2.0 not supported, error: invalid plugin name",
	} {
		r := newUseListFixture(t).run(t, "use", "-g", arg).mustFail(t, "use "+arg)
		if got := colorSequence.ReplaceAllString(r.stderr, ""); !strings.HasPrefix(got, want) || strings.Contains(got, "Could not use") {
			t.Errorf("use %s: stderr = %q, want %q", arg, got, want)
		}
	}
}

func TestUseListResolvesBareNames(t *testing.T) {
	f := newUseListFixture(t)
	must(t, os.WriteFile(f.scopeConfig("-p"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))

	// The project selects a version of alpha, and none of plain.
	r := f.run(t, "use", "-g", "plain", "alpha").mustFail(t, "use -g plain alpha")
	mustContain(t, "stderr", r.stderr, "Could not use plain: give a version, for example plain@1.0.0", "failed to use: plain\n")
	global := readFile(t, f.scopeConfig("-g"))
	mustContain(t, "global config", global, `alpha = "1.0.0"`)
	mustNotContain(t, "global config", global, "plain")
}

// A plugin can have a name that reads as a version.
func TestUseListTakesAnAddedPluginNamedLikeAVersion(t *testing.T) {
	f := newUseListFixture(t)
	f.writePlugin(t, "v8", strings.Replace(plainPlugin, `name="plain"`, `name="v8"`, 1))
	f.installOnDisk(t, "v8", "1.0.0", "v8tool")
	must(t, os.WriteFile(f.scopeConfig("-p"), []byte("[tools]\nv8 = \"1.0.0\"\n"), 0644))

	useOutput(t, f, "-g", "alpha@1.0.0", "V8")
	mustContain(t, "global config", readFile(t, f.scopeConfig("-g")), `alpha = "1.0.0"`, `v8 = "1.0.0"`)
}

func TestUseListUnlinkAppliesToEverySDK(t *testing.T) {
	links := func(f *cliFixture) []string {
		return []string{filepath.Join(f.work, ".vfox", "sdks", "alpha"), filepath.Join(f.work, ".vfox", "sdks", "plain")}
	}
	f := newUseListFixture(t)
	useOutput(t, f, "-p", "alpha@1.0.0", "plain@1.0.0")
	for _, link := range links(f) {
		if !exists(link) {
			t.Errorf("use -p made no link %s", link)
		}
	}

	f = newUseListFixture(t)
	useOutput(t, f, "-p", "--unlink", "alpha@1.0.0", "plain@1.0.0")
	mustContain(t, "project config", readFile(t, f.scopeConfig("-p")), "alpha", "plain")
	for _, link := range links(f) {
		if exists(link) {
			t.Errorf("use -p --unlink made the link %s", link)
		}
	}
}

func TestUseListPrintsFindings(t *testing.T) {
	t.Run("a closer scope for each SDK", func(t *testing.T) {
		f := newUseListFixture(t)
		f.installOnDisk(t, "plain", "2.0.0", "plaintool")
		must(t, os.WriteFile(f.scopeConfig("-p"), []byte("[tools]\nalpha = \"1.0.0\"\nplain = \"1.0.0\"\n"), 0644))
		mustContain(t, "use -g", useOutput(t, f, "-g", "alpha@2.0.0", "plain@2.0.0"),
			"Fix: vfox use -p alpha@2.0.0", "Fix: vfox use -p plain@2.0.0")
	})
	t.Run("an unusable directory once", func(t *testing.T) {
		f := newUseListFixture(t)
		tmp := filepath.Join(f.userHome, "tmp")
		must(t, os.RemoveAll(tmp))
		must(t, os.WriteFile(tmp, []byte("file"), 0644))
		out := f.run(t, "use", "-g", "alpha@1.0.0", "plain@1.0.0").output()
		if got := strings.Count(out, "Cannot use user temp directory"); got != 1 {
			t.Errorf("the finding was printed %d times, want once:\n%s", got, out)
		}
	})
}

func TestUseListWithoutTheHook(t *testing.T) {
	f := newUseListFixture(t)
	f.env["__VFOX_SHELL"] = ""
	args := []string{"use", "-p", "alpha@2.0.0", "plain@1.0.0"}
	if runtime.GOOS != "windows" {
		r := f.run(t, args...).mustFail(t, "use without the hook")
		if got := strings.Count(r.stderr, "vfox requires hook support"); got != 1 {
			t.Errorf("the missing hook was reported %d times, want once: %q", got, r.stderr)
		}
		mustNotContain(t, "stderr", r.stderr, "Could not use")
		if exists(f.scopeConfig("-p")) {
			t.Error("use without the hook wrote the project config")
		}
		return
	}

	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// See TestUseWithoutTheHookSaysNothingAboutScopes.
	cmd := f.command(ctx, "cmd", slices.Concat([]string{"/c", exe, "-test.run=TestCLIProcess", "--"}, args)...)
	cmd.Env = append(cmd.Env, "VFOX_TEST_CLI=1")
	r := runCommand(t, cmd).mustSucceed(t, "use without the hook")
	out := r.output()
	if got := strings.Count(out, "Switching to global scope"); got != 1 {
		t.Errorf("the switch to the global scope was announced %d times, want once:\n%s", got, out)
	}
	mustContain(t, "global config", readFile(t, f.scopeConfig("-g")), `alpha = "2.0.0"`, `plain = "1.0.0"`)
	// The new shell is a cmd without /c, which prints its banner when it starts.
	const banner = "Microsoft Windows ["
	if got := strings.Count(r.stdout, banner); got != 1 {
		t.Errorf("use opened %d shells, want one:\n%s", got, r.stdout)
	}
	if strings.Index(r.stdout, banner) < strings.LastIndex(r.stdout, "Now using") {
		t.Errorf("use opened the shell before the last SDK:\n%s", r.stdout)
	}
}
