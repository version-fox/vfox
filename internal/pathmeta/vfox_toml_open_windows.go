//go:build windows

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

package pathmeta

import (
	"os"

	"github.com/version-fox/vfox/internal/shared/util"
)

// openVfoxToml opens path so that a command that saves the file meanwhile is not
// refused, and waits for the moment in which such a save replaces the file.
func openVfoxToml(path string) (*os.File, error) {
	return util.OpenReplacedFile(path)
}
