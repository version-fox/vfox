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

package logger

import (
	"os"
	"path/filepath"
	"testing"
)

// capture runs fn with os.Stdout and os.Stderr replaced by files and returns
// what each received. The logger reads the variables when it writes, so the
// swapped streams see its output.
func capture(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	outFile, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	errFile, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outFile, errFile
	defer func() { os.Stdout, os.Stderr = origOut, origErr }()
	fn()
	os.Stdout, os.Stderr = origOut, origErr
	if err := outFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := errFile.Close(); err != nil {
		t.Fatal(err)
	}
	outData, err := os.ReadFile(outFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	errData, err := os.ReadFile(errFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(outData), string(errData)
}

// TestLogWritesDiagnosticsToStderr checks that the logger never writes to
// stdout and that the level still decides what is printed.
func TestLogWritesDiagnosticsToStderr(t *testing.T) {
	origLevel := currentLevel
	t.Cleanup(func() { SetLevel(origLevel) })
	SetLevel(InfoLevel)

	stdout, stderr := capture(t, func() {
		Debug("hidden")
		Debugf("hidden %d", 1)
		Info("info")
		Infof("infof %d", 2)
		Warn("warn")
		Warnf("warnf %d", 3)
		Error("error")
		Errorf("errorf %d", 4)
	})
	if stdout != "" {
		t.Errorf("logger wrote to stdout: %q", stdout)
	}
	want := "info\ninfof 2\nwarn\nwarnf 3\nerror\nerrorf 4\n"
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

// TestLogfEndsEveryLine checks that a formatted diagnostic that lacks a
// newline cannot glue itself to the next line, and that a message which
// already ends with one is not followed by a blank line.
func TestLogfEndsEveryLine(t *testing.T) {
	origLevel := currentLevel
	t.Cleanup(func() { SetLevel(origLevel) })
	SetLevel(DebugLevel)

	stdout, stderr := capture(t, func() {
		Debugf("no newline %s", "here")
		Debugf("with newline %s\n", "here")
		Warnf("warn %s", "here")
		Errorf("error %s", "here")
		Debug("plain")
	})
	if stdout != "" {
		t.Errorf("logger wrote to stdout: %q", stdout)
	}
	want := "no newline here\nwith newline here\nwarn here\nerror here\nplain\n"
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

// TestNilStderrIsIgnored covers a command that hides its streams around a
// spinner, such as install --all. A diagnostic is dropped there instead of
// being written to a nil *os.File.
func TestNilStderrIsIgnored(t *testing.T) {
	origLevel := currentLevel
	origStderr := os.Stderr
	t.Cleanup(func() {
		SetLevel(origLevel)
		os.Stderr = origStderr
	})
	SetLevel(DebugLevel)
	os.Stderr = nil

	Debugf("dropped %d", 1)
	Logf(WarnLevel, "dropped %s", "too")
	Log(ErrorLevel, "dropped")
}
