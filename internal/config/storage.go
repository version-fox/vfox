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

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type Storage struct {
	SdkPath string `yaml:"sdkPath"`
}

var EmptyStorage = &Storage{
	SdkPath: "",
}

// ErrStoragePathNotAbsolute reports a storage.sdkPath that would be resolved
// against each command's working directory instead of naming a fixed root.
var ErrStoragePathNotAbsolute = errors.New("storage.sdkPath must be an absolute path")

func (s *Storage) Validate() error {
	if s == nil || s.SdkPath == "" {
		return nil
	}
	if err := s.validatePath(); err != nil {
		return err
	}
	stat, err := os.Stat(s.SdkPath)
	if err != nil {
		return err
	}
	if !stat.IsDir() {
		return fmt.Errorf("%s is not a directory", s.SdkPath)
	}
	// Probe write access with a uniquely named file so an existing file in
	// SdkPath is never opened or removed.
	f, err := os.CreateTemp(s.SdkPath, ".vfox-write-check-*")
	if err != nil {
		return err
	}
	name := f.Name()
	closeErr := f.Close()
	// Best effort: the file only probes that the directory is writable.
	_ = os.Remove(name)
	return closeErr
}

// validatePath checks that a non-empty storage.sdkPath can name one stable
// directory regardless of the process working directory, without touching the
// filesystem. An empty path leaves the default install root in effect.
func (s *Storage) validatePath() error {
	if s == nil || s.SdkPath == "" {
		return nil
	}
	if !filepath.IsAbs(s.SdkPath) {
		return ErrStoragePathNotAbsolute
	}
	return nil
}
