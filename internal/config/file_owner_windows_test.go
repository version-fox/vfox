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
package config

import (
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// checkOwnerSID decides whether a save may replace the config. A file owned
// by another account needs a second account to create, so this uses two
// well-known SIDs instead.
func TestCheckOwnerSIDRefusesAnotherOwner(t *testing.T) {
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOwnerSID(system, system); err != nil {
		t.Errorf("same owner: %v", err)
	}
	err = checkOwnerSID(system, admins)
	if err == nil || !strings.Contains(err.Error(), "the file is owned by") || !strings.Contains(err.Error(), "run vfox as") {
		t.Errorf("another owner: %v, want a refusal that names the owner", err)
	}
}
