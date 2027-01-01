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

package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

func TestVersionInEffectIsWhatEnvFallsBackTo(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\nplain = \"9.9.9\"\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644)) // not installed
	manager := f.manager(t)
	alpha, err := manager.LookupSdk("alpha")
	must(t, err)
	plain, err := manager.LookupSdk("plain")
	must(t, err)

	inEffect := versionInEffect(manager)
	if inEffect == nil {
		t.Fatal("the version files can be read, so there is a resolver")
	}
	if got, _ := inEffect(alpha); got != "1.0.0" {
		t.Errorf("alpha: %q, want the installed version the global scope asks for", got)
	}
	// Sdk.Current stops at the highest-priority version, which is not installed.
	if got := alpha.Current(); got != "" {
		t.Errorf("Current() = %q: the situation of this test is gone", got)
	}
	if got, _ := inEffect(plain); got != "" {
		t.Errorf("plain: %q, want none: the version it is configured for is not installed", got)
	}

	// Version files that cannot be read: the caller goes by Current instead.
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools\n"), 0644))
	if versionInEffect(manager) != nil {
		t.Error("without readable version files there is nothing to resolve with")
	}
}

// Legacy version files fill in the tools that .vfox.toml does not name, the way
// env and activate read them.
func TestLoadToolChainLetsLegacyFilesFillGapsOnly(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "legacy", legacyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
	manager := f.manager(t)

	version := func(scopes ...env.UseScope) (string, bool) {
		t.Helper()
		chain, err := loadToolChain(manager, scopes...)
		must(t, err)
		v, _, ok := chain.GetToolVersion("legacy")
		return v, ok
	}

	if v, ok := version(env.Global, env.Session, env.Project); !ok || v != "1.0.0" {
		t.Errorf("legacy = %q (%v), want the version of the legacy file", v, ok)
	}
	if v, ok := version(env.Global, env.Project); !ok || v != "1.0.0" {
		t.Errorf("legacy = %q (%v) without the session scope", v, ok)
	}
	if _, ok := version(env.Global); ok {
		t.Error("with no project scope there is no project to read a legacy file for")
	}

	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"3.0.0\"\n"), 0644))
	if v, ok := version(env.Global, env.Session, env.Project); !ok || v != "3.0.0" {
		t.Errorf("legacy = %q (%v), want .vfox.toml to win over the legacy file", v, ok)
	}
}

// env --json and env -s resolve the versions the same way: a version that is not
// installed falls back to the next configured one, and a legacy version file
// counts. They differ only in where the paths lead: env -s points at the scope
// links it makes, env --json at the installed directories behind them.
func TestEnvJSONResolvesVersionsLikeTheShellExport(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "legacy", legacyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	alpha := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	legacy := f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"2.0.0\"\n"), 0644)) // not installed
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))

	var data struct {
		IsHookEnv *bool                         `json:"is_hook_env"`
		Paths     []string                      `json:"paths"`
		SDKs      map[string]map[string]*string `json:"sdks"`
	}
	out := f.run(t, "env", "--json").mustSucceed(t, "env --json").stdout
	if err := json.Unmarshal([]byte(out), &data); err != nil || data.IsHookEnv == nil || data.Paths == nil || data.SDKs == nil {
		t.Fatalf("env --json = %s (%v), want the keys is_hook_env, paths and sdks", out, err)
	}
	names := make([]string, 0, len(data.SDKs))
	for name := range data.SDKs {
		names = append(names, name)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "alpha,legacy" {
		t.Errorf("sdks = %v, want alpha (from the global scope) and legacy (from its legacy file)", names)
	}
	want := []string{filepath.Join(alpha, "bin"), filepath.Join(legacy, "bin")}
	if strings.Join(data.Paths, "|") != strings.Join(want, "|") {
		t.Errorf("paths = %v, want the installed directories %v", data.Paths, want)
	}

	// Each directory env --json reports is where a link that env -s exports leads.
	exported := pathOf(t, f.run(t, "env", "-s", "bash").mustSucceed(t, "env -s bash"))
	for _, dir := range data.Paths {
		info, err := os.Stat(dir)
		must(t, err)
		found := false
		for _, entry := range exported {
			if linked, err := os.Stat(fromShellPath(entry)); err == nil && os.SameFile(info, linked) {
				found = true
			}
		}
		if !found {
			t.Errorf("env -s bash exports no link to %s: PATH = %v", dir, exported)
		}
	}
}

// fromShellPath undoes shellPath: /c/a/b in the PATH bash gets is C:\a\b on Windows.
func fromShellPath(entry string) string {
	if runtime.GOOS != "windows" {
		return entry
	}
	if len(entry) > 2 && entry[0] == '/' && entry[2] == '/' {
		entry = strings.ToUpper(entry[1:2]) + ":" + entry[2:]
	}
	return filepath.FromSlash(entry)
}
