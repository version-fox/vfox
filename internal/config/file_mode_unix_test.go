//go:build unix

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
	"path/filepath"
	"syscall"
	"testing"
)

// A config file vfox creates is as private as the umask makes the 0666 it is
// created with: under umask 077 the new file is 0600, as it was when the file
// was written with os.WriteFile. A file that already exists keeps its mode,
// which the umask of the moment does not narrow either.
func TestSaveCreatesANewFileWithTheUmaskApplied(t *testing.T) {
	// The existing file is made before the umask changes, so it really has
	// 0644 and not what the umask below would leave of it.
	existing := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(existing, []byte("cache:\n  availableHookDuration: 1h\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	path := filepath.Join(t.TempDir(), "config.yaml")
	setKey(t, path, "path.mode", "baseline")

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode of the new file = %o, want 0600 (0666 masked by umask 077)", got)
	}

	setKey(t, existing, "path.mode", "baseline")
	info, err = os.Stat(existing)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("mode of an existing file = %o, want the 0644 it had", got)
	}
}
