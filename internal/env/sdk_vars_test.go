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
	"reflect"
	"testing"
)

func TestTrackSDKVars(t *testing.T) {
	str := func(s string) *string { return &s }
	const name, other = "VFOX_TEST_ALPHA_HOME", "VFOX_TEST_BETA_HOME"
	recordUnset := `{"` + name + `":{"value":"/sdk"}}`
	recordSet := `{"` + name + `":{"value":"/sdk","previous":"/user"}}`

	for title, tt := range map[string]struct {
		environ    map[string]string
		vars, want Vars
		userValues bool
	}{
		"nothing to track": {
			vars: Vars{}, want: Vars{},
		},
		"set for the first time": {
			vars: Vars{name: str("/sdk")},
			want: Vars{name: str("/sdk"), SDKVarsFlag: &recordUnset},
		},
		"set over a value of the user": {
			environ:    map[string]string{name: "/user"},
			vars:       Vars{name: str("/sdk")},
			want:       Vars{name: str("/sdk"), SDKVarsFlag: &recordSet},
			userValues: true,
		},
		"unchanged": {
			environ: map[string]string{name: "/sdk", SDKVarsFlag: recordSet},
			vars:    Vars{name: str("/sdk")},
			want:    Vars{name: str("/sdk")},
		},
		"another version keeps the value of the user": {
			environ:    map[string]string{name: "/sdk", SDKVarsFlag: recordSet},
			vars:       Vars{name: str("/sdk2")},
			want:       Vars{name: str("/sdk2"), SDKVarsFlag: str(`{"` + name + `":{"value":"/sdk2","previous":"/user"}}`)},
			userValues: true,
		},
		"no longer active, unset before": {
			environ: map[string]string{name: "/sdk", SDKVarsFlag: recordUnset},
			vars:    Vars{},
			want:    Vars{name: nil, SDKVarsFlag: nil},
		},
		"no longer active, set before": {
			environ:    map[string]string{name: "/sdk", SDKVarsFlag: recordSet},
			vars:       Vars{other: str("/beta")},
			want:       Vars{name: str("/user"), other: str("/beta"), SDKVarsFlag: str(`{"` + other + `":{"value":"/beta"}}`)},
			userValues: true,
		},
		"no longer active, changed by the user": {
			environ: map[string]string{name: "/mine", SDKVarsFlag: recordSet},
			vars:    Vars{},
			want:    Vars{SDKVarsFlag: nil},
		},
		"no longer active, unset by the user": {
			environ: map[string]string{SDKVarsFlag: recordSet},
			vars:    Vars{},
			want:    Vars{SDKVarsFlag: nil},
		},
		"unreadable record": {
			environ: map[string]string{name: "/user", SDKVarsFlag: "{"},
			vars:    Vars{},
			want:    Vars{SDKVarsFlag: nil},
		},
	} {
		t.Run(title, func(t *testing.T) {
			for _, key := range []string{name, other, SDKVarsFlag} {
				t.Setenv(key, "") // restores the variable after the test
				_ = os.Unsetenv(key)
				if value, ok := tt.environ[key]; ok {
					_ = os.Setenv(key, value)
				}
			}
			if got := TrackSDKVars(tt.vars); got != tt.userValues {
				t.Errorf("TrackSDKVars() = %v, want %v", got, tt.userValues)
			}
			if !reflect.DeepEqual(tt.vars, tt.want) {
				t.Errorf("vars = %v, want %v", tt.vars, tt.want)
			}
		})
	}
}
