//go:build linux || darwin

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

package config

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
)

// TestSaveKeepsTheFileWhenTheWriteFails is the report of issue #854: with a
// file size limit of 0 every write fails, as on a full disk, and the config
// must keep what it had. The limit is set in a child process so that it does
// not reach the rest of the tests.
func TestSaveKeepsTheFileWhenTheWriteFails(t *testing.T) {
	const content = "path:\n  mode: legacy\n"
	path := writeConfigFile(t, content)

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestSaveWithAFileSizeLimitOfZero$")
	child.Env = append(os.Environ(), "VFOX_TEST_SAVE_WITHOUT_FILE_SPACE="+path)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("the child process failed: %v\n%s", err, out)
	}
	if got := readConfigFile(t, path); got != content {
		t.Errorf("the file was changed: %q", got)
	}
	assertOnlyEntry(t, filepath.Dir(path), "config.yaml")
}

// TestSaveWithAFileSizeLimitOfZero runs only as the child process of
// TestSaveKeepsTheFileWhenTheWriteFails. It ends with os.Exit, as
// TestExecCLIProcess in cmd does, so that the test binary writes no file, such
// as coverage data, under the limit.
func TestSaveWithAFileSizeLimitOfZero(t *testing.T) {
	path := os.Getenv("VFOX_TEST_SAVE_WITHOUT_FILE_SPACE")
	if path == "" {
		return
	}
	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Set("path.mode", "baseline"); err != nil {
		t.Fatal(err)
	}
	// Exceeding the limit sends SIGXFSZ, which ends the process unless it is
	// ignored; ignored, the write returns EFBIG instead.
	signal.Ignore(syscall.SIGXFSZ)
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	limit.Cur = 0
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	if err := file.Save(); err == nil {
		_, _ = os.Stderr.WriteString("Save succeeded although no byte could be written\n")
		os.Exit(1)
	}
	os.Exit(0)
}
