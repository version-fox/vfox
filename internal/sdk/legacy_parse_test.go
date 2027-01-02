/*
 *    Copyright 2027 Han Li and contributors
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

	sdk := &impl{
		Name:       "java_with_metadata",
		envContext: envContext,
		plugin:     plug,
	}

	// The plugin declares .node-version, then .nvmrc.
	for _, tt := range []struct{ filename, want string }{
		{".node-version", "14.17.0"},
		{".nvmrc", "0.0.1"},
	} {
		t.Run("only "+tt.filename, func(t *testing.T) {
			legacyFile := filepath.Join(t.TempDir(), tt.filename)
			if err := os.WriteFile(legacyFile, []byte(tt.want+"\n"), 0644); err != nil {
				t.Fatalf("write legacy file: %v", err)
			}

			version, file, err := sdk.ParseLegacyFile(filepath.Dir(legacyFile))
			if err != nil {
				t.Fatalf("parse legacy file: %v", err)
			}
			if string(version) != tt.want {
				t.Fatalf("expected legacy file version %s, got %q", tt.want, version)
			}
			if file != legacyFile {
				t.Errorf("legacy file = %q, want %q", file, legacyFile)
			}
		})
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

	version, _, err := sdk.ParseLegacyFile(projectDir)
	var fileErr *LegacyFileError
	if err == nil || !errors.As(err, &fileErr) || !strings.Contains(err.Error(), "is not a regular file") {
		t.Fatalf("expected a not-a-regular-file error, got version %q and error %v", version, err)
	}
	if fileErr.Filename != ".node-version" || fileErr.Reason() != "it is not a regular file" {
		t.Errorf("failure = %+v, want the legacy filename and its reason", fileErr)
	}
}

func TestSdkParseLegacyFilePreservesHookError(t *testing.T) {
	const source = `PLUGIN = {name="fixture", version="1.0.0", description="test", author="test", legacyFilenames={".fixture-version"}}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
function PLUGIN:ParseLegacyFile(ctx) error("unsupported version format") end
`
	envContext := &env.RuntimeEnvContext{
		UserConfig:     config.DefaultConfig,
		RuntimeVersion: "test",
	}
	pluginDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	plug, err := plugin.CreatePlugin(pluginDir, envContext)
	if err != nil {
		t.Fatalf("create plugin: %v", err)
	}
	defer plug.Close()
	projectDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projectDir, ".fixture-version"), []byte("not a version\n"), 0644); err != nil {
		t.Fatal(err)
	}
	s := &impl{Name: "fixture", envContext: envContext, plugin: plug}
	version, _, err := s.ParseLegacyFile(projectDir)
	var fileErr *LegacyFileError
	if version != "" || !errors.As(err, &fileErr) {
		t.Fatalf("parse result = %q, %v; want no version and a LegacyFileError", version, err)
	}
	if fileErr.Filename != ".fixture-version" {
		t.Errorf("legacy filename = %q, want .fixture-version", fileErr.Filename)
	}
	cause := errors.Unwrap(err)
	if cause == nil || !strings.Contains(cause.Error(), "unsupported version format") {
		t.Errorf("hook error = %v, cause = %v; want the original parse failure", err, cause)
	}
	if !strings.Contains(fileErr.Error(), ".fixture-version") || !strings.Contains(fileErr.Error(), "unsupported version format") {
		t.Errorf("error = %q, want the file and its cause", fileErr.Error())
	}
}

// A plugin error can carry a traceback, a position on its own, a message as
// long as the file it read, or control characters from that file.
func TestLegacyFileErrorReason(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "the message on the first line",
			err:  errors.New("main.lua:19: bad version\nstack traceback:\n\tmain.lua:19"),
			want: "main.lua:19: bad version",
		},
		{
			name: "a message that starts with a newline",
			err:  errors.New("main.lua:13: \n\nsecond\nstack traceback:"),
			want: "second",
		},
		{
			name: "an empty message leaves only the position",
			err:  errors.New("main.lua:13: "),
			want: "",
		},
		{
			name: "an empty message and a traceback",
			err:  errors.New("main.lua:13: \nstack traceback:\n\t[G]: in function 'error'"),
			want: "",
		},
		{
			name: "a message that ends with a colon",
			err:  errors.New("main.lua:5: unsupported version, expected one of:\n  lts/*\n  latest"),
			want: "main.lua:5: unsupported version, expected one of:",
		},
		{
			name: "a message that ends with a colon and nothing else",
			err:  errors.New("main.lua:5: invalid version: "),
			want: "main.lua:5: invalid version:",
		},
		{
			name: "control characters are dropped",
			err:  errors.New("main.lua:19: bad \x1b[31mred\x1b[0m version"),
			want: "main.lua:19: bad [31mred[0m version",
		},
		{
			name: "a very long line is cut",
			err:  errors.New("main.lua:19: " + strings.Repeat("x", 100000)),
			want: "main.lua:19: " + strings.Repeat("x", 187) + "...",
		},
		{
			name: "the not-regular-file cause",
			err:  ErrNotRegularFile,
			want: "it is not a regular file",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			failure := &LegacyFileError{Filename: ".fixture-version", Path: "/tmp/project/.fixture-version", Err: c.err}
			if got := failure.Reason(); got != c.want {
				t.Errorf("Reason() = %q, want %q", got, c.want)
			}
			if got := failure.Reason(); len(got) > 220 {
				t.Errorf("Reason() is %d bytes long, want a short line", len(got))
			}
		})
	}
}
