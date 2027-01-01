// Copyright 2027 Han Li and contributors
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

package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/shared/logger"
)

func TestRefusalInAnyHook(t *testing.T) {
	for name := range HookFuncMap {
		t.Run(name, func(t *testing.T) {
			p := newTestPlugin(t, "function PLUGIN:"+name+`(ctx) error({message="no build for linux/arm64", code=7}) end`)
			err := hookCalls[name](p)
			var refusal *RefusalError
			if !errors.As(err, &refusal) || err.Error() != "no build for linux/arm64" {
				t.Fatalf("error = %v, want a refusal with the message only", err)
			}
			if !strings.Contains(refusal.Traceback, "stack traceback:") {
				t.Errorf("traceback = %q, want where the hook raised it", refusal.Traceback)
			}
			if got := HookError("plugin ["+name+"] method error: ", err); got.Error() != err.Error() {
				t.Errorf("HookError = %v, want the message only", got)
			}
		})
	}
}

func TestOtherHookErrorsAreNotRefusals(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"string", `error("broken")`, "broken"},
		{"string without a position", `error("broken", 0)`, "broken"},
		{"number", `error(42)`, "42"},
		{"table without a message", `error({code=7})`, "table: "},
		{"message that is not a string", `error({message=7})`, "table: "},
		{"blank message", `error({message=" "})`, "table: "},
		{"runtime error", `local x = nil; return x.y`, "attempt to index"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestPlugin(t, "function PLUGIN:PreInstall(ctx) "+tc.body+" end")
			_, err := p.PreInstall(&PreInstallHookCtx{})
			var refusal *RefusalError
			if err == nil || errors.As(err, &refusal) {
				t.Fatalf("error = %v, want an error that is not a refusal", err)
			}
			wrapped := HookError("plugin [PreInstall] method error: ", err)
			if !errors.Is(wrapped, err) || !strings.HasPrefix(wrapped.Error(), "plugin [PreInstall] method error: ") {
				t.Errorf("HookError = %v, want the prefix in front of the error", wrapped)
			}
			if !strings.Contains(err.Error(), tc.want) || strings.Count(err.Error(), "stack traceback:") != 1 {
				t.Errorf("error = %v, want %q and one traceback", err, tc.want)
			}
		})
	}
}

// A refusal raised again by the plugin after its own cleanup is still one.
func TestRefusalRaisedAgainAfterPcall(t *testing.T) {
	p := newTestPlugin(t, `function PLUGIN:PreInstall(ctx)
  local ok, err = pcall(function() error({message="no build"}) end)
  error(err)
end`)
	_, err := p.PreInstall(&PreInstallHookCtx{})
	if err == nil || err.Error() != "no build" {
		t.Fatalf("error = %v, want no build", err)
	}
}

func TestDevelopmentRefusal(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`function PLUGIN:PreInstall(ctx) error({message="no build"}) end`)

	_, err := RunDevelopmentHook(context.Background(), dir, "PreInstall", nil, developmentOptions())
	if err == nil || err.Error() != "PreInstall: no build" {
		t.Errorf("plugin run: error = %v, want PreInstall: no build", err)
	}

	file := writePluginFile(t, dir, "tests/case_test.lua", `local p = require("vfox.test").load()
local ok, err = pcall(function() p:PreInstall({version="1"}) end)
assert(not ok and type(err) == "string")
assert(err:find("PreInstall: no build", 1, true), err)
assert(not err:find("traceback", 1, true), err)`)
	if err := TestDevelopmentFile(context.Background(), dir, file, developmentOptions()); err != nil {
		t.Errorf("plugin test: %v", err)
	}
}

// With --debug the author of a plugin sees where a hook refused, also in
// `vfox plugin run` and `vfox plugin test`.
func TestDevelopmentRefusalLogsTheTraceback(t *testing.T) {
	dir := t.TempDir()
	writePluginFile(t, dir, "main.lua", minimalPlugin+`function PLUGIN:PreInstall(ctx) error({message="no build"}) end`)
	stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stderr
	os.Stderr = stderr
	logger.SetLevel(logger.DebugLevel)
	_, hookErr := RunDevelopmentHook(context.Background(), dir, "PreInstall", nil, developmentOptions())
	logger.SetLevel(logger.InfoLevel)
	os.Stderr = original
	if err := stderr.Close(); err != nil {
		t.Fatal(err)
	}
	if hookErr == nil || hookErr.Error() != "PreInstall: no build" {
		t.Errorf("error = %v, want PreInstall: no build", hookErr)
	}
	logged, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logged), "PreInstall hook refused: no build\nstack traceback:") {
		t.Errorf("logged %q, want the message and the traceback", logged)
	}
}
