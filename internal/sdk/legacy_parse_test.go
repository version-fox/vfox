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

package sdk

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
)

func TestSdkParseLegacyFile_UsesDeclaredLegacyFilenames(t *testing.T) {
	envContext := &env.RuntimeEnvContext{
		UserConfig:     config.DefaultConfig,
		RuntimeVersion: "test",
	}

	plug, err := plugin.CreatePlugin(filepath.Join("..", "plugin", "testdata", "plugins", "java_with_metadata"), envContext)
	if err != nil {
		t.Fatalf("create plugin: %v", err)
	}
	defer plug.Close()

	projectDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projectDir, ".node-version"), []byte("14.17.0\n"), 0644); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}

	sdk := &impl{
		Name:       "java_with_metadata",
		envContext: envContext,
		plugin:     plug,
	}

	version, err := sdk.ParseLegacyFile(projectDir)
	if err != nil {
		t.Fatalf("parse legacy file: %v", err)
	}
	if version != "14.17.0" {
		t.Fatalf("expected legacy file version 14.17.0, got %q", version)
	}
}

// A project can hold a legacy version file that is a link to a FIFO or to a
// device; its path is not given to the plugin, which would never finish reading it.
func TestSdkParseLegacyFile_RefusesFileThatIsNotRegular(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.DevNull is not a device that a link can point to on Windows")
	}
	envContext := &env.RuntimeEnvContext{
		UserConfig:     config.DefaultConfig,
		RuntimeVersion: "test",
	}

	plug, err := plugin.CreatePlugin(filepath.Join("..", "plugin", "testdata", "plugins", "java_with_metadata"), envContext)
	if err != nil {
		t.Fatalf("create plugin: %v", err)
	}
	defer plug.Close()

	projectDir := t.TempDir()
	legacyFile := filepath.Join(projectDir, ".node-version")
	if err := os.Symlink(os.DevNull, legacyFile); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}

	sdk := &impl{
		Name:       "java_with_metadata",
		envContext: envContext,
		plugin:     plug,
	}

	version, err := sdk.ParseLegacyFile(projectDir)
	if err == nil || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("expected a not-a-regular-file error, got version %q and error %v", version, err)
	}
}

// quotingPlugin raises an error that quotes the legacy version file.
const quotingPlugin = `PLUGIN = {name="quoting", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0", legacyFilenames={".quoting-version"}}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  error("no version in " .. content)
end
`

// The reason is printed in a terminal, so it is one line without the control
// characters that a file can put into the error of the plugin.
func TestSdkParseLegacyFile_SaysWhyThePluginFailed(t *testing.T) {
	envContext := &env.RuntimeEnvContext{
		UserConfig:     config.DefaultConfig,
		RuntimeVersion: "test",
	}
	pluginDir := filepath.Join(t.TempDir(), "quoting")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(quotingPlugin), 0644); err != nil {
		t.Fatal(err)
	}
	plug, err := plugin.CreatePlugin(pluginDir, envContext)
	if err != nil {
		t.Fatalf("create plugin: %v", err)
	}
	defer plug.Close()

	projectDir := t.TempDir()
	legacyFile := filepath.Join(projectDir, ".quoting-version")
	if err := os.WriteFile(legacyFile, []byte("lts/*\x1b[31m\nsecond line\n"), 0644); err != nil {
		t.Fatal(err)
	}

	sdk := &impl{Name: "quoting", envContext: envContext, plugin: plug}
	version, err := sdk.ParseLegacyFile(projectDir)
	var failure *LegacyFileError
	if version != "" || !errors.As(err, &failure) {
		t.Fatalf("got version %q and error %v, want a LegacyFileError", version, err)
	}
	if failure.Filename != ".quoting-version" || failure.Path != legacyFile || !strings.Contains(err.Error(), legacyFile) {
		t.Errorf("error %q names %q at %q, want .quoting-version at %q", err, failure.Filename, failure.Path, legacyFile)
	}
	if failure.Err == nil || !errors.Is(err, failure.Err) {
		t.Errorf("error %v does not wrap its cause", err)
	}
	reason := failure.Reason()
	if !strings.Contains(reason, "no version in lts/*") || strings.Contains(reason, "second line") || strings.ContainsAny(reason, "\x1b\n") {
		t.Errorf("Reason() = %q, want the first line without control characters", reason)
	}
}

// These are errors of real plugins, so the position and the traceback are Lua's.
func TestLegacyFileErrorReasonIsOneShortLine(t *testing.T) {
	tests := []struct {
		name, raise, want string // want follows the position
	}{
		{"message after empty lines", `error("\n\nsecond")`, "second"},
		{"message after a line of control characters", `error("\27\n \nsecond\nthird")`, "second"},
		{"empty message", `error("")`, "the plugin gave no reason"},
		{"only empty lines", `error("\n\n")`, "the plugin gave no reason"},
		{"longest message kept whole", `error(string.rep("x", 200))`, strings.Repeat("x", 200)},
		{"long message", `error(string.rep("x", 100000))`, strings.Repeat("x", 200) + "..."},
		{"long message of wide characters", `error(string.rep("版", 201))`, strings.Repeat("版", 200) + "..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			envContext := &env.RuntimeEnvContext{UserConfig: config.DefaultConfig, RuntimeVersion: "test"}
			pluginDir := filepath.Join(t.TempDir(), "quoting")
			if err := os.MkdirAll(pluginDir, 0755); err != nil {
				t.Fatal(err)
			}
			source := strings.Replace(quotingPlugin, `error("no version in " .. content)`, tt.raise, 1)
			if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(source), 0644); err != nil {
				t.Fatal(err)
			}
			plug, err := plugin.CreatePlugin(pluginDir, envContext)
			if err != nil {
				t.Fatalf("create plugin: %v", err)
			}
			defer plug.Close()
			projectDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(projectDir, ".quoting-version"), []byte("x"), 0644); err != nil {
				t.Fatal(err)
			}

			sdk := &impl{Name: "quoting", envContext: envContext, plugin: plug}
			_, err = sdk.ParseLegacyFile(projectDir)
			var failure *LegacyFileError
			if !errors.As(err, &failure) {
				t.Fatalf("got error %v, want a LegacyFileError", err)
			}
			reason := failure.Reason()
			if !strings.HasSuffix(reason, "main.lua:9: "+tt.want) || strings.ContainsAny(reason, "\x1b\n") {
				t.Errorf("Reason() = %q, want it to end with the position and %q", reason, tt.want)
			}
		})
	}

	plain := &LegacyFileError{Err: errors.New("it is not a regular file")}
	if got := plain.Reason(); got != "it is not a regular file" {
		t.Errorf("Reason() = %q for an error without a position", got)
	}
	// A message cannot pass for a position to get around the limit.
	posing := &LegacyFileError{Err: errors.New(strings.Repeat("x", 100000) + ".lua:1: y")}
	if got := posing.Reason(); got != strings.Repeat("x", 200)+"..." {
		t.Errorf("Reason() has %d bytes for a long message that ends like a position", len(got))
	}
}
