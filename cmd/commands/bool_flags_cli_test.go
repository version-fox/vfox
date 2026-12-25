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
	"path/filepath"
	"strings"
	"testing"
)

// A script that passes a value on, as in `--global=$IS_GLOBAL`, gets the
// default when the value is false.
func TestAFlagSetToFalseCountsAsNotGiven(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	global := filepath.Join(f.userHome, ".vfox.toml")
	project := filepath.Join(f.work, ".vfox.toml")
	selected := "[tools]\nalpha = \"1.0.0\"\n"

	for _, flag := range []string{"--global=false", "--project=false"} {
		f.run(t, "use", flag, "alpha@1.0.0").mustSucceed(t, "use "+flag)
		if exists(global) || exists(project) {
			t.Fatalf("use %s did not stay in the session", flag)
		}
	}

	f.run(t, "use", "--global", "alpha@1.0.0").mustSucceed(t, "use --global")
	f.run(t, "use", "--project", "--unlink=false", "alpha@1.0.0").mustSucceed(t, "use --project --unlink=false")
	for _, flag := range []string{"--global=false", "--project=false"} {
		f.run(t, "unuse", flag, "alpha").mustSucceed(t, "unuse "+flag)
		for _, config := range []string{global, project} {
			if got := readFile(t, config); got != selected {
				t.Errorf("%s after unuse %s = %q, want %q", config, flag, got, selected)
			}
		}
	}

	if out := f.run(t, "info", "--json=false", "--format", "{{.Name}}", "alpha").mustSucceed(t, "info --json=false").stdout; out != "alpha" {
		t.Errorf("info --json=false --format = %q", out)
	}
	// An SDK, a version of it, and a version of an SDK that is not added.
	for _, spec := range []string{"alpha", "alpha@1.0.0", "nosuchsdk@1.0.0"} {
		text := f.run(t, "info", spec).mustSucceed(t, "info "+spec).stdout
		if out := f.run(t, "info", "--json=false", spec).mustSucceed(t, "info --json=false "+spec).stdout; out != text || strings.Contains(out, "{") {
			t.Errorf("info --json=false %s = %q, want the text %q", spec, out, text)
		}
		mustContain(t, "info --json "+spec, f.run(t, "info", "--json", spec).mustSucceed(t, "info --json "+spec).stdout, `"name"`)
	}
	script := f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash").stdout
	for _, flag := range []string{"--json=false", "--cleanup=false"} {
		if out := f.run(t, "env", flag, "-s", "bash").mustSucceed(t, "env "+flag).stdout; out != script {
			t.Errorf("env %s -s bash = %q, want the shell script %q", flag, out, script)
		}
	}
}
