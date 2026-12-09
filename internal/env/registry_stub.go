//go:build !windows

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

// applyEnvsToRegistry is a no-op outside Windows.
func applyEnvsToRegistry(envs *Envs) error {
	return nil
}

// removeEnvsFromRegistry is a no-op outside Windows.
func removeEnvsFromRegistry(envs *Envs) error {
	return nil
}

// readRegistry is a no-op outside Windows.
func readRegistry() (RegistryState, error) {
	return nil, nil
}

// writeRegistry is a no-op outside Windows.
func writeRegistry(RegistryState) error {
	return nil
}

// rewriteInstallRootInRegistry is a no-op outside Windows.
func rewriteInstallRootInRegistry(oldRoot, newRoot string) error {
	return nil
}
