//go:build !linux && !darwin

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

package config

// keepAttributes keeps the ACLs and extended attributes of the config on Linux
// and macOS only. Elsewhere they are not copied: the BSDs keep ACLs outside the
// extended attributes, and Windows keeps its access list in the file's security
// descriptor (#868).
func keepAttributes(_, _ string) (func(remove bool), error) {
	return func(bool) {}, nil
}

// makeRemovable does nothing where keepAttributes copies nothing: the save
// gives its temporary file no access rules that could stop its removal.
func makeRemovable(string) {}
