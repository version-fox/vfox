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
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveReportsMissingPluginBeforeBanner(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"with -y", []string{"remove", "nosuch", "-y"}},
		{"without -y", []string{"remove", "nosuch"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := f.run(t, tc.args...).mustFail(t, tc.name)
			mustContain(t, tc.name, res.output(), "nosuch not installed")
			mustNotContain(t, tc.name, res.output(), "Removing the following plugins will also remove their installed SDKs:")
		})
	}
}

func TestRemoveBrokenPluginStillReachesBanner(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	brokenDir := filepath.Join(f.shared, "plugin", "broken")
	marker := filepath.Join(f.root, "loads.log")
	must(t, os.MkdirAll(brokenDir, 0755))
	script := fmt.Sprintf("local f = assert(io.open(%q, 'a'))\nf:write('load\\n')\nf:close()\nerror('cannot load')\n", filepath.ToSlash(marker))
	must(t, os.WriteFile(filepath.Join(brokenDir, "main.lua"), []byte(script), 0644))

	res := f.run(t, "remove", "broken", "-y").mustSucceed(t, "broken plugin")
	mustContain(t, "broken plugin", res.output(), "Removing the following plugins will also remove their installed SDKs:")
	mustContain(t, "broken plugin", res.output(), "plugin successfully!")
	if exists(brokenDir) {
		t.Fatalf("broken plugin directory still exists: %s", brokenDir)
	}
	if data, err := os.ReadFile(marker); err == nil {
		if got := strings.Count(string(data), "load\n"); got > 1 {
			t.Fatalf("broken plugin Lua loaded %d times, want at most 1", got)
		}
	}
}
