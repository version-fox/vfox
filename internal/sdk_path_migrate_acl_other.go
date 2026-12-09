//go:build !darwin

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

package internal

// On Linux and the BSDs an ACL is an extended attribute, which readXattrs
// and writeXattrs copy with the rest, and Windows has none a copy could
// keep: the ACL calls of the migration read and write nothing here.

// platformReadACL reports no ACL: none is kept apart from the extended
// attributes.
func platformReadACL(string, bool) ([]byte, error) {
	return nil, nil
}

// platformWriteACL matches the signature of the macOS implementation and
// does nothing.
func platformWriteACL(string, []byte, bool) error {
	return nil
}
