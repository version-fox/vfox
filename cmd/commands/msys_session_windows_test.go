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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/shared/util"
)

// msysShell returns the Bash or Zsh of Git for Windows or MSYS2, or "" if there
// is none. The bash.exe of WSL, which can come first on PATH, is not one.
func msysShell(name string) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		// Git for Windows may have only its cmd directory on PATH.
		for _, dir := range []string{dir, filepath.Join(dir, "..", "usr", "bin")} {
			path := filepath.Join(dir, name+".exe")
			if util.FileExists(path) && util.FileExists(filepath.Join(dir, "msys-2.0.dll")) {
				return path
			}
		}
	}
	return ""
}

// inMSYSShells runs test with a fixture in the Bash and the Zsh of MSYS2. script
// is a command that activates vfox in that shell and then runs the code it gets,
// with a vfox function and without the cleanup on exit.
func inMSYSShells(t *testing.T, test func(t *testing.T, f *cliFixture, script func(code string) *exec.Cmd)) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	for _, tt := range []struct{ name, noExitHook string }{
		{"bash", "trap - EXIT"},
		{"zsh", "zshexit_functions=()"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			binary := msysShell(tt.name)
			if binary == "" {
				if tt.name == "zsh" && os.Getenv("VFOX_TEST_MSYS_ZSH") == "1" {
					t.Fatal("the zsh of MSYS2 is not on PATH")
				}
				t.Skipf("no %s of Git for Windows or MSYS2", tt.name)
			}
			f := newEmptyCLIFixture(t, false)
			for _, name := range []string{"__VFOX_SHELL", "__VFOX_PID", "__VFOX_CURTMPPATH", "__VFOX_ORIG_PATH"} {
				f.env[name] = "-"
			}
			f.env["PATH"] = pathList(f.system, filepath.Dir(binary)) // for mkdir
			test(t, f, func(code string) *exec.Cmd {
				return f.command(t.Context(), binary, "-f", "-c", `
					set -e
					vfox() { VFOX_TEST_CLI=1 "$exe" "-test.run=^TestCLIProcess$" -- "$@"; }
					exe=$1 tmp=$2
					eval "$(vfox activate `+tt.name+`)"
					`+tt.noExitHook+`
				`+code, tt.name, filepath.ToSlash(exe), filepath.ToSlash(filepath.Join(f.userHome, "tmp")))
			})
		})
	}
}

// TestMSYSSessionOutlivesTheDailyCleanup has a Bash and a Zsh of MSYS2 activate
// vfox, gives the session directory the date of an earlier day and runs the
// cleanup, which deletes the directories of shells that ended. $(vfox activate
// bash) runs vfox under a process that is not the shell and ends at once.
func TestMSYSSessionOutlivesTheDailyCleanup(t *testing.T) {
	inMSYSShells(t, func(t *testing.T, f *cliFixture, script func(string) *exec.Cmd) {
		runCommand(t, script(`
			mkdir "$tmp/20200101-${__VFOX_CURTMPPATH##*-}" "$tmp/20200101-4000000000"
			vfox env --cleanup
		`)).mustSucceed(t, "activate and clean up")

		var left []string
		dirs, err := filepath.Glob(filepath.Join(f.userHome, "tmp", "20200101-*"))
		must(t, err)
		for _, dir := range dirs {
			left = append(left, filepath.Base(dir))
		}
		if len(left) != 1 || left[0] == "20200101-4000000000" {
			t.Errorf("session directories after the cleanup = %q, want only the one of the running shell", left)
		}
	})
}

// TestMSYSSessionInheritedFromAnotherShell starts a Bash and a Zsh of MSYS2 with
// the variables of an activated shell. The session of a PowerShell that runs is
// kept, with what "vfox use -s" selected in it. The cleanup would delete that of
// one that ended, and the PID that Bash exports is not a Windows PID.
func TestMSYSSessionInheritedFromAnotherShell(t *testing.T) {
	running := fmt.Sprint(os.Getpid())
	const ended = "2147483644" // no process has this PID
	inMSYSShells(t, func(t *testing.T, f *cliFixture, script func(string) *exec.Cmd) {
		for _, tt := range []struct {
			name, shell, pid string
			shared           bool
		}{
			{"PowerShell that runs", "pwsh", running, true},
			{"Nushell that runs", "nushell", running, true},
			{"PowerShell that ended", "pwsh", ended, false},
			{"Bash", "bash", running, false},
			{"Zsh", "zsh", running, false},
		} {
			f.env["__VFOX_SHELL"], f.env["__VFOX_PID"] = tt.shell, tt.pid
			r := runCommand(t, script(`
				read -r winpid < /proc/self/winpid
				echo "${__VFOX_CURTMPPATH##*-} $winpid"
			`)).mustSucceed(t, tt.name)
			dir, self, _ := strings.Cut(strings.TrimSpace(r.stdout), " ")
			want := self
			if tt.shared {
				want = tt.pid
			}
			if dir != want {
				t.Errorf("%s: the session directory is named after %s, want %s (this shell is %s)", tt.name, dir, want, self)
			}
		}
	})
}
