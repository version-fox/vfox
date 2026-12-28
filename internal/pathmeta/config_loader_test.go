/*
 *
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
 *
 */

package pathmeta

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/version-fox/vfox/internal/shared/util"
)

func TestConfigHasToolFollowsConfigPriorityWithoutMigrating(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []struct {
		name, content string
		want          bool
	}{
		{".tool-versions", "alpha 1.0.0\n", true},
		{"vfox.toml", "[tools]\nbeta = \"2.0.0\"\n", false},
		{".vfox.toml", "[tools]\nalpha = \"system\"\n", true},
	} {
		if err := os.WriteFile(filepath.Join(dir, file.name), []byte(file.content), 0644); err != nil {
			t.Fatal(err)
		}
		if got, err := ConfigHasTool(dir, "alpha"); err != nil || got != file.want {
			t.Errorf("after adding %s: got (%v, %v), want (%v, nil)", file.name, got, err, file.want)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte("[tools"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ConfigHasTool(dir, "alpha"); err == nil {
		t.Error("expected an error for malformed .vfox.toml")
	}
}

func TestLoadConfig(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("load from non-existent directory", func(t *testing.T) {
		config, err := LoadConfig(tempDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}
		if config == nil {
			t.Fatal("Expected config to be returned")
		}
		// Path should be set to default (.vfox.toml)
		if config.Path == "" {
			t.Error("Expected config.Path to be set")
		}
		if filepath.Base(config.Path) != ".vfox.toml" {
			t.Errorf("Expected path to end with .vfox.toml, got %s", config.Path)
		}
	})

	t.Run("load from .vfox.toml", func(t *testing.T) {
		// Create .vfox.toml
		tomlPath := filepath.Join(tempDir, ".vfox.toml")
		content := "[tools]\nnodejs = \"21.5.0\"\n"
		if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create .vfox.toml: %v", err)
		}

		config, err := LoadConfig(tempDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}
		if config.Path != tomlPath {
			t.Errorf("Expected path %s, got %s", tomlPath, config.Path)
		}
		version, ok := config.Tools.GetVersion("nodejs")
		if !ok {
			t.Error("Expected nodejs to be found")
		}
		if version != "21.5.0" {
			t.Errorf("Expected version 21.5.0, got %s", version)
		}
	})

	t.Run("load from vfox.toml (fallback)", func(t *testing.T) {
		// Use a unique temp directory
		testDir := t.TempDir()
		// Create vfox.toml
		tomlPath := filepath.Join(testDir, "vfox.toml")
		content := "[tools]\njava = \"21\"\n"
		if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create vfox.toml: %v", err)
		}

		config, err := LoadConfig(testDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}
		if config.Path != tomlPath {
			t.Errorf("Expected path %s, got %s", tomlPath, config.Path)
		}
		version, ok := config.Tools.GetVersion("java")
		if !ok {
			t.Error("Expected java to be found")
		}
		if version != "21" {
			t.Errorf("Expected version 21, got %s", version)
		}
	})

	t.Run("priority: .vfox.toml > vfox.toml", func(t *testing.T) {
		// Create both files
		dotTomlPath := filepath.Join(tempDir, ".vfox.toml")
		tomlPath := filepath.Join(tempDir, "vfox.toml")

		dotContent := "[tools]\nnodejs = \"21.5.0\"\n"
		tomlContent := "[tools]\nnodejs = \"20.0.0\"\n"

		if err := os.WriteFile(dotTomlPath, []byte(dotContent), 0644); err != nil {
			t.Fatalf("Failed to create .vfox.toml: %v", err)
		}
		if err := os.WriteFile(tomlPath, []byte(tomlContent), 0644); err != nil {
			t.Fatalf("Failed to create vfox.toml: %v", err)
		}

		config, err := LoadConfig(tempDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}
		if config.Path != dotTomlPath {
			t.Errorf("Expected path %s (priority), got %s", dotTomlPath, config.Path)
		}
		version, ok := config.Tools.GetVersion("nodejs")
		if !ok {
			t.Error("Expected nodejs to be found")
		}
		if version != "21.5.0" {
			t.Errorf("Expected version 21.5.0 from .vfox.toml, got %s", version)
		}
	})

	t.Run("migrate from .tool-versions", func(t *testing.T) {
		// Create .tool-versions
		toolVersionsPath := filepath.Join(tempDir, ".tool-versions")
		content := "nodejs 21.5.0\njava 21\n"
		if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create .tool-versions: %v", err)
		}

		config, err := LoadConfig(tempDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}

		// Check that config was loaded
		version, ok := config.Tools.GetVersion("nodejs")
		if !ok {
			t.Error("Expected nodejs to be found")
		}
		if version != "21.5.0" {
			t.Errorf("Expected version 21.5.0, got %s", version)
		}

		// Check that .vfox.toml was created
		vfoxTomlPath := filepath.Join(tempDir, ".vfox.toml")
		if !util.FileExists(vfoxTomlPath) {
			t.Error("Expected .vfox.toml to be created")
		}

		// Check that .tool-versions still exists
		if !util.FileExists(toolVersionsPath) {
			t.Error("Expected .tool-versions to still exist")
		}

		// Verify .vfox.toml content
		loadedConfig, err := LoadVfoxToml(vfoxTomlPath)
		if err != nil {
			t.Fatalf("Failed to load migrated .vfox.toml: %v", err)
		}
		if loadedConfig.Path != vfoxTomlPath {
			t.Errorf("Expected path %s, got %s", vfoxTomlPath, loadedConfig.Path)
		}
	})

	t.Run("migrated .tool-versions with a namespaced tool loads again", func(t *testing.T) {
		testDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(testDir, ".tool-versions"), []byte("demo 1.0.0\nnpm:prettier 3.3.3\n"), 0644); err != nil {
			t.Fatalf("Failed to create .tool-versions: %v", err)
		}

		for i := 0; i < 2; i++ {
			config, err := LoadConfig(testDir)
			if err != nil {
				t.Fatalf("LoadConfig call %d: %v", i+1, err)
			}
			if version, ok := config.Tools.GetVersion("npm:prettier"); !ok || version != "3.3.3" {
				t.Errorf("call %d: npm:prettier = %q (%t), want 3.3.3", i+1, version, ok)
			}
		}
	})

	t.Run("read .tool-versions lines with tabs, extra spaces and comments", func(t *testing.T) {
		testDir := t.TempDir()
		content := "# managed by asdf\n" +
			"nodejs 21.5.0\n" +
			"java\t21\n" +
			"erlang  26.2.1\n" +
			"elixir 1.16.0 # pinned for CI\n" +
			"python 3.11.0 2.7.18\n"
		if err := os.WriteFile(filepath.Join(testDir, ".tool-versions"), []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create .tool-versions: %v", err)
		}

		config, err := LoadConfig(testDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}

		expected := map[string]string{
			"nodejs": "21.5.0",
			"java":   "21",
			"erlang": "26.2.1",
			"elixir": "1.16.0",
		}
		for name, want := range expected {
			version, ok := config.Tools.GetVersion(name)
			if !ok || version != want {
				t.Errorf("Expected %s %s, got %q (found: %v)", name, want, version, ok)
			}
		}
		if config.Tools.Len() != len(expected) {
			t.Errorf("Expected %d tools, got %v", len(expected), config.Tools.List())
		}
	})

	t.Run("read .tool-versions with a UTF-8 byte order mark", func(t *testing.T) {
		testDir := t.TempDir()
		content := "\ufeffnodejs 21.5.0\r\njava 21\r\n"
		if err := os.WriteFile(filepath.Join(testDir, ".tool-versions"), []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create .tool-versions: %v", err)
		}

		// The second load reads the .vfox.toml the first one migrated to.
		for _, load := range []string{"first", "second"} {
			config, err := LoadConfig(testDir)
			if err != nil {
				t.Fatalf("%s load: expected no error, got: %v", load, err)
			}
			expected := map[string]string{"nodejs": "21.5.0", "java": "21"}
			for name, want := range expected {
				version, ok := config.Tools.GetVersion(name)
				if !ok || version != want {
					t.Errorf("%s load: expected %s %s, got %q (found: %v)", load, name, want, version, ok)
				}
			}
			if config.Tools.Len() != len(expected) {
				t.Errorf("%s load: expected %d tools, got %q", load, len(expected), config.Tools.List())
			}
		}
	})

	t.Run("migrate from .tool-versions in its order", func(t *testing.T) {
		testDir := t.TempDir()
		content := "nodejs 20.0.0\nerlang 26.2\nelixir 1.16.0\n"
		if err := os.WriteFile(filepath.Join(testDir, ".tool-versions"), []byte(content), 0644); err != nil {
			t.Fatalf("Failed to create .tool-versions: %v", err)
		}
		if _, err := LoadConfig(testDir); err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}

		want := "[tools]\nnodejs = \"20.0.0\"\nerlang = \"26.2\"\nelixir = \"1.16.0\"\n"
		if got, err := os.ReadFile(filepath.Join(testDir, ".vfox.toml")); err != nil || string(got) != want {
			t.Errorf(".vfox.toml = %q (%v), want %q", got, err, want)
		}
	})

	t.Run("save new config", func(t *testing.T) {
		emptyDir := t.TempDir()
		config, err := LoadConfig(emptyDir)
		if err != nil {
			t.Fatalf("Expected no error, got: %v", err)
		}

		// Add a tool and save
		config.SetTool("nodejs", "21.5.0")
		if err := config.Save(); err != nil {
			t.Fatalf("Failed to save config: %v", err)
		}

		// Verify file was created
		expectedPath := filepath.Join(emptyDir, ".vfox.toml")
		if !util.FileExists(expectedPath) {
			t.Errorf("Expected .vfox.toml to be created at %s", expectedPath)
		}

		// Verify content
		loadedConfig, err := LoadVfoxToml(expectedPath)
		if err != nil {
			t.Fatalf("Failed to load saved config: %v", err)
		}
		version, ok := loadedConfig.Tools.GetVersion("nodejs")
		if !ok || version != "21.5.0" {
			t.Errorf("Expected nodejs@21.5.0, got %v", version)
		}
	})
}

func TestDetermineConfigPath(t *testing.T) {
	tempDir := t.TempDir()

	t.Run("default to .vfox.toml when nothing exists", func(t *testing.T) {
		path := DetermineConfigPath(tempDir)
		expected := filepath.Join(tempDir, ".vfox.toml")
		if path != expected {
			t.Errorf("Expected %s, got %s", expected, path)
		}
	})

	t.Run("prefer .vfox.toml if it exists", func(t *testing.T) {
		dotTomlPath := filepath.Join(tempDir, ".vfox.toml")
		if err := os.WriteFile(dotTomlPath, []byte(""), 0644); err != nil {
			t.Fatalf("Failed to create .vfox.toml: %v", err)
		}

		path := DetermineConfigPath(tempDir)
		if path != dotTomlPath {
			t.Errorf("Expected %s, got %s", dotTomlPath, path)
		}
	})

	t.Run("use vfox.toml if only it exists", func(t *testing.T) {
		testDir := t.TempDir()
		// Don't create .vfox.toml
		tomlPath := filepath.Join(testDir, "vfox.toml")
		if err := os.WriteFile(tomlPath, []byte(""), 0644); err != nil {
			t.Fatalf("Failed to create vfox.toml: %v", err)
		}

		path := DetermineConfigPath(testDir)
		if path != tomlPath {
			t.Errorf("Expected %s, got %s", tomlPath, path)
		}
	})
}

// `.tool-versions` is only a source for the config. Reading it, or changing and
// saving the config afterwards, must never write TOML into it (#992).
func TestLoadConfigNeverSavesToToolVersions(t *testing.T) {
	for name, content := range map[string]string{
		"asdf fallback only": "python 3.12.0 3.11.0\n",
		"comment only":       "# managed by asdf\n# python 3.12.0\n",
		"empty":              "",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			toolVersionsPath := filepath.Join(dir, ".tool-versions")
			tomlPath := filepath.Join(dir, ".vfox.toml")
			if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}

			config, err := LoadConfig(dir)
			if err != nil {
				t.Fatalf("LoadConfig() error = %v", err)
			}
			if !config.IsEmpty() {
				t.Fatalf("tools = %v, want none", config.GetAllTools())
			}
			if config.Path != tomlPath {
				t.Errorf("Path = %q, want %q", config.Path, tomlPath)
			}
			if _, err := os.Stat(tomlPath); !os.IsNotExist(err) {
				t.Errorf(".vfox.toml exists after LoadConfig (stat err = %v), want no file", err)
			}
			if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
				t.Errorf(".tool-versions after LoadConfig = %q (%v), want %q", got, err, content)
			}

			config.SetTool("nodejs", "21.5.0")
			if err := config.Save(); err != nil {
				t.Fatalf("Save() error = %v", err)
			}
			if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
				t.Errorf(".tool-versions after Save = %q (%v), want %q", got, err, content)
			}
			if got, err := os.ReadFile(tomlPath); err != nil {
				t.Errorf("reading .vfox.toml after Save: %v", err)
			} else if want := "[tools]\nnodejs = \"21.5.0\"\n"; string(got) != want {
				t.Errorf(".vfox.toml = %q, want %q", got, want)
			}
		})
	}
}

// A normal migration still writes .vfox.toml and leaves .tool-versions as it was.
func TestLoadConfigMigratesAndKeepsToolVersions(t *testing.T) {
	dir := t.TempDir()
	toolVersionsPath := filepath.Join(dir, ".tool-versions")
	tomlPath := filepath.Join(dir, ".vfox.toml")
	content := "# pinned by asdf\nnodejs 21.5.0\npython 3.12.0 3.11.0\n"
	if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if version, ok := config.GetToolVersion("nodejs"); !ok || version != "21.5.0" {
		t.Errorf("nodejs = %q (%t), want 21.5.0", version, ok)
	}
	if config.Path != tomlPath {
		t.Errorf("Path = %q, want %q", config.Path, tomlPath)
	}
	if got, err := os.ReadFile(tomlPath); err != nil || string(got) != "[tools]\nnodejs = \"21.5.0\"\n" {
		t.Errorf("migrated .vfox.toml = %q (%v)", got, err)
	}
	if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
		t.Errorf(".tool-versions after migration = %q (%v), want %q", got, err, content)
	}

	config.SetTool("nodejs", "22.0.0")
	if err := config.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
		t.Errorf(".tool-versions after Save = %q (%v), want %q", got, err, content)
	}
}

// Another command can read the same .tool-versions, and save a selection to the
// .vfox.toml before this one writes the file it made from the .tool-versions.
// LoadConfig then keeps that file and reads it.
func TestLoadConfigKeepsAConfigSavedDuringTheMigration(t *testing.T) {
	dir := t.TempDir()
	tomlPath := filepath.Join(dir, ".vfox.toml")
	if err := os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	saved := "[tools]\nalpha = \"1.0.0\"\ngamma = \"1.0.0\"\n"
	t.Cleanup(func() { renameNew = util.RenameNew })
	renameNew = func(oldPath, newPath string) error {
		if err := os.WriteFile(tomlPath, []byte(saved), 0644); err != nil {
			t.Fatal(err)
		}
		return util.RenameNew(oldPath, newPath)
	}

	config, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if got, err := os.ReadFile(tomlPath); err != nil || string(got) != saved {
		t.Errorf(".vfox.toml = %q (%v), want it as the other command saved it: %q", got, err, saved)
	}
	if version, ok := config.GetToolVersion("gamma"); !ok || version != "1.0.0" {
		t.Errorf("gamma = %q (%t), want the 1.0.0 that the other command saved", version, ok)
	}
	if config.Path != tomlPath {
		t.Errorf("Path = %q, want %q", config.Path, tomlPath)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Errorf("the directory holds %v (%v), want only the two version files", entries, err)
	}
}

// Where the filesystem cannot create the file without the risk of replacing
// another, LoadConfig does not write it. The config still saves to .vfox.toml.
func TestLoadConfigWithoutASafeMigration(t *testing.T) {
	dir := t.TempDir()
	tomlPath := filepath.Join(dir, ".vfox.toml")
	if err := os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { renameNew = util.RenameNew })
	renameNew = func(string, string) error { return errors.ErrUnsupported }

	config, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("the directory holds %v (%v), want only the .tool-versions", entries, err)
	}
	config.SetTool("beta", "2.0.0")
	if err := config.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if got, err := os.ReadFile(tomlPath); err != nil || string(got) != "[tools]\nalpha = \"1.0.0\"\nbeta = \"2.0.0\"\n" {
		t.Errorf(".vfox.toml after Save = %q (%v), want alpha and beta", got, err)
	}
}

// Removing the last tool that .tool-versions selected still has to leave a
// .vfox.toml that records the removal. With no TOML file on disk (as after a
// migration that could not write one), Save writes the empty config instead of
// silently doing nothing (#992).
func TestLoadConfigSavesEmptyTomlAfterRemovingTheLastTool(t *testing.T) {
	dir := t.TempDir()
	toolVersionsPath := filepath.Join(dir, ".tool-versions")
	tomlPath := filepath.Join(dir, ".vfox.toml")
	content := "alpha 1.0.0\n"
	if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	// A migration that could not write .vfox.toml leaves the config loaded
	// from .tool-versions with no TOML file on disk.
	if err := os.Remove(tomlPath); err != nil {
		t.Fatal(err)
	}

	config.RemoveTool("alpha")
	if err := config.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if got, err := os.ReadFile(tomlPath); err != nil || string(got) != "[tools]\n" {
		t.Errorf(".vfox.toml after removing the last tool = %q (%v), want %q", got, err, "[tools]\n")
	}
	if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
		t.Errorf(".tool-versions = %q (%v), want %q", got, err, content)
	}
}

// When .vfox.toml cannot be created, reading .tool-versions still works, but
// saving the changed config fails instead of writing TOML into .tool-versions.
func TestLoadConfigReadOnlyDirLeavesToolVersionsAlone(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop the write here")
	}
	for name, content := range map[string]string{
		"nothing to migrate": "python 3.12.0 3.11.0\n",
		"migration fails":    "nodejs 21.5.0\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			toolVersionsPath := filepath.Join(dir, ".tool-versions")
			tomlPath := filepath.Join(dir, ".vfox.toml")
			if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

			config, err := LoadConfig(dir)
			if err != nil {
				t.Fatalf("LoadConfig() error = %v", err)
			}
			if config.Path != tomlPath {
				t.Errorf("Path = %q, want %q", config.Path, tomlPath)
			}

			config.SetTool("nodejs", "22.0.0")
			if err := config.Save(); err == nil {
				t.Error("Save() succeeded in a read-only directory, want an error")
			}
			if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
				t.Errorf(".tool-versions after failed Save = %q (%v), want %q", got, err, content)
			}
			if _, err := os.Stat(tomlPath); !os.IsNotExist(err) {
				t.Errorf(".vfox.toml exists after failed Save (stat err = %v)", err)
			}
		})
	}

	t.Run("removing the last tool fails", func(t *testing.T) {
		dir := t.TempDir()
		toolVersionsPath := filepath.Join(dir, ".tool-versions")
		tomlPath := filepath.Join(dir, ".vfox.toml")
		content := "alpha 1.0.0\n"
		if err := os.WriteFile(toolVersionsPath, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

		config, err := LoadConfig(dir)
		if err != nil {
			t.Fatalf("LoadConfig() error = %v", err)
		}
		config.RemoveTool("alpha")
		if err := config.Save(); err == nil {
			t.Error("Save() of the removed last tool succeeded in a read-only directory, want an error")
		}
		if got, err := os.ReadFile(toolVersionsPath); err != nil || string(got) != content {
			t.Errorf(".tool-versions after failed Save = %q (%v), want %q", got, err, content)
		}
		if _, err := os.Stat(tomlPath); !os.IsNotExist(err) {
			t.Errorf(".vfox.toml exists after failed Save (stat err = %v)", err)
		}
	})
}
