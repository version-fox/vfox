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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/shared/logger"
)

func TestRenderActivateScriptForIDEEnvironmentResolutionSkipsHookSessionState(t *testing.T) {
	t.Setenv("VSCODE_RESOLVING_ENVIRONMENT", "1")

	path := "/tmp/bin"
	exportEnvs := env.Vars{
		"PATH": &path,
	}

	got, err := renderActivateScript("zsh", "/usr/bin/vfox", nil, exportEnvs, false, false)
	if err != nil {
		t.Fatalf("renderActivateScript() failed: %v", err)
	}

	if strings.Contains(got, "_vfox_hook") {
		t.Fatalf("IDE environment resolution script should not register hook:\n%s", got)
	}
	// Hook session vars must be unset (not just omitted) so they cannot leak
	// from the IDE's parent shell into every integrated terminal. So must the
	// selection of a `vfox exec` the IDE was started under, which the exported
	// PATH does not follow.
	for _, key := range []string{env.PidFlag, env.HookFlag, env.InitializedFlag, env.OrigPathFlag, pathmeta.HookCurTmpPath, env.ExecVersionsFlag} {
		want := "unset " + key + ";"
		if !strings.Contains(got, want) {
			t.Fatalf("IDE environment resolution script should unset %q, got:\n%s", key, got)
		}
		// And it must never re-export them.
		if strings.Contains(got, "export "+key+"=") {
			t.Fatalf("IDE environment resolution script should not export %q, got:\n%s", key, got)
		}
	}

	if !strings.Contains(got, `export PATH="/tmp/bin"`) {
		t.Fatalf("IDE environment resolution script should still export PATH, got:\n%s", got)
	}
}

func TestRenderActivateScriptPowerShellIsASCII(t *testing.T) {
	path := `C:\用户\bin;C:\Windows`
	got, err := renderActivateScript("pwsh", "C:/用户/vfox.exe", nil, env.Vars{
		"PATH":           &path,
		env.OrigPathFlag: &path,
	}, false, false)
	if err != nil {
		t.Fatalf("renderActivateScript() failed: %v", err)
	}
	// PowerShell reads what `vfox activate` prints with the console's code page,
	// which is not UTF-8 on a Chinese Windows, before the script can change it.
	for i := 0; i < len(got); i++ {
		if got[i] >= 0x80 {
			t.Fatalf("the PowerShell activation script has a non-ASCII byte at %d:\n%s", i, got)
		}
	}
	if !strings.Contains(got, "$env:PATH=") {
		t.Fatalf("the PowerShell activation script does not set PATH:\n%s", got)
	}
}

func TestRenderActivateScriptPassesNushellConfigPath(t *testing.T) {
	configDir := t.TempDir()

	got, err := renderActivateScript("nushell", "/usr/bin/vfox", []string{configDir}, env.Vars{}, false, false)
	if err != nil {
		t.Fatalf("renderActivateScript() failed: %v", err)
	}

	if !strings.Contains(got, `source ($nu.default-config-dir | path join "vfox.nu")`) {
		t.Fatalf("renderActivateScript() returned unexpected Nushell source script:\n%s", got)
	}

	vfoxNu := filepath.Join(configDir, "vfox.nu")
	content, err := os.ReadFile(vfoxNu)
	if err != nil {
		t.Fatalf("expected generated %s: %v", vfoxNu, err)
	}
	if !strings.Contains(string(content), "^'/usr/bin/vfox' activate nushell $nu.default-config-dir") {
		t.Fatalf("generated vfox.nu does not reference self path:\n%s", string(content))
	}
}

func TestRenderActivateScriptPassesNuConfigPath(t *testing.T) {
	configDir := t.TempDir()

	got, err := renderActivateScript("nu", "/usr/bin/vfox", []string{configDir}, env.Vars{}, false, false)
	if err != nil {
		t.Fatalf("renderActivateScript() failed: %v", err)
	}

	if !strings.Contains(got, `source ($nu.default-config-dir | path join "vfox.nu")`) {
		t.Fatalf("renderActivateScript() returned unexpected Nushell source script:\n%s", got)
	}

	vfoxNu := filepath.Join(configDir, "vfox.nu")
	content, err := os.ReadFile(vfoxNu)
	if err != nil {
		t.Fatalf("expected generated %s: %v", vfoxNu, err)
	}
	if !strings.Contains(string(content), "^'/usr/bin/vfox' activate nushell $nu.default-config-dir") {
		t.Fatalf("generated vfox.nu does not reference self path:\n%s", string(content))
	}
}

func TestRenderActivateScriptNushellDirectOutput(t *testing.T) {
	for _, shellName := range []string{"nu", "nushell"} {
		t.Run(shellName, func(t *testing.T) {
			got, err := renderActivateScript(shellName, "/usr/bin/vfox", nil, env.Vars{}, false, false)
			if err != nil {
				t.Fatalf("renderActivateScript(%q) failed: %v", shellName, err)
			}

			if strings.Contains(got, "source ($nu.default-config-dir") {
				t.Fatalf("direct activation script should not contain source line:\n%s", got)
			}
			if !strings.Contains(got, "export-env") {
				t.Fatalf("direct activation script missing export-env:\n%s", got)
			}
			if !strings.Contains(got, "def --env updateVfoxEnvironment") {
				t.Fatalf("direct activation script missing updateVfoxEnvironment:\n%s", got)
			}
			if !strings.Contains(got, "/usr/bin/vfox") {
				t.Fatalf("direct activation script missing self path:\n%s", got)
			}
			if !strings.Contains(got, "$env.__VFOX_SHELL = 'nushell'") {
				t.Fatalf("direct activation script missing __VFOX_SHELL:\n%s", got)
			}
		})
	}
}

func TestRenderActivateScriptCallsTheSameExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake vfox is a shell script")
	}
	for name, prompt := range map[string]string{"bash": "_vfox_hook", "zsh": "_vfox_hook", "fish": "emit fish_prompt"} {
		t.Run(name, func(t *testing.T) {
			shellPath, err := exec.LookPath(name)
			if err != nil {
				t.Skipf("%s is not installed", name)
			}
			dir := t.TempDir()
			record := filepath.Join(dir, "args")
			self := filepath.Join(dir, "not on PATH $HOME\"`\\'{{ bs\\$x bsq\\\"d", "vfox")
			if err := os.MkdirAll(filepath.Dir(self), 0o755); err != nil {
				t.Fatal(err)
			}
			script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + record + "'\n"
			if err := os.WriteFile(self, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			hook := activateWithExecutable(t, name, self)
			cmd := exec.Command(shellPath, "-c", hook+"\n"+prompt)
			cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s failed: %v\n%s", name, err, out)
			}
			got, _ := os.ReadFile(record)
			for _, want := range []string{"env -s " + name, "env --cleanup"} {
				if !strings.Contains(string(got), want) {
					t.Errorf("the hook did not run %s %s; it ran: %q", self, want, got)
				}
			}
		})
	}
}

// Outside Windows a backslash is part of a name, so it must reach the hook as it is.
func TestActivateKeepsBackslashInExecutablePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows separates directories with a backslash")
	}
	const self = `/opt/back\slash/vfox`
	for name, wants := range map[string][]string{
		"pwsh": {
			`Set-Variable -Name "__VFOX_SELF_$__vfoxPromptId" -Value '` + self + `' -Scope Global;`,
			`& $global:__VFOX_SELF_@@ID@@ env -s pwsh;`,
		},
		"nushell": {`^'` + self + `' env -s nushell`},
	} {
		t.Run(name, func(t *testing.T) {
			got := activateWithExecutable(t, name, self)
			for _, want := range wants {
				if !strings.Contains(got, want) {
					t.Fatalf("activate does not contain %s:\n%s", want, got)
				}
			}
		})
	}
}

// activateWithExecutable returns what `vfox activate` prints when vfox is self.
func activateWithExecutable(t *testing.T, shellName, self string) string {
	t.Helper()
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	original := pathmeta.Executable
	pathmeta.Executable = func() (string, error) { return self, nil }
	t.Cleanup(func() { pathmeta.Executable = original })
	out, _ := runInProcessCaptured(t, f, logger.InfoLevel, "activate", shellName)
	return out
}

// The script that activate prints for Nushell is read as a template once more,
// so a "{{" in the path of vfox must not reach it as it is.
func TestRenderActivateScriptNushellDirectOutputKeepsBracesInPath(t *testing.T) {
	got, err := renderActivateScript("nushell", "/opt/{{x}}/vfox", nil, env.Vars{}, false, false)
	if err != nil {
		t.Fatalf("renderActivateScript() failed: %v", err)
	}
	if want := `^"/opt/\{\{x\}\}/vfox" env -s nushell --full`; !strings.Contains(got, want) {
		t.Fatalf("direct activation script does not run %s:\n%s", want, got)
	}
}

func TestActivateUsesStablePathOnlyForTheRunningExecutable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux resolves the vfox symlink through /proc/self/exe")
	}
	for _, tc := range []struct {
		name string
		path string
	}{
		{"same file", "link"},
		{"different installation", "other"},
		{"relative PATH entry", "relative"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEmptyCLIFixture(t, false)
			self := filepath.Join(f.root, "Cellar", "vfox", "1.0", "bin", "vfox")
			must(t, os.MkdirAll(filepath.Dir(self), 0o755))
			must(t, os.WriteFile(self, nil, 0o755))
			original := pathmeta.Executable
			pathmeta.Executable = func() (string, error) { return self, nil }
			t.Cleanup(func() { pathmeta.Executable = original })

			link := filepath.Join(f.system, "vfox")
			want := self
			switch tc.path {
			case "link":
				must(t, os.Symlink(self, link))
				want = link
			case "other":
				must(t, os.WriteFile(link, nil, 0o755))
			case "relative":
				must(t, os.Symlink(self, link))
				relative, err := filepath.Rel(f.work, f.system)
				must(t, err)
				f.env["PATH"] = relative
				t.Setenv("GODEBUG", "execerrdot=0")
			}
			out, _ := runInProcessCaptured(t, f, logger.InfoLevel, "activate", "bash")
			if !strings.Contains(out, `"`+want+`" env -s bash`) {
				t.Errorf("expected the hook to run %s:\n%s", want, out)
			}
		})
	}
}

// A saved vfox.nu regenerates itself by invoking vfox by its absolute path.
// The next shell may have a different PATH from the one that saved the script.
func TestActivateUsesTheWindowsAppsAliasForAnMsixPackage(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(dir, "Microsoft", "WindowsApps", "vfox.exe")
	must(t, os.MkdirAll(filepath.Dir(alias), 0o755))
	must(t, os.WriteFile(alias, nil, 0o644))
	t.Setenv("LOCALAPPDATA", dir)

	packagePath := `C:\Program Files\WindowsApps\VersionFox.vfox_1.1.0.0_x64__qs83q3ecahvs6\vfox.exe`
	if got := activationExecutable(packagePath); got != alias {
		t.Fatalf("activationExecutable(%q) = %q, want %q", packagePath, got, alias)
	}
	slashPath := `C:/Program Files/WindowsApps/VersionFox.vfox_1.1.0.0_x64__qs83q3ecahvs6/vfox.exe`
	if got := activationExecutable(slashPath); got != alias {
		t.Fatalf("activationExecutable(%q) = %q, want %q", slashPath, got, alias)
	}
}

func TestActivateLeavesNonMsixPathsUnchanged(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(dir, "Microsoft", "WindowsApps", "vfox.exe")
	must(t, os.MkdirAll(filepath.Dir(alias), 0o755))
	must(t, os.WriteFile(alias, nil, 0o644))
	t.Setenv("LOCALAPPDATA", dir)

	for _, self := range []string{
		filepath.Join(dir, "scoop", "apps", "vfox", "current", "vfox.exe"),
		`C:\Program Files\vfox\vfox.exe`,
		`C:\Program Files\WindowsApps\SomeOther.App_1.0.0.0_x64__abc\vfox.exe`,
		`C:\Users\me\WindowsApps\VersionFox.vfox_1.1.0.0_x64__qs83q3ecahvs6\vfox.exe`,
	} {
		if got := activationExecutable(self); got != self {
			t.Errorf("activationExecutable(%q) = %q, want the original path", self, got)
		}
	}
}

func TestActivateKeepsTheMsixPathWhenTheAliasIsMissing(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	self := `C:\Program Files\WindowsApps\VersionFox.vfox_1.1.0.0_x64__qs83q3ecahvs6\vfox.exe`
	if got := activationExecutable(self); got != self {
		t.Fatalf("activationExecutable(%q) = %q, want the package path", self, got)
	}
}

func TestActivateKeepsNushellInvocationPath(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux resolves the vfox symlink through /proc/self/exe")
	}
	self, err := os.Executable()
	must(t, err)
	for _, name := range []string{"not on PATH", "another installation first", "another link first"} {
		t.Run(name, func(t *testing.T) {
			f := newEmptyCLIFixture(t, false)
			link := filepath.Join(f.root, "vfox")
			linkFile(t, self, link)
			original := os.Args[0]
			os.Args[0] = link
			t.Cleanup(func() { os.Args[0] = original })

			switch name {
			case "another installation first":
				writeCommand(t, f.system, "vfox")
				f.env["PATH"] = pathList(f.system, f.root)
			case "another link first":
				linkFile(t, self, filepath.Join(f.system, "vfox"))
				f.env["PATH"] = pathList(f.system, f.root)
			}

			runInProcessCaptured(t, f, logger.InfoLevel, "activate", "nushell", f.work)
			script := readFile(t, filepath.Join(f.work, "vfox.nu"))
			mustContain(t, "saved vfox.nu", script, "^'"+link+"' activate nushell $nu.default-config-dir")
		})
	}
}
