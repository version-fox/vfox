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

// ApplyEnvsToRegistry writes envs to the user's environment in the Windows
// registry, and RemoveEnvsFromRegistry takes them out again. Both do nothing
// on other systems. They are variables so that a test can replace them and
// leave the registry of whoever runs it alone.
var (
	ApplyEnvsToRegistry    = applyEnvsToRegistry
	RemoveEnvsFromRegistry = removeEnvsFromRegistry
)

// RegistryState is the user's environment in the Windows registry as
// ReadRegistry found it: every string value, Path included, by name. It is nil
// on other systems.
type RegistryState map[string]RegistryValue

// RegistryValue is a string value of the environment and whether it is
// expanded (REG_EXPAND_SZ).
type RegistryValue struct {
	Data   string
	Expand bool
}

// ReadRegistry reads the user's environment in the Windows registry, and
// WriteRegistry sets it back to a state that ReadRegistry returned: every value
// gets its data and type back, and a string value that was not there is
// deleted. Both do nothing on other systems. They are variables for the same
// reason as ApplyEnvsToRegistry.
var (
	ReadRegistry  = readRegistry
	WriteRegistry = writeRegistry
)
