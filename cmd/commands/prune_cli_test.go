// Copyright 2026 Han Li and contributors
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

package commands

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// pruneFixture has alpha 1.0.0 and 2.0.0 installed by vfox, so with a receipt,
// and nothing that selects either.
func pruneFixture(t *testing.T) *cliFixture {
	t.Helper()
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	installWith(t, f, "alpha", "1.0.0", "1.0.0")
	installWith(t, f, "alpha", "2.0.0", "2.0.0")
	return f
}

func (f *cliFixture) projectsFile() string { return filepath.Join(f.userHome, "projects") }

// project makes a directory that selects alpha at version and is a known project.
func (f *cliFixture) project(t *testing.T, name, version string) string {
	t.Helper()
	dir := filepath.Join(f.root, name)
	must(t, os.MkdirAll(dir, 0755))
	writeTools(t, dir, "alpha", version)
	f.know(t, dir)
	return dir
}

// know adds a directory to the known projects.
func (f *cliFixture) know(t *testing.T, dir string) {
	t.Helper()
	known, err := os.ReadFile(f.projectsFile())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	must(t, os.WriteFile(f.projectsFile(), append(known, dir+"\n"...), 0644))
}

// mustKnow checks the lines of the projects file. The temporary directory of
// macOS is reached through a link, and a process may write either spelling.
func mustKnow(t *testing.T, f *cliFixture, want ...string) {
	t.Helper()
	got := strings.Split(strings.TrimSuffix(readFile(t, f.projectsFile()), "\n"), "\n")
	resolve := func(dirs []string) []string {
		resolved := make([]string, len(dirs))
		for i, dir := range dirs {
			path, err := filepath.EvalSymlinks(dir)
			must(t, err)
			resolved[i] = path
		}
		return resolved
	}
	if !slices.Equal(resolve(got), resolve(want)) {
		t.Fatalf("known projects = %q, want %q", got, want)
	}
}

func writeTools(t *testing.T, dir, sdk, version string) {
	t.Helper()
	must(t, os.MkdirAll(dir, 0755))
	must(t, os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte("[tools]\n"+sdk+" = \""+version+"\"\n"), 0644))
}

// mustOffer checks which versions of an SDK a dry run lists.
func mustOffer(t *testing.T, f *cliFixture, sdk string, want ...string) cliResult {
	t.Helper()
	r := f.run(t, "prune", "--dry-run").mustSucceed(t, "prune --dry-run")
	var got []string
	for _, row := range regexp.MustCompile(`(?m)^`+sdk+` +(\S+) .* not selected by `).FindAllStringSubmatch(r.stdout, -1) {
		got = append(got, row[1])
	}
	if !slices.Equal(got, want) {
		t.Fatalf("prune --dry-run offers %q of %s, want %q:\n%s", got, sdk, want, r.output())
	}
	return r
}

// #1129: 3.0.0 is global, one project pins 1.1.0, another 2.0.0, and nothing
// selects 1.0.0.
func TestPruneDryRunListsWhatNothingSelects(t *testing.T) {
	f := pruneFixture(t)
	installWith(t, f, "alpha", "1.1.0", "1.1.0")
	installWith(t, f, "alpha", "3.0.0", "3.0.0")
	writeTools(t, f.userHome, "alpha", "3.0.0")
	f.project(t, "web", "1.1.0")
	f.project(t, "api", "2.0.0")
	payload := filepath.Join(f.shared, "cache", "alpha", "v-1.0.0", "alpha-1.0.0", "payload")
	must(t, os.WriteFile(payload, make([]byte, 12_000_000), 0644))

	r := mustOffer(t, f, "alpha", "1.0.0")
	mustContain(t, "prune --dry-run", r.stdout,
		"12 MB", "installed "+time.Now().Format(time.DateOnly),
		"not selected by global, 1 shell, the current directory, 2 known projects",
		"Would remove 1 version (12 MB). Nothing was removed.",
		"Not selected by anything vfox knows of")
	if !exists(payload) {
		t.Error("prune --dry-run removed alpha@1.0.0")
	}
}

// Each of these keeps alpha@1.0.0 or takes its place, and leaves 2.0.0 the only candidate.
func TestPruneKeepsWhatIsSelected(t *testing.T) {
	alpha := func(f *cliFixture, version string) string {
		return filepath.Join(f.shared, "cache", "alpha", "v-"+version)
	}
	for _, tt := range []struct {
		name string
		keep func(t *testing.T, f *cliFixture)
	}{
		{"global", func(t *testing.T, f *cliFixture) { writeTools(t, f.userHome, "alpha", "1.0.0") }},
		{"this shell", func(t *testing.T, f *cliFixture) {
			writeTools(t, filepath.Join(f.userHome, "tmp", "test-session"), "alpha", "1.0.0")
		}},
		{"another shell", func(t *testing.T, f *cliFixture) {
			writeTools(t, filepath.Join(f.userHome, "tmp", "20261224-4242"), "alpha", "1.0.0")
		}},
		{"current directory", func(t *testing.T, f *cliFixture) { writeTools(t, f.work, "alpha", "1.0.0") }},
		{"known project", func(t *testing.T, f *cliFixture) { f.project(t, "web", "1.0.0") }},
		{"another spelling of the name", func(t *testing.T, f *cliFixture) {
			writeTools(t, f.project(t, "web", "1.0.0"), "Alpha", "1.0.0")
		}},
		{"known project with .tool-versions", func(t *testing.T, f *cliFixture) {
			dir := t.TempDir()
			must(t, os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte("alpha 1.0.0\n"), 0644))
			f.know(t, dir)
		}},
		{"alias", func(t *testing.T, f *cliFixture) {
			f.run(t, "alias", "set", "alpha", "old", "1.0.0").mustSucceed(t, "alias set")
		}},
		{"no receipt", func(t *testing.T, f *cliFixture) {
			must(t, os.Remove(filepath.Join(alpha(f, "1.0.0"), ".vfox-receipt.json")))
		}},
		{"installation in progress", func(t *testing.T, f *cliFixture) {
			must(t, os.WriteFile(filepath.Join(f.shared, "cache", "alpha", ".v-1.0.0.installing"), nil, 0644))
		}},
		{"linked version", func(t *testing.T, f *cliFixture) {
			must(t, os.RemoveAll(alpha(f, "1.0.0")))
			f.run(t, "link", "alpha@1.0.0", f.external(t, "alphatool")).mustSucceed(t, "link")
		}},
		{"copy", func(t *testing.T, f *cliFixture) {
			must(t, os.RemoveAll(alpha(f, "1.0.0")))
			installWith(t, f, "alpha", "1.0.0", "1.0.0-db", "--as", "1.0.0-db")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := pruneFixture(t)
			mustOffer(t, f, "alpha", "2.0.0", "1.0.0")
			tt.keep(t, f)
			mustOffer(t, f, "alpha", "2.0.0")
		})
	}
}

// A partial version keeps the one that `vfox use` picks for it, and the other
// versions it could stand for stay candidates.
func TestPruneKeepsOneVersionForAPartialOne(t *testing.T) {
	f := pruneFixture(t)
	installWith(t, f, "alpha", "1.2.0", "1.2.0")
	f.project(t, "web", "1")
	mustOffer(t, f, "alpha", "2.0.0", "1.0.0")
}

// A name only the plugin knows keeps the version installed for it.
func TestPruneKeepsTheVersionInstalledForAName(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "beta", movingPlugin)
	f.env["BETA_LTS"] = "3.0.0"
	installWith(t, f, "beta", "lts", "3.0.0")
	installWith(t, f, "beta", "2.0.0", "2.0.0")
	mustOffer(t, f, "beta", "3.0.0", "2.0.0")

	writeTools(t, f.work, "beta", "lts")
	mustOffer(t, f, "beta", "2.0.0")
}

// `system` is not a version and keeps none.
func TestPruneSystemKeepsNothing(t *testing.T) {
	f := pruneFixture(t)
	f.project(t, "web", "system")
	mustOffer(t, f, "alpha", "2.0.0", "1.0.0")
}

// The legacy files of enabled plugins count in every project, as for vfox env.
func TestPruneReadsLegacyVersionFiles(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "legacy", legacyPlugin)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	for _, version := range []string{"1.0.0", "2.0.0", "3.0.0"} {
		installWith(t, f, "legacy", version, version)
	}
	web := t.TempDir()
	must(t, os.WriteFile(filepath.Join(web, ".legacy-version"), []byte("1.0.0\n"), 0644))
	f.know(t, web)
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("2.0.0\n"), 0644))
	mustOffer(t, f, "legacy", "3.0.0")
}

// vfox env passes over a legacy file its plugin cannot parse. What the file
// selects is not known then, so prune stops, unless .vfox.toml sets the tool.
func TestPruneStopsAtALegacyFileThePluginCannotParse(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "legacy", legacyPlugin+`function PLUGIN:ParseLegacyFile(ctx) error("no version in it") end`)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	installWith(t, f, "legacy", "1.0.0", "1.0.0")
	installWith(t, f, "legacy", "2.0.0", "2.0.0")
	web := t.TempDir()
	must(t, os.WriteFile(filepath.Join(web, ".legacy-version"), []byte("?"), 0644))
	f.know(t, web)

	r := f.run(t, "prune", "--dry-run").mustFail(t, "prune --dry-run")
	mustContain(t, "error", r.stderr, "cannot tell which", "the legacy plugin could not parse "+filepath.Join(web, ".legacy-version"), "no version in it")
	mustNotContain(t, "error", r.stderr, "stack traceback")
	mustNotContain(t, "prune --dry-run", r.stdout, "Would remove")

	writeTools(t, web, "legacy", "1.0.0")
	mustOffer(t, f, "legacy", "2.0.0")
}

func TestPruneNothingToPrune(t *testing.T) {
	f := pruneFixture(t)
	f.project(t, "web", "1.0.0")
	f.project(t, "api", "2.0.0")
	r := mustOffer(t, f, "alpha")
	mustContain(t, "prune --dry-run", r.stdout, "Nothing to prune. Checked global, 1 shell, the current directory, 2 known projects.")
}

// The first part of #1129 cannot remove anything.
func TestPruneWithoutDryRunStops(t *testing.T) {
	f := pruneFixture(t)
	r := f.run(t, "prune").mustFail(t, "prune")
	mustContain(t, "prune", r.output(), "cannot remove versions yet", "vfox prune --dry-run")
	mustOffer(t, f, "alpha", "2.0.0", "1.0.0")
}

func TestPruneLimitsTheRunToTheGivenSDKs(t *testing.T) {
	f := pruneFixture(t)
	installWith(t, f, "plain", "1.0.0", "1.0.0")
	mustOffer(t, f, "plain", "1.0.0")

	// The flag counts after the names too: once prune removes, it has to.
	out := f.run(t, "prune", "Plain", "plain", "--dry-run").mustSucceed(t, "prune plain --dry-run").stdout
	mustContain(t, "prune plain", out, "plain", "Would remove 1 version ")
	mustNotContain(t, "prune plain", out, "alpha")

	r := f.run(t, "prune", "--dry-run", "alpha", "nosuch").mustFail(t, "prune nosuch")
	mustContain(t, "prune nosuch", r.output(), "nosuch not supported")
	mustNotContain(t, "prune nosuch", r.output(), "Would remove")
}

// A plugin author keeps the plugin in a checkout and links it into the plugin
// directory, and its versions count like any other.
func TestPruneListsTheVersionsOfALinkedPlugin(t *testing.T) {
	f := pruneFixture(t)
	checkout, plugin := filepath.Join(f.root, "checkout"), filepath.Join(f.shared, "plugin", "alpha")
	must(t, os.Rename(plugin, checkout))
	linkDirectory(t, checkout, plugin)
	mustOffer(t, f, "alpha", "2.0.0", "1.0.0")
}

func TestPruneSkipsAnSDKWhosePluginDoesNotLoad(t *testing.T) {
	f := pruneFixture(t)
	f.writePlugin(t, "broken", "this is not Lua")
	r := mustOffer(t, f, "alpha", "2.0.0", "1.0.0")
	mustContain(t, "stderr", r.stderr, "Skipping broken, its plugin cannot be loaded")
}

// A project that is gone is skipped. The dry run leaves the list as it is: the
// project may be on a drive that is not there now.
func TestPruneSkipsVanishedProjects(t *testing.T) {
	f := pruneFixture(t)
	f.project(t, "web", "1.0.0")
	must(t, os.RemoveAll(f.project(t, "gone", "2.0.0")))
	must(t, os.Remove(filepath.Join(f.project(t, "moved-on", "2.0.0"), ".vfox.toml")))
	file := filepath.Join(f.root, "a-file-now")
	must(t, os.WriteFile(file, nil, 0644))
	f.know(t, file)
	before := readFile(t, f.projectsFile())

	r := mustOffer(t, f, "alpha", "2.0.0")
	mustContain(t, "prune --dry-run", r.stdout, "1 known project\n", "Skipped 3 known projects whose version file is gone or empty.")
	if after := readFile(t, f.projectsFile()); after != before {
		t.Errorf("prune --dry-run changed the projects file from %q to %q", before, after)
	}
}

// What a version file that cannot be read selects is not known, so prune must
// not say that nothing selects it.
func TestPruneStopsAtAVersionFileItCannotRead(t *testing.T) {
	broken := func(t *testing.T, dir string) {
		must(t, os.MkdirAll(dir, 0755))
		must(t, os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte("[tools\n"), 0644))
	}
	for _, tt := range []struct {
		name, want string
		breakIt    func(t *testing.T, f *cliFixture)
	}{
		{"global", "global scope", func(t *testing.T, f *cliFixture) { broken(t, f.userHome) }},
		{"another shell", "20261224-4242", func(t *testing.T, f *cliFixture) {
			broken(t, filepath.Join(f.userHome, "tmp", "20261224-4242"))
		}},
		{"current directory", "current directory", func(t *testing.T, f *cliFixture) { broken(t, f.work) }},
		{"known project", "remove its line from", func(t *testing.T, f *cliFixture) { broken(t, f.project(t, "web", "1.0.0")) }},
		{"projects file", "line 1 of", func(t *testing.T, f *cliFixture) { f.know(t, "web") }},
		{"known project out of reach", "permission denied", func(t *testing.T, f *cliFixture) {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("needs a directory this user may not enter")
			}
			dir := f.project(t, "web", "1.0.0")
			must(t, os.Chmod(dir, 0600))
			t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := pruneFixture(t)
			tt.breakIt(t, f)
			r := f.run(t, "prune", "--dry-run").mustFail(t, "prune --dry-run")
			mustContain(t, "error", r.stderr, "cannot tell which", tt.want)
			mustNotContain(t, "prune --dry-run", r.stdout, "Would remove")
		})
	}
}

// Only `use -p` and `install --all` say that a project uses its versions.
func TestKnownProjectsAreRecordedByUseAndInstallAll(t *testing.T) {
	f := pruneFixture(t)
	f.run(t, "use", "-s", "alpha@1.0.0").mustSucceed(t, "use -s")
	f.run(t, "install", "--all", "-y").mustSucceed(t, "install --all without a version file")
	f.run(t, "use", "-p", "alpha@9.9.9").mustFail(t, "use -p of a version that is not installed")
	if exists(f.projectsFile()) {
		t.Fatalf("a project was recorded: %q", readFile(t, f.projectsFile()))
	}

	f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p")
	f.run(t, "use", "-p", "alpha@2.0.0").mustSucceed(t, "use -p again")
	mustKnow(t, f, f.work)
	project := f.work

	f.work = filepath.Join(f.root, "cloned")
	writeTools(t, f.work, "alpha", "1.0.0")
	f.run(t, "install", "--all").mustSucceed(t, "install --all with everything installed")
	f.run(t, "install", "--all").mustSucceed(t, "install --all again")
	mustKnow(t, f, project, f.work)

	// From elsewhere, both projects keep their version.
	f.work = filepath.Join(f.root, "elsewhere")
	must(t, os.MkdirAll(f.work, 0755))
	mustOffer(t, f, "alpha")
}

// The list is not worth failing a command that has done its work.
func TestUseReportsAProjectItCannotRecord(t *testing.T) {
	f := pruneFixture(t)
	must(t, os.Mkdir(f.projectsFile(), 0755))
	out := f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p").output()
	mustContain(t, "use -p", out, "Now using", "Could not record this project")
}

// env runs at every prompt and must stay free of new writes, and the others
// only read as well.
func TestOtherCommandsLeaveTheKnownProjectsAlone(t *testing.T) {
	commands := [][]string{{"env", "-s", "bash"}, {"env", "--json"}, {"activate", "bash"}, {"current"}, {"current", "alpha"}, {"doctor"}}
	f := pruneFixture(t)
	writeTools(t, f.work, "alpha", "1.0.0")
	runAll := func(t *testing.T) {
		t.Helper()
		for _, args := range commands {
			f.run(t, args...).mustSucceed(t, args[0])
		}
	}

	runAll(t)
	if exists(f.projectsFile()) {
		t.Fatalf("one of %q recorded a project: %q", commands, readFile(t, f.projectsFile()))
	}

	f.project(t, "web", "1.0.0")
	must(t, os.RemoveAll(filepath.Join(f.root, "web"))) // nothing drops it either
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	must(t, os.Chtimes(f.projectsFile(), old, old))
	before := readFile(t, f.projectsFile())
	runAll(t)
	info, err := os.Stat(f.projectsFile())
	must(t, err)
	if after := readFile(t, f.projectsFile()); after != before || !info.ModTime().Equal(old) {
		t.Errorf("one of %q wrote the projects file: %q, was %q", commands, after, before)
	}
}

func TestFormatSize(t *testing.T) {
	for bytes, want := range map[int64]string{
		0: "0 B", 999: "999 B", 1000: "1.0 kB", 12_345: "12 kB", 12_000_000: "12 MB", 1_500_000_000: "1.5 GB", 2_000_000_000_000_000: "2000 TB",
	} {
		if got := formatSize(bytes); got != want {
			t.Errorf("formatSize(%d) = %q, want %q", bytes, got, want)
		}
	}
}
