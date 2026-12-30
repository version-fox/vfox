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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandsRejectSurplusArguments(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		want    string
		wantNot []string
	}{
		// use takes a list, in which a version is not an argument of its own.
		{[]string{"use", "-g", "alpha", "2.0.0"}, "If 2.0.0 is a version, use alpha@2.0.0", nil},
		{[]string{"use", "-g", "alpha", "v2"}, "If v2 is a version, use alpha@v2", nil},
		{[]string{"use", "-g", "alpha", "latest"}, "If latest is a version, use alpha@latest", nil},
		{[]string{"use", "-g", "plain@1.0.0", "alpha", "2.0.0"}, "If 2.0.0 is a version, use alpha@2.0.0", nil},
		// The name of a version, which reads like an SDK that is not added.
		{[]string{"use", "-g", "alpha", "stable"}, "If stable is a version, use alpha@stable", nil},
		{[]string{"use", "-g", "plain@1.0.0", "alpha", "lts"}, "If lts is a version, use alpha@lts", nil},
		{[]string{"use", "-g", "2.0.0", "alpha@1.0.0"}, "usage: vfox use", []string{"If "}},
		{[]string{"use", "-g", "alpha@1.0.0", "@2.0.0"}, "usage: vfox use", []string{"If "}},
		// Without the --, the flag parser stops at an empty argument.
		{[]string{"use", "-g", "--", "alpha@1.0.0", ""}, "usage: vfox use", []string{"If "}},
		{[]string{"use", "-g", "alpha@1.0.0", "plain@1.0.0", "Alpha@2.0.0"}, "use cannot switch two versions of alpha, give one", nil},
		// The first argument carries the SDK, so the second is not mistaken
		// for a version and no "If ... is a version" hint is printed.
		{[]string{"use", "alpha@1.0.0", "2.0.0"}, "usage: vfox use", []string{"If "}},
		{[]string{"current", "alpha", "plain"}, "usage: vfox current", nil},
		{[]string{"list", "alpha", "plain"}, "usage: vfox list", nil},
		{[]string{"info", "alpha", "plain"}, "usage: vfox info", nil},
		{[]string{"doctor", "alpha", "plain", "nosuchsdk"}, "usage: vfox doctor", nil},
		{[]string{"doctor", "--adopt", "alpha", "plain"}, "usage: vfox doctor", nil},
		{[]string{"lock", "alpha"}, "usage: vfox lock [--check] [--json]", nil},
		{[]string{"install", "-y", "--all", "plain@2.0.0"}, "usage: vfox install --all", nil},
		{[]string{"config", "plugin.http.timeout", "40s", "50s"}, "usage: vfox config", nil},
		{[]string{"update", "alpha", "plain"}, "usage: vfox update", nil},
		{[]string{"update", "--all", "alpha"}, "usage: vfox update", nil},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newCLIFixture(t, false)
			home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			// A bare use would select the project pin, and --all would install plain.
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nplain = \"1.0.0\"\n"), 0644))

			r := f.run(t, tc.args...).mustFail(t, tc.args[0])
			mustContain(t, "stderr", r.stderr, tc.want)
			if len(tc.wantNot) > 0 {
				mustNotContain(t, "stderr", r.stderr, tc.wantNot...)
			}
			if r.stdout != "" {
				t.Errorf("unexpected stdout: %q", r.stdout)
			}
			for _, path := range []string{
				filepath.Join(f.userHome, "sdks"), // created even by opening the manager
				filepath.Join(f.userHome, ".vfox.toml"),
				filepath.Join(f.shared, "cache", "plain"),
				filepath.Join(filepath.Dir(home), ".vfox-receipt.json"),
			} {
				if exists(path) {
					t.Errorf("invalid invocation created %s", path)
				}
			}
		})
	}
}

func TestCommandsProcessEveryArgument(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		failed []string
	}{
		{[]string{"uninstall", "alpha@1.1.0", "alpha@2.0.0"}, nil},
		{[]string{"remove", "-y", "alpha", "plain"}, nil},
		{[]string{"unuse", "-g", "alpha", "plain"}, nil},
		{[]string{"uninstall", "alpha@9.9.9", "alpha@1.1.0", "alpha@2.0.0"}, []string{"alpha@9.9.9"}},
		{[]string{"remove", "-y", "missing", "alpha", "plain"}, []string{"missing"}},
		{[]string{"unuse", "-g", "missing", "alpha", "plain"}, []string{"missing"}},
		{[]string{"uninstall", "alpha@1.1.0", "malformed", "alpha@9.9.9", "alpha@2.0.0"}, []string{"malformed", "alpha@9.9.9"}},
		{[]string{"remove", "-y", "alpha", "missing1", "missing2", "plain"}, []string{"missing1", "missing2"}},
		{[]string{"unuse", "-g", "alpha", "missing1", "missing2", "plain"}, []string{"missing1", "missing2"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newCLIFixture(t, false)
			keep := f.installOnDisk(t, "alpha", "1.0.0")
			first := f.installOnDisk(t, "alpha", "1.1.0")
			second := f.installOnDisk(t, "alpha", "2.0.0")
			f.installOnDisk(t, "plain", "1.0.0")
			global := filepath.Join(f.userHome, ".vfox.toml")
			if tc.args[0] == "unuse" {
				must(t, os.WriteFile(global, []byte("[tools]\nalpha = \"1.1.0\"\nplain = \"1.0.0\"\n"), 0644))
			}

			r := f.run(t, tc.args...)
			if len(tc.failed) == 0 {
				r.mustSucceed(t, tc.args[0])
			} else {
				r.mustFail(t, tc.args[0])
				mustContain(t, "stderr", r.stderr, "failed to "+tc.args[0]+": "+strings.Join(tc.failed, ", "))
				for _, arg := range tc.failed {
					mustContain(t, "stderr", r.stderr, "Could not "+tc.args[0]+" "+arg+":")
				}
			}

			switch tc.args[0] {
			case "uninstall":
				if exists(first) || exists(second) || !exists(keep) {
					t.Error("expected only alpha@1.0.0 to remain installed for alpha")
				}
			case "remove":
				for _, name := range []string{"alpha", "plain"} {
					if exists(filepath.Join(f.shared, "plugin", name)) || exists(filepath.Join(f.shared, "cache", name)) {
						t.Errorf("expected plugin and installations of %s to be removed", name)
					}
				}
			case "unuse":
				mustNotContain(t, "global config", readFile(t, global), "alpha", "plain")
			}
		})
	}
}

// TestCommandsSingleArgumentReportsOriginalError pins that a single failing
// argument is reported as the command's own error, not as the list of failures
// that forEachArg prints for several arguments. Without the single-argument
// branch the same failure would grow a "Could not <cmd> <arg>: ..." line and a
// "failed to <cmd>: ..." line, so the exact stderr below would change.
func TestCommandsSingleArgumentReportsOriginalError(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"uninstall", []string{"uninstall", "alpha@9"}, "alpha@9 is not installed"},
		{"unuse", []string{"unuse", "-g", "missing"}, "missing not supported, error: missing not installed"},
		{"remove", []string{"remove", "-y", "missing"}, "missing not installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")

			r := f.run(t, tc.args...).mustFail(t, strings.Join(tc.args, " "))
			// pterm colors the label in the uninstall error; compare the message
			// without the terminal color, which does not change what is reported.
			got := colorSequence.ReplaceAllString(r.stderr, "")
			if got != tc.want+"\n" {
				t.Errorf("stderr = %q, want exactly the single original error %q\nstdout: %q", r.stderr, tc.want+"\n", r.stdout)
			}
			if strings.Contains(r.stderr, "Could not ") {
				t.Errorf("stderr has the multi-argument %q prefix: %q", "Could not ", r.stderr)
			}
			if strings.Contains(r.stderr, "failed to ") {
				t.Errorf("stderr has the multi-argument summary %q: %q", "failed to ", r.stderr)
			}
		})
	}
}

func TestUninstallMultipleVersionsFollowsGlobalFallbacks(t *testing.T) {
	f := newCLIFixture(t, false)
	for _, version := range []string{"1.0.0", "1.1.0", "2.0.0"} {
		f.installOnDisk(t, "alpha", version, "alphatool")
	}
	f.run(t, "use", "-g", "alpha@2.0.0").mustSucceed(t, "use -g alpha@2.0.0")

	// The first fallback is itself the next version to uninstall.
	out := f.run(t, "uninstall", "alpha@2.0.0", "alpha@1.1.0").mustSucceed(t, "uninstall").output()
	mustContain(t, "uninstall", out,
		"Auto switch to the other version: alpha@1.1.0",
		"Auto switch to the other version: alpha@1.0.0")
	mustContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `alpha = "1.0.0"`)
	assertLinkedTo(t, filepath.Join(f.userHome, "sdks", "alpha"), "alpha-1.0.0")
}

func TestUnuseMultipleSDKsPreservesOtherSelections(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	writeGlobalVersion(t, f, "alpha", "1.0.0")
	project := filepath.Join(f.work, ".vfox.toml")
	links := filepath.Join(f.work, ".vfox", "sdks")
	const keep = "[tools]\nnodejs = \"20.0.0\"\n"
	must(t, os.WriteFile(project, []byte(keep), 0644))
	for _, name := range []string{"alpha", "plain"} {
		f.installOnDisk(t, name, "2.0.0", name+"tool")
		f.run(t, "use", "-p", name+"@2.0.0").mustSucceed(t, "use -p "+name)
		assertLinkedTo(t, filepath.Join(links, name), name+"-2.0.0")
	}

	f.run(t, "unuse", "-p", "alpha", "plain").mustSucceed(t, "unuse -p alpha plain")
	if got := readFile(t, project); got != keep {
		t.Errorf("project config = %q, want %q", got, keep)
	}
	mustContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `alpha = "1.0.0"`)
	for _, name := range []string{"alpha", "plain"} {
		if exists(filepath.Join(links, name)) {
			t.Errorf("project link for %s still exists", name)
		}
	}
}

// upgrade takes no argument: the name of a plugin or of an SDK must not start an
// upgrade of vfox itself. The GitHub address that is refused makes a run that
// does start it fail at once.
func TestUpgradeRejectsArguments(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writeUserConfig(t, "github:\n  baseUrl: http://127.0.0.1:1\n")
	r := f.run(t, "upgrade", "alpha").mustFail(t, "upgrade alpha")
	mustContain(t, "stderr", r.stderr, "usage: vfox upgrade")
	mustNotContain(t, "output", r.stdout+r.stderr, "Current version", "Failed to fetch")
}

// The checks refuse surplus arguments only. A plain upgrade still starts, and
// stops at the GitHub address that is refused. One plugin name still reaches
// the update, which reports that the plugin is not installed.
func TestUpgradeAndUpdateStillTakeTheirForms(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writeUserConfig(t, "github:\n  baseUrl: http://127.0.0.1:1\n")
	r := f.run(t, "upgrade").mustFail(t, "upgrade")
	mustContain(t, "output", r.stdout+r.stderr, "Failed to fetch")
	mustNotContain(t, "output", r.stdout+r.stderr, "usage: vfox upgrade")

	r = f.run(t, "update", "nosuchplugin").mustFail(t, "update nosuchplugin")
	mustContain(t, "stderr", r.stderr, "nosuchplugin plugin not installed")
	mustNotContain(t, "output", r.stdout+r.stderr, "usage: vfox update")
}
