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
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLoadVfoxToml_NotExists(t *testing.T) {
	// Test loading a non-existent file
	config, err := LoadVfoxToml("/nonexistent/path/vfox.toml")
	if err != nil {
		t.Fatalf("expected no error for non-existent file, got: %v", err)
	}

	if config == nil {
		t.Fatal("expected config to be returned")
	}

	if len(config.Tools) != 0 {
		t.Fatalf("expected empty tools map, got %d tools", len(config.Tools))
	}
}

func TestLoadVfoxToml_ModTime(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vfox.toml")
	if err := os.WriteFile(path, []byte("[tools]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// whole seconds, as file systems such as NTFS keep times in 100 ns steps
	mtime := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}

	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.ModTime != mtime.UnixNano() {
		t.Errorf("ModTime = %d, want %d", config.ModTime, mtime.UnixNano())
	}

	missing, err := LoadVfoxToml(filepath.Join(dir, "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if missing.ModTime != 0 {
		t.Errorf("ModTime of a missing file = %d, want 0", missing.ModTime)
	}
}

func TestLoadVfoxToml_SimpleFormat(t *testing.T) {
	// Create a temporary TOML file
	tmpDir := t.TempDir()
	tomlPath := filepath.Join(tmpDir, "vfox.toml")

	content := `[tools]
nodejs = "21.5.1"
python = "3.11.0"
`

	if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	// Load the file
	config, err := LoadVfoxToml(tomlPath)
	if err != nil {
		t.Fatalf("failed to load vfox.toml: %v", err)
	}

	// Verify tools
	if len(config.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(config.Tools))
	}

	// Check nodejs
	nodeVersion, ok := config.GetToolVersion("nodejs")
	if !ok {
		t.Fatal("nodejs tool not found")
	}
	if nodeVersion != "21.5.1" {
		t.Errorf("expected nodejs version 21.5.1, got %s", nodeVersion)
	}

	// Check python
	pythonVersion, ok := config.GetToolVersion("python")
	if !ok {
		t.Fatal("python tool not found")
	}
	if pythonVersion != "3.11.0" {
		t.Errorf("expected python version 3.11.0, got %s", pythonVersion)
	}
}

func TestLoadVfoxToml_ComplexFormat(t *testing.T) {
	// Create a temporary TOML file with complex format
	tmpDir := t.TempDir()
	tomlPath := filepath.Join(tmpDir, "vfox.toml")

	content := `[tools]
java = { version = "21", vendor = "openjdk", flag = true }
go = { version = "1.21.5", experimental = false }
`

	if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	// Load the file
	config, err := LoadVfoxToml(tomlPath)
	if err != nil {
		t.Fatalf("failed to load vfox.toml: %v", err)
	}

	// Verify java
	javaConfig, ok := config.GetToolConfig("java")
	if !ok {
		t.Fatal("java tool not found")
	}
	if javaConfig.Version != "21" {
		t.Errorf("expected java version 21, got %s", javaConfig.Version)
	}
	if javaConfig.Attr["vendor"] != "openjdk" {
		t.Errorf("expected java vendor openjdk, got %s", javaConfig.Attr["vendor"])
	}
	if javaConfig.Attr["flag"] != "true" {
		t.Errorf("expected java flag true, got %s", javaConfig.Attr["flag"])
	}

	// Verify go
	goConfig, ok := config.GetToolConfig("go")
	if !ok {
		t.Fatal("go tool not found")
	}
	if goConfig.Version != "1.21.5" {
		t.Errorf("expected go version 1.21.5, got %s", goConfig.Version)
	}
	if goConfig.Attr["experimental"] != "false" {
		t.Errorf("expected go experimental false, got %s", goConfig.Attr["experimental"])
	}
}

func TestLoadVfoxToml_MixedFormat(t *testing.T) {
	// Create a temporary TOML file with mixed formats
	tmpDir := t.TempDir()
	tomlPath := filepath.Join(tmpDir, "vfox.toml")

	content := `[tools]
nodejs = "21.5.1"
java = { version = "21", vendor = "openjdk" }
python = "3.11.0"
rust = { version = "1.75.0", nightly = false }
`

	if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	// Load the file
	config, err := LoadVfoxToml(tomlPath)
	if err != nil {
		t.Fatalf("failed to load vfox.toml: %v", err)
	}

	// Verify all tools
	if len(config.Tools) != 4 {
		t.Fatalf("expected 4 tools, got %d", len(config.Tools))
	}

	// Check simple format tools
	nodeVersion, _ := config.GetToolVersion("nodejs")
	if nodeVersion != "21.5.1" {
		t.Errorf("expected nodejs version 21.5.1, got %s", nodeVersion)
	}

	pythonVersion, _ := config.GetToolVersion("python")
	if pythonVersion != "3.11.0" {
		t.Errorf("expected python version 3.11.0, got %s", pythonVersion)
	}

	// Check complex format tools
	javaConfig, _ := config.GetToolConfig("java")
	javaVersion := javaConfig.Version
	javaAttrs := javaConfig.Attr
	if javaVersion != "21" {
		t.Errorf("expected java version 21, got %s", javaVersion)
	}
	if javaAttrs["vendor"] != "openjdk" {
		t.Errorf("expected java vendor openjdk, got %s", javaAttrs["vendor"])
	}

	rustConfgi, _ := config.GetToolConfig("rust")
	rustVersion := rustConfgi.Version
	rustAttrs := rustConfgi.Attr
	if rustVersion != "1.75.0" {
		t.Errorf("expected rust version 1.75.0, got %s", rustVersion)
	}
	if rustAttrs["nightly"] != "false" {
		t.Errorf("expected rust nightly false, got %s", rustAttrs["nightly"])
	}
}

// A table without a version names no version: its version is blank, as an
// empty version string is, and the attributes it has are still read.
func TestLoadVfoxToml_TableWithoutVersionIsBlank(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".vfox.toml")
	if err := os.WriteFile(path, []byte("[tools]\nalpha = { vendor = \"acme\" }\n"), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	alpha, ok := config.GetToolConfig("alpha")
	if !ok {
		t.Fatal("alpha not found")
	}
	if alpha.Version != "" {
		t.Errorf("alpha version = %q, want blank (no version configured)", alpha.Version)
	}
	if alpha.Attr["vendor"] != "acme" {
		t.Errorf("alpha vendor = %q, want acme", alpha.Attr["vendor"])
	}
	if version, ok := config.GetToolVersion("alpha"); !ok || version != "" {
		t.Errorf("GetToolVersion(alpha) = %q, %v; want \"\", true", version, ok)
	}
}

func TestVfoxToml_Save(t *testing.T) {
	// Create a config
	config := NewVfoxToml()
	config.SetTool("nodejs", "21.5.1")
	config.SetToolWithAttr("java", "21", map[string]string{"vendor": "openjdk", "flag": "true"})
	config.SetTool("python", "3.11.0")

	// Save to temp file
	tmpDir := t.TempDir()
	tomlPath := filepath.Join(tmpDir, "vfox.toml")

	if err := config.SaveToPath(tomlPath); err != nil {
		t.Fatalf("failed to save vfox.toml: %v", err)
	}

	// Read the file
	data, err := os.ReadFile(tomlPath)
	if err != nil {
		t.Fatalf("failed to read saved file: %v", err)
	}

	content := string(data)

	// Verify the format
	if !strings.Contains(content, "[tools]") {
		t.Error("expected [tools] section")
	}

	if !strings.Contains(content, `nodejs = "21.5.1"`) {
		t.Error("expected nodejs = \"21.5.1\"")
	}

	// Check that java uses inline format
	if !strings.Contains(content, `java = {version = "21",`) {
		t.Error("expected java to use inline table format")
	}

	if !strings.Contains(content, `vendor = "openjdk"`) {
		t.Error("expected vendor = \"openjdk\"")
	}

	if !strings.Contains(content, `flag = true`) {
		t.Error("expected flag = true")
	}

	if !strings.Contains(content, `python = "3.11.0"`) {
		t.Error("expected python = \"3.11.0\"")
	}
}

func TestVfoxToml_RoundTrip(t *testing.T) {
	// Create a config
	original := NewVfoxToml()
	original.SetTool("nodejs", "21.5.1")
	original.SetToolWithAttr("java", "21", Attr{"vendor": "openjdk", "flag": "true"})
	original.SetToolWithAttr("go", "1.21.5", Attr{"experimental": "false"})
	original.SetTool("python", "3.11.0")

	// Save to temp file
	tmpDir := t.TempDir()
	tomlPath := filepath.Join(tmpDir, "vfox.toml")

	if err := original.SaveToPath(tomlPath); err != nil {
		t.Fatalf("failed to save: %v", err)
	}

	// Load the file
	loaded, err := LoadVfoxToml(tomlPath)
	if err != nil {
		t.Fatalf("failed to load: %v", err)
	}

	// Verify all tools are preserved
	originalTools := original.GetAllTools()
	loadedTools := loaded.GetAllTools()

	if len(originalTools) != len(loadedTools) {
		t.Fatalf("tool count mismatch: %d vs %d", len(originalTools), len(loadedTools))
	}

	for name, version := range originalTools {
		loadedVersion, ok := loaded.GetToolVersion(name)
		if !ok {
			t.Errorf("tool %s not found in loaded config", name)
			continue
		}
		if loadedVersion != version {
			t.Errorf("tool %s version mismatch: %s vs %s", name, version, loadedVersion)
		}
	}

	// Verify attributes for tools with attributes
	javaConfig, _ := loaded.GetToolConfig("java")
	javaVersion := javaConfig.Version
	javaAttrs := javaConfig.Attr
	if javaVersion != "21" {
		t.Errorf("java version mismatch: expected 21, got %s", javaVersion)
	}
	if javaAttrs["vendor"] != "openjdk" {
		t.Errorf("java vendor mismatch: expected openjdk, got %s", javaAttrs["vendor"])
	}
	if javaAttrs["flag"] != "true" {
		t.Errorf("java flag mismatch: expected true, got %s", javaAttrs["flag"])
	}

	goConfig, _ := loaded.GetToolConfig("go")
	goVersion := goConfig.Version
	goAttrs := goConfig.Attr
	if goVersion != "1.21.5" {
		t.Errorf("go version mismatch: expected 1.21.5, got %s", goVersion)
	}
	if goAttrs["experimental"] != "false" {
		t.Errorf("go experimental mismatch: expected false, got %s", goAttrs["experimental"])
	}

	// Verify simple tools have no attributes
	nodeConfig, _ := loaded.GetToolConfig("nodejs")
	nodeAttrs := nodeConfig.Attr
	if len(nodeAttrs) != 0 {
		t.Errorf("nodejs should have no attributes, got %d", len(nodeAttrs))
	}
}

func TestVfoxToml_SetTool(t *testing.T) {
	config := NewVfoxToml()

	// Set tool without attributes
	config.SetTool("nodejs", "21.5.1")

	tc, ok := config.GetToolConfig("nodejs")
	version := tc.Version
	attrs := tc.Attr
	if !ok {
		t.Fatal("tool not found after SetTool")
	}
	if version != "21.5.1" {
		t.Errorf("expected version 21.5.1, got %s", version)
	}
	if len(attrs) != 0 {
		t.Errorf("expected no attributes, got %d", len(attrs))
	}

	// Set tool with attributes
	config.SetToolWithAttr("java", "21", Attr{"vendor": "openjdk"})

	tc, ok = config.GetToolConfig("java")
	version = tc.Version
	attrs = tc.Attr
	if !ok {
		t.Fatal("tool not found after SetTool")
	}
	if version != "21" {
		t.Errorf("expected version 21, got %s", version)
	}
	if attrs["vendor"] != "openjdk" {
		t.Errorf("expected vendor openjdk, got %s", attrs["vendor"])
	}

	// Update existing tool
	config.SetTool("nodejs", "22.0.0")

	version, _ = config.GetToolVersion("nodejs")
	if version != "22.0.0" {
		t.Errorf("expected updated version 22.0.0, got %s", version)
	}
}

func TestVfoxToml_RemoveTool(t *testing.T) {
	config := NewVfoxToml()
	config.SetTool("nodejs", "21.5.1")
	config.SetTool("java", "21")

	if len(config.Tools) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(config.Tools))
	}

	// Remove a tool
	config.RemoveTool("nodejs")

	if len(config.Tools) != 1 {
		t.Fatalf("expected 1 tool after removal, got %d", len(config.Tools))
	}

	_, ok := config.GetToolVersion("nodejs")
	if ok {
		t.Error("nodejs should not exist after removal")
	}

	_, ok = config.GetToolVersion("java")
	if !ok {
		t.Error("java should still exist")
	}
}

func TestVfoxToml_GetAllTools(t *testing.T) {
	config := NewVfoxToml()
	config.SetTool("nodejs", "21.5.1")
	config.SetToolWithAttr("java", "21", map[string]string{"vendor": "openjdk"})
	config.SetTool("python", "3.11.0")

	allTools := config.GetAllTools()

	if len(allTools) != 3 {
		t.Fatalf("expected 3 tools, got %d", len(allTools))
	}

	if allTools["nodejs"] != "21.5.1" {
		t.Errorf("expected nodejs version 21.5.1, got %s", allTools["nodejs"])
	}

	if allTools["java"] != "21" {
		t.Errorf("expected java version 21, got %s", allTools["java"])
	}

	if allTools["python"] != "3.11.0" {
		t.Errorf("expected python version 3.11.0, got %s", allTools["python"])
	}
}

func TestVfoxToml_MarshalTOML(t *testing.T) {
	config := NewVfoxToml()
	config.SetToolWithAttr("nodejs", "21.5.1", nil)
	config.SetToolWithAttr("java", "21", map[string]string{"vendor": "openjdk", "flag": "true"})
	config.SetToolWithAttr("python", "3.11.0", nil)
	config.SetToolWithAttr("rust", "1.75.0", map[string]string{"nightly": "false"})

	data, err := config.MarshalTOML()
	if err != nil {
		t.Fatalf("failed to marshal: %v", err)
	}

	content := string(data)

	// Verify structure
	lines := strings.Split(content, "\n")

	// First line should be [tools]
	if !strings.HasPrefix(lines[0], "[tools]") {
		t.Errorf("first line should be [tools], got: %s", lines[0])
	}

	// Verify simple format tools
	if !strings.Contains(content, `nodejs = "21.5.1"`) {
		t.Error("expected nodejs simple format")
	}

	if !strings.Contains(content, `python = "3.11.0"`) {
		t.Error("expected python simple format")
	}

	// Verify inline table format
	if !strings.Contains(content, `java = {version = "21",`) {
		t.Error("expected java inline table format")
	}

	if !strings.Contains(content, `vendor = "openjdk"`) {
		t.Error("expected vendor attribute")
	}

	if !strings.Contains(content, `flag = true`) {
		t.Error("expected flag attribute")
	}

	if !strings.Contains(content, `rust = {version = "1.75.0",`) {
		t.Error("expected rust inline table format")
	}

	if !strings.Contains(content, `nightly = false`) {
		t.Error("expected nightly attribute")
	}
}

func TestToolConfig_MarshalInline(t *testing.T) {
	tests := []struct {
		name     string
		config   *ToolConfig
		expected string
	}{
		{
			name:     "simple format",
			config:   &ToolConfig{Version: "21.5.1", Attr: make(Attr)},
			expected: `"21.5.1"`,
		},
		{
			name: "complex format with string attribute",
			config: &ToolConfig{
				Version: "21",
				Attr:    Attr{"vendor": "openjdk"},
			},
			expected: `{version = "21", vendor = "openjdk"}`,
		},
		{
			name: "complex format with boolean attribute",
			config: &ToolConfig{
				Version: "21",
				Attr:    Attr{"flag": "true"},
			},
			expected: `{version = "21", flag = true}`,
		},
		{
			name: "complex format with integer attribute",
			config: &ToolConfig{
				Version: "1.21.5",
				Attr:    Attr{"port": "8080"},
			},
			expected: `{version = "1.21.5", port = 8080}`,
		},
		{
			name: "complex format with multiple attributes",
			config: &ToolConfig{
				Version: "21",
				Attr:    Attr{"vendor": "openjdk", "flag": "true"},
			},
			expected: `{version = "21", flag = true, vendor = "openjdk"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.config.MarshalInline()
			if result != tt.expected {
				t.Errorf("MarshalInline() = %s, want %s", result, tt.expected)
			}
		})
	}
}

// String attributes that merely look like numbers must survive a save and
// reload unchanged, and must never produce a file that cannot be parsed.
func TestVfoxToml_StringAttrRoundTrip(t *testing.T) {
	values := []string{"17.0", "1.50", "007", "1e3", "1_000", "+5", "nan", "inf", "21", "true", "openjdk"}
	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			dir := t.TempDir()
			config := NewVfoxToml()
			config.SetToolWithAttr("java", "21", Attr{"dist": value})
			if err := config.SaveTo(dir); err != nil {
				t.Fatalf("SaveTo() error: %v", err)
			}

			loaded, err := LoadVfoxToml(DetermineConfigPath(dir))
			if err != nil {
				t.Fatalf("LoadVfoxToml() error: %v", err)
			}
			tool, ok := loaded.GetToolConfig("java")
			if !ok {
				t.Fatal("java not found after reload")
			}
			if got := tool.Attr["dist"]; got != value {
				t.Errorf("dist = %q after round trip, want %q", got, value)
			}
		})
	}
}

// A version that TOML reads as something other than a string is refused, as it is
// in the simple format: 1.10 cannot be recovered from the float it is parsed to.
func TestLoadVfoxToml_TableVersionMustBeAString(t *testing.T) {
	tests := map[string]struct{ version, wantType string }{
		"integer": {"21", "int64"},
		"float":   {"1.10", "float64"},
		"boolean": {"true", "bool"},
		"date":    {"2026-12-22", "time.Time"},
		"array":   {`["21"]`, "[]interface {}"},
		"table":   {`{ major = "21" }`, "map[string]interface {}"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".vfox.toml")
			content := "[tools]\nalpha = { version = " + tt.version + ", vendor = \"demo\" }\n"
			if err := os.WriteFile(path, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := LoadVfoxToml(path)
			if err == nil {
				t.Fatalf("LoadVfoxToml() accepted version = %s", tt.version)
			}
			want := "failed to unmarshal tool alpha: version must be a string, not " + tt.wantType
			if !strings.Contains(err.Error(), want) {
				t.Errorf("LoadVfoxToml() error = %q, want it to contain %q", err, want)
			}
		})
	}
}

func TestVfoxToml_QuotedAttrKeyRoundTrip(t *testing.T) {
	for _, key := range []string{"vendor.id", "vendor name"} {
		t.Run(key, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".vfox.toml")
			content := "[tools]\njava = { version = \"21\", \"" + key + "\" = \"temurin\" }\n"
			if err := os.WriteFile(path, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}
			config, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatalf("load original config: %v", err)
			}
			if err := config.Save(); err != nil {
				t.Fatalf("save config: %v", err)
			}
			loaded, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatalf("reload saved config: %v", err)
			}
			tool, ok := loaded.GetToolConfig("java")
			if !ok {
				t.Fatal("java not found after reload")
			}
			if got := tool.Attr[key]; got != "temurin" {
				t.Errorf("attribute %q = %q after reload, want temurin", key, got)
			}
		})
	}
}

// Control characters (such as BEL, VT, SOH, DEL) in versions or attributes must
// be written with valid TOML 1.0 escapes so saved files reload cleanly.
func TestVfoxToml_ControlCharRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	initial := "[tools]\n" +
		"java = { version = \"21\", vendor = \"a\\U00000007b\", note = \"x\\u0001\\u007Fy\" }\n" +
		"nodejs = \"21\\U0000000B\"\n"
	if err := os.WriteFile(path, []byte(initial), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatalf("initial LoadVfoxToml() error: %v", err)
	}
	if err := config.Save(); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, goOnly := range []string{`\a`, `\v`, `\x`} {
		if strings.Contains(string(saved), goOnly) {
			t.Errorf("saved .vfox.toml contains non-TOML-1.0 escape %q:\n%s", goOnly, saved)
		}
	}

	reloaded, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatalf("LoadVfoxToml() after Save() error: %v", err)
	}
	nodeVer, ok := reloaded.GetToolVersion("nodejs")
	if !ok || nodeVer != "21\x0b" {
		t.Errorf("nodejs version = %q (%t), want %q", nodeVer, ok, "21\x0b")
	}
	javaCfg, ok := reloaded.GetToolConfig("java")
	if !ok {
		t.Fatal("java not found after reload")
	}
	if javaCfg.Attr["vendor"] != "a\x07b" {
		t.Errorf("java vendor = %q, want %q", javaCfg.Attr["vendor"], "a\x07b")
	}
	if javaCfg.Attr["note"] != "x\x01\x7fy" {
		t.Errorf("java note = %q, want %q", javaCfg.Attr["note"], "x\x01\x7fy")
	}
}

func TestVfoxToml_ToolNameRoundTrip(t *testing.T) {
	for _, name := range []string{"vendor.id", "my tool", "npm:prettier"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".vfox.toml")
			config := NewVfoxToml()
			config.Tools = Tools{name: &ToolConfig{Version: "1.0.0"}}
			if err := config.SaveToPath(path); err != nil {
				t.Fatalf("save config: %v", err)
			}
			loaded, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatalf("reload saved config: %v", err)
			}
			if version, ok := loaded.GetToolVersion(name); !ok || version != "1.0.0" {
				t.Errorf("tool %q = %q (%t) after reload, want 1.0.0", name, version, ok)
			}
			if len(loaded.Tools) != 1 {
				t.Errorf("got %d tools after reload, want 1", len(loaded.Tools))
			}
		})
	}
}

// SDK names are not case-sensitive: a plugin is looked up by the lower-cased
// name, so a version file may spell one as it likes.
func TestToolNamesAreNotCaseSensitive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".vfox.toml")
	if err := os.WriteFile(path, []byte("[tools]\nNodeJS = \"20.0.0\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	config, err := LoadVfoxToml(path)
	if err != nil {
		t.Fatal(err)
	}
	if version, ok := config.GetToolVersion("nodejs"); !ok || version != "20.0.0" {
		t.Errorf("GetToolVersion(nodejs) = %q, %t", version, ok)
	}
	// Setting the tool changes the entry the file has, in the file's spelling.
	config.SetTool("nodejs", "22.0.0")
	if got := config.GetAllTools(); len(got) != 1 || got["NodeJS"] != "22.0.0" {
		t.Errorf("tools after SetTool = %v", got)
	}
	config.SetToolWithAttr("NODEJS", "23.0.0", Attr{"dist": "x"})
	if got, ok := config.GetToolConfig("nodejs"); !ok || got.Version != "23.0.0" || got.Attr["dist"] != "x" || config.Tools.Len() != 1 {
		t.Errorf("tools after SetToolWithAttr = %v", config.GetAllTools())
	}
	config.RemoveTool("nodejs")
	if !config.IsEmpty() {
		t.Errorf("tools after RemoveTool = %v", config.GetAllTools())
	}
}

// A file can name one SDK in several spellings: `vfox use` used to add its
// lower-case name next to a capitalized one. Every lookup then answers with the
// same entry, the lower-case one if there is one, else the first in sorted
// order, and both stay in the file until the tool is set or removed.
func TestSeveralSpellingsOfOneTool(t *testing.T) {
	for name, tt := range map[string]struct {
		content, counts, version string
	}{
		"lower case counts":              {"[tools]\nNodeJS = \"1\"\nnodejs = \"2\"\nNODEJS = \"3\"\n", "nodejs", "2"},
		"else the first in sorted order": {"[tools]\nNodejs = \"1\"\nNODEJS = \"3\"\n", "NODEJS", "3"},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".vfox.toml")
			if err := os.WriteFile(path, []byte(tt.content), 0644); err != nil {
				t.Fatal(err)
			}
			config, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatal(err)
			}
			entries := config.Tools.Len()
			if entries < 2 {
				t.Fatalf("tools = %v, want every spelling kept", config.GetAllTools())
			}
			for _, spelling := range []string{"nodejs", "Nodejs", "NodeJS", "NODEJS"} {
				if version, ok := config.GetToolVersion(spelling); !ok || version != tt.version {
					t.Errorf("GetToolVersion(%s) = %q, %t, want %q", spelling, version, ok, tt.version)
				}
			}
			config.SetTool("nodejs", "9")
			if got := config.GetAllTools(); len(got) != 1 || got[tt.counts] != "9" {
				t.Errorf("tools after SetTool = %v, want only %s = 9", got, tt.counts)
			}

			config, err = LoadVfoxToml(path)
			if err != nil {
				t.Fatal(err)
			}
			config.RemoveTool("nodejs")
			if !config.IsEmpty() {
				t.Errorf("tools after RemoveTool = %v", config.GetAllTools())
			}
		})
	}

	// .tool-versions keeps its lines the same way, whatever their order.
	for _, content := range []string{"NodeJS 1\nnodejs 2\n", "nodejs 2\nNodeJS 1\n"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		config, err := LoadConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		if version, ok := config.GetToolVersion("NodeJS"); !ok || version != "2" || config.Tools.Len() != 2 {
			t.Errorf("%q: GetToolVersion = %q, %t, tools = %v", content, version, ok, config.GetAllTools())
		}
	}
}

func TestLoadVfoxToml_RejectsDeeplyNestedFile(t *testing.T) {
	// 8000 nested inline tables take seconds for the TOML decoder, so the file is refused before it.
	depth := 8000
	content := "[tools]\nx = " + strings.Repeat("{a=", depth) + "1" + strings.Repeat("}", depth) + "\n"
	tomlPath := filepath.Join(t.TempDir(), ".vfox.toml")
	if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	start := time.Now()
	_, err := LoadVfoxToml(tomlPath)
	if err == nil {
		t.Fatal("expected an error for a deeply nested file")
	}
	if !strings.Contains(err.Error(), "failed to parse vfox.toml") || !strings.Contains(err.Error(), "nested deeper than") {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("the file should be refused at once, took %v", elapsed)
	}
}

func TestLoadVfoxToml_RejectsOversizedFile(t *testing.T) {
	content := "[tools]\nnodejs = \"21.5.1\"\n# " + strings.Repeat("x", maxVfoxTomlSize) + "\n"
	tomlPath := filepath.Join(t.TempDir(), ".vfox.toml")
	if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	_, err := LoadVfoxToml(tomlPath)
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("expected a size error, got: %v", err)
	}
}

func TestCheckVfoxTomlLimits(t *testing.T) {
	deep := strings.Repeat("[", maxVfoxTomlDepth+1)
	limit := strings.Repeat("[", maxVfoxTomlDepth) + strings.Repeat("]", maxVfoxTomlDepth)
	tests := []struct {
		name    string
		content string
		wantErr bool
	}{
		{"simple tools", "[tools]\nnodejs = \"21.5.1\"\n", false},
		{"inline table", "[tools]\njava = { version = \"21\", vendor = \"openjdk\" }\n", false},
		{"nested at the limit", "x = " + limit + "\n", false},
		{"nested over the limit", "x = " + deep + "\n", true},
		{"nested inline tables over the limit", "x = " + strings.Repeat("{a=", maxVfoxTomlDepth+1) + "1\n", true},
		{"brackets in a basic string", "x = \"" + deep + "\"\n", false},
		{"brackets in a literal string", "x = '" + deep + "'\n", false},
		{"brackets in an escaped string", "x = \"a\\\"" + deep + "\"\n", false},
		{"brackets in a multi-line string", "x = \"\"\"\n" + deep + "\n\"\"\"\n", false},
		{"brackets in a multi-line literal string", "x = '''\n" + deep + "\n'''\n", false},
		{"brackets in a comment", "# " + deep + "\nx = 1\n", false},
		{"nesting after a multi-line string", "x = \"\"\"a\"\"\"\ny = " + deep + "\n", true},
		{"multi-line string ending in quotes", "x = \"\"\"a\"\"\"\"\ny = " + deep + "\n", true},
		{"nesting after a comment", "# c\ny = " + deep + "\n", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkVfoxTomlLimits([]byte(tt.content))
			if (err != nil) != tt.wantErr {
				t.Fatalf("checkVfoxTomlLimits() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestCheckVfoxTomlLimits_DottedKeysAndHeaders(t *testing.T) {
	dotted := func(parts int) string { return strings.TrimSuffix(strings.Repeat("a.", parts), ".") }
	longString := strings.Repeat("a.", maxVfoxTomlDepth+5)
	tests := []struct {
		name    string
		content string
		wantErr bool
	}{
		{"key with 32 parts", "[tools]\n" + dotted(maxVfoxTomlDepth) + " = 1\n", false},
		{"key with 33 parts", "[tools]\n" + dotted(maxVfoxTomlDepth+1) + " = 1\n", true},
		{"header with 32 parts", "[" + dotted(maxVfoxTomlDepth) + "]\nx = 1\n", false},
		{"header with 33 parts", "[" + dotted(maxVfoxTomlDepth+1) + "]\nx = 1\n", true},
		{"array of tables header with 33 parts", "[[" + dotted(maxVfoxTomlDepth+1) + "]]\n", true},
		{"dotted key in an inline table", "x = { " + dotted(maxVfoxTomlDepth+1) + " = 1 }\n", true},
		{"dots in a basic string", "x = \"" + longString + "\"\n", false},
		{"dots in a literal string", "x = '" + longString + "'\n", false},
		{"dots in a multi-line string", "x = \"\"\"\n" + longString + "\n\"\"\"\n", false},
		{"dots in a quoted key", "\"" + longString + "\" = 1\n", false},
		{"dots in a quoted key in a header", "['" + longString + "']\nx = 1\n", false},
		{"dots in a comment", "# " + longString + "\nx = 1\n", false},
		{"dotted keys on separate lines", strings.Repeat(dotted(20)+" = 1\n", 3), false},
		{"dotted key after a comment", "# c\n" + dotted(maxVfoxTomlDepth+1) + " = 1\n", true},
		{"dotted keys separated by commas", "x = [" + strings.Repeat(dotted(20)+", ", 3) + "1]\n", false},
		{"32-part key followed by a float value", "[tools]\n" + dotted(maxVfoxTomlDepth) + " = 1.5\n", false},
		{"32-part key on the line after a float value", "x = 1.5\n" + dotted(maxVfoxTomlDepth) + " = 1\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkVfoxTomlLimits([]byte(tt.content))
			if (err != nil) != tt.wantErr {
				t.Fatalf("checkVfoxTomlLimits() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestLoadVfoxToml_SizeLimit(t *testing.T) {
	prefix := "[tools]\nnodejs = \"21.5.1\"\n#"
	for _, tt := range []struct {
		name    string
		size    int
		wantErr bool
	}{
		{"exactly the limit", maxVfoxTomlSize, false},
		{"one byte more", maxVfoxTomlSize + 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := prefix + strings.Repeat("x", tt.size-len(prefix))
			if len(content) != tt.size {
				t.Fatalf("bad test content length %d", len(content))
			}
			tomlPath := filepath.Join(t.TempDir(), ".vfox.toml")
			if err := os.WriteFile(tomlPath, []byte(content), 0644); err != nil {
				t.Fatalf("failed to write test file: %v", err)
			}
			_, err := LoadVfoxToml(tomlPath)
			if (err != nil) != tt.wantErr {
				t.Fatalf("LoadVfoxToml() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Saving a .vfox.toml that was read from a file changes only the lines of the
// tools that were set or removed. A new tool goes after the last tool of
// [tools], and every other line stays as it was written.
func TestVfoxToml_SaveKeepsTheFileAsWritten(t *testing.T) {
	for name, tt := range map[string]struct {
		content string
		change  func(*VfoxToml)
		want    string
	}{
		"a changed tool keeps its key, spacing and comment": {
			content: "[tools]\n# the API server\n  \"NodeJS\"  =  \"20.0.0\"   # LTS\nerlang = \"26.2\"\n",
			change:  func(v *VfoxToml) { v.SetTool("nodejs", "22.0.0") },
			want:    "[tools]\n# the API server\n  \"NodeJS\"  =  \"22.0.0\"   # LTS\nerlang = \"26.2\"\n",
		},
		"inline tables of other tools stay as written": {
			content: "[tools]\njava = { version = \"21\", vendor = \"openjdk\" } # JDK\nnodejs = \"20.0.0\"\n",
			change:  func(v *VfoxToml) { v.SetTool("nodejs", "22.0.0") },
			want:    "[tools]\njava = { version = \"21\", vendor = \"openjdk\" } # JDK\nnodejs = \"22.0.0\"\n",
		},
		"a changed inline table keeps its spacing": {
			content: "[tools]\njava = { version = \"21\", vendor = \"openjdk\" } # JDK\n",
			change:  func(v *VfoxToml) { v.SetToolWithAttr("java", "22", Attr{"vendor": "openjdk"}) },
			want:    "[tools]\njava = { version = \"22\", vendor = \"openjdk\" } # JDK\n",
		},
		"a new tool goes after the last tool of [tools]": {
			content: "[tools]\nnodejs = \"20.0.0\"\n\n# not a tool\n[other]\nkey = \"value\"\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\nnodejs = \"20.0.0\"\nalpha = \"1.0.0\"\n\n# not a tool\n[other]\nkey = \"value\"\n",
		},
		"a removed tool takes only its own lines": {
			content: "[tools]\nNodeJS = \"1\"\n# kept\nnodejs = \"2\"\nerlang = \"26.2\"\n",
			change:  func(v *VfoxToml) { v.RemoveTool("nodejs") },
			want:    "[tools]\n# kept\nerlang = \"26.2\"\n",
		},
		"no newline at the end": {
			content: "[tools]\nnodejs = \"20.0.0\"",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\nnodejs = \"20.0.0\"\nalpha = \"1.0.0\"\n",
		},
		"no newline at the end, after a removed tool": {
			content: "[tools]\nnodejs = \"20.0.0\"\nerlang = \"26.2\"",
			change: func(v *VfoxToml) {
				v.RemoveTool("erlang")
				v.SetTool("alpha", "1.0.0")
			},
			want: "[tools]\nnodejs = \"20.0.0\"\nalpha = \"1.0.0\"\n",
		},
		"CRLF line endings": {
			content: "[tools]\r\nnodejs = \"20.0.0\"\r\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\r\nnodejs = \"20.0.0\"\r\nalpha = \"1.0.0\"\r\n",
		},
		"no [tools] table yet": {
			content: "# project tools\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "# project tools\n[tools]\nalpha = \"1.0.0\"\n",
		},
		"a tool in a table of its own is written anew": {
			content: "[tools.java]\nversion = \"21\"\n",
			change:  func(v *VfoxToml) { v.SetTool("nodejs", "20.0.0") },
			want:    "[tools]\njava = \"21\"\nnodejs = \"20.0.0\"\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".vfox.toml")
			if err := os.WriteFile(path, []byte(tt.content), 0644); err != nil {
				t.Fatal(err)
			}
			config, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatal(err)
			}
			tt.change(config)
			if err := config.Save(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.want {
				t.Errorf("saved %q, want %q", data, tt.want)
			}
		})
	}
}

// Saving never leaves a file that does not parse or that holds other tools:
// a byte order mark, a tools key outside a [tools] table and lines that start
// inside a multiline string or array are handled, and anything editTools gets
// wrong makes the file be written anew.
func TestVfoxToml_SaveKeepsTheFileValid(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for name, tt := range map[string]struct {
		content string
		change  func(*VfoxToml)
		want    string
	}{
		"a byte order mark before an empty [tools]": {
			content: bom + "[tools]\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    bom + "[tools]\nalpha = \"1.0.0\"\n",
		},
		"a byte order mark before [tools] with tools": {
			content: bom + "[tools]\n# pinned\nnodejs = \"20.0.0\"\nerlang = \"26.2\"\n",
			change:  func(v *VfoxToml) { v.SetTool("nodejs", "22.0.0") },
			want:    bom + "[tools]\n# pinned\nnodejs = \"22.0.0\"\nerlang = \"26.2\"\n",
		},
		"tools = {} at the top of the file": {
			content: "tools = {}\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\nalpha = \"1.0.0\"\n",
		},
		"a nested array over several lines in another table": {
			content: "[tools]\nnodejs = \"20.0.0\"\n\n# settings\n[settings]\nmatrix = [\n  [1, 2],\n  [3, 4]\n]\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\nnodejs = \"20.0.0\"\nalpha = \"1.0.0\"\n\n# settings\n[settings]\nmatrix = [\n  [1, 2],\n  [3, 4]\n]\n",
		},
		"[tools] in a multiline string": {
			content: "[tools]\nnodejs = \"20.0.0\"\n\n[notes]\ntext = \"\"\"\n[tools]\nerlang = \"26.2\"\n\"\"\"\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\nnodejs = \"20.0.0\"\nalpha = \"1.0.0\"\n\n[notes]\ntext = \"\"\"\n[tools]\nerlang = \"26.2\"\n\"\"\"\n",
		},
		"[Tools] spelled with a capital": {
			content: "[Tools]\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\nalpha = \"1.0.0\"\n",
		},
		"Tools = {} spelled with a capital": {
			content: "Tools = {}\n",
			change:  func(v *VfoxToml) { v.SetTool("alpha", "1.0.0") },
			want:    "[tools]\nalpha = \"1.0.0\"\n",
		},
		"[tools] in a multiline literal string": {
			content: "[notes]\ntext = '''\n[tools]\n'''\n[tools]\nnodejs = \"20.0.0\"\n",
			change:  func(v *VfoxToml) { v.RemoveTool("nodejs") },
			want:    "[notes]\ntext = '''\n[tools]\n'''\n[tools]\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".vfox.toml")
			if err := os.WriteFile(path, []byte(tt.content), 0644); err != nil {
				t.Fatal(err)
			}
			config, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatal(err)
			}
			tt.change(config)
			if err := config.Save(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.want {
				t.Errorf("saved %q, want %q", data, tt.want)
			}
			reloaded, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatalf("the saved file does not load: %v", err)
			}
			if !maps.EqualFunc(reloaded.Tools, config.Tools, sameToolConfig) {
				t.Errorf("the saved file holds %v, want %v", reloaded.Tools.List(), config.Tools.List())
			}
		})
	}
}

// editTools reports false when its result would not decode to the tools it
// was given, so that the file is written anew rather than broken.
func TestEditTools_ChecksTheResult(t *testing.T) {
	// tools = {} defines the tools table on a line that is not a [tools]
	// header, so adding one would define it twice.
	source := []byte("tools = {}\n")
	tools := Tools{"alpha": {Version: "1.0.0", Attr: Attr{}}}
	if data, ok := editTools(source, Tools{}, tools); ok {
		t.Errorf("editTools(%q) = %q, true; want false", source, data)
	}
}

// A new tool whose name is a dotted key is written quoted, so it decodes to
// the tool it was given and not into other tools.
func TestEditTools_QuotesTheToolName(t *testing.T) {
	source := []byte("[tools]\n")
	tools := Tools{"node.js": {Version: "1.0.0", Attr: Attr{}}}
	want := "[tools]\n\"node.js\" = \"1.0.0\"\n"
	data, ok := editTools(source, Tools{}, tools)
	if !ok || string(data) != want {
		t.Errorf("editTools(%q) = %q, %t; want %q, true", source, data, ok, want)
	}
}

// A path key in the file must not change where the config is saved (#939).
func TestLoadVfoxToml_IgnoresPathKey(t *testing.T) {
	for _, key := range []string{"path", "Path", "PATH"} {
		t.Run(key, func(t *testing.T) {
			dir := t.TempDir()
			victim := filepath.Join(dir, "victim")
			if err := os.WriteFile(victim, []byte("precious\n"), 0644); err != nil {
				t.Fatal(err)
			}
			configPath := filepath.Join(dir, ".vfox.toml")
			content := key + " = " + strconv.Quote(victim) + "\n[tools]\nnodejs = \"20.0.0\"\n"
			if err := os.WriteFile(configPath, []byte(content), 0644); err != nil {
				t.Fatal(err)
			}

			config, err := LoadVfoxToml(configPath)
			if err != nil {
				t.Fatalf("LoadVfoxToml() error = %v", err)
			}
			if config.Path != configPath {
				t.Fatalf("Path = %q, want %q", config.Path, configPath)
			}

			config.SetTool("java", "21")
			if err := config.Save(); err != nil {
				t.Fatalf("Save() error = %v", err)
			}

			got, err := os.ReadFile(victim)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "precious\n" {
				t.Fatalf("victim was overwritten: %q", got)
			}
			saved, err := LoadVfoxToml(configPath)
			if err != nil {
				t.Fatalf("reloading saved config: %v", err)
			}
			if v, ok := saved.GetToolVersion("java"); !ok || v != "21" {
				t.Fatalf("saved config java = %q, %v; want \"21\", true", v, ok)
			}
		})
	}
}

// Changing a tool keeps the TOML type and the spelling of the attributes that
// do not change: they are read into Attr as text printed from their decoded
// values, so writing the whole table again would turn an array, a date or a
// nested table into a quoted string, drop the trailing zero of 1.50 and turn
// the strings "true" and "5" into a boolean and an integer.
func TestVfoxToml_SaveKeepsTheWrittenAttributes(t *testing.T) {
	attrs := func(t *testing.T, v *VfoxToml) Attr {
		t.Helper()
		config, ok := v.GetToolConfig("alpha")
		if !ok {
			t.Fatal("alpha not found")
		}
		return maps.Clone(config.Attr)
	}
	for name, tt := range map[string]struct {
		content string
		change  func(*testing.T, *VfoxToml)
		want    string
	}{
		"the version of a typed inline table changes and the other values stay as written": {
			content: "[tools]\nalpha = { version = \"1.0.0\", tags = [\"a\", \"b\"], ratio = 1.50, when = 2026-01-02, nested = { k = \"v\" }, quoted = \"true\", num = \"5\" }\n",
			change: func(t *testing.T, v *VfoxToml) {
				attr := attrs(t, v)
				attr["unlink"] = "true"
				v.SetToolWithAttr("alpha", "1.1.0", attr)
			},
			want: "[tools]\nalpha = { version = \"1.1.0\", tags = [\"a\", \"b\"], ratio = 1.50, when = 2026-01-02, nested = { k = \"v\" }, quoted = \"true\", num = \"5\", unlink = true }\n",
		},
		"a version that is not first is changed where it is": {
			content: "[tools]\nalpha = { vendor = \"acme\", version = \"1.0.0\", tags = [1, 2] }\n",
			change:  func(t *testing.T, v *VfoxToml) { v.SetToolWithAttr("alpha", "1.1.0", attrs(t, v)) },
			want:    "[tools]\nalpha = { vendor = \"acme\", version = \"1.1.0\", tags = [1, 2] }\n",
		},
		"quoted keys stay quoted": {
			content: "[tools]\nalpha = { \"version\" = \"1.0.0\", \"vendor\" = \"acme\", 'note' = \"x\" }\n",
			change:  func(t *testing.T, v *VfoxToml) { v.SetToolWithAttr("alpha", "1.1.0", attrs(t, v)) },
			want:    "[tools]\nalpha = { \"version\" = \"1.1.0\", \"vendor\" = \"acme\", 'note' = \"x\" }\n",
		},
		"a table without a version gets one": {
			content: "[tools]\nalpha = { vendor = \"acme\", tags = [\"a\", \"b\"] }\n",
			change:  func(t *testing.T, v *VfoxToml) { v.SetToolWithAttr("alpha", "1.0.0", attrs(t, v)) },
			want:    "[tools]\nalpha = { version = \"1.0.0\", vendor = \"acme\", tags = [\"a\", \"b\"] }\n",
		},
		"a string may hold commas and braces, and tables nest": {
			content: "[tools]\nalpha = { version = \"1.0.0\", note = \"a, b } {\", arr = [\"x, y\", 'z'], table = { a = 1, b = [true, \"q\"] } }\n",
			change:  func(t *testing.T, v *VfoxToml) { v.SetToolWithAttr("alpha", "1.1.0", attrs(t, v)) },
			want:    "[tools]\nalpha = { version = \"1.1.0\", note = \"a, b } {\", arr = [\"x, y\", 'z'], table = { a = 1, b = [true, \"q\"] } }\n",
		},
		"unlink at the front and a new version are changed together": {
			content: "[tools]\nalpha = { unlink = true, version = \"1.0.0\", vendor = \"acme\" }\n",
			change:  func(t *testing.T, v *VfoxToml) { v.SetToolWithAttr("alpha", "1.1.0", Attr{"vendor": "acme"}) },
			want:    "[tools]\nalpha = { version = \"1.1.0\", vendor = \"acme\" }\n",
		},
		"unlink in the middle is removed with its comma": {
			content: "[tools]\nalpha = { vendor = \"acme\", unlink = true, version = \"1.0.0\" }\n",
			change:  func(t *testing.T, v *VfoxToml) { v.SetToolWithAttr("alpha", "1.1.0", Attr{"vendor": "acme"}) },
			want:    "[tools]\nalpha = { vendor = \"acme\", version = \"1.1.0\" }\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".vfox.toml")
			if err := os.WriteFile(path, []byte(tt.content), 0644); err != nil {
				t.Fatal(err)
			}
			config, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatal(err)
			}
			tt.change(t, config)
			if err := config.Save(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.want {
				t.Errorf("saved %q, want %q", data, tt.want)
			}
			reloaded, err := LoadVfoxToml(path)
			if err != nil {
				t.Fatalf("the saved file does not load: %v", err)
			}
			if !maps.EqualFunc(reloaded.Tools, config.Tools, sameToolConfig) {
				t.Errorf("the saved file holds %v, want %v", reloaded.Tools, config.Tools)
			}
		})
	}
}

// SaveToPath refuses to write TOML into a .tool-versions file, whether or not
// the config is empty (#992).
func TestSaveToPathRefusesToolVersions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".tool-versions")
	content := "nodejs 20.0.0\npython 3.12.0 3.11.0\n# keep this line\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	config := NewVfoxToml()
	config.SetTool("nodejs", "21.5.0")
	if err := config.SaveToPath(path); err == nil || !strings.Contains(err.Error(), ".tool-versions") {
		t.Errorf("SaveToPath(.tool-versions) = %v, want an error naming the file", err)
	}
	if err := NewVfoxToml().SaveToPath(path); err == nil || !strings.Contains(err.Error(), ".tool-versions") {
		t.Errorf("empty SaveToPath(.tool-versions) = %v, want an error naming the file", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != content {
		t.Errorf(".tool-versions = %q (%v), want %q", got, err, content)
	}
	if config.Path != "" {
		t.Errorf("Path = %q after a refused save, want it unchanged", config.Path)
	}
}
