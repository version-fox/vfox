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
	"path/filepath"
)

// ExecSelection is what `vfox exec` selected for one SDK.
type ExecSelection struct {
	Version string `json:"version"`
	// Paths are the directories exec put on PATH for it.
	Paths []string `json:"paths,omitempty"`
}

// execRecord is the value of ExecVersionsFlag.
type execRecord struct {
	// Session is the PidFlag `vfox exec` ran with. A shell that is started
	// under exec and activates vfox sets its own, and puts the configured
	// versions on PATH, so the selection no longer holds there.
	Session string                   `json:"session"`
	SDKs    map[string]ExecSelection `json:"sdks"` // by lower-cased SDK name
}

// ExecSelections returns what `vfox exec` selected for this process, by
// lower-cased SDK name. It is empty outside exec, and in a shell that has
// activated vfox since.
func ExecSelections() map[string]ExecSelection {
	var record execRecord
	err := json.Unmarshal([]byte(os.Getenv(ExecVersionsFlag)), &record)
	if err != nil || record.Session != os.Getenv(PidFlag) || record.SDKs == nil {
		return map[string]ExecSelection{}
	}
	return record.SDKs
}

// EncodeExecSelections is the ExecVersionsFlag of a process `vfox exec` is about
// to start with these selections, by lower-cased SDK name.
func EncodeExecSelections(selections map[string]ExecSelection) string {
	// Strings, and maps and slices of them, always marshal.
	data, _ := json.Marshal(execRecord{Session: os.Getenv(PidFlag), SDKs: selections})
	return string(data)
}

// SelectedPaths returns the entries of pathEnv that are directories of the
// selections, in the order they have there.
func SelectedPaths(pathEnv string, selections map[string]ExecSelection) *Paths {
	dirs := make(map[string]bool)
	for _, selection := range selections {
		for _, dir := range selection.Paths {
			dirs[normalizePathEntry(dir)] = true
		}
	}
	paths := NewPaths(EmptyPaths)
	for _, entry := range filepath.SplitList(pathEnv) {
		if entry != "" && dirs[normalizePathEntry(entry)] {
			paths.Add(entry)
		}
	}
	return paths
}
