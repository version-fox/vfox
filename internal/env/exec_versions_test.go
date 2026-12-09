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
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestExecSelectionsLastUntilAShellActivatesAgain(t *testing.T) {
	want := map[string]ExecSelection{
		"nodejs": {Version: "22.0.0", Paths: []string{"/a/nodejs/bin"}},
		"java":   {Version: `21 "tem"`},
	}
	for _, session := range []string{"", "100"} { // exec outside and inside an activated shell
		t.Setenv(PidFlag, session)
		t.Setenv(ExecVersionsFlag, EncodeExecSelections(want))
		if got := ExecSelections(); !reflect.DeepEqual(got, want) {
			t.Errorf("session %q: ExecSelections = %v, want %v", session, got, want)
		}
		// A shell started under exec that activates vfox sets its own PID.
		t.Setenv(PidFlag, "200")
		if got := ExecSelections(); len(got) != 0 {
			t.Errorf("session %q: ExecSelections after another activation = %v, want none", session, got)
		}
	}
}

func TestExecSelectionsOutsideExec(t *testing.T) {
	t.Setenv(PidFlag, "")
	for _, value := range []string{"", "not json", `{"session":""}`, `{"session":"","sdks":null}`} {
		t.Setenv(ExecVersionsFlag, value)
		got := ExecSelections()
		if got == nil || len(got) != 0 {
			t.Errorf("ExecSelections with %q = %#v, want an empty map", value, got)
		}
	}
}

// The directories of a selection are found in PATH however it spells them, and
// come out in the order PATH has them.
func TestSelectedPathsAreThoseInPath(t *testing.T) {
	root := t.TempDir()
	node, java, gone, other := filepath.Join(root, "node"), filepath.Join(root, "java"), filepath.Join(root, "gone"), filepath.Join(root, "other")
	selections := map[string]ExecSelection{
		"nodejs": {Version: "22", Paths: []string{node + string(filepath.Separator)}},
		"java":   {Version: "21", Paths: []string{java, gone}},
	}
	pathEnv := strings.Join([]string{"", java, other, node, java}, string(os.PathListSeparator))
	if got, want := SelectedPaths(pathEnv, selections).Slice(), []string{java, node}; !slices.Equal(got, want) {
		t.Errorf("SelectedPaths = %q, want %q", got, want)
	}
	if got := SelectedPaths(pathEnv, nil).Slice(); len(got) != 0 {
		t.Errorf("SelectedPaths without selections = %q, want none", got)
	}
}
