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
	// Windows drops trailing spaces and dots, so all of these names run a.cmd or a.BAT.
	for _, name := range []string{"a.cmd", "a.cmd ", "a.cmd.", "a.BAT. ."} {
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
