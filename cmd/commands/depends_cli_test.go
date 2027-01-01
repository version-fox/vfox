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
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

const dependsFinding = "sdk.dependency-unselected"

// writeDependentPlugin adds an SDK that sets <NAME>_HOME and SHARED, and that
// declares depends, a Lua value, in its metadata.
func (f *cliFixture) writeDependentPlugin(t *testing.T, name, depends string) {
	t.Helper()
	f.writePlugin(t, name, fmt.Sprintf(`PLUGIN = {name=%[1]q, version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
PLUGIN.depends = %[2]s
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx)
  return {
    {key="PATH", value=ctx.path .. "/bin"},
    {key=%[3]q, value=ctx.path},
    {key="SHARED", value=%[1]q},
  }
end
`, name, depends, strings.ToUpper(name)+"_HOME"))
}

func (f *cliFixture) selectTools(t *testing.T, tools ...string) {
	t.Helper()
	content := "[tools]\n"
	for _, tool := range tools {
		name, version, _ := strings.Cut(tool, "@")
		content += fmt.Sprintf("%s = %q\n", name, version)
	}
	must(t, os.WriteFile(filepath.Join(f.work, ".vfox.toml"), []byte(content), 0644))
}

func TestExecAddsWhatThePluginDependsOn(t *testing.T) {
	for _, tt := range []struct {
		why   string
		tools []string
		specs []execSDKSpec
		outer map[string]env.ExecSelection
		want  []string // <name>-<version> on PATH, in this order, and recorded
	}{
		{"behind the named SDK, with what the dependency needs", []string{"alpha@1.0.0", "beta@1.0.0", "gamma@1.0.0"},
			[]execSDKSpec{{Name: "alpha"}}, nil, []string{"alpha-1.0.0", "beta-1.0.0", "gamma-1.0.0"}},
		{"a named SDK is not replaced", []string{"beta@1.0.0"},
			[]execSDKSpec{{Name: "alpha", Version: "1.0.0"}, {Name: "beta", Version: "2.0.0"}}, nil, []string{"alpha-1.0.0", "beta-2.0.0"}},
		{"nor is one named in another case", []string{"beta@1.0.0"},
			[]execSDKSpec{{Name: "alpha", Version: "1.0.0"}, {Name: "Beta", Version: "2.0.0"}}, nil, []string{"alpha-1.0.0", "beta-2.0.0"}},
		{"system adds nothing", []string{"beta@system"},
			[]execSDKSpec{{Name: "alpha", Version: "1.0.0"}}, nil, []string{"alpha-1.0.0"}},
		{"a selected version that is not installed adds nothing", []string{"beta@9.9.9"},
			[]execSDKSpec{{Name: "alpha", Version: "1.0.0"}}, nil, []string{"alpha-1.0.0"}},
		{"what an outer exec selected stays", []string{"beta@1.0.0"},
			[]execSDKSpec{{Name: "alpha", Version: "1.0.0"}}, map[string]env.ExecSelection{"beta": {Version: "2.0.0"}}, []string{"alpha-1.0.0", "beta-2.0.0"}},
	} {
		t.Run(tt.why, func(t *testing.T) {
			f := newCLIFixtureWithoutRegistryGuard(t, false)
			f.writeDependentPlugin(t, "alpha", `{"beta"}`)
			f.writeDependentPlugin(t, "beta", `{"gamma", "alpha"}`) // a cycle
			f.writeDependentPlugin(t, "gamma", `nil`)
			bins := map[string]string{}
			for _, installed := range []string{"alpha-1.0.0", "beta-1.0.0", "beta-2.0.0", "gamma-1.0.0"} {
				name, version, _ := strings.Cut(installed, "-")
				bins[installed] = filepath.Join(f.installOnDisk(t, name, version, name+"tool"), "bin")
			}
			f.selectTools(t, tt.tools...)
			path := []string{f.system}
			for name, selection := range tt.outer {
				selection.Paths = []string{bins[name+"-"+selection.Version]}
				tt.outer[name] = selection
				path = append(selection.Paths, path...)
			}
			f.env["PATH"] = pathList(path...)
			manager := f.manager(t)
			if tt.outer != nil {
				t.Setenv(env.ExecVersionsFlag, env.EncodeExecSelections(tt.outer))
			}

			got, err := resolveExecCommandEnv(manager, tt.specs, true)
			must(t, err)
			want := make([]string, 0, len(tt.want)+1)
			for _, name := range tt.want {
				want = append(want, bins[name])
			}
			if path := pathList(append(want, f.system)...); got["PATH"] != path {
				t.Errorf("PATH = %q, want %q", got["PATH"], path)
			}
			if got["SHARED"] != "alpha" {
				t.Errorf("SHARED = %q, want the value of the named SDK", got["SHARED"])
			}
			if _, ok := got["BETA_HOME"]; ok != (len(tt.want) > 1 && tt.outer == nil) {
				t.Errorf("BETA_HOME = %q, set: %v", got["BETA_HOME"], ok)
			}
			t.Setenv(env.ExecVersionsFlag, got[env.ExecVersionsFlag])
			var recorded []string
			for name, selection := range env.ExecSelections() {
				recorded = append(recorded, name+"-"+selection.Version)
			}
			slices.Sort(recorded)
			if !reflect.DeepEqual(recorded, tt.want) {
				t.Errorf("recorded %v, want %v", recorded, tt.want)
			}
		})
	}
}

// A dependency that cannot be added gets one line, and the command still
// decides how exec ends.
func TestExecRunsWithoutADependency(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeDependentPlugin(t, "alpha", `{"beta"}`)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	const note = "SDK alpha needs beta at run time, but no installed version of beta is in effect here"

	r := f.run(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "exec without the plugin of the dependency")
	if r.stdout != "" || strings.Count(r.stderr, "\n") != 1 {
		t.Errorf("exec printed %q and %q, want one line on stderr", r.stdout, r.stderr)
	}
	mustContain(t, "exec", r.stderr, note)

	f.writeDependentPlugin(t, "beta", `nil`)
	f.installOnDisk(t, "beta", "1.0.0", "betatool")
	r = f.run(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "exec with no version of the dependency selected")
	mustContain(t, "exec", r.stderr, note)

	f.selectTools(t, "beta@system")
	r = f.run(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "exec with the dependency set to system")
	if r.output() != "" {
		t.Errorf("exec printed %q, want nothing for system", r.output())
	}

	f.writePlugin(t, "beta", `PLUGIN = {name="beta", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {{version="1.0.0"}} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) error("no keys today") end
`)
	f.selectTools(t, "beta@1.0.0")
	runnableVersion(t, f, "alpha", "1.0.0", "alphatool")
	r = f.run(t, "exec", "alpha@1.0.0", "--", "alphatool").mustSucceed(t, "exec with a dependency whose hook fails")
	mustContain(t, "exec", r.stdout, "ran 1.0.0")
	mustContain(t, "exec", r.stderr, "SDK alpha needs beta at run time, which is left out: ", "beta@1.0.0", "no keys today")
}

func TestDoctorReportsADependencyThatIsNotSelected(t *testing.T) {
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeDependentPlugin(t, "alpha", `{"beta"}`)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	doctor := func(args ...string) doctorJSON {
		t.Helper()
		return parseDoctor(t, f.run(t, append([]string{"doctor", "--json"}, args...)...).mustSucceed(t, "doctor --json"))
	}

	if _, found := doctor().find(dependsFinding); found {
		t.Error("alpha has no version in effect, so nothing needs beta")
	}

	f.selectTools(t, "alpha@1.0.0")
	check := func(message string, fix ...string) {
		t.Helper()
		for _, finding := range doctor().Findings {
			if finding.ID != dependsFinding {
				continue
			}
			if finding.SDK != "alpha" || finding.Severity != "warn" || finding.Message != message || !reflect.DeepEqual(finding.Fix, fix) {
				t.Errorf("finding = %+v, want the message %q and the fix %q", finding, message, fix)
			}
			return
		}
		t.Errorf("doctor has no %s", dependsFinding)
	}
	check("alpha needs beta at run time, but the beta plugin is not added.", "vfox install beta@<version>", "vfox use beta@<version>")
	f.selectTools(t, "alpha@1.0.0", "beta@system")
	if _, found := doctor().find(dependsFinding); found {
		t.Error("beta is left to PATH, so its plugin is not needed")
	}
	f.selectTools(t, "alpha@1.0.0")
	f.writeDependentPlugin(t, "beta", `nil`)
	check("alpha needs beta at run time, but no version of beta is selected.", "vfox install beta@<version>", "vfox use beta@<version>")
	f.installOnDisk(t, "beta", "1.0.0", "betatool")
	check("alpha needs beta at run time, but no version of beta is selected.", "vfox use beta@<version>")

	ignored := func(report doctorJSON) {
		t.Helper()
		for _, finding := range report.Findings {
			if finding.ID == dependsFinding && !finding.Ignored {
				t.Errorf("finding = %+v, want it ignored", finding)
			}
		}
	}
	ignored(doctor("--ignore", dependsFinding+":alpha"))
	f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - "+dependsFinding+":alpha\n")
	ignored(doctor())
	f.writeUserConfig(t, "")

	for _, beta := range []string{"beta@1.0.0", "beta@system", "beta@9.9.9"} {
		f.selectTools(t, "alpha@1.0.0", beta)
		if _, found := doctor().find(dependsFinding); found {
			t.Errorf("%s is selected, so %s does not apply", beta, dependsFinding)
		}
	}
	if _, found := doctor().find("sdk.not-installed"); !found {
		t.Error("a selected dependency that is not installed is reported as such")
	}
}

func TestInstallNotesADependencyWithoutAVersion(t *testing.T) {
	const note = "alpha declares that it needs beta at run time, and no installed version of beta is in effect here"
	f := newCLIFixtureWithoutRegistryGuard(t, false)
	f.writeDependentPlugin(t, "alpha", `{"beta"}`)

	out := f.run(t, "install", "alpha@1.0.0").mustSucceed(t, "install").stdout
	mustContain(t, "install", out, note, "Preinstalling alpha@1.0.0")
	if strings.Index(out, note) > strings.Index(out, "Preinstalling") {
		t.Errorf("install printed %q, want the note before the installation", out)
	}
	mustNotContain(t, "install of an installed version", f.run(t, "install", "alpha@1.0.0").output(), note)
	for _, args := range [][]string{{"--reinstall"}, {"--as", "mycopy"}} {
		args = append(append([]string{"install"}, args...), "alpha@1.0.0")
		out := f.run(t, args...).mustSucceed(t, strings.Join(args, " ")).output()
		if strings.Count(out, note) != 1 {
			t.Errorf("%s printed %q, want the note once", strings.Join(args, " "), out)
		}
	}

	f.selectTools(t, "beta@system")
	mustNotContain(t, "install with the dependency set to system", f.run(t, "install", "alpha@2.0.0").mustSucceed(t, "install").output(), note)

	must(t, os.Remove(filepath.Join(f.work, ".vfox.toml")))
	f.writeUserConfig(t, "diagnostics:\n  ignore:\n    - "+dependsFinding+"\n")
	mustNotContain(t, "install with the finding ignored", f.run(t, "install", "alpha@3.0.0").mustSucceed(t, "install").output(), note)
}
