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
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A plugin builds its SDK with vfox.process: the module is there in an installed
// plugin, and the program gets its arguments, directory and environment.
func TestPostInstallRunsAProgramWithTheProcessModule(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "alpha", alphaPlugin+`
function PLUGIN:PostInstall(ctx)
  local process = require("vfox.process")
  local path = ctx.sdkInfo.alpha.path
  assert(process.which("alphabuild"), "alphabuild is not on PATH")
  local r, err = process.run({
    program = "alphabuild",
    args = {"--name=a b", "x;y & z"},
    cwd = path,
    env = {ALPHA_MODE = "release"},
    timeout = 60,
  })
  assert(r, err)
  assert(r.stdout:find("mode release", 1, true), r.stdout)
  assert(not r.stdout:find("warning", 1, true) and r.stderr:find("warning", 1, true), r.stderr)
  if ctx.sdkInfo.alpha.version == "2.0.0" and not r.ok then
    error("alphabuild failed with status " .. r.code, 0)
  end
  print("alphabuild ended with " .. r.code)
end
`)
	script := "#!/bin/sh\necho \"mode $ALPHA_MODE\"\necho warning >&2\nprintf '%s|%s' \"$1\" \"$2\" > built.txt\nexit 3\n"
	want := "--name=a b|x;y & z"
	if runtime.GOOS == "windows" {
		script = "@echo off\r\necho mode %ALPHA_MODE%\r\necho warning 1>&2\r\n>built.txt echo %1%2\r\nexit /b 3\r\n"
		want = "\"--name=a b\"\"x;y & z\"\r\n"
	}
	must(t, os.WriteFile(filepath.Join(f.system, commandFile("alphabuild")), []byte(script), 0755))

	r := f.runProcess(t, "install", "alpha@1.0.0")
	r.mustSucceed(t, "install")
	mustContain(t, "install", r.output(), "alphabuild ended with 3")
	built, err := os.ReadFile(filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0", "built.txt"))
	must(t, err)
	if string(built) != want {
		t.Errorf("arguments = %q, want %q", built, want)
	}

	r = f.runProcess(t, "install", "alpha@2.0.0")
	if r.code == 0 {
		t.Error("install succeeded although PostInstall failed")
	}
	mustContain(t, "failed install", r.output(), "alphabuild failed with status 3")
}
