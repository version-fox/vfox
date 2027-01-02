//go:build windows

// Copyright 2026 vfox project contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package util

type GroupOwnership struct{}

// InheritGroup is a no-op on Windows, which has no Unix group ownership.
func InheritGroup(path, parent string) error { return nil }

func InheritGroupSetgid(path, parent string) error { return nil }

func SnapshotGroupOwnership(path string) (GroupOwnership, error) {
	return GroupOwnership{}, nil
}

func RestoreGroupOwnership(snapshot GroupOwnership) error { return nil }

func InheritGroupSetgidAll(path, parent string) error {
	return nil
}

func InheritGroupAll(path, parent string) error {
	return nil
}
