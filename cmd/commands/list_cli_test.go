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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// markedCurrent runs `vfox list <sdk>` and returns the lines marked as current.
func markedCurrent(t *testing.T, f *cliFixture, sdk string) []string {
	t.Helper()
	out := colorSequence.ReplaceAllString(f.run(t, "list", sdk).mustSucceed(t, "list "+sdk).output(), "")
	var marked []string
	for line := range strings.Lines(out) {
		if version, ok := strings.CutSuffix(strings.TrimSpace(line), " <— current"); ok {
			marked = append(marked, strings.TrimPrefix(version, "-> "))
		}
	}
	return marked
}

func mustMarkCurrent(t *testing.T, f *cliFixture, sdk string, want ...string) {
	t.Helper()
	if got := markedCurrent(t, f, sdk); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("list %s marks %q as current, want %q", sdk, got, want)
	}
}

// list marks the version `vfox current` reports, so a legacy version file wins
// over the global version, and .vfox.toml over the legacy file.
func TestListMarksTheVersionOfALegacyFile(t *testing.T) {
	f := newLegacyCurrentFixture(t, "2.0.0")
	f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	mustMarkCurrent(t, f, "legacy", "2.0.0")

	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
	mustMarkCurrent(t, f, "legacy", "1.0.0")

	must(t, os.Remove(filepath.Join(f.userHome, ".vfox.toml")))
	mustMarkCurrent(t, f, "legacy", "1.0.0")

	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nlegacy = \"2.0.0\"\n"), 0644))
	mustMarkCurrent(t, f, "legacy", "2.0.0")
}

// The version the legacy file asks for is not installed, so there is no current
// version, as `vfox current` says: the global version is not marked instead.
func TestListMarksNothingForALegacyVersionThatIsNotInstalled(t *testing.T) {
	f := newLegacyCurrentFixture(t, "2.0.0")
	f.installOnDisk(t, "legacy", "2.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("3.0.0\n"), 0644))
	mustMarkCurrent(t, f, "legacy")
}

func TestListSkipsABlankVersionForTheOneBelow(t *testing.T) {
	for name, blank := range map[string]string{"empty": `""`, "whitespace": `" "`} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
			must(t, os.WriteFile(filepath.Join(f.userHome, ".vfox.toml"), []byte("[tools]\nalpha = \"1.0.0\"\n"), 0644))
			must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = "+blank+"\n"), 0644))
			mustMarkCurrent(t, f, "alpha", "1.0.0")
		})
	}
}

// Version files that cannot be read configure nothing: the versions are listed.
func TestListTreatsUnreadableVersionFilesAsNoConfiguration(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha =\n"), 0644))
	mustContain(t, "list alpha", f.run(t, "list", "alpha").mustSucceed(t, "list alpha").output(), "1.0.0")
	mustMarkCurrent(t, f, "alpha")
}
