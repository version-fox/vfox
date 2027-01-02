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
	"encoding/json"
	"os"
	"strings"
)

// exportedVar is what SDKVarsFlag records about one variable.
type exportedVar struct {
	// Value is what vfox set the variable to.
	Value string `json:"value"`
	// Previous is the value the variable had before, nil if it was not set.
	Previous *string `json:"previous,omitempty"`
}

// TrackSDKVars adds to vars, the variables the active SDKs export, what the
// shell needs to drop those of the SDKs that are no longer active: each
// variable vfox set earlier that vars does not name gets the value it had
// before vfox set it, or nil (unset) when it had none. SDKVarsFlag carries the
// record of this from one run to the next.
//
// A variable whose value is no longer the one vfox set was changed by the user
// since. It is left alone, or, when vars sets it again, comes back later with
// the value of the user.
//
// It reports whether it added values of the user to vars. Those can be secrets,
// so output made from vars must then not be written to disk.
func TrackSDKVars(vars Vars) (hasUserValues bool) {
	recorded, hadRecord := os.LookupEnv(SDKVarsFlag)
	var old map[string]exportedVar
	if err := json.Unmarshal([]byte(recorded), &old); err != nil {
		old = nil
	}

	current := make(map[string]exportedVar, len(vars))
	for name, value := range vars {
		if value == nil || strings.EqualFold(name, PathVarName) {
			continue
		}
		entry := exportedVar{Value: *value}
		if now, set := os.LookupEnv(name); set {
			entry.Previous = &now
			if was, ok := old[name]; ok && was.Value == now {
				entry.Previous = was.Previous
			}
		}
		current[name] = entry
	}

	for name, was := range old {
		if _, active := vars[name]; active {
			continue
		}
		if now, set := os.LookupEnv(name); set && now == was.Value {
			vars[name] = was.Previous
			hasUserValues = hasUserValues || was.Previous != nil
		}
	}

	if len(current) > 0 {
		// Strings, and maps and structs of them, always marshal.
		data, _ := json.Marshal(current)
		if record := string(data); record != recorded {
			vars[SDKVarsFlag] = &record
			for _, entry := range current {
				hasUserValues = hasUserValues || entry.Previous != nil
			}
		}
	} else if hadRecord {
		vars[SDKVarsFlag] = nil
	}
	return hasUserValues
}
