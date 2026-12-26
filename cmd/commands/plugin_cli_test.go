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

package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
)

func TestPluginRunEnvType(t *testing.T) {
	dir := t.TempDir()
	mainLua := `PLUGIN = {name = "example", version = "0.1.0"}
function PLUGIN:Available(ctx) return {{version = RUNTIME.envType or "unknown"}} end
function PLUGIN:PreInstall(ctx) return {version = ctx.version} end
function PLUGIN:EnvKeys(ctx) return {} end
`
	if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(mainLua), 0600); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) (string, error) {
		var stdout, stderr bytes.Buffer
		pluginCmd := cloneCommands(Plugin)[0]
		pluginCmd.Writer = &stdout
		pluginCmd.ErrWriter = &stderr
		for _, sub := range pluginCmd.Commands {
			sub.Writer = &stdout
			sub.ErrWriter = &stderr
		}
		app := &cli.Command{
			Name:      "vfox",
			Commands:  []*cli.Command{pluginCmd},
			Writer:    &stdout,
			ErrWriter: &stderr,
		}
		err := app.Run(t.Context(), append([]string{"vfox", "plugin", "run", dir, "Available", "--offline"}, args...))
		return stdout.String(), err
	}

	out, err := run("--os", "linux", "--env-type", "musl", "--json")
	if err != nil {
		t.Fatalf("valid --env-type failed: %v", err)
	}
	if !strings.Contains(out, `"musl"`) {
		t.Fatalf("stdout = %q, want substring %q", out, `"musl"`)
	}

	_, err = run("--os", "linux", "--env-type", "")
	if err == nil || !strings.Contains(err.Error(), "--env-type must be gnu or musl") {
		t.Fatalf("empty --env-type err = %v, want substring %q", err, "--env-type must be gnu or musl")
	}

	_, err = run("--os", "darwin", "--env-type", "musl")
	if err == nil || !strings.Contains(err.Error(), "envType requires Linux") {
		t.Fatalf("non-Linux --env-type err = %v, want substring %q", err, "envType requires Linux")
	}
}
