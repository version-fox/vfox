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

package env

import (
	"maps"
	"testing"
)

func TestExecVersionsLastUntilAShellActivatesAgain(t *testing.T) {
	want := map[string]string{"nodejs": "22.0.0", "java": `21 "tem"`}
	for _, session := range []string{"", "100"} { // exec outside and inside an activated shell
		t.Setenv(PidFlag, session)
		t.Setenv(ExecVersionsFlag, EncodeExecVersions(want))
		if got := ExecVersions(); !maps.Equal(got, want) {
			t.Errorf("session %q: ExecVersions = %v, want %v", session, got, want)
		}
		// A shell started under exec that activates vfox sets its own PID.
		t.Setenv(PidFlag, "200")
		if got := ExecVersions(); len(got) != 0 {
			t.Errorf("session %q: ExecVersions after another activation = %v, want none", session, got)
		}
	}
}

func TestExecVersionsOutsideExec(t *testing.T) {
	t.Setenv(PidFlag, "")
	for _, value := range []string{"", "not json", `{"session":""}`, `{"session":"","versions":null}`} {
		t.Setenv(ExecVersionsFlag, value)
		got := ExecVersions()
		if got == nil || len(got) != 0 {
			t.Errorf("ExecVersions with %q = %#v, want an empty map", value, got)
		}
	}
}
