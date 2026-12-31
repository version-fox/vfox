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
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

// outdatedRow is one entry of `vfox list --outdated --json`.
type outdatedRow struct {
	SDK       string  `json:"sdk"`
	Installed string  `json:"installed"`
	Requested *string `json:"requested"`
	Wanted    *string `json:"wanted"`
	Latest    *string `json:"latest"`
	Scope     *string `json:"scope"`
	Status    string  `json:"status"`
	Reason    *string `json:"reason"`
}

// outdatedPlugin is an SDK whose catalog is picked when it loads, from ALPHA_CATALOG:
// "new" has releases that "old" does not. @AVAILABLE@ and @PREINSTALL@ are the bodies
// of those two hooks, and @NAME@ is the name of the plugin.
const outdatedPlugin = `PLUGIN = {name="@NAME@", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
local old = {"2.0.0", "1.2.0", "1.1.0", "1.0.0"}
local new = {"2.1.0", "2.0.0", "1.3.0", "1.2.0", "1.1.0", "1.0.0"}
local catalog = old
if os.getenv("ALPHA_CATALOG") == "new" then catalog = new end
function PLUGIN:Available(ctx)
@AVAILABLE@
end
function PLUGIN:PreInstall(ctx)
@PREINSTALL@
end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
`

// listCatalog is the body of Available that lists the catalog, newest first.
const listCatalog = `  local result = {}
  for i, v in ipairs(catalog) do result[i] = {version=v} end
  return result`

// newestOneX is the body of PreInstall that maps "1" to the newest 1.x of the
// catalog and answers any other version with itself.
const newestOneX = `  if ctx.version == "1" then
    for _, v in ipairs(catalog) do
      if v:match("^1%.") then return {version=v} end
    end
  end
  return {version=ctx.version}`

// recordingPreInstall writes the version, the flavor option and the number of
// installed SDKs that PreInstall receives to the file "seen", then behaves like
// newestOneX.
const recordingPreInstall = `  local installed = "nil"
  if ctx.installedSdks ~= nil then
    local n = 0
    for _ in pairs(ctx.installedSdks) do n = n + 1 end
    installed = tostring(n)
  end
  local log = assert(io.open("seen", "a"))
  log:write(ctx.version, " flavor=", tostring(ctx.options and ctx.options.flavor), " installed=", installed, "\n")
  log:close()
` + newestOneX

// outdatedPluginSource is the alpha-style plugin with the given hook bodies.
func outdatedPluginSource(name, available, preInstall string) string {
	source := strings.Replace(outdatedPlugin, "@NAME@", name, 1)
	source = strings.Replace(source, "@AVAILABLE@", available, 1)
	return strings.Replace(source, "@PREINSTALL@", preInstall, 1)
}

// availableReturning is the body of Available that lists the given versions in order.
func availableReturning(versions ...string) string {
	entries := make([]string, len(versions))
	for i, v := range versions {
		entries[i] = fmt.Sprintf(`{version=%q}`, v)
	}
	return "  return {" + strings.Join(entries, ", ") + "}"
}

// newOutdatedBase is a vfox home with the plugin alpha, which reads its catalog from
// ALPHA_CATALOG, and nothing installed or selected. Nothing here selects an SDK
// globally through a command, so the tests also run on a developer's Windows.
func newOutdatedBase(t *testing.T) *cliFixture {
	t.Helper()
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "alpha", outdatedPluginSource("alpha", listCatalog, newestOneX))
	f.env["ALPHA_CATALOG"] = "new"
	return f
}

// newOutdatedFixture has alpha@1 installed under the old catalog, which makes
// 1.2.0 with the request 1, and the new catalog from then on.
func newOutdatedFixture(t *testing.T) *cliFixture {
	t.Helper()
	f := newOutdatedBase(t)
	f.installAlpha(t, "old", "1")
	return f
}

// installAlpha installs alpha@request with the plugin reading the given catalog,
// and leaves the catalog as the new one.
func (f *cliFixture) installAlpha(t *testing.T, catalog, request string) {
	t.Helper()
	f.env["ALPHA_CATALOG"] = catalog
	f.run(t, "install", "-y", "alpha@"+request).mustSucceed(t, "install alpha@"+request)
	f.env["ALPHA_CATALOG"] = "new"
}

// writeOutdatedTools writes a [tools] file with the given lines into dir. It is the
// project file for f.work, the global one for f.userHome, and the session one for
// the directory that __VFOX_CURTMPPATH names.
func writeOutdatedTools(t *testing.T, dir string, lines ...string) {
	t.Helper()
	must(t, os.MkdirAll(dir, 0755))
	must(t, os.WriteFile(filepath.Join(dir, ".vfox.toml"), []byte("[tools]\n"+strings.Join(lines, "\n")+"\n"), 0644))
}

// outdatedJSON runs `vfox list <args> --outdated --json` and returns its rows.
func outdatedJSON(t *testing.T, f *cliFixture, args ...string) []outdatedRow {
	t.Helper()
	what := strings.TrimSpace("list " + strings.Join(args, " ") + " --outdated --json")
	r := f.run(t, append(append([]string{"list"}, args...), "--outdated", "--json")...).mustSucceed(t, what)
	var doc struct {
		SDKs []outdatedRow `json:"sdks"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%s printed %q: %v", what, r.stdout, err)
	}
	return doc.SDKs
}

func mustOutdatedRows(t *testing.T, what string, got, want []outdatedRow) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Errorf("%s: %s, want %s", what, gotJSON, wantJSON)
	}
}

// mustBePlain fails when text holds a control character other than a line break.
func mustBePlain(t *testing.T, what, text string) {
	t.Helper()
	for _, r := range text {
		if r != '\n' && unicode.IsControl(r) {
			t.Errorf("%s has the control character %U:\n%q", what, r, text)
			return
		}
	}
}

// snapshotTree returns every file and folder under root with its content, leaving
// out the availability cache.
func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".available.cache" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if target, err := os.Readlink(path); err == nil { // a junction on Windows
			tree[rel] = "link to " + target
			return nil
		}
		if d.IsDir() {
			tree[rel+string(filepath.Separator)] = "<dir>"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		tree[rel] = string(data)
		return nil
	}))
	return tree
}

const emptyOutdatedJSON = "{\n  \"sdks\": []\n}\n"

const outdatedHeader = "SDK    INSTALLED  REQUESTED  WANTED  LATEST  SCOPE    STATUS\n"

// outdatedAlphaText is the table for alpha alone, which is outdated.
const outdatedAlphaText = outdatedHeader +
	"alpha  1.2.0      1          1.3.0   2.1.0   project  outdated\n" +
	"Checked 1 version in effect: 1 outdated, 0 newer, 0 not checked, 0 current.\n"

// outdatedAlphaJSON is the document for alpha alone.
const outdatedAlphaJSON = `{
  "sdks": [
    {
      "sdk": "alpha",
      "installed": "1.2.0",
      "requested": "1",
      "wanted": "1.3.0",
      "latest": "2.1.0",
      "scope": "project",
      "status": "outdated",
      "reason": null
    }
  ]
}
`

// outdatedGoldenText is the table for the four SDKs of newOutdatedGoldenFixture.
const outdatedGoldenText = outdatedHeader +
	"alpha  1.2.0      1          1.3.0   2.1.0   project  outdated\n" +
	"beta   2.0.0      2.0.0      -       3.0.0   project  newer\n" +
	"gamma  17-system  -          -       -       project  unchecked (linked)\n" +
	"Checked 4 versions in effect: 1 outdated, 1 newer, 1 not checked, 1 current.\n"

// outdatedGoldenJSON is the document for the four SDKs of newOutdatedGoldenFixture.
const outdatedGoldenJSON = `{
  "sdks": [
    {
      "sdk": "alpha",
      "installed": "1.2.0",
      "requested": "1",
      "wanted": "1.3.0",
      "latest": "2.1.0",
      "scope": "project",
      "status": "outdated",
      "reason": null
    },
    {
      "sdk": "beta",
      "installed": "2.0.0",
      "requested": "2.0.0",
      "wanted": null,
      "latest": "3.0.0",
      "scope": "project",
      "status": "newer",
      "reason": null
    },
    {
      "sdk": "gamma",
      "installed": "17-system",
      "requested": null,
      "wanted": null,
      "latest": null,
      "scope": "project",
      "status": "unchecked",
      "reason": "linked"
    }
  ]
}
`

// newOutdatedGoldenFixture has four SDKs in effect for the project: alpha is
// outdated, beta is newer, gamma is linked and not checked, and delta is current.
func newOutdatedGoldenFixture(t *testing.T) *cliFixture {
	t.Helper()
	f := newOutdatedFixture(t)
	f.writePlugin(t, "beta", outdatedPluginSource("beta", availableReturning("3.0.0", "2.0.0", "1.0.0"), newestOneX))
	f.writePlugin(t, "gamma", outdatedPluginSource("gamma", availableReturning("1.0.0"), newestOneX))
	f.writePlugin(t, "delta", outdatedPluginSource("delta", availableReturning("1.0.0"), newestOneX))
	f.run(t, "install", "-y", "beta@2.0.0").mustSucceed(t, "install beta@2.0.0")
	f.run(t, "install", "-y", "delta@1.0.0").mustSucceed(t, "install delta@1.0.0")
	f.run(t, "link", "gamma@17-system", f.external(t, "gammatool")).mustSucceed(t, "link gamma@17-system")
	writeOutdatedTools(t, f.work, `alpha = "1.2.0"`, `beta = "2.0.0"`, `delta = "1.0.0"`, `gamma = "17-system"`)
	return f
}

func sp(s string) *string { return &s }

// The verdict of each version in effect, and each reason it is not checked. Every
// row is compared as a whole, both for `list --outdated` and for `list alpha --outdated`.
func TestOutdatedVerdictsAndReasons(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *cliFixture)
		want  outdatedRow
	}{
		{
			name: "outdated by request",
			setup: func(t *testing.T, f *cliFixture) {
				f.installAlpha(t, "old", "1")
				writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)
			},
			want: outdatedRow{"alpha", "1.2.0", sp("1"), sp("1.3.0"), sp("2.1.0"), sp("project"), "outdated", nil},
		},
		{
			name: "exact pin is newer, nothing wanted",
			setup: func(t *testing.T, f *cliFixture) {
				f.installAlpha(t, "new", "1.2.0")
				writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)
			},
			want: outdatedRow{"alpha", "1.2.0", sp("1.2.0"), nil, sp("2.1.0"), sp("project"), "newer", nil},
		},
		{
			name: "newer major only",
			setup: func(t *testing.T, f *cliFixture) {
				f.installAlpha(t, "new", "1")
				writeOutdatedTools(t, f.work, `alpha = "1.3.0"`)
			},
			want: outdatedRow{"alpha", "1.3.0", sp("1"), sp("1.3.0"), sp("2.1.0"), sp("project"), "newer", nil},
		},
		{
			name: "no receipt",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.2.0", "alphatool")
				writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)
			},
			want: outdatedRow{"alpha", "1.2.0", nil, nil, nil, sp("project"), "unchecked", sp("no receipt")},
		},
		{
			name: "adopted receipt",
			setup: func(t *testing.T, f *cliFixture) {
				f.installOnDisk(t, "alpha", "1.2.0", "alphatool")
				f.run(t, "doctor", "--adopt", "alpha").mustSucceed(t, "doctor --adopt alpha")
				writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)
			},
			want: outdatedRow{"alpha", "1.2.0", nil, nil, nil, sp("project"), "unchecked", sp("no request recorded")},
		},
		{
			name: "linked",
			setup: func(t *testing.T, f *cliFixture) {
				f.run(t, "link", "alpha@17-system", f.external(t, "alphatool")).mustSucceed(t, "link")
				writeOutdatedTools(t, f.work, `alpha = "17-system"`)
			},
			want: outdatedRow{"alpha", "17-system", nil, nil, nil, sp("project"), "unchecked", sp("linked")},
		},
		{
			name: "copy made with install --as",
			setup: func(t *testing.T, f *cliFixture) {
				f.installAlpha(t, "old", "1")
				f.run(t, "install", "-y", "--as", "db", "alpha@1").mustSucceed(t, "install --as db")
				writeOutdatedTools(t, f.work, `alpha = "db"`)
			},
			want: outdatedRow{"alpha", "db", sp("1"), nil, nil, sp("project"), "unchecked", sp("copy")},
		},
		{
			name: "names cannot be ordered",
			setup: func(t *testing.T, f *cliFixture) {
				f.writePlugin(t, "alpha", outdatedPluginSource("alpha", availableReturning("OTP-29.2.0"), newestOneX))
				f.installAlpha(t, "new", "OTP-29.1.2")
				writeOutdatedTools(t, f.work, `alpha = "OTP-29.1.2"`)
			},
			want: outdatedRow{"alpha", "OTP-29.1.2", sp("OTP-29.1.2"), nil, sp("OTP-29.2.0"), sp("project"), "unchecked", sp("names cannot be ordered")},
		},
		{
			name: "another vendor's suffix",
			setup: func(t *testing.T, f *cliFixture) {
				f.writePlugin(t, "alpha", outdatedPluginSource("alpha", availableReturning("21.0.12+1-tem"), newestOneX))
				f.installAlpha(t, "new", "21.0.9+10-amzn")
				writeOutdatedTools(t, f.work, `alpha = "21.0.9+10-amzn"`)
			},
			want: outdatedRow{"alpha", "21.0.9+10-amzn", sp("21.0.9+10-amzn"), nil, sp("21.0.12+1-tem"), sp("project"), "unchecked", sp("names differ after the numbers")},
		},
		{
			name: "same vendor with a newer build",
			setup: func(t *testing.T, f *cliFixture) {
				f.writePlugin(t, "alpha", outdatedPluginSource("alpha", availableReturning("21.0.12+1-tem"), newestOneX))
				f.installAlpha(t, "new", "21.0.9+10-tem")
				writeOutdatedTools(t, f.work, `alpha = "21.0.9+10-tem"`)
			},
			want: outdatedRow{"alpha", "21.0.9+10-tem", sp("21.0.9+10-tem"), nil, sp("21.0.12+1-tem"), sp("project"), "newer", nil},
		},
		{
			name: "PreInstall fails",
			setup: func(t *testing.T, f *cliFixture) {
				f.installAlpha(t, "old", "1")
				f.writePlugin(t, "alpha", outdatedPluginSource("alpha", listCatalog, `  error("boom", 0)`))
				writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)
			},
			want: outdatedRow{"alpha", "1.2.0", sp("1"), nil, nil, sp("project"), "unchecked", sp("plugin [PreInstall] method error: boom")},
		},
		{
			name: "Available fails",
			setup: func(t *testing.T, f *cliFixture) {
				f.installAlpha(t, "old", "1")
				f.writePlugin(t, "alpha", outdatedPluginSource("alpha", `  error("boom", 0)`, newestOneX))
				writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)
			},
			want: outdatedRow{"alpha", "1.2.0", sp("1"), sp("1.3.0"), nil, sp("project"), "unchecked", sp("plugin [Available] method error: boom")},
		},
		{
			name: "latest was asked for",
			setup: func(t *testing.T, f *cliFixture) {
				f.installAlpha(t, "old", "2.0.0")
				receipt := filepath.Join(f.shared, "cache", "alpha", "v-2.0.0", ".vfox-receipt.json")
				content := readFile(t, receipt)
				edited := strings.Replace(content, `"requested": "2.0.0"`, `"requested": "latest"`, 1)
				if edited == content {
					t.Fatalf("the receipt has no request to edit: %s", content)
				}
				must(t, os.WriteFile(receipt, []byte(edited), 0644))
				// install never gives latest to PreInstall, so the check must not either.
				f.writePlugin(t, "alpha", outdatedPluginSource("alpha", listCatalog,
					`  if ctx.version == "latest" then error("asked for latest") end`+"\n"+newestOneX))
				writeOutdatedTools(t, f.work, `alpha = "2.0.0"`)
			},
			want: outdatedRow{"alpha", "2.0.0", sp("latest"), sp("2.1.0"), sp("2.1.0"), sp("project"), "outdated", nil},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOutdatedBase(t)
			tc.setup(t, f)
			mustOutdatedRows(t, "list --outdated --json", outdatedJSON(t, f), []outdatedRow{tc.want})
			mustOutdatedRows(t, "list alpha --outdated --json", outdatedJSON(t, f, "alpha"), []outdatedRow{tc.want})
		})
	}
}

// A version in effect that is current is counted in the summary and not listed.
func TestOutdatedCurrentIsCountedNotListed(t *testing.T) {
	f := newOutdatedBase(t)
	f.installAlpha(t, "new", "2.1.0")
	writeOutdatedTools(t, f.work, `alpha = "2.1.0"`)

	if got := f.run(t, "list", "--outdated", "--json").mustSucceed(t, "list --outdated --json").stdout; got != emptyOutdatedJSON {
		t.Errorf("list --outdated --json = %q, want %q", got, emptyOutdatedJSON)
	}
	want := "Checked 1 version in effect: 0 outdated, 0 newer, 0 not checked, 1 current.\n"
	if got := f.run(t, "list", "--outdated").mustSucceed(t, "list --outdated").stdout; got != want {
		t.Errorf("list --outdated = %q, want %q", got, want)
	}
}

// The verdict depends on the version in effect: the scope it comes from is named.
func TestOutdatedScopes(t *testing.T) {
	outdated := func(scope string) []outdatedRow {
		return []outdatedRow{{"alpha", "1.2.0", sp("1"), sp("1.3.0"), sp("2.1.0"), sp(scope), "outdated", nil}}
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, f *cliFixture)
		rows  []outdatedRow
	}{
		{
			name: "session",
			setup: func(t *testing.T, f *cliFixture) {
				writeOutdatedTools(t, filepath.Join(f.userHome, "tmp", "test-session"), `alpha = "1.2.0"`)
			},
			rows: outdated("session"),
		},
		{
			name: "global",
			setup: func(t *testing.T, f *cliFixture) {
				writeOutdatedTools(t, f.userHome, `alpha = "1.2.0"`)
			},
			rows: outdated("global"),
		},
		{
			name: "project asks for a version that is not installed, so global is in effect",
			setup: func(t *testing.T, f *cliFixture) {
				writeOutdatedTools(t, f.userHome, `alpha = "1.2.0"`)
				writeOutdatedTools(t, f.work, `alpha = "9.9.9"`)
			},
			rows: outdated("global"),
		},
		{
			name: "system has no row",
			setup: func(t *testing.T, f *cliFixture) {
				writeOutdatedTools(t, f.work, `alpha = "system"`)
			},
			rows: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOutdatedFixture(t)
			tc.setup(t, f)
			mustOutdatedRows(t, "list --outdated --json", outdatedJSON(t, f), tc.rows)
			if tc.rows == nil {
				mustNotContain(t, "list --outdated", f.run(t, "list", "--outdated").mustSucceed(t, "list --outdated").stdout, "alpha")
			}
		})
	}
}

// A legacy version file, such as one for .legacy-version, is the project's version.
func TestOutdatedReadsALegacyVersionFile(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writePlugin(t, "legacy", strings.Replace(legacyPlugin,
		`function PLUGIN:Available(ctx) return {{version="1.0.0"}} end`,
		`function PLUGIN:Available(ctx) return {{version="2.0.0"}, {version="1.0.0"}} end`, 1))
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("legacy true\n"), 0644))
	f.run(t, "install", "-y", "legacy@1.0.0").mustSucceed(t, "install legacy@1.0.0")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))

	mustOutdatedRows(t, "list --outdated --json", outdatedJSON(t, f), []outdatedRow{
		{"legacy", "1.0.0", sp("1.0.0"), nil, sp("2.0.0"), sp("project"), "newer", nil},
	})
}

// The options recorded in the receipt reach PreInstall, and PreInstall gets no
// installed SDKs.
func TestOutdatedPassesTheRecordedOptions(t *testing.T) {
	f := newOutdatedBase(t)
	f.writePlugin(t, "alpha", outdatedPluginSource("alpha", listCatalog, recordingPreInstall))
	f.env["ALPHA_CATALOG"] = "old"
	writeOutdatedTools(t, f.work, `alpha = { version = "1", flavor = "zts" }`)
	f.run(t, "install", "--all", "-y").mustSucceed(t, "install --all")
	f.env["ALPHA_CATALOG"] = "new"
	// Another flavor in the entry by now: the one in the receipt counts.
	writeOutdatedTools(t, f.work, `alpha = { version = "1.2.0", flavor = "nts" }`)
	must(t, os.Remove(filepath.Join(f.work, "seen")))

	mustOutdatedRows(t, "list --outdated --json", outdatedJSON(t, f), []outdatedRow{
		{"alpha", "1.2.0", sp("1"), sp("1.3.0"), sp("2.1.0"), sp("project"), "outdated", nil},
	})
	if got := readFile(t, filepath.Join(f.work, "seen")); got != "1 flavor=zts installed=0\n" {
		t.Errorf("PreInstall received %q, want %q", got, "1 flavor=zts installed=0\n")
	}
}

// A reinstall is asked for the exact version, but the version still stands for what it
// was installed as, so the verdict stays the same.
func TestOutdatedAfterAReinstall(t *testing.T) {
	for _, tc := range []struct {
		name, request string
		want          outdatedRow
	}{
		{"partial request", "1", outdatedRow{"alpha", "1.2.0", sp("1"), sp("1.3.0"), sp("2.1.0"), sp("project"), "outdated", nil}},
		{"exact version", "1.2.0", outdatedRow{"alpha", "1.2.0", sp("1.2.0"), nil, sp("2.1.0"), sp("project"), "newer", nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOutdatedBase(t)
			f.installAlpha(t, "old", tc.request)
			writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)
			for _, when := range []string{"before the reinstall", "after it", "after a second one"} {
				mustOutdatedRows(t, when, outdatedJSON(t, f), []outdatedRow{tc.want})
				f.run(t, "install", "-y", "--reinstall", "alpha@1.2.0").mustSucceed(t, "install --reinstall")
			}
		})
	}
}

func TestOutdatedNamedSDK(t *testing.T) {
	t.Run("no version in effect", func(t *testing.T) {
		f := newOutdatedFixture(t)
		r := f.run(t, "list", "alpha", "--outdated").mustSucceed(t, "list alpha --outdated")
		mustContain(t, "stderr", r.stderr, "no version of alpha is in effect here")
		if r.stdout != "" {
			t.Errorf("list alpha --outdated printed %q to stdout", r.stdout)
		}
		if got := f.run(t, "list", "alpha", "--outdated", "--json").mustSucceed(t, "list alpha --outdated --json").stdout; got != emptyOutdatedJSON {
			t.Errorf("list alpha --outdated --json = %q, want %q", got, emptyOutdatedJSON)
		}
	})
	t.Run("SDK not added", func(t *testing.T) {
		f := newOutdatedFixture(t)
		for _, args := range [][]string{{"list", "nosuch", "--outdated"}, {"list", "nosuch", "--outdated", "--json"}} {
			what := strings.Join(args, " ")
			r := f.run(t, args...).mustFail(t, what)
			mustContain(t, what, r.stderr, "not supported")
			if r.stdout != "" {
				t.Errorf("%s printed %q to stdout", what, r.stdout)
			}
		}
	})
	t.Run("unreadable version file", func(t *testing.T) {
		f := newOutdatedFixture(t)
		writeOutdatedTools(t, f.work, "alpha =")
		for _, args := range [][]string{{"list", "--outdated"}, {"list", "--outdated", "--json"}} {
			what := strings.Join(args, " ")
			if r := f.run(t, args...).mustFail(t, what); r.stdout != "" {
				t.Errorf("%s printed %q to stdout", what, r.stdout)
			}
		}
	})
}

// What plugins print goes to stderr, and stdout keeps exactly the table or the document.
func TestOutdatedPluginOutputGoesToStderr(t *testing.T) {
	f := newOutdatedFixture(t)
	noisy := `print("loading noise")` + "\n" + outdatedPluginSource("alpha",
		"  print(\"available noise\")\n"+listCatalog,
		"  print(\"pre-install noise\")\n"+newestOneX)
	f.writePlugin(t, "alpha", noisy)
	writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)

	r := f.run(t, "list", "--outdated").mustSucceed(t, "list --outdated")
	if r.stdout != outdatedAlphaText {
		t.Errorf("list --outdated stdout = %q, want %q", r.stdout, outdatedAlphaText)
	}
	for _, noise := range []string{"loading noise", "available noise", "pre-install noise"} {
		mustContain(t, "list --outdated stderr", r.stderr, noise)
	}
	if got := f.run(t, "list", "--outdated", "--json").mustSucceed(t, "list --outdated --json").stdout; got != outdatedAlphaJSON {
		t.Errorf("list --outdated --json stdout = %q, want %q", got, outdatedAlphaJSON)
	}
}

// A hook error with a line break and an escape sequence is still one row, with no
// control characters in it.
func TestOutdatedHookErrorStaysOneRow(t *testing.T) {
	f := newOutdatedFixture(t)
	f.writePlugin(t, "alpha", outdatedPluginSource("alpha", listCatalog, `  error("boom\nsecond line\27[2K", 0)`))
	writeOutdatedTools(t, f.work, `alpha = "1.2.0"`)

	text := f.run(t, "list", "--outdated").mustSucceed(t, "list --outdated").stdout
	want := outdatedHeader +
		"alpha  1.2.0      1          -       -       project  unchecked (plugin [PreInstall] method error: boom second line[2K)\n" +
		"Checked 1 version in effect: 0 outdated, 0 newer, 1 not checked, 0 current.\n"
	if text != want {
		t.Errorf("list --outdated = %q, want %q", text, want)
	}
	mustBePlain(t, "list --outdated stdout", text)

	raw := f.run(t, "list", "--outdated", "--json").mustSucceed(t, "list --outdated --json").stdout
	mustBePlain(t, "list --outdated --json stdout", raw)
	mustOutdatedRows(t, "list --outdated --json", outdatedJSON(t, f), []outdatedRow{
		{"alpha", "1.2.0", sp("1"), nil, nil, sp("project"), "unchecked", sp("plugin [PreInstall] method error: boom\nsecond line\x1b[2K")},
	})
}

// Golden text and JSON for several SDKs, with the summary.
func TestOutdatedGoldenTextAndJSON(t *testing.T) {
	f := newOutdatedGoldenFixture(t)
	if got := f.run(t, "list", "--outdated").mustSucceed(t, "list --outdated").stdout; got != outdatedGoldenText {
		t.Errorf("list --outdated stdout:\n%s\nwant:\n%s", got, outdatedGoldenText)
	}
	if got := f.run(t, "list", "--outdated", "--json").mustSucceed(t, "list --outdated --json").stdout; got != outdatedGoldenJSON {
		t.Errorf("list --outdated --json stdout:\n%s\nwant:\n%s", got, outdatedGoldenJSON)
	}
}

// Listing for the verdicts writes nothing: no scope file, no receipt, no cache
// other than the availability cache.
func TestOutdatedWritesNothing(t *testing.T) {
	f := newOutdatedGoldenFixture(t)
	before := snapshotTree(t, f.root)
	f.run(t, "list", "--outdated").mustSucceed(t, "list --outdated")
	f.run(t, "list", "--outdated", "--json").mustSucceed(t, "list --outdated --json")
	f.run(t, "list", "alpha", "--outdated", "--json").mustSucceed(t, "list alpha --outdated --json")
	if after := snapshotTree(t, f.root); !reflect.DeepEqual(before, after) {
		t.Errorf("list --outdated changed the files:\nbefore: %v\nafter: %v", before, after)
	}
}
