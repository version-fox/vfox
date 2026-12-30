//go:build windows

// Copyright 2026 vfox project contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgramCommandChecksBatchFileArguments(t *testing.T) {
	// Windows resolves all of these names to a.cmd or a.BAT.
	for _, name := range []string{"a.cmd", "a.cmd ", "a.cmd.", "a.BAT. .", `a.cmd\.`, `a.cmd\x\..`} {
		if _, err := ProgramCommand(name, []string{"%OS%"}); err == nil {
			t.Errorf("ProgramCommand(%q) accepted the argument %%OS%%, want an error", name)
		}
		if _, err := ProgramCommand(name, []string{"safe"}); err != nil {
			t.Errorf("ProgramCommand(%q) refused a safe argument: %v", name, err)
		}
	}
	for _, name := range []string{"a.exe", "a.cmd.exe", "a"} {
		if _, err := ProgramCommand(name, []string{"%OS%"}); err != nil {
			t.Errorf("ProgramCommand(%q) refused an argument, but it is not a batch file: %v", name, err)
		}
	}
}

func TestProgramCommandRunsBatchFileWithTrailingSpace(t *testing.T) {
	batch := filepath.Join(t.TempDir(), "fwd.cmd")
	if err := os.WriteFile(batch, []byte("@echo off\r\necho got=[%~1]\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{batch, batch + " "} {
		cmd, err := ProgramCommand(path, []string{"two words"})
		if err != nil {
			t.Fatalf("ProgramCommand(%q): %v", path, err)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("running %q: %v\n%s", path, err, out)
		}
		if got := strings.TrimSpace(string(out)); got != "got=[two words]" {
			t.Errorf("%q printed %q, want %q", path, got, "got=[two words]")
		}
	}
}

func TestProgramCommandQuotesMsiexecProperties(t *testing.T) {
	args := []string{
		"/a", `C:\a b\app.msi`, "/qn",
		`TARGETDIR=C:\a b\c`, `PLAIN=C:\c`, "EMPTY=", `NOTE=say "hi"`, `_A1.b=x y`,
		`QUOTE=a"b`, "TAB=a\tb",
		"/l*v", `C:\a b\x=y.log`, "1A=x y",
	}
	const tail = ` /a "C:\a b\app.msi" /qn` +
		` TARGETDIR="C:\a b\c" PLAIN=C:\c EMPTY="" NOTE="say ""hi""" _A1.b="x y"` +
		` QUOTE="a""b" TAB="a` + "\t" + `b"` +
		` /l*v "C:\a b\x=y.log" "1A=x y"`
	for path, quoted := range map[string]string{
		`C:\Windows\System32\msiexec.exe`: `C:\Windows\System32\msiexec.exe`,
		`C:\my tools\MSIEXEC.EXE`:         `"C:\my tools\MSIEXEC.EXE"`,
	} {
		cmd, err := ProgramCommand(path, args)
		if err != nil {
			t.Fatalf("ProgramCommand(%q): %v", path, err)
		}
		if got, want := cmd.SysProcAttr.CmdLine, quoted+tail; got != want {
			t.Errorf("command line of %q:\n got %s\nwant %s", path, got, want)
		}
	}
	// Another program gets its arguments quoted as before.
	cmd, err := ProgramCommand(`C:\bin\my-msiexec.exe`, args)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.SysProcAttr != nil || len(cmd.Args) != len(args)+1 {
		t.Errorf("ProgramCommand changed the arguments of another program: %q", cmd.Args)
	}
}
