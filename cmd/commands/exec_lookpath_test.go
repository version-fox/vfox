/*
 *    Copyright 2027 Han Li and contributors
 *
 *    Licensed under the Apache License, Version 2.0 (the "License");
 *    you may not use this file except in compliance with the License.
 *    You may obtain a copy of the License at
 *
 *        http://www.apache.org/licenses/LICENSE-2.0
 *
 *    Unless required by applicable law or agreed to in writing, software
 *    distributed under the License is distributed on an "AS IS" BASIS,
 *    WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *    See the License for the specific language governing permissions and
 *    limitations under the License.
 */

package commands

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUnixLookPathSkipsUnusableCandidates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable permissions")
	}
	for _, kind := range []string{"no execute bits", "other users only", "directory", "inaccessible parent", "symlink to non-executable"} {
		t.Run(kind, func(t *testing.T) {
			first, second := t.TempDir(), t.TempDir()
			candidate := filepath.Join(first, "alphatool")
			switch kind {
			case "inaccessible parent":
				must(t, os.WriteFile(candidate, nil, 0755))
				must(t, os.Chmod(first, 0600))
				t.Cleanup(func() { must(t, os.Chmod(first, 0755)) })
				if _, err := exec.LookPath(candidate); err == nil {
					t.Skip("current user can traverse the inaccessible parent fixture")
				}
			case "directory":
				must(t, os.Mkdir(candidate, 0755))
			case "symlink to non-executable":
				target := filepath.Join(first, "target")
				must(t, os.WriteFile(target, nil, 0644))
				must(t, os.Symlink(target, candidate))
			default:
				must(t, os.WriteFile(candidate, nil, 0644))
				if kind == "other users only" {
					must(t, os.Chmod(candidate, 0011))
					if _, err := exec.LookPath(candidate); err == nil {
						t.Skip("current user can execute the other-users-only fixture")
					}
				}
			}
			want := filepath.Join(second, "alphatool")
			must(t, os.WriteFile(want, []byte("#!/bin/sh\nexit 0\n"), 0755))
			t.Setenv("PATH", t.TempDir())
			got, err := lookPathInEnvWithExt("alphatool", pathList(first, second), "")
			if err != nil || got != want {
				t.Fatalf("lookup = (%q, %v), want %q", got, err, want)
			}
		})
	}
}

func TestUnixLookPathPermissionErrorsAndFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable permissions")
	}
	first, fallback := t.TempDir(), t.TempDir()
	denied := filepath.Join(first, "alphatool")
	must(t, os.WriteFile(denied, nil, 0644))
	t.Setenv("PATH", fallback)
	if got, err := lookPathInEnvWithExt("alphatool", first, ""); got != "" || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("non-executable candidate = (%q, %v), want permission error", got, err)
	}
	if got, err := lookPathInEnvWithExt(denied, first, ""); got != "" || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("explicit non-executable = (%q, %v), want permission error", got, err)
	}
	want := filepath.Join(fallback, "alphatool")
	must(t, os.WriteFile(want, []byte("#!/bin/sh\nexit 0\n"), 0755))
	if got, err := lookPathInEnvWithExt("alphatool", first, ""); err != nil || got != want {
		t.Fatalf("process PATH fallback = (%q, %v), want %q", got, err, want)
	}
}

// When the SDK PATH has no match, the fallback walks the process's own PATH
// with the same rules instead of exec.LookPath, which would return the first
// PATHEXT hit in PATH order and so pick a .ps1 ahead of a later .cmd.
func TestLookPathFallbackFollowsTheSameRulesOnTheProcessPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("lookPathInEnvWithExt uses PATHEXT only on Windows")
	}
	sdkBin := t.TempDir()
	first := t.TempDir()
	second := t.TempDir()
	touch := func(dir, name string) string {
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, []byte("@echo off\r\n"), 0755))
		return path
	}
	touch(first, "alphatool.ps1")
	cmdFile := touch(second, "alphatool.cmd")
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)
	t.Setenv("PATHEXT", ".COM;.EXE;.BAT;.CMD;.PS1")

	got, err := lookPathInEnvWithExt("alphatool", sdkBin, ".COM;.EXE;.BAT;.CMD;.PS1")
	if err != nil || !strings.EqualFold(got, cmdFile) {
		t.Errorf("fallback = (%q, %v), want %q", got, err, cmdFile)
	}
	if got, err := lookPathInEnvWithExt("missingtool", sdkBin, ".CMD"); err == nil {
		t.Errorf("a name found nowhere = %q, want an error", got)
	}
}
