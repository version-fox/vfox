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
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// buildExecPath must join entries with the native path list separator no
// matter which shell hook is active. On Windows, env.Paths.String() emits a
// POSIX-style, ":"-joined PATH for bash/zsh hooks, meant for the hook shell;
// a process launched by exec cannot consume it. Splitting the exec PATH on
// os.PathListSeparator must always reproduce the original entries, so this
// check exercises the separator logic on every platform.
func TestBuildExecPathUsesNativeSeparator(t *testing.T) {
	for _, shell := range []string{"", "bash", "zsh"} {
		t.Run("shell="+shell, func(t *testing.T) {
			t.Setenv(env.HookFlag, shell)

			paths := env.NewPaths(env.EmptyPaths)
			first := filepath.Join(t.TempDir(), "one")
			second := filepath.Join(t.TempDir(), "two")
			paths.Add(first)
			paths.Add(second)

			got := strings.Split(buildExecPath(paths), string(os.PathListSeparator))
			if !slices.Equal(got, paths.Slice()) {
				t.Fatalf("buildExecPath = %q, want %q", got, paths.Slice())
			}
		})
	}
}

func TestParseExecInvocationPreservesCommandFlagsWithoutSeparator(t *testing.T) {
	t.Run("accepts command flags without --", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			args        []string
			wantSpecs   []execSDKSpec
			wantCommand string
			wantArgs    []string
		}{
			{
				name:        "single sdk without -- and --version",
				args:        []string{"etcd@3.5.12", "etcd", "--version"},
				wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
				wantCommand: "etcd",
				wantArgs:    []string{"--version"},
			},
			{
				name:        "single sdk without -- and --help",
				args:        []string{"etcd@3.5.12", "etcd", "--help"},
				wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
				wantCommand: "etcd",
				wantArgs:    []string{"--help"},
			},
			{
				name:        "single sdk without -- and multiple vfox-like flags",
				args:        []string{"etcd@3.5.12", "etcd", "-v", "-V", "-h", "--debug"},
				wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
				wantCommand: "etcd",
				wantArgs:    []string{"-v", "-V", "-h", "--debug"},
			},
			{
				name:        "single sdk with -- and --version",
				args:        []string{"etcd@3.5.12", "--", "etcd", "--version"},
				wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
				wantCommand: "etcd",
				wantArgs:    []string{"--version"},
			},
			{
				name:        "multiple sdks with -- and flags",
				args:        []string{"nodejs@20", "python@3.12", "--", "python", "--help", "--version"},
				wantSpecs:   []execSDKSpec{{Name: "nodejs", Version: "20"}, {Name: "python", Version: "3.12"}},
				wantCommand: "python",
				wantArgs:    []string{"--help", "--version"},
			},
			{
				name:        "single sdk without -- and slash path containing @",
				args:        []string{"etcd@3.5.12", "./node_modules/@foo/bin/run", "arg"},
				wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
				wantCommand: "./node_modules/@foo/bin/run",
				wantArgs:    []string{"arg"},
			},
			{
				name:        "single sdk without -- and backslash path containing @",
				args:        []string{"etcd@3.5.12", `.\node_modules\@foo\bin\run.cmd`, "arg"},
				wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
				wantCommand: `.\node_modules\@foo\bin\run.cmd`,
				wantArgs:    []string{"arg"},
			},
			{
				name:        "single sdk without -- and dash command",
				args:        []string{"etcd@3.5.12", "-", "arg"},
				wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
				wantCommand: "-",
				wantArgs:    []string{"arg"},
			},
			{
				name:        "separator with no sdk reads the configured tools",
				args:        []string{"--", "etcd", "--version"},
				wantSpecs:   nil,
				wantCommand: "etcd",
				wantArgs:    []string{"--version"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				specs, cmdName, cmdArgs, err := parseExecInvocation(tc.args)
				if err != nil {
					t.Fatalf("parseExecInvocation(%q) unexpected error: %v", tc.args, err)
				}
				if !slices.Equal(specs, tc.wantSpecs) {
					t.Fatalf("specs = %#v, want %#v", specs, tc.wantSpecs)
				}
				if cmdName != tc.wantCommand {
					t.Fatalf("command = %q, want %q", cmdName, tc.wantCommand)
				}
				if !slices.Equal(cmdArgs, tc.wantArgs) {
					t.Fatalf("cmdArgs = %q, want %q", cmdArgs, tc.wantArgs)
				}
			})
		}
	})

	t.Run("rejects missing command or flag before command", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			args            []string
			wantErrContains string
		}{
			{name: "no args", args: nil, wantErrContains: "usage: vfox exec"},
			{name: "only sdk", args: []string{"etcd@3.5.12"}, wantErrContains: "usage: vfox exec"},
			{name: "flag instead of command --version", args: []string{"clang", "--version"}, wantErrContains: "--version"},
			{name: "flag instead of command --help", args: []string{"etcd@3.5.12", "--help"}, wantErrContains: "--help"},
			{name: "leading --version flag", args: []string{"--version"}, wantErrContains: "usage: vfox exec"},
			{name: "leading flag before --", args: []string{"--version", "etcd", "--", "echo"}, wantErrContains: "--version"},
			{name: "flag in sdk list before --", args: []string{"etcd@3.5.12", "-v", "--", "etcd"}, wantErrContains: "-v"},
			{name: "separator with no command", args: []string{"etcd@3.5.12", "--"}, wantErrContains: "usage: vfox exec"},
			{name: "two sdk specs without separator", args: []string{"etcd@3.5.12", "golang@1.25.6", "etcd"}, wantErrContains: "multiple SDKs require '--'"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, _, _, err := parseExecInvocation(tc.args)
				if err == nil {
					t.Fatalf("parseExecInvocation(%q) succeeded unexpectedly", tc.args)
				}
				if tc.wantErrContains != "" && !strings.Contains(err.Error(), tc.wantErrContains) {
					t.Fatalf("parseExecInvocation(%q) error = %q, want substring %q", tc.args, err.Error(), tc.wantErrContains)
				}
			})
		}
	})
}

func TestParseExecLeadingArgs(t *testing.T) {
	t.Run("consumes leading --debug and --help flags only before sdk", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			args          []string
			wantRemaining []string
			wantOpts      execOptions
		}{
			{
				name:          "leading --debug before sdk",
				args:          []string{"--debug", "etcd@3.5.12", "etcd", "put"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "put"},
				wantOpts:      execOptions{Debug: true, DebugSet: true},
			},
			{
				name:          "leading -debug before sdk",
				args:          []string{"-debug", "etcd@3.5.12", "etcd", "put"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "put"},
				wantOpts:      execOptions{Debug: true, DebugSet: true},
			},
			{
				name:          "leading -debug=true before sdk",
				args:          []string{"-debug=true", "etcd@3.5.12", "etcd", "put"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "put"},
				wantOpts:      execOptions{Debug: true, DebugSet: true},
			},
			{
				name:          "leading --debug=1 before sdk",
				args:          []string{"--debug=1", "etcd@3.5.12", "etcd", "put"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "put"},
				wantOpts:      execOptions{Debug: true, DebugSet: true},
			},
			{
				name:          "leading --debug=TRUE before sdk",
				args:          []string{"--debug=TRUE", "etcd@3.5.12", "etcd", "put"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "put"},
				wantOpts:      execOptions{Debug: true, DebugSet: true},
			},
			{
				name:          "leading --debug=0 before sdk",
				args:          []string{"--debug=0", "etcd@3.5.12", "etcd", "--debug"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "--debug"},
				wantOpts:      execOptions{Debug: false, DebugSet: true},
			},
			{
				name:          "leading --debug=false before sdk",
				args:          []string{"--debug=false", "etcd@3.5.12", "etcd", "--debug"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "--debug"},
				wantOpts:      execOptions{Debug: false, DebugSet: true},
			},
			{
				name:          "leading -debug=false before sdk",
				args:          []string{"-debug=false", "etcd@3.5.12", "etcd", "--debug"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "--debug"},
				wantOpts:      execOptions{Debug: false, DebugSet: true},
			},
			{
				name:          "leading --help",
				args:          []string{"--help"},
				wantRemaining: nil,
				wantOpts:      execOptions{ShowHelp: true},
			},
			{
				name:          "leading -help",
				args:          []string{"-help"},
				wantRemaining: nil,
				wantOpts:      execOptions{ShowHelp: true},
			},
			{
				name:          "leading --debug then -h",
				args:          []string{"--debug", "-h"},
				wantRemaining: nil,
				wantOpts:      execOptions{ShowHelp: true, Debug: true, DebugSet: true},
			},
			{
				name:          "leading --debug then -help",
				args:          []string{"--debug", "-help"},
				wantRemaining: nil,
				wantOpts:      execOptions{ShowHelp: true, Debug: true, DebugSet: true},
			},
			{
				name:          "stops at sdk so trailing flags pass to command",
				args:          []string{"etcd@3.5.12", "etcd", "-v", "-help", "--debug", "--help"},
				wantRemaining: []string{"etcd@3.5.12", "etcd", "-v", "-help", "--debug", "--help"},
				wantOpts:      execOptions{},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				remaining, opts, err := parseExecLeadingArgs(tc.args)
				if err != nil {
					t.Fatalf("parseExecLeadingArgs(%q) unexpected error: %v", tc.args, err)
				}
				if !slices.Equal(remaining, tc.wantRemaining) {
					t.Fatalf("remaining = %q, want %q", remaining, tc.wantRemaining)
				}
				if opts != tc.wantOpts {
					t.Fatalf("opts = %+v, want %+v", opts, tc.wantOpts)
				}
			})
		}
	})

	t.Run("rejects unsupported leading flags and names the flag", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			args        []string
			wantFlag    string
			wantContain string
		}{
			{name: "-v before sdk", args: []string{"-v", "etcd@3.5.12", "etcd", "put"}, wantFlag: "-v", wantContain: "vfox --version"},
			{name: "-V before sdk", args: []string{"-V", "etcd@3.5.12", "etcd", "put"}, wantFlag: "-V", wantContain: "vfox --version"},
			{name: "--version before sdk", args: []string{"--version", "etcd@3.5.12", "etcd", "put"}, wantFlag: "--version", wantContain: "vfox --version"},
			{name: "--debug=invalid before sdk", args: []string{"--debug=invalid", "etcd@3.5.12", "etcd"}, wantFlag: "--debug=invalid"},
			{name: "--unknown after --debug", args: []string{"--debug", "--unknown", "etcd@3.5.12", "etcd"}, wantFlag: "--unknown"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := parseExecLeadingArgs(tc.args)
				if err == nil {
					t.Fatalf("parseExecLeadingArgs(%q) succeeded unexpectedly", tc.args)
				}
				if !strings.Contains(err.Error(), tc.wantFlag) {
					t.Fatalf("error = %q, want flag name %q", err.Error(), tc.wantFlag)
				}
				if tc.wantContain != "" && !strings.Contains(err.Error(), tc.wantContain) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantContain)
				}
				if !strings.Contains(err.Error(), "usage: vfox exec") {
					t.Fatalf("error = %q, want usage line", err.Error())
				}
			})
		}
	})
}

func TestParseExecArgsBetweenSDKAndCommand(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		wantSpecs   []execSDKSpec
		wantCommand string
		wantArgs    []string
		wantOpts    execOptions
		wantSep     bool
	}{
		{
			name:        "single sdk then --debug then command",
			args:        []string{"etcd@3.5.12", "--debug", "etcd", "put"},
			wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
			wantCommand: "etcd",
			wantArgs:    []string{"put"},
			wantOpts:    execOptions{Debug: true, DebugSet: true},
		},
		{
			name:        "single sdk then -debug then command with trailing --debug",
			args:        []string{"etcd@3.5.12", "-debug", "etcd", "--debug"},
			wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
			wantCommand: "etcd",
			wantArgs:    []string{"--debug"},
			wantOpts:    execOptions{Debug: true, DebugSet: true},
		},
		{
			name:        "single sdk then --debug=false overrides leading --debug",
			args:        []string{"--debug", "etcd@3.5.12", "--debug=false", "etcd", "put"},
			wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}},
			wantCommand: "etcd",
			wantArgs:    []string{"put"},
			wantOpts:    execOptions{Debug: false, DebugSet: true},
		},
		{
			name:        "multiple sdks then --debug before --",
			args:        []string{"etcd@3.5.12", "golang@1.25.6", "--debug", "--", "etcd", "--debug"},
			wantSpecs:   []execSDKSpec{{Name: "etcd", Version: "3.5.12"}, {Name: "golang", Version: "1.25.6"}},
			wantCommand: "etcd",
			wantArgs:    []string{"--debug"},
			wantOpts:    execOptions{Debug: true, DebugSet: true},
			wantSep:     true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			specs, cmdName, cmdArgs, opts, hasSep, err := parseExecArgs(tc.args)
			if err != nil {
				t.Fatalf("parseExecArgs(%q) unexpected error: %v", tc.args, err)
			}
			if !slices.Equal(specs, tc.wantSpecs) {
				t.Fatalf("specs = %#v, want %#v", specs, tc.wantSpecs)
			}
			if cmdName != tc.wantCommand {
				t.Fatalf("command = %q, want %q", cmdName, tc.wantCommand)
			}
			if !slices.Equal(cmdArgs, tc.wantArgs) {
				t.Fatalf("cmdArgs = %q, want %q", cmdArgs, tc.wantArgs)
			}
			if opts != tc.wantOpts {
				t.Fatalf("opts = %+v, want %+v", opts, tc.wantOpts)
			}
			if hasSep != tc.wantSep {
				t.Fatalf("hasSep = %v, want %v", hasSep, tc.wantSep)
			}
		})
	}
}

func TestLookPathInEnvWithDotEntry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix '.' PATH entry lookup test")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "etcd")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	got, err := lookPathInEnvWithExt("etcd", "."+string(os.PathListSeparator)+"/nonexistent", "")
	if err != nil {
		t.Fatalf("lookPathInEnvWithExt returned error: %v", err)
	}
	want := "." + string(os.PathSeparator) + "etcd"
	if got != want {
		t.Fatalf("lookPathInEnvWithExt = %q, want %q", got, want)
	}
}

func TestExecuteCommandRunsFromDotEntryOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("TestLookPathInEnvWithDotEntry covers Unix")
	}
	dir := t.TempDir()
	// Copy the already-built test binary so exec.Command launches a real Windows executable.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "etcd.exe"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := executeCommand("etcd.exe", []string{"-test.run=^$"}, map[string]string{"PATH": "."}); err != nil {
		t.Fatalf("executeCommand(etcd.exe) with PATH=. failed: %v", err)
	}
}

// `vfox exec` without an explicit version must read the project's legacy
// version files, the way `vfox env`, `vfox activate` and `vfox current` do.
// Without that, a project whose version lives only in .nvmrc runs the global
// version, or fails with "no version configured" (#895).
func TestResolveExecSDKVersionReadsLegacyVersionFiles(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "legacy", legacyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
	manager := f.manager(t)

	got, _, err := resolveExecSDKVersion(manager, execSDKSpec{Name: "legacy"})
	must(t, err)
	if got != "1.0.0" {
		t.Errorf("exec resolved %q, want the version named by the legacy file", got)
	}
}

// A blank version configures nothing, so the scope below it decides, for exec as
// for `vfox env` and `vfox current`. The attributes come from the entry that sets
// the version.
func TestExecSkipsABlankVersionForTheOneBelow(t *testing.T) {
	for name, blank := range map[string]string{
		"empty":                     `""`,
		"whitespace":                `" "`,
		"attributes and no version": `{ vendor = "project" }`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = "+blank+"\n"), 0644))

			_, _, err := resolveExecSDKVersion(f.manager(t), execSDKSpec{Name: "alpha"})
			if err == nil || !strings.Contains(err.Error(), "no version configured for alpha") {
				t.Errorf("exec without a version in any scope: error = %v, want no version configured", err)
			}

			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = { version = \"1.0.0\", vendor = \"global\" }\n"), 0644))
			got, options, err := resolveExecSDKVersion(f.manager(t), execSDKSpec{Name: "alpha"})
			must(t, err)
			if got != "1.0.0" || !maps.Equal(options, map[string]string{"vendor": "global"}) {
				t.Errorf("exec resolved %q with the options %v, want 1.0.0 with those of the global entry", got, options)
			}
		})
	}
}

// A legacy version file does not count for a tool that .vfox.toml names, also
// with a blank version, so exec must not name it as the source of the version.
func TestExecDoesNotBlameALegacyFileForTheVersionBelowABlankOne(t *testing.T) {
	f := newLegacyCurrentFixture(t, "2.0.0")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("2.0.0\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"\"\n"), 0644))

	got, _, err := resolveExecSDKVersion(f.manager(t), execSDKSpec{Name: "legacy"})
	must(t, err)
	if got != "2.0.0" {
		t.Errorf("exec resolved %q, want the global version as it is written", got)
	}
}

// A legacy version file that names a version that is not installed falls back to
// the installed version of a lower-priority scope, the way `vfox env` does, and
// says on stderr which version runs instead. The rows are the ones a review of
// the fix asked for, with a global 24.0.0 and 20.19.0 also installed: `.nvmrc`
// = 20.19.0 runs as it is, and 20, lts/* and 22 each fall back to 24.0.0. Two
// more rows cover a partial version of an installed one and a version nobody
// installed.
func TestExecFallsBackWhenALegacyVersionFileIsNotInstalled(t *testing.T) {
	for _, tc := range []struct {
		file, want, why string
	}{
		{"20.19.0", "20.19.0", "an installed version from the legacy file runs as it is"},
		{"20", "24.0.0", "a partial version is not installed under that name, so the installed global version runs"},
		{"lts/*", "24.0.0", "a range is not installed under that name either"},
		{"22", "24.0.0", "a version nothing installed matches falls back too"},
		{"20.19", "24.0.0", "a partial version of an installed one is still not installed under its own name"},
		{"9.9.9", "24.0.0", "so is a version nobody installed"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			f := newLegacyCurrentFixture(t, "24.0.0")
			f.installOnDisk(t, "legacy", "24.0.0", "legacytool")
			f.installOnDisk(t, "legacy", "20.19.0", "legacytool")
			must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte(tc.file+"\n"), 0644))
			manager := f.manager(t)

			got, _, err := resolveExecSDKVersion(manager, execSDKSpec{Name: "legacy"})
			must(t, err)
			if string(got) != tc.want {
				t.Errorf("exec resolved %q, want %q: %s", got, tc.want, tc.why)
			}
		})
	}
}

// SDK names are not case-sensitive, so `vfox exec Legacy` reads the same version
// files as `vfox exec legacy`, and a version that only a legacy version file
// names gets the same fallback whichever way the SDK is spelled.
func TestExecFallsBackForALegacyVersionWhateverTheSDKNameCase(t *testing.T) {
	f := newLegacyCurrentFixture(t, "24.0.0")
	f.installOnDisk(t, "legacy", "24.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("20\n"), 0644)) // not installed under that name
	manager := f.manager(t)

	for _, name := range []string{"legacy", "Legacy", "LEGACY"} {
		got, _, err := resolveExecSDKVersion(manager, execSDKSpec{Name: name})
		must(t, err)
		if got != "24.0.0" {
			t.Errorf("exec %s resolved %q, want the installed global 24.0.0", name, got)
		}
	}
}

// The substitution is announced on stderr, and a version that .vfox.toml asks
// for keeps failing: the project named that version, so exec does not run
// another one in its place.
func TestExecAnnouncesALegacyFallbackAndKeepsFailingForTheProjectConfig(t *testing.T) {
	t.Run("fallback is announced on stderr", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustSucceed(t, "exec with an uninstalled legacy version")
		mustContain(t, "exec stderr", res.stderr,
			"SDK legacy@3.0.0 from a legacy version file is not installed, using 2.0.0 instead")
		mustNotContain(t, "exec stdout", res.stdout, "from a legacy version file")
	})

	t.Run("a version from .vfox.toml still fails", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with an uninstalled version from .vfox.toml")
		mustNotContain(t, "exec output", res.output(), "from a legacy version file")
		mustContain(t, "exec stderr", res.stderr, "legacy@3.0.0 is not installed")
		mustContain(t, "exec stderr", res.stderr, "vfox install legacy@3.0.0")
		mustContain(t, "exec stderr", res.stderr, "write an installed version in the file instead: 2.0.0")
		mustNotContain(t, "exec stderr", res.stderr, "failed to get runtime package")
	})

	// A version from .vfox.toml is used as written, so `2` stays missing while
	// 2.0.0 is installed, and an install of `2` does not change that. The
	// message names the installed version to write in the file.
	t.Run("a version an install lands under another name gets the other way out", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"2\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with a partial version from .vfox.toml")
		mustContain(t, "exec stderr", res.stderr, "legacy@2 is not installed")
		mustContain(t, "exec stderr", res.stderr, "'vfox install legacy@2'; if that fails or exec still does not run it")
		mustContain(t, "exec stderr", res.stderr, "write an installed version in the file instead: 2.0.0")
	})

	// vfox reads vfox.toml when there is no .vfox.toml. A message that named
	// .vfox.toml would have the user make a second file, which hides the first.
	t.Run("a version from vfox.toml gets a message that names no other file", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, "vfox.toml"), []byte("[tools]\nlegacy = \"2\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with a partial version from vfox.toml")
		mustContain(t, "exec stderr", res.stderr, "legacy@2 is not installed")
		mustContain(t, "exec stderr", res.stderr, "write an installed version in the file instead: 2.0.0")
		mustNotContain(t, "exec stderr", res.stderr, ".vfox.toml")
	})

	t.Run("the message lists every installed version, newest first", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with two installed versions and neither named")
		mustContain(t, "exec stderr", res.stderr, "write an installed version in the file instead: 2.0.0, 1.0.0")
	})

	t.Run("with nothing installed the message still has the command and the way out", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with nothing installed")
		mustContain(t, "exec stderr", res.stderr,
			"legacy@3.0.0 is not installed. Install it with 'vfox install legacy@3.0.0'; "+
				"if that fails or exec still does not run it, install a version and write it in the file")
	})

	t.Run("with nothing installed, text that is not a version gets no install command", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0;id\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with nothing installed and text that is not a version")
		mustContain(t, "exec stderr", res.stderr,
			"legacy@3.0.0;id is not installed. Install a version and write it in the file instead")
		mustNotContain(t, "exec stderr", res.stderr, "vfox install")
	})

	// The directory of the version is there, but the installation is not: the
	// version is as good as missing, and an install is the way out.
	t.Run("an installation that did not finish is not installed", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		versionDir := filepath.Dir(f.installOnDisk(t, "legacy", "3.0.0", "legacytool"))
		must(t, os.WriteFile(filepath.Join(filepath.Dir(versionDir), ".v-3.0.0.installing"), nil, 0644))
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with an installation that did not finish")
		mustContain(t, "exec stderr", res.stderr, "legacy@3.0.0 is not installed. Install it with 'vfox install legacy@3.0.0'")
		mustNotContain(t, "exec stderr", res.stderr, "runtime not found")
	})

	t.Run("a version directory without a runtime is not installed", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		versionDir := filepath.Dir(f.installOnDisk(t, "legacy", "2.0.0", "legacytool"))
		must(t, os.Mkdir(filepath.Join(filepath.Dir(versionDir), "v-3.0.0"), 0755))
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with an empty version directory")
		mustContain(t, "exec stderr", res.stderr, "legacy@3.0.0 is not installed. Install it with 'vfox install legacy@3.0.0'")
		mustNotContain(t, "exec stderr", res.stderr, "runtime not found")
	})

	// zsh and fish expand an unquoted `lts/*`, so the command quotes it.
	t.Run("the install command quotes lts/*", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"lts/*\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with lts/* from .vfox.toml")
		mustContain(t, "exec stderr", res.stderr, "legacy@lts/* is not installed")
		mustContain(t, "exec stderr", res.stderr, `vfox install "legacy@lts/*"`)
	})

	// The directory is there, so the version is installed: the error is the one
	// that stops exec from reading it, not an install command that cannot help.
	t.Run("a version directory that cannot be read keeps its own error", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("the directory mode does not stop this user from reading it")
		}
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		versionDir := filepath.Dir(f.installOnDisk(t, "legacy", "3.0.0", "legacytool"))
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))
		// It can be entered but not listed.
		must(t, os.Chmod(versionDir, 0100))
		t.Cleanup(func() { _ = os.Chmod(versionDir, 0755) })

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with a version directory that cannot be read")
		mustContain(t, "exec stderr", res.stderr, "failed to get runtime package for legacy@3.0.0")
		mustContain(t, "exec stderr", res.stderr, "permission denied")
		mustNotContain(t, "exec stderr", res.stderr, "is not installed")
	})

	// The same for a place where exec was refused a look: 3.0.0 is installed, and
	// the install command of the message would fail on the same permission.
	for _, tc := range []struct {
		name string
		path func(f *cliFixture, versionDir string) string
		mode os.FileMode
	}{
		{"a version directory that cannot be searched", func(_ *cliFixture, versionDir string) string { return versionDir }, 0400},
		{"an SDK directory that cannot be entered", func(_ *cliFixture, versionDir string) string { return filepath.Dir(versionDir) }, 0},
		{"a cache directory that cannot be entered", func(f *cliFixture, _ string) string { return filepath.Join(f.shared, "cache") }, 0},
	} {
		t.Run(tc.name+" keeps its own error", func(t *testing.T) {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("the directory mode does not stop this user from reading it")
			}
			f := newLegacyCurrentFixture(t, "2.0.0")
			f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
			versionDir := filepath.Dir(f.installOnDisk(t, "legacy", "3.0.0", "legacytool"))
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))
			closed := tc.path(f, versionDir)
			must(t, os.Chmod(closed, tc.mode))
			t.Cleanup(func() { _ = os.Chmod(closed, 0755) })

			res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with "+tc.name)
			mustContain(t, "exec stderr", res.stderr, "permission denied")
			mustNotContain(t, "exec stderr", res.stderr, "is not installed")
			mustNotContain(t, "exec stderr", res.stderr, "vfox install")
		})
	}

	// The text goes into a command the user is told to run, so text that is
	// not a version gets no command (installCommandLeadsOut).
	t.Run("text from .vfox.toml that is not a version gets no install command", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0;id\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with text from .vfox.toml that is not a version")
		mustContain(t, "exec stderr", res.stderr,
			"legacy@3.0.0;id is not installed. Install a version and write it in the file instead; installed: 2.0.0")
		mustNotContain(t, "exec stderr", res.stderr, "vfox install")
		mustNotContain(t, "exec stderr", res.stderr, "failed to get runtime package")
	})

	t.Run("text that is not a version lists every installed version, newest first", func(t *testing.T) {
		f := newLegacyCurrentFixture(t, "2.0.0")
		f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
		f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
		must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0;id\"\n"), 0644))

		res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with text that is not a version and two installed versions")
		mustContain(t, "exec stderr", res.stderr,
			"legacy@3.0.0;id is not installed. Install a version and write it in the file instead; installed: 2.0.0, 1.0.0")
	})
}

// A legacy version file that names a version nothing installed matches, with
// nothing installed to fall back to either, has to say so: the version comes
// from a legacy version file and it has to be installed. Without this the run
// fails later on the cache path of a version that was never installed, which
// names neither the file nor what to do (#896 review, point 1).
func TestExecExplainsALegacyVersionFileWithNothingToFallBackTo(t *testing.T) {
	for _, tc := range []struct {
		name   string
		global string
	}{
		{"no global version", ""},
		{"a global version that is not installed", "2.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f *cliFixture
			if tc.global == "" {
				f = newCLIFixture(t, false)
				f.writePlugin(t, "legacy", legacyPlugin)
				must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
			} else {
				f = newLegacyCurrentFixture(t, tc.global)
			}
			must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))

			res := f.run(t, "exec", "legacy", "--", "legacytool").mustFail(t, "exec with an uninstalled legacy version and nothing to fall back to")
			mustContain(t, "exec stderr", res.stderr, "legacy@3.0.0 comes from a legacy version file and is not installed")
			mustContain(t, "exec stderr", res.stderr, "vfox install legacy@3.0.0")
			mustNotContain(t, "exec stderr", res.stderr, "failed to get runtime package")
		})
	}
}

// legacyRangePlugin is the legacy version file plugin the exec tests use for a
// file whose version needs an install or a resolution step, the way vfox-nodejs
// turns 1 into 1.0.0 and lts/* into a release.
const legacyRangePlugin = `PLUGIN = {name="legacyrange", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".legacy-version"}}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx)
  if ctx.version == "1" or ctx.version == "lts/*" then return {version="1.0.0"} end
  if ctx.version == "2" or ctx.version == "v2" then return {version="2.0.0"} end
  if ctx.version == "21.0.5" then return {version="21.0.5+11"} end
  return {version=ctx.version}
end
function PLUGIN:PreUse(ctx)
  if ctx.version == "lts/*" then return {version="1.0.0"} end
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  return {version=(content:gsub("%s+", ""))}
end
`

// legacyGuardPlugin fails its PreUse hook, the way a plugin does when something it
// needs is missing.
const legacyGuardPlugin = `PLUGIN = {name="guard", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".legacy-version"}}
function PLUGIN:Available(ctx) return {{version="1.2.3"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:PreUse(ctx) error("GUARD_HOME is not set") end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  return {version=(content:gsub("%s+", ""))}
end
`

// newLegacyRangeFixture is a vfox home with nothing installed and no global
// version: the state a project starts in, where a legacy version file is the only
// place a version comes from.
func newLegacyRangeFixture(t *testing.T, plugin, name string) *cliFixture {
	t.Helper()
	f := newCLIFixture(t, false)
	f.writePlugin(t, name, plugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte(name+" true\n"), 0644))
	return f
}

func writeLegacyVersion(t *testing.T, f *cliFixture, version string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte(version+"\n"), 0644))
}

func writeGlobalVersion(t *testing.T, f *cliFixture, sdk, version string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\n"+sdk+" = \""+version+"\"\n"), 0644))
}

// runnableVersion puts a command that says which version ran into the directory a
// fake install leaves behind.
func runnableVersion(t *testing.T, f *cliFixture, sdk, version, command string) {
	t.Helper()
	dir := filepath.Join(f.shared, "cache", sdk, "v-"+version, sdk+"-"+version, "bin")
	must(t, os.MkdirAll(dir, 0755))
	content := "#!/bin/sh\nprintf 'ran " + version + "\\n'\n"
	if runtime.GOOS == "windows" {
		content = "@echo off\r\necho ran " + version + "\r\n"
	}
	must(t, os.WriteFile(filepath.Join(dir, commandFile(command)), []byte(content), 0755))
}

// linkedVersion links a directory with a command that says which version ran, the way
// a user links a toolchain they built by hand.
func linkedVersion(t *testing.T, f *cliFixture, sdk, version, command string) {
	t.Helper()
	dir := f.external(t, command)
	content := "#!/bin/sh\nprintf 'ran " + version + "\\n'\n"
	if runtime.GOOS == "windows" {
		content = "@echo off\r\necho ran " + version + "\r\n"
	}
	must(t, os.WriteFile(filepath.Join(dir, "bin", commandFile(command)), []byte(content), 0755))
	f.run(t, "link", sdk+"@"+version, dir).mustSucceed(t, "link "+version)
}

// The install command has to lead out for every shape an install can settle: a full
// version, a partial one and a range. Each row runs the failing exec, runs the exact
// command the message names, then runs exec again and asserts the installed version
// runs (#896 review, point 2).
func TestExecRunsTheVersionTheSuggestedInstallBrings(t *testing.T) {
	for _, file := range []string{"1.0.0", "1", "v1", "lts/*"} {
		t.Run(file, func(t *testing.T) {
			f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
			writeLegacyVersion(t, f, file)

			// The lts range is the one command the message quotes, because its
			// asterisk is a glob in zsh and fish.
			command := "vfox install legacyrange@" + file
			if file == "lts/*" {
				command = `vfox install "legacyrange@lts/*"`
			}

			before := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec before the install")
			mustContain(t, "exec stderr before the install", before.stderr,
				"legacyrange@"+file+" comes from a legacy version file and is not installed. Install it with '"+command+"'")

			f.run(t, "install", "legacyrange@"+file).mustSucceed(t, "the install the error suggests")
			runnableVersion(t, f, "legacyrange", "1.0.0", "legacytool")

			after := f.run(t, "exec", "legacyrange", "--", "legacytool").mustSucceed(t, "exec after the install")
			mustContain(t, "exec stdout after the install", after.stdout, "ran 1.0.0")
		})
	}
}

// Every shape an install can settle gets the command, including a prerelease, build
// metadata and a v-prefixed version: after that install exec resolves the file and
// runs what it brought.
func TestExecNamesAnInstallForEveryShapeThatLeadsOut(t *testing.T) {
	for _, file := range []string{"3.0.0-rc.1", "21.0.5+11", "v3.0.0", "jdk-21", "20", "20.19.5"} {
		t.Run(file, func(t *testing.T) {
			f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
			writeLegacyVersion(t, f, file)

			res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with a version nothing installed matches")
			mustContain(t, "exec stderr", res.stderr, "Install it with 'vfox install legacyrange@"+file+"'")
		})
	}
}

// The text an install cannot act on gets no command: `latest`, `node`, `lts/latest`, a
// dotted wildcard, a range such as `>=18`, a name such as `default` or text carrying a
// shell metacharacter as in `20;id` never appears in a command the message suggests,
// and the message says to install a version and write it in the file instead (#896
// review, point 1: the check is the text's shape, not a list of names).
func TestExecAsksForAnInstalledVersionWhenNoCommandLeadsOut(t *testing.T) {
	for _, file := range []string{"1.x", "20.*", "latest", "node", "stable", "unstable", "iojs", "lts/latest", "lts/-1", "lts/-2", ">=18", "default", "20;id"} {
		t.Run(file, func(t *testing.T) {
			f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
			f.installOnDisk(t, "legacyrange", "2.0.0", "legacytool")
			writeLegacyVersion(t, f, file)

			res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with a name an install cannot settle")
			mustContain(t, "exec stderr", res.stderr,
				"legacyrange@"+file+" comes from a legacy version file and is not installed. Install a version and write it in the file instead; installed: 2.0.0")
			mustNotContain(t, "exec stderr", res.stderr, "vfox install")
		})
	}
}

// The file's text must never reach a command the message suggests. `20;id` would paste
// into bash as a working install followed by `id`, which is why the check is the shape
// of the text and not a list of names to leave out (#896 review, point 1).
func TestExecNeverPutsFileTextIntoASuggestedCommand(t *testing.T) {
	for _, file := range []string{"20;id", ">=18", "default", "18||20"} {
		t.Run(file, func(t *testing.T) {
			f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
			f.installOnDisk(t, "legacyrange", "2.0.0", "legacytool")
			writeLegacyVersion(t, f, file)

			res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with text that is not a version")
			mustNotContain(t, "exec stderr", res.stderr, "vfox install")
			mustNotContain(t, "exec stderr", res.stderr, "install '")
		})
	}
}

// The lts range is the one command the message quotes: unquoted, its asterisk is a
// glob in zsh and fish, so the command never reaches vfox in those shells and the next
// exec gives the same message. Every other shape stays unquoted (#896 review, point 1).
func TestExecQuotesTheLtsRangeAndNothingElse(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	writeLegacyVersion(t, f, "lts/*")

	quoted := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with an lts range")
	mustContain(t, "exec stderr", quoted.stderr, `Install it with 'vfox install "legacyrange@lts/*"'`)

	writeLegacyVersion(t, f, "20.19.5")
	plain := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with a plain version")
	mustContain(t, "exec stderr", plain.stderr, "Install it with 'vfox install legacyrange@20.19.5'")
	mustNotContain(t, "exec stderr", plain.stderr, `"legacyrange@20.19.5"`)
}

// The versions the message names come in the order `vfox list` shows, newest first,
// because InstalledList already keeps them that way.
func TestExecListsInstalledVersionsNewestFirst(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	for _, version := range []string{"9.11.2", "10.24.1", "20.19.5"} {
		f.installOnDisk(t, "legacyrange", version, "legacytool")
	}
	writeLegacyVersion(t, f, "latest")

	res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with latest in the file")
	mustContain(t, "exec stderr", res.stderr, "installed: 20.19.5, 10.24.1, 9.11.2")
}

// A leading v is only a spelling of the same version, so a legacy file that says
// v2.0.0 runs an installed 2.0.0.
func TestExecResolvesAVPrefixedLegacyVersion(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	f.installOnDisk(t, "legacyrange", "2.0.0", "legacytool")
	writeLegacyVersion(t, f, "v2.0.0")

	res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustSucceed(t, "exec with a v-prefixed legacy version")
	mustNotContain(t, "exec stderr", res.stderr, "from a legacy version file")
}

// A linked version can be named with a v, and a legacy file that leaves the v out
// still has to reach it: the stripped name is resolved first, and the name as
// written when that finds nothing installed (#896 review, point 1).
func TestExecResolvesALinkedVersionNamedWithAVFromALegacyFile(t *testing.T) {
	for _, file := range []string{"v2", "v2.0"} {
		t.Run(file, func(t *testing.T) {
			f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
			linkedVersion(t, f, "legacyrange", "v2.0.0", "legacytool")
			writeLegacyVersion(t, f, file)

			res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustSucceed(t, "exec with a linked v-named version")
			mustContain(t, "exec stdout", res.stdout, "ran v2.0.0")
			mustContain(t, "exec stderr", res.stderr, "using v2.0.0 instead")
		})
	}
}

// The lower-priority fallback runs before anything is stripped: with a global 1.0.0
// and v2.0.0 in the legacy file, exec runs the global version and says so, the way
// `vfox env` does.
func TestExecUsesTheGlobalVersionWhenALegacyFileHasALeadingV(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	f.installOnDisk(t, "legacyrange", "1.0.0", "legacytool")
	f.installOnDisk(t, "legacyrange", "2.0.0", "legacytool")
	writeGlobalVersion(t, f, "legacyrange", "1.0.0")
	writeLegacyVersion(t, f, "v2.0.0")

	res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustSucceed(t, "exec with a global version and a v-prefixed legacy file")
	mustContain(t, "exec stderr", res.stderr, "legacyrange@v2.0.0 from a legacy version file is not installed, using 1.0.0 instead")
}

// An alias is a name in the user's config, not a version: a legacy version file that
// holds one is left alone, and exec does not run the version the alias points at.
func TestExecLeavesAnAliasInALegacyFileAlone(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	f.installOnDisk(t, "legacyrange", "1.0.0", "legacytool")
	f.installOnDisk(t, "legacyrange", "2.0.0", "legacytool")
	f.run(t, "alias", "set", "legacyrange", "work", "1.0.0").mustSucceed(t, "alias set")
	writeLegacyVersion(t, f, "work")

	res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with an alias in the legacy file")
	mustNotContain(t, "exec stderr", res.stderr, "using 1.0.0 instead")
	mustNotContain(t, "exec stdout", res.stdout, "ran 1.0.0")
}

// The same for a version .vfox.toml holds: a version file names versions, and an
// alias there is not resolved either.
func TestExecLeavesAnAliasInTheProjectConfigAlone(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	f.installOnDisk(t, "legacyrange", "1.0.0", "legacytool")
	f.run(t, "alias", "set", "legacyrange", "work", "1.0.0").mustSucceed(t, "alias set")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacyrange = \"work\"\n"), 0644))

	res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with an alias in the project config")
	mustNotContain(t, "exec stderr", res.stderr, "using 1.0.0 instead")
	mustNotContain(t, "exec stdout", res.stdout, "ran 1.0.0")
}

// A PreUse hook that fails has a reason of its own, and AGENTS.md says hook errors
// propagate. The typed path reports it, and so does this one, instead of sending
// the user to install a version that is not the problem.
func TestExecReportsAFailingPreUseFromALegacyVersion(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyGuardPlugin, "guard")
	f.installOnDisk(t, "guard", "1.2.3", "demotool")
	writeLegacyVersion(t, f, "1")

	res := f.run(t, "exec", "guard", "--", "demotool").mustFail(t, "exec with a failing PreUse")
	mustContain(t, "exec stderr", res.stderr, "failed to resolve guard@1")
	mustContain(t, "exec stderr", res.stderr, "GUARD_HOME is not set")
	mustNotContain(t, "exec stderr", res.stderr, "vfox install")
}

// The circle a partial version with a leading v used to make: exec says to install
// v2, the install brings 2.0.0, and exec has to run it. The v is dropped for the
// resolution, not only for the exact lookup, so PreUse and the prefix match reach
// 2.0.0 (#896 review, point 1).
func TestExecClosesTheCircleForAPartialVersionWithALeadingV(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	writeLegacyVersion(t, f, "v2")

	before := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec before the install")
	mustContain(t, "exec stderr before the install", before.stderr, "Install it with 'vfox install legacyrange@v2'")

	f.run(t, "install", "legacyrange@v2").mustSucceed(t, "the install the error suggests")
	runnableVersion(t, f, "legacyrange", "2.0.0", "legacytool")

	after := f.run(t, "exec", "legacyrange", "--", "legacytool").mustSucceed(t, "exec after the install")
	mustContain(t, "exec stdout after the install", after.stdout, "ran 2.0.0")

	f.run(t, "install", "legacyrange@v2").mustSucceed(t, "the same install a second time")
	again := f.run(t, "exec", "legacyrange", "--", "legacytool").mustSucceed(t, "exec after the second install")
	mustContain(t, "exec stdout after the second install", again.stdout, "ran 2.0.0")
}

// An install does not always settle the file: 21.0.5 can land as 21.0.5+11, which
// the file does not name, so exec still fails. The message names the command and the
// way out in the same breath, and after that install it names the version to write.
// Before the install the way out is to install a version, since none is installed.
func TestExecOffersTheWayOutWhenAnInstallDoesNotSettleTheFile(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	writeLegacyVersion(t, f, "21.0.5")

	before := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec before the install")
	mustContain(t, "exec stderr before the install", before.stderr, "Install it with 'vfox install legacyrange@21.0.5'")
	// Nothing is installed yet, so the way out is to install a version and write it
	// in the file: there is no installed version to name (#896 review, point 3).
	mustContain(t, "exec stderr before the install", before.stderr,
		"if that fails or exec still does not run it, install a version and write it in the file")
	mustNotContain(t, "exec stderr before the install", before.stderr, "write an installed version in the file instead")

	f.run(t, "install", "legacyrange@21.0.5").mustSucceed(t, "the install the error suggests")

	after := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec after the install")
	mustContain(t, "exec stderr after the install", after.stderr, "write an installed version in the file instead: 21.0.5+11")
}

// A version in .vfox.toml is used as written, a leading v included: exec does not
// strip it and does not run the installed 2.0.0 in its place.
func TestExecLeavesAVInTheProjectConfigAsWritten(t *testing.T) {
	f := newLegacyRangeFixture(t, legacyRangePlugin, "legacyrange")
	f.installOnDisk(t, "legacyrange", "2.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacyrange = \"v2.0.0\"\n"), 0644))

	res := f.run(t, "exec", "legacyrange", "--", "legacytool").mustFail(t, "exec with a v in the project config")
	mustNotContain(t, "exec stderr", res.stderr, "using 2.0.0 instead")
	mustNotContain(t, "exec stdout", res.stdout, "ran 2.0.0")
}
