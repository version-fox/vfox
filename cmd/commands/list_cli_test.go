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
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/sdk"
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

// newMixedListFixture has every kind of version of alpha (linked, installed, with
// aliases, and a copy made with install --as), and none of plain. It returns the
// directory the linked version leads to.
func newMixedListFixture(t *testing.T) (*cliFixture, string) {
	t.Helper()
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "1.1.0", "alphatool")
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@17-system", external).mustSucceed(t, "link")
	f.run(t, "install", "--as", "db", "alpha@1.0.0").mustSucceed(t, "install --as")
	f.run(t, "alias", "set", "alpha", "b1", "1.1.0").mustSucceed(t, "alias set b1")
	f.run(t, "alias", "set", "alpha", "a1", "1.1.0").mustSucceed(t, "alias set a1")
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte("[tools]\nalpha = \"1.1.0\"\n"), 0644))
	return f, external
}

const mixedListJSON = `{
  "sdks": [
    {
      "sdk": "alpha",
      "versions": [
        {
          "version": "17-system",
          "origin": "linked",
          "target": EXTERNAL,
          "resolved": null,
          "aliases": []
        },
        {
          "version": "1.1.0",
          "origin": "installed",
          "target": null,
          "resolved": null,
          "aliases": [
            "a1",
            "b1"
          ]
        },
        {
          "version": "1.0.0",
          "origin": "installed",
          "target": null,
          "resolved": null,
          "aliases": []
        },
        {
          "version": "db",
          "origin": "installed",
          "target": null,
          "resolved": "1.0.0",
          "aliases": []
        }
      ]
    }PLAIN
  ]
}
`

// Every key is there in a fixed order, null when there is nothing to report, and
// an SDK without versions has an empty list. A named SDK gets the same document
// with one entry, and nothing in it depends on NO_COLOR.
func TestListJSON(t *testing.T) {
	f, external := newMixedListFixture(t)
	golden := strings.Replace(mixedListJSON, "EXTERNAL", mustJSONString(t, external), 1)
	all := strings.Replace(golden, "PLAIN", `,
    {
      "sdk": "plain",
      "versions": []
    }`, 1)
	alpha := strings.Replace(golden, "PLAIN", "", 1)
	plain := `{
  "sdks": [
    {
      "sdk": "plain",
      "versions": []
    }
  ]
}
`
	for _, noColor := range []string{"-", "1"} {
		f.env["NO_COLOR"] = noColor
		for _, tt := range []struct {
			args []string
			want string
		}{
			{[]string{"list", "--json"}, all},
			{[]string{"ls", "--json"}, all},
			{[]string{"list", "--json", "alpha"}, alpha},
			{[]string{"list", "ALPHA", "--json"}, alpha},
			{[]string{"list", "--json", "plain"}, plain},
		} {
			name := strings.Join(tt.args, " ")
			if got := f.runProcess(t, tt.args...).mustSucceed(t, name).stdout; got != tt.want {
				t.Errorf("%s (NO_COLOR %s) = %s\nwant %s", name, noColor, got, tt.want)
			}
		}
	}
}

// The text is for people and stays as it was, also with --json=false.
func TestListTextIsNotChangedByTheJSONFlag(t *testing.T) {
	f, external := newMixedListFixture(t)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, `All installed sdk versions
├─┬alpha
│ ├──17-system (linked → ` + external + `)
│ ├──1.1.0 [alias: a1, b1]
│ ├──1.0.0
│ └──db (1.0.0)
└──plain

`},
		{[]string{"alpha"}, `-> 17-system (linked → ` + external + `)
-> 1.1.0 [alias: a1, b1] <— current
-> 1.0.0
-> db (1.0.0)
`},
	} {
		for _, flag := range [][]string{nil, {"--json=false"}} {
			args := append(append([]string{"list"}, flag...), tt.args...)
			name := strings.Join(args, " ")
			out := f.run(t, args...).mustSucceed(t, name).stdout
			if got := colorSequence.ReplaceAllString(out, ""); got != tt.want {
				t.Errorf("%s = %q, want %q", name, got, tt.want)
			}
		}
	}
}

// An empty list is an answer for --json. The text output calls it an error.
func TestListJSONWithNothingToList(t *testing.T) {
	f := newCLIFixture(t, false)
	mustContain(t, "list plain", f.run(t, "list", "plain").mustFail(t, "list plain").stderr, "no available version")

	must(t, os.RemoveAll(filepath.Join(f.shared, "plugin")))
	mustContain(t, "list", f.run(t, "list").mustFail(t, "list").stderr, "you don't have any sdk installed yet")
	r := f.run(t, "list", "--json").mustSucceed(t, "list --json without SDKs")
	if want := "{\n  \"sdks\": []\n}\n"; r.stdout != want {
		t.Errorf("list --json without SDKs = %q, want %q", r.stdout, want)
	}
}

func TestListJSONFailsWithNothingOnStdout(t *testing.T) {
	f := newCLIFixture(t, false)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"list", "--json", "nosuchsdk"}, "nosuchsdk not supported"},
		{[]string{"list", "--json", "alpha", "plain"}, "usage: vfox list [<sdk>]"},
	} {
		name := strings.Join(tt.args, " ")
		r := f.run(t, tt.args...)
		if r.code != 1 || r.stdout != "" {
			t.Errorf("%s: exit status %d and stdout %q, want 1 and nothing", name, r.code, r.stdout)
		}
		mustContain(t, name+" stderr", r.stderr, tt.want)
	}
}

// The JSON does not name the current version, so no version file is read for it.
func TestListJSONReadsNoVersionFiles(t *testing.T) {
	f := newLegacyCurrentFixture(t, "1.0.0")
	f.writePlugin(t, "legacy", legacyPlugin+`
function PLUGIN:ParseLegacyFile(ctx)
  assert(io.open("legacy-read", "w")):close()
  return {version="1.0.0"}
end
`)
	f.installOnDisk(t, "legacy", "1.0.0", "legacytool")
	must(t, os.WriteFile(filepath.Join(f.work, ".legacy-version"), []byte("1.0.0\n"), 0644))
	marker := filepath.Join(f.work, "legacy-read")

	f.run(t, "list", "--json", "legacy").mustSucceed(t, "list --json legacy")
	if exists(marker) {
		t.Error("list --json read the legacy version file")
	}
	f.run(t, "list", "legacy").mustSucceed(t, "list legacy")
	if !exists(marker) {
		t.Error("list no longer reads the legacy version file, so this test shows nothing")
	}
}

// describedSdk has one version, with the given description of it.
type describedSdk struct {
	sdk.Sdk
	installation *sdk.Installation
	err          error
}

func (s describedSdk) Installation(sdk.Version) (*sdk.Installation, error) {
	return s.installation, s.err
}

// The JSON of a version says what its label in the text output says.
func TestListedVersionSaysWhatTheLabelSays(t *testing.T) {
	for _, tt := range []struct {
		name        string
		sdk         describedSdk
		label, json string
	}{
		{"linked, target unknown", describedSdk{installation: &sdk.Installation{Origin: sdk.OriginLinked}},
			"1.0.0 (linked)", `{"version":"1.0.0","origin":"linked","target":null,"resolved":null,"aliases":[]}`},
		{"installed, a link of the plugin inside", describedSdk{installation: &sdk.Installation{Origin: sdk.OriginInstalled, Target: "/opt/x"}},
			"1.0.0", `{"version":"1.0.0","origin":"installed","target":null,"resolved":null,"aliases":[]}`},
		{"resolved to its own name", describedSdk{installation: &sdk.Installation{Origin: sdk.OriginInstalled, Receipt: &sdk.Receipt{Resolved: "1.0.0"}}},
			"1.0.0", `{"version":"1.0.0","origin":"installed","target":null,"resolved":null,"aliases":[]}`},
		{"gone meanwhile", describedSdk{err: errors.New("not installed")},
			"1.0.0", `{"version":"1.0.0","origin":"installed","target":null,"resolved":null,"aliases":[]}`},
	} {
		if got := versionLabel(tt.sdk, "1.0.0", nil); got != tt.label {
			t.Errorf("%s: label = %q, want %q", tt.name, got, tt.label)
		}
		got, err := json.Marshal(listedVersionOf(tt.sdk, "1.0.0", nil))
		must(t, err)
		if string(got) != tt.json {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.json)
		}
	}
}
