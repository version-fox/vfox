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
	"strings"
	"testing"
)

const refusalMessage = "alpha has no build for this machine"

// refusingPlugin is alphaPlugin with one hook that refuses.
func refusingPlugin(hook string) string {
	return alphaPlugin + "function PLUGIN:" + hook + `(ctx) error({message="` + refusalMessage + `"}) end` + "\n"
}

// mustRefuse checks that a command failed and showed the message of the plugin
// once, without what vfox puts around the error of a hook.
func mustRefuse(t *testing.T, what string, r cliResult) {
	t.Helper()
	if r.code != 1 {
		t.Errorf("%s exited with %d, want 1:\n%s", what, r.code, r.output())
	}
	if n := strings.Count(r.output(), refusalMessage); n != 1 {
		t.Errorf("%s printed the message %d times, want once:\n%s", what, n, r.output())
	}
	mustNotContain(t, what, r.output(), "stack traceback:", "main.lua", "method error", "error: err:", "table: ")
}

func TestInstallCommandShowsARefusal(t *testing.T) {
	for _, hook := range []string{"PreInstall", "PostInstall"} {
		t.Run(hook, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writePlugin(t, "alpha", refusingPlugin(hook))

			r := f.runProcess(t, "install", "-y", "alpha@1.0.0")

			mustRefuse(t, "install", r)
			mustContain(t, "install", r.output(), "failed to install alpha")
			mustNotContain(t, "install", r.output(), "no installable runtime provided")
			for _, name := range []string{"v-1.0.0", ".v-1.0.0.installing"} {
				if _, err := os.Lstat(filepath.Join(f.shared, "cache", "alpha", name)); !os.IsNotExist(err) {
					t.Errorf("%s was left behind (%v)", name, err)
				}
			}
		})
	}
}

func TestSearchCommandShowsARefusal(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "alpha", refusingPlugin("Available"))
	mustRefuse(t, "search", f.runProcess(t, "search", "alpha"))
}

func TestUseCommandShowsARefusal(t *testing.T) {
	for _, hook := range []string{"PreUse", "EnvKeys"} {
		t.Run(hook, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.writePlugin(t, "alpha", refusingPlugin(hook))
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			mustRefuse(t, "use", f.runProcess(t, "use", "-g", "alpha@1.0.0"))
		})
	}
}

func TestUninstallCommandShowsARefusal(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", refusingPlugin("PreUninstall"))
	main := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	mustRefuse(t, "uninstall", f.runProcess(t, "uninstall", "alpha@1.0.0"))
	if _, err := os.Stat(main); err != nil {
		t.Errorf("the refused version was removed: %v", err)
	}
}

func TestDoctorCommandShowsARefusal(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", refusingPlugin("EnvKeys"))
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	r := f.runProcess(t, "doctor", "alpha@1.0.0")
	mustRefuse(t, "doctor", r)
	mustContain(t, "doctor", r.output(), "could not say what to put in the environment: "+refusalMessage+".")
}
