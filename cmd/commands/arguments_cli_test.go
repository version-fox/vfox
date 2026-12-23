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
		args []string
		want string
	}{
		{[]string{"use", "-g", "alpha@1.0.0", "plain@1.0.0"}, "usage: vfox use"},
		{[]string{"use", "-g", "alpha", "2.0.0"}, "alpha@2.0.0"},
		{[]string{"current", "alpha", "plain"}, "usage: vfox current"},
		{[]string{"list", "alpha", "plain"}, "usage: vfox list"},
		{[]string{"info", "alpha", "plain"}, "usage: vfox info"},
		{[]string{"doctor", "alpha", "plain", "nosuchsdk"}, "usage: vfox doctor"},
		{[]string{"doctor", "--adopt", "alpha", "plain"}, "usage: vfox doctor"},
		{[]string{"install", "-y", "--all", "plain@2.0.0"}, "usage: vfox install --all"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newCLIFixture(t, false)
			home := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			// A bare use would select the project pin, and --all would install plain.
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nplain = \"1.0.0\"\n"), 0644))

			r := f.run(t, tc.args...).mustFail(t, tc.args[0])
			mustContain(t, "stderr", r.stderr, tc.want)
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
