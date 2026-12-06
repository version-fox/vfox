//go:build !windows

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
	"testing"

	"golang.org/x/sys/unix"
)

func TestCheckInstallRootTreatsEROFSAsNotHeld(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	if err := os.MkdirAll(s.envContext.PathMeta.Shared.Installs, 0755); err != nil {
		t.Fatal(err)
	}
	prevOpen := openRootLockForCheck
	openRootLockForCheck = func(string) (*os.File, error) {
		return nil, &os.PathError{Op: "open", Path: s.rootLockPath(), Err: unix.EROFS}
	}
	t.Cleanup(func() { openRootLockForCheck = prevOpen })

	if err := s.checkInstallRoot(); err != nil {
		t.Fatalf("checkInstallRoot with EROFS = %v, want nil", err)
	}
}
