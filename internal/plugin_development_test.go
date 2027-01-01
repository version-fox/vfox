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

package internal

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/plugin"
)

func TestRunPluginHookEnvType(t *testing.T) {
	dir := t.TempDir()
	mainLua := `PLUGIN = {name = "example", version = "0.1.0"}
function PLUGIN:Available(ctx) return {{version = RUNTIME.envType or "unknown"}} end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`
	if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(mainLua), 0600); err != nil {
		t.Fatal(err)
	}

	result, err := RunPluginHook(t.Context(), dir, "Available", nil, PluginRunOptions{
		OS:          "linux",
		EnvType:     "musl",
		Offline:     true,
		Diagnostics: io.Discard,
	})
	if err != nil {
		t.Fatalf("RunPluginHook(musl): %v", err)
	}
	items := result.([]*plugin.AvailableHookResultItem)
	if len(items) != 1 {
		t.Fatalf("RunPluginHook(musl) returned %d items, want 1", len(items))
	}
	if items[0].Version != "musl" {
		t.Fatalf("RunPluginHook(musl) = %q, want %q", items[0].Version, "musl")
	}

	_, err = RunPluginHook(t.Context(), dir, "Available", nil, PluginRunOptions{
		OS:          "darwin",
		EnvType:     "musl",
		Offline:     true,
		Diagnostics: io.Discard,
	})
	if err == nil || !strings.Contains(err.Error(), "envType requires Linux") {
		t.Fatalf("RunPluginHook(darwin, musl): err = %v, want substring %q", err, "envType requires Linux")
	}
}
