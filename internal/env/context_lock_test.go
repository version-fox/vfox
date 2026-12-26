/*
 *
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
 *
 */

package env

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/shared/filelock"
)

// The project config of the vfox home is the global one, and so is its lock:
// locking both scopes there must not wait for itself.
func TestLockVfoxTomlTakesASharedLockOnce(t *testing.T) {
	home := t.TempDir()
	m := &RuntimeEnvContext{PathMeta: &pathmeta.PathMeta{
		User: pathmeta.UserPaths{Home: home},
		Working: pathmeta.WorkingPaths{
			Directory:     home,
			ProjectSdkDir: filepath.Join(home, ".vfox", "sdks"),
			SessionSdkDir: filepath.Join(home, "tmp", "session"),
			GlobalSdkDir:  filepath.Join(home, "sdks"),
		},
	}}
	unlock, err := m.LockVfoxToml(Project, Global, Session)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, vfoxTomlLockName)
	file, err := filelock.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := filelock.TryLock(file, filelock.Exclusive); !filelock.IsHeld(err) {
		t.Errorf("locking %s while the scopes are locked = %v, want it held", path, err)
	}
	unlock()
	if err := filelock.TryLock(file, filelock.Exclusive); err != nil {
		t.Errorf("locking %s after unlock: %v", path, err)
	}
}

// In a read-only project no lock file can be created. That is not an error: the
// save says what cannot be written.
func TestLockVfoxTomlOfAReadOnlyProject(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the write here")
	}
	home, project := t.TempDir(), t.TempDir()
	m := &RuntimeEnvContext{PathMeta: &pathmeta.PathMeta{
		User: pathmeta.UserPaths{Home: home},
		Working: pathmeta.WorkingPaths{
			Directory:     project,
			ProjectSdkDir: filepath.Join(project, ".vfox", "sdks"),
		},
	}}
	if err := os.Chmod(project, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(project, 0755) })

	unlock, err := m.LockVfoxToml(Project, Global)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	file, err := filelock.Open(filepath.Join(home, vfoxTomlLockName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := filelock.TryLock(file, filelock.Exclusive); !filelock.IsHeld(err) {
		t.Errorf("locking the global config = %v, want it held all the same", err)
	}
}
