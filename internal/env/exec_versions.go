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
)

// execVersions is the value of ExecVersionsFlag.
type execVersions struct {
	// Session is the PidFlag `vfox exec` ran with. A shell that is started
	// under exec and activates vfox sets its own, and puts the configured
	// versions on PATH, so the selection no longer holds there.
	Session  string            `json:"session"`
	Versions map[string]string `json:"versions"` // by lower-cased SDK name
}

// ExecVersions returns the versions `vfox exec` selected for this process, by
// lower-cased SDK name. It is empty outside exec, and in a shell that has
// activated vfox since.
func ExecVersions() map[string]string {
	var record execVersions
	err := json.Unmarshal([]byte(os.Getenv(ExecVersionsFlag)), &record)
	if err != nil || record.Session != os.Getenv(PidFlag) || record.Versions == nil {
		return map[string]string{}
	}
	return record.Versions
}

// EncodeExecVersions is the ExecVersionsFlag of a process `vfox exec` is about
// to start with these versions, by lower-cased SDK name.
func EncodeExecVersions(versions map[string]string) string {
	// Strings and a map of strings always marshal.
	data, _ := json.Marshal(execVersions{Session: os.Getenv(PidFlag), Versions: versions})
	return string(data)
}
