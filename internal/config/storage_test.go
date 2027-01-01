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
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const storagePathNotAbsolute = "storage.sdkPath must be an absolute path"

func TestStorageValidateRejectsNonAbsoluteSdkPath(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)

	for _, sdkPath := range []string{"sdks", "./sdks", "../sdks", "~/vfox-sdks", "~", "C:sdks"} {
		t.Run(sdkPath, func(t *testing.T) {
			err := (&Storage{SdkPath: sdkPath}).Validate()
			if err == nil || err.Error() != storagePathNotAbsolute {
				t.Fatalf("Validate(%q) = %v, want %q", sdkPath, err, storagePathNotAbsolute)
			}
			entries, err := os.ReadDir(cwd)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("Validate(%q) created entries in the working directory: %v", sdkPath, entries)
			}
		})
	}

	if err := (&Storage{}).Validate(); err != nil {
		t.Fatalf("Validate with an empty sdkPath = %v, want nil", err)
	}
	dir := t.TempDir()
	if err := (&Storage{SdkPath: dir}).Validate(); err != nil {
		t.Fatalf("Validate with an absolute sdkPath = %v, want nil", err)
	}
}

func TestConfigLoadRejectsNonAbsoluteSdkPath(t *testing.T) {
	for name, value := range map[string]string{
		"relative":           "sdks",
		"dot relative":       "./sdks",
		"parent relative":    "../sdks",
		"quoted tilde":       "'~/vfox-sdks'",
		"unquoted tilde":     "~/vfox-sdks",
		"tilde only":         "'~'",
		"drive relative":     "C:sdks",
		"legacy numeric str": "21",
	} {
		t.Run(name, func(t *testing.T) {
			cwd := t.TempDir()
			t.Chdir(cwd)
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte("storage:\n  sdkPath: "+value+"\n"), 0600); err != nil {
				t.Fatal(err)
			}

			cfg, err := NewConfigWithPath(path)
			if err == nil || !strings.Contains(err.Error(), storagePathNotAbsolute) {
				t.Fatalf("NewConfigWithPath(%s) = %+v, %v; want %q", path, cfg, err, storagePathNotAbsolute)
			}
			entries, err := os.ReadDir(cwd)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("loading sdkPath %q created entries in the working directory: %v", value, entries)
			}
		})
	}
}

func TestConfigLoadNamesFileForNonAbsoluteSdkPath(t *testing.T) {
	for name, isShared := range map[string]bool{"shared config": true, "user config": false} {
		t.Run(name, func(t *testing.T) {
			cwd := t.TempDir()
			t.Chdir(cwd)
			dir := t.TempDir()
			sharedPath, userPath := filepath.Join(dir, "shared.yaml"), filepath.Join(dir, "user.yaml")
			badPath := userPath
			if err := os.WriteFile(userPath, []byte("proxy:\n  enable: true\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if isShared {
				badPath = sharedPath
				if err := os.WriteFile(sharedPath, []byte("storage:\n  sdkPath: sdks\n"), 0600); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(userPath, []byte("storage:\n  sdkPath: '~/vfox-sdks'\n"), 0600); err != nil {
				t.Fatal(err)
			}

			_, err := LoadConfigWithFallback(sharedPath, userPath)
			if err == nil || !strings.Contains(err.Error(), badPath) || !strings.Contains(err.Error(), storagePathNotAbsolute) {
				t.Fatalf("LoadConfigWithFallback = %v, want the config path %q and %q", err, badPath, storagePathNotAbsolute)
			}
			if !strings.Contains(err.Error(), "set storage.sdkPath to an absolute path or remove the key") {
				t.Fatalf("LoadConfigWithFallback = %v, want guidance for repairing the config", err)
			}
			if isShared {
				if !strings.Contains(err.Error(), "remove the key in that file by hand") || strings.Contains(err.Error(), "vfox config") {
					t.Fatalf("LoadConfigWithFallback = %v, want hand-editing guidance and no vfox config command for a shared config", err)
				}
			} else if !strings.Contains(err.Error(), "vfox config --unset storage.sdkPath") {
				t.Fatalf("LoadConfigWithFallback = %v, want the vfox config repair commands for the user config", err)
			}
			entries, err := os.ReadDir(cwd)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("loading a relative sdkPath created entries in the working directory: %v", entries)
			}
		})
	}
}

func TestConfigLoadAcceptsAbsoluteOrEmptySdkPath(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "sdks")
	root := filepath.VolumeName(abs) + string(filepath.Separator)
	for _, sdkPath := range []string{abs, root, ""} {
		t.Run(sdkPath, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(fmt.Sprintf("storage:\n  sdkPath: %q\n", sdkPath)), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := NewConfigWithPath(path)
			if err != nil {
				t.Fatalf("NewConfigWithPath(%q) = %v, want nil", sdkPath, err)
			}
			if cfg.Storage.SdkPath != sdkPath {
				t.Fatalf("Storage.SdkPath = %q, want %q", cfg.Storage.SdkPath, sdkPath)
			}
		})
	}
}

func TestSetSdkPathRejectsNonAbsoluteAndKeepsDocument(t *testing.T) {
	path := writeConfigFile(t, "# keep\nproxy:\n    enable: true\n")
	want := declared(t, path)
	for _, sdkPath := range []string{"sdks", "./sdks", "../sdks", "~/vfox-sdks", "~", "C:sdks"} {
		t.Run(sdkPath, func(t *testing.T) {
			file, err := LoadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			err = file.Set("storage.sdkPath", sdkPath)
			if err == nil || err.Error() != storagePathNotAbsolute {
				t.Fatalf("Set(storage.sdkPath, %q) = %v, want %q", sdkPath, err, storagePathNotAbsolute)
			}
			if err := file.Save(); err != nil {
				t.Fatal(err)
			}
			if got := declared(t, path); !reflect.DeepEqual(got, want) {
				t.Fatalf("declared = %v, want %v", got, want)
			}
			if saved := readConfigFile(t, path); !strings.Contains(saved, "# keep") {
				t.Fatalf("the comment is gone:\n%s", saved)
			}
		})
	}
}

func TestSetSdkPathAcceptsAbsolute(t *testing.T) {
	path := writeConfigFile(t, "")
	abs := filepath.Join(t.TempDir(), "sdks")
	root := filepath.VolumeName(abs) + string(filepath.Separator)
	for _, sdkPath := range []string{abs, root, ""} {
		file, err := LoadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Set("storage.sdkPath", sdkPath); err != nil {
			t.Fatalf("Set(storage.sdkPath, %q) = %v, want nil", sdkPath, err)
		}
		if err := file.Save(); err != nil {
			t.Fatal(err)
		}
		loaded, err := NewConfigWithPath(path)
		if err != nil {
			t.Fatal(err)
		}
		if loaded.Storage.SdkPath != sdkPath {
			t.Fatalf("Storage.SdkPath = %q, want %q", loaded.Storage.SdkPath, sdkPath)
		}
	}
}

func TestSaveRefusesNonAbsoluteSdkPath(t *testing.T) {
	const content = "proxy:\n    enable: true\n"
	path := writeConfigFile(t, content)
	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.put([]string{"storage", "sdkPath"}, "sdks"); err != nil {
		t.Fatal(err)
	}
	err = file.Save()
	if err == nil || !strings.Contains(err.Error(), "would not load") || !strings.Contains(err.Error(), storagePathNotAbsolute) {
		t.Fatalf("Save = %v, want a refusal containing %q", err, storagePathNotAbsolute)
	}
	if !strings.Contains(err.Error(), "vfox config --unset storage.sdkPath") {
		t.Fatalf("Save = %v, want guidance for removing the key", err)
	}
	if got := readConfigFile(t, path); got != content {
		t.Fatalf("the file was changed: %q", got)
	}
}

func TestSaveConfigRefusesNonAbsoluteSdkPath(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{
		Plugin:  Plugin{HTTP: &HTTP{}},
		Storage: &Storage{SdkPath: "~/vfox-sdks"},
	}
	err := cfg.SaveConfig(dir)
	if err == nil || err.Error() != storagePathNotAbsolute {
		t.Fatalf("SaveConfig = %v, want %q", err, storagePathNotAbsolute)
	}
	if _, statErr := os.Stat(filepath.Join(dir, filename)); !os.IsNotExist(statErr) {
		t.Fatalf("SaveConfig wrote the config despite the error: %v", statErr)
	}
}
