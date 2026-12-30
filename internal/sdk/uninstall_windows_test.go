//go:build windows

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

package sdk

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A recently run SDK can still have a file open without FILE_SHARE_DELETE
// when uninstall tries to move its version directory (#1312).
func TestUninstallWaitsForWindowsPayload(t *testing.T) {
	s := installedSDK(t)
	stubShellAndRegistry(t)
	capturePterm(t)
	payload, err := os.Create(filepath.Join(s.packagePath("1.0.0"), "busy.exe"))
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	time.AfterFunc(200*time.Millisecond, func() { released <- payload.Close() })
	err = s.Uninstall("1.0.0")
	if closeErr := <-released; closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatalf("Uninstall with a transient lock: %v", err)
	}
	if s.CheckRuntimeExist("1.0.0") {
		t.Fatal("version is still installed")
	}
}
