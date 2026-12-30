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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pterm/pterm"
)

func TestUninstallDoesNotRestoreVersionRemovedDuringRetry(t *testing.T) {
	t.Run("switch", func(t *testing.T) {
		testUninstallDuringRetry(t, "2.0.0", "Auto switch to the other version: test-sdk@2.0.0.")
	})
	t.Run("unset", func(t *testing.T) {
		testUninstallDuringRetry(t, "", "Unset test-sdk successfully.")
	})
}

func testUninstallDuringRetry(t *testing.T, fallback Version, wantMessage string) {
	t.Helper()
	s := installedSDK(t)
	stubShellAndRegistry(t)
	out := capturePterm(t)
	var fallbacks []Version
	if fallback != "" {
		mustInstall(t, s, fallback)
		fallbacks = []Version{fallback}
	}
	mustMakeGlobal(t, s, "1.0.0")
	out.Reset()
	payload, err := os.Create(filepath.Join(s.packagePath("1.0.0"), "busy.exe"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = payload.Close() })

	synctest.Test(t, func(t *testing.T) {
		first := make(chan error, 1)
		go func() { first <- s.Uninstall("1.0.0", fallbacks...) }()
		synctest.Wait()

		// The first uninstall released the global version and is waiting
		// to retry the rename. Let a second uninstall win the rename.
		if err := payload.Close(); err != nil {
			t.Fatal(err)
		}
		if err := s.Uninstall("1.0.0"); err != nil {
			t.Fatalf("second uninstall: %v", err)
		}
		if err := <-first; !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "no longer installed") {
			t.Errorf("first uninstall = %v, want the missing version reported", err)
		}
		if got := s.globalVersion(); got != fallback {
			t.Errorf("global version = %q, want %q", got, fallback)
		}
		if got := pterm.RemoveColorFromString(out.String()); strings.Count(got, wantMessage) != 1 {
			t.Errorf("uninstall output = %q, want %q exactly once", got, wantMessage)
		}
	})
}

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
