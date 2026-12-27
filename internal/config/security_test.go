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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMissingSecurityGetsDefaults(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, []byte("proxy:\n  enable: false\n"), 0644); err != nil {
		t.Fatal(err)
	}
	c, err := NewConfigWithPath(file)
	if err != nil {
		t.Fatal(err)
	}
	if c.Security != EmptySecurity {
		t.Error("a section the file does not declare must be the shared default")
	}
	if c.Security.RequireChecksum {
		t.Error("security.requireChecksum must default to false")
	}
}

func TestSecuritySetAndUnsetThroughFile(t *testing.T) {
	path := writeConfigFile(t, "proxy:\n  enable: false\n")

	setKey(t, path, "security.requireChecksum", "true")
	c, err := NewConfigWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Security.RequireChecksum {
		t.Error("security.requireChecksum: true was not honored")
	}

	file, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := file.Unset("security.requireChecksum")
	if err != nil || !removed {
		t.Fatalf("Unset = (%v, %v), want (true, nil)", removed, err)
	}
	if err := file.Save(); err != nil {
		t.Fatal(err)
	}
	if got := readConfigFile(t, path); strings.Contains(got, "security") {
		t.Errorf("unsetting the only key left the empty section:\n%s", got)
	}
	c, err = NewConfigWithPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Security != EmptySecurity || c.Security.RequireChecksum {
		t.Errorf("after unset: security = %+v", c.Security)
	}
}

func TestMergeSecurity(t *testing.T) {
	shared := &Config{Security: &Security{RequireChecksum: true}}

	t.Run("user declares nothing: shared wins", func(t *testing.T) {
		user := &Config{Security: EmptySecurity}
		got := Merge(shared, user)
		if !got.Security.RequireChecksum {
			t.Errorf("shared security.requireChecksum was lost: %+v", got.Security)
		}
	})

	t.Run("user declares the section: user wins even when disabling", func(t *testing.T) {
		user := &Config{Security: &Security{RequireChecksum: false}}
		got := Merge(shared, user)
		if got.Security.RequireChecksum {
			t.Errorf("user security.requireChecksum: false was lost: %+v", got.Security)
		}
	})

	t.Run("one side only", func(t *testing.T) {
		if got := Merge(shared, nil); !got.Security.RequireChecksum {
			t.Errorf("shared settings were lost: %+v", got.Security)
		}
		if got := Merge(&Config{}, &Config{}); got.Security != EmptySecurity {
			t.Errorf("empty configs must merge to the defaults: %+v", got)
		}
	})
}

func TestSharedSecurityAppliesOverANewUserConfigFile(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "shared.yaml")
	if err := os.WriteFile(shared, []byte("security:\n  requireChecksum: true\n"), 0644); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(dir, "config.yaml")

	for run := 1; run <= 3; run++ {
		c, err := LoadConfigWithFallback(shared, user)
		if err != nil {
			t.Fatal(err)
		}
		if !c.Security.RequireChecksum {
			t.Errorf("run %d: security.requireChecksum is off, want the shared setting", run)
		}
	}

	setKey(t, user, "security.requireChecksum", "false")
	c, err := LoadConfigWithFallback(shared, user)
	if err != nil {
		t.Fatal(err)
	}
	if c.Security.RequireChecksum {
		t.Error("user's security.requireChecksum: false must win over shared")
	}
}

func TestSecurityRoundTripThroughYAML(t *testing.T) {
	dir := t.TempDir()
	c := *DefaultConfig
	c.Security = &Security{RequireChecksum: true}
	if err := c.SaveConfig(dir); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Security.RequireChecksum {
		t.Errorf("security = %+v", loaded.Security)
	}
}

func TestSecurityMustBeAMapping(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, []byte("security: 5\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewConfigWithPath(file); err == nil {
		t.Error("a security section that is not a mapping must be reported, not replaced by the defaults")
	}
}
