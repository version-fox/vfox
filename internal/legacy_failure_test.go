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
	"os"
	"path/filepath"
	"testing"

	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/sdk"
)

// strictLegacyPlugin reads .samplerc and raises an error without a version in it.
const strictLegacyPlugin = `PLUGIN = {name="sample", version="0.0.1", description="test", author="test", legacyFilenames={".samplerc"}}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:ParseLegacyFile(ctx)
  local f = io.open(ctx.filepath, "r")
  local content = f:read("*a")
  f:close()
  local version = content:match("^%d+%.%d+%.%d+")
  if not version then error("no version") end
  return {version=version}
end
`

func newStrictLegacyFixture(t *testing.T) (f *managerFixture, legacyFile string) {
	t.Helper()
	f = newManagerFixture(t)
	f.RuntimeEnvContext.UserConfig = &config.Config{
		LegacyVersionFile: &config.LegacyVersionFile{Enable: true},
	}
	pluginDir := filepath.Join(f.meta.Shared.Plugins, "sample")
	if err := os.MkdirAll(pluginDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "main.lua"), []byte(strictLegacyPlugin), 0644); err != nil {
		t.Fatal(err)
	}
	record, err := f.loadLegacyFileRecord()
	if err != nil {
		t.Fatal(err)
	}
	record.Record["sample"] = "true"
	if err := record.Save(); err != nil {
		t.Fatal(err)
	}
	return f, filepath.Join(f.RuntimeEnvContext.CurrentWorkingDir, ".samplerc")
}

// readLegacy returns the versions and the failures of the legacy files of sample.
func readLegacy(t *testing.T, f *managerFixture) (versions []string, failures []*sdk.LegacyFileError) {
	t.Helper()
	err := f.ParseLegacyFileReportingFailures(f.RuntimeEnvContext.CurrentWorkingDir, "sample", func(_, version string) {
		versions = append(versions, version)
	}, func(failure *sdk.LegacyFileError) {
		failures = append(failures, failure)
	})
	if err != nil {
		t.Fatal(err)
	}
	return versions, failures
}

func TestLegacyFileThatCannotBeReadIsReported(t *testing.T) {
	f, legacyFile := newStrictLegacyFixture(t)
	if err := os.WriteFile(legacyFile, []byte("lts/*\n"), 0644); err != nil {
		t.Fatal(err)
	}
	versions, failures := readLegacy(t, f)
	if len(versions) != 0 || len(failures) != 1 {
		t.Fatalf("got versions %v and %d failures, want one failure only", versions, len(failures))
	}
	if failures[0].Filename != ".samplerc" || failures[0].Path != legacyFile {
		t.Errorf("failure names %q at %q, want .samplerc at %q", failures[0].Filename, failures[0].Path, legacyFile)
	}

	// Without a callback the file is skipped, as `env` and `activate` need.
	if err := f.ParseLegacyFileForSDK(f.RuntimeEnvContext.CurrentWorkingDir, "sample", func(_, version string) {
		t.Errorf("reported version %q from an unreadable file", version)
	}); err != nil {
		t.Errorf("ParseLegacyFileForSDK: %v", err)
	}
}

func TestReadableOrMissingLegacyFileIsNotAFailure(t *testing.T) {
	f, legacyFile := newStrictLegacyFixture(t)
	if versions, failures := readLegacy(t, f); len(versions) != 0 || len(failures) != 0 {
		t.Errorf("no file: got versions %v and %d failures, want none", versions, len(failures))
	}
	if err := os.WriteFile(legacyFile, []byte("1.0.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	versions, failures := readLegacy(t, f)
	if len(versions) != 1 || versions[0] != "1.0.0" || len(failures) != 0 {
		t.Errorf("readable file: got versions %v and %d failures, want 1.0.0 only", versions, len(failures))
	}
}
