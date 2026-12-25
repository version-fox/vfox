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

package storagepath

import (
	"errors"
	"path/filepath"
)

// ErrNotAbsolute reports a non-empty storage.sdkPath that would be resolved
// against each command's working directory instead of naming a fixed root.
var ErrNotAbsolute = errors.New("storage.sdkPath must be an absolute path")

// Validate checks that a non-empty storage.sdkPath can name one stable
// directory regardless of the process working directory, without touching the
// filesystem. An empty path leaves the default install root in effect.
func Validate(sdkPath string) error {
	if sdkPath == "" {
		return nil
	}
	if !filepath.IsAbs(sdkPath) {
		return ErrNotAbsolute
	}
	return nil
}
