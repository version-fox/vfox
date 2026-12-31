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
 *
 */

package luai

import (
	"strings"
	"testing"
)

func TestPrepareTurnsOsExitIntoAnError(t *testing.T) {
	for script, want := range map[string]string{
		"os.exit()":  "os.exit(0) called",
		"os.exit(3)": "os.exit(3) called",
	} {
		t.Run(script, func(t *testing.T) {
			vm := NewLuaVM()
			defer vm.Close()
			if err := vm.Prepare(nil); err != nil {
				t.Fatal(err)
			}
			if err := vm.Instance.DoString(script); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want %s", err, want)
			}
		})
	}
}
