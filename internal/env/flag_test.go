// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//   http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package env

import "testing"

func TestIsIDEEnvironmentResolution(t *testing.T) {
	tests := []struct {
		name string
		key  string
	}{
		{
			name: "VS Code environment resolution",
			key:  "VSCODE_RESOLVING_ENVIRONMENT",
		},
		{
			name: "JetBrains environment reader",
			key:  "INTELLIJ_ENVIRONMENT_READER",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.key, "1")
			if !IsIDEEnvironmentResolution() {
				t.Fatalf("IsIDEEnvironmentResolution() = false, want true when %s is set", tt.key)
			}
		})
	}

	t.Run("ordinary shell", func(t *testing.T) {
		t.Setenv("VSCODE_RESOLVING_ENVIRONMENT", "")
		t.Setenv("INTELLIJ_ENVIRONMENT_READER", "")
		if IsIDEEnvironmentResolution() {
			t.Fatal("IsIDEEnvironmentResolution() = true, want false without IDE env markers")
		}
	})
}

func TestIsInheritedHookSessionDetectsPidMismatchWithoutShellFlag(t *testing.T) {
	t.Setenv(PidFlag, "0")
	t.Setenv(HookFlag, "")

	if !IsInheritedHookSession() {
		t.Fatal("IsInheritedHookSession() = false, want true when inherited pid differs from parent process")
	}
}

func TestGetPidUsesHookPidEvenWhenCalledFromSubshell(t *testing.T) {
	t.Setenv(HookFlag, "bash")
	t.Setenv(PidFlag, "123")

	if got := GetPid(); got != 123 {
		t.Fatalf("GetPid() = %d, want hook pid 123", got)
	}
}
