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
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal"
	"github.com/version-fox/vfox/internal/config"
	"github.com/version-fox/vfox/internal/sdk"
)

func parseReport(t *testing.T, r cliResult) reportEnvironment {
	t.Helper()
	var report struct{ Environment *reportEnvironment }
	if err := json.Unmarshal([]byte(r.stdout), &report); err != nil {
		t.Fatalf("doctor --report --json printed %q: %v", r.stdout, err)
	}
	if report.Environment == nil {
		t.Fatalf("doctor --report --json printed no environment:\n%s", r.stdout)
	}
	return *report.Environment
}

// mustHideHome checks for the home directory of the fixture as it is and as JSON
// writes it.
func mustHideHome(t *testing.T, f *cliFixture, what, text string) {
	t.Helper()
	escaped := strings.ReplaceAll(f.root, `\`, `\\`)
	mustNotContain(t, what, text, f.root, filepath.ToSlash(f.root), escaped, strings.ReplaceAll(escaped, `\`, `\\`))
}

func TestDoctorReport(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	f.installOnDisk(t, "alpha", "2.0.0", "alphatool")
	f.run(t, "use", "-g", "alpha@2.0.0").mustSucceed(t, "use -g")
	f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p")
	f.run(t, "config", "path.mode", "legacy").mustSucceed(t, "config")
	outside := filepath.Join(filepath.Dir(f.root), "outside")
	f.env["PATH"] = strings.Join([]string{f.system, outside}, string(filepath.ListSeparator))

	home := func(elements ...string) string { return filepath.Join(append([]string{"~", ".vfox"}, elements...)...) }
	plainOutput := f.run(t, "doctor")
	r := f.run(t, "doctor", "--report")
	if r.code != plainOutput.code {
		t.Errorf("doctor --report exited with %d, doctor with %d", r.code, plainOutput.code)
	}
	system := "system      " + runtime.GOOS + "/" + runtime.GOARCH
	mustContain(t, "doctor --report", r.stdout,
		"vfox        "+internal.RuntimeVersion+"  ",
		system,
		"shell       bash, activated\n",
		"user root   "+home()+"\n",
		"shared root "+home()+"\n",
		"sdk root    "+home("cache")+"\n",
		"config      "+home("config.yaml")+"\n",
		"path.mode   legacy\n",
		"proxy       not set\nregistry    default\ngithub      default\n",
		"plugins     alpha 0.0.1, plain 0.0.1\n",
		"current     alpha 1.0.0 (project)\n",
		"PATH        "+filepath.Join("~", "system-bin")+"\n            "+outside+"\n\n",
	)
	mustHideHome(t, f, "doctor --report", r.output())
	if environment, findings, _ := strings.Cut(r.stdout, "\n\n"); !strings.HasPrefix(environment, "vfox ") || !strings.HasPrefix(findings, "Found ") && !strings.HasPrefix(findings, "No problems") {
		t.Errorf("doctor --report printed\n%s\nwant the environment and then the findings", r.stdout)
	}

	j := f.run(t, "doctor", "--report", "--json")
	report := parseReport(t, j)
	mustHideHome(t, f, "doctor --report --json", j.output())
	if report.Vfox.Version != internal.RuntimeVersion || report.System.OS != runtime.GOOS || report.System.Arch != runtime.GOARCH ||
		report.Shell.Name != "bash" || !report.Shell.Activated || report.PathMode != "legacy" ||
		report.UserRoot != home() || report.SharedRoot != home() || report.SdkRoot != home("cache") {
		t.Errorf("environment = %+v", report)
	}
	if len(report.ConfigFiles) != 1 || report.ConfigFiles[0] != home("config.yaml") {
		t.Errorf("config files = %q, want the one that exists", report.ConfigFiles)
	}
	if len(report.Current) != 1 || report.Current[0] != (reportCurrent{SDK: "alpha", Version: "1.0.0", Scope: "project"}) {
		t.Errorf("current = %+v", report.Current)
	}
	if len(report.Path) != 2 || report.Path[1] != outside {
		t.Errorf("path = %q", report.Path)
	}

	// Without the flag nothing changes.
	mustNotContain(t, "doctor", plainOutput.stdout, "shared root")
	mustNotContain(t, "doctor --json", f.run(t, "doctor", "--json").stdout, "environment")
}

func TestDoctorReportOnAnEmptyHome(t *testing.T) {
	f := newEmptyCLIFixture(t, false)
	f.env["__VFOX_SHELL"] = "-"
	f.env["PATH"] = ""
	r := f.run(t, "doctor", "--report")
	mustContain(t, "doctor --report", r.stdout,
		"shell       not activated\n", "plugins     none\n", "current     none\n", "PATH        none\n")

	j := f.run(t, "doctor", "--report", "--json")
	mustContain(t, "doctor --report --json", j.stdout, `"plugins": []`, `"current": []`, `"path": []`)
	if report := parseReport(t, j); report.Shell.Activated || report.Shell.Name != "" {
		t.Errorf("shell = %+v, want one that is not activated", report.Shell)
	}
}

func TestDoctorReportNamesTheSharedRoot(t *testing.T) {
	f := newCLIFixture(t, true)
	shared := filepath.Join(filepath.Dir(f.root), "elsewhere")
	must(t, os.Rename(f.shared, shared))
	f.shared = shared
	must(t, os.WriteFile(filepath.Join(shared, "config.yaml"), []byte("proxy:\n  enable: false\n"), 0644))
	f.writeUserConfig(t, "proxy:\n  enable: false\n")

	r := f.run(t, "doctor", "--report")
	mustContain(t, "doctor --report", r.stdout,
		"user root   "+filepath.Join("~", ".vfox")+"\n",
		"shared root "+shared+"\n",
		"config      "+filepath.Join(shared, "config.yaml")+"\n            "+filepath.Join("~", ".vfox", "config.yaml")+"\n")
}

func TestDoctorReportHidesAddresses(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writeUserConfig(t, `proxy:
  enable: true
  url: http://me:secret@proxy.example.test:3128
registry:
  address: https://registry.example.test/index
github:
  baseUrl: https://mirror.example.test/https://github.com
`)
	// The error of a hook can quote an address and a path. It is a finding.
	f.writePlugin(t, "alpha", alphaPlugin+`PLUGIN.legacyFilenames = {".alpha-version"}
function PLUGIN:ParseLegacyFile(ctx)
  error("Get https://registry.example.test/index/x: proxyconnect: http://me:***@proxy.example.test:3128, " .. ctx.filepath)
end
`)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("alpha true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".alpha-version"), []byte("1.0.0\n"), 0644))
	mustContain(t, "doctor", f.run(t, "doctor").stdout, "sdk.legacy-parse-failed", "registry.example.test")

	for _, args := range [][]string{{"doctor", "--report"}, {"doctor", "--report", "--json"}} {
		r := f.run(t, args...)
		what := strings.Join(args, " ")
		mustContain(t, what, r.stdout, "sdk.legacy-parse-failed")
		mustNotContain(t, what, r.output(), "example.test", "secret", "me:")
		mustHideHome(t, f, what, r.output())
	}
	mustContain(t, "doctor --report", f.run(t, "doctor", "--report").stdout, "proxy       set\nregistry    set\ngithub      set\n")

	// A proxy that is not enabled is not used.
	f.writeUserConfig(t, "proxy:\n  enable: false\n  url: http://proxy.example.test:3128\n")
	mustContain(t, "doctor --report", f.run(t, "doctor", "--report").stdout, "proxy       not set\n")
}

// A long message is cut. What is left of an address or of the home directory must
// not show, wherever the cut falls.
func TestDoctorReportRedactsBeforeItCuts(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writeUserConfig(t, "proxy:\n  enable: true\n  url: http://me:secret@proxy.example.test:3128\n")
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("alpha true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".alpha-version"), []byte("1.0.0\n"), 0644))
	for quoted, replacement := range map[string]string{
		f.root:                                  "~",
		"http://me:***@proxy.example.test:3128": "[address]",
	} {
		for left := 1; left < len(quoted); left += 7 {
			f.writePlugin(t, "alpha", alphaPlugin+fmt.Sprintf(`PLUGIN.legacyFilenames = {".alpha-version"}
function PLUGIN:ParseLegacyFile(ctx) error(string.rep("x", %d) .. " " .. %q, 0) end
`, 199-left, quoted))
			out := f.run(t, "doctor", "--report").output()
			_, shown, _ := strings.Cut(out, "xx ")
			shown, _, _ = strings.Cut(shown, "\n")
			shown = strings.TrimRight(shown, ".")
			if shown == "" || !strings.HasPrefix(replacement, shown) {
				t.Errorf("with room for %d characters of %q the report shows %q, want %q or a part of it", left, quoted, shown, replacement)
			}
		}
	}
}

func TestDoctorReportRedactsAFactBeforeItCutsIt(t *testing.T) {
	f := newCLIFixture(t, false)
	runtimeDir := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	version := filepath.Join(runtimeDir, "VERSION")
	must(t, os.WriteFile(version, []byte("1.0.0"), 0644))
	f.run(t, "doctor", "--adopt").mustSucceed(t, "doctor --adopt")
	must(t, os.WriteFile(version, []byte(filepath.Join(f.root, "a", "long", "way", "down")), 0644))

	start := string([]rune(f.root)[:12])
	mustContain(t, "doctor", f.run(t, "doctor").stdout, "version: 1.0.0 -> "+start+"…")
	r := f.run(t, "doctor", "--report")
	mustContain(t, "doctor --report", r.stdout, "version: 1.0.0 -> "+filepath.Join("~", "a", "long", "way")+"…")
	mustNotContain(t, "doctor --report", r.output(), "-> "+start)
}

// Without a proxy in the configuration, the requests of a hook use the one of the
// environment.
func TestDoctorReportHidesTheProxyOfTheEnvironment(t *testing.T) {
	f := newCLIFixture(t, false)
	// A server that hangs up, so that no request reaches a network.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	address := listener.Addr().String()
	must(t, listener.Close())
	f.writePlugin(t, "alpha", alphaPlugin+`PLUGIN.legacyFilenames = {".alpha-version"}
function PLUGIN:ParseLegacyFile(ctx)
  local _, err = require("http").get({url="https://sdk.example.test/versions"})
  error(err, 0)
end
`)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("alpha true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".alpha-version"), []byte("1.0.0\n"), 0644))
	for _, proxy := range []string{"http://me:secret@" + address, address} {
		f.env["HTTPS_PROXY"] = proxy
		mustContain(t, "doctor", f.runProcess(t, "doctor").stdout, "proxyconnect", address)
		for _, args := range [][]string{{"doctor", "--report"}, {"doctor", "--report", "--json"}} {
			r := f.runProcess(t, args...)
			mustContain(t, strings.Join(args, " "), r.stdout, "proxyconnect", "[address]", "not set")
			mustNotContain(t, strings.Join(args, " "), r.output(), address, "127.0.0.1", "secret", "me:")
		}
	}
}

// On macOS the temporary directory is reached through a link, and a home can be
// linked anywhere: vfox prints the directory it leads to for paths it resolved.
func TestDoctorReportHidesALinkedHome(t *testing.T) {
	f := newCLIFixture(t, false)
	resolved, err := filepath.EvalSymlinks(f.root)
	must(t, err)
	link := filepath.Join(t.TempDir(), "linked-home")
	if err := os.Symlink(resolved, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	f.env["HOME"], f.env["USERPROFILE"] = link, link
	f.env["PATH"] = strings.Join([]string{filepath.Join(link, "bin"), filepath.Join(resolved, "bin")}, string(filepath.ListSeparator))
	f.writePlugin(t, "alpha", alphaPlugin+fmt.Sprintf(`PLUGIN.legacyFilenames = {".alpha-version"}
function PLUGIN:ParseLegacyFile(ctx) error("cannot read " .. %q, 0) end
`, filepath.Join(resolved, "file")))
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("alpha true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".alpha-version"), []byte("1.0.0\n"), 0644))

	r := f.run(t, "doctor", "--report")
	bin := filepath.Join("~", "bin")
	mustContain(t, "doctor --report", r.stdout,
		"PATH        "+bin+"\n            "+bin+"\n", "cannot read "+filepath.Join("~", "file"))
	mustNotContain(t, "doctor --report", r.output(), link, resolved)
}

func TestDoctorReportAsJSONWhenNothingCanBeChecked(t *testing.T) {
	f := newCLIFixture(t, false)
	for spec, message := range map[string]string{
		"alpha@9.9.9": "alpha@9.9.9 is not installed",
		"nosuch":      "nosuch not supported",
	} {
		r := f.run(t, "doctor", "--report", "--json", spec).mustFail(t, "doctor --report --json "+spec)
		if report := parseReport(t, r); report.UserRoot != filepath.Join("~", ".vfox") || len(report.Plugins) != 2 {
			t.Errorf("%s: environment = %+v", spec, report)
		}
		var document struct {
			OK       bool
			Error    string
			Findings []sdk.Finding
		}
		must(t, json.Unmarshal([]byte(r.stdout), &document))
		if document.OK || !strings.Contains(document.Error, message) || document.Findings == nil {
			t.Errorf("%s: document = %+v", spec, document)
		}
		mustContain(t, spec, r.stderr, message)
		mustHideHome(t, f, spec, r.output())

		// Without --report there is no document, as before.
		if out := f.run(t, "doctor", "--json", spec).stdout; out != "" {
			t.Errorf("doctor --json %s printed %q", spec, out)
		}
	}
}

func TestDoctorReportWithAPluginThatDoesNotLoad(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", "this is not lua (")
	// Not a plugin: nothing to load and nothing installed.
	must(t, os.MkdirAll(filepath.Join(f.shared, "plugin", "notes"), 0755))

	r := f.run(t, "doctor", "--report").mustFail(t, "doctor --report")
	mustContain(t, "doctor --report", r.stdout, "plugins     alpha (does not load), plain 0.0.1\n", "error  plugin.load-failed  alpha")
	mustHideHome(t, f, "doctor --report", r.output())

	j := f.run(t, "doctor", "--report", "--json").mustFail(t, "doctor --report --json")
	mustHideHome(t, f, "doctor --report --json", j.output())
	want := []reportPlugin{{Name: "alpha"}, {Name: "plain", Version: "0.0.1", Loads: true}}
	if got := parseReport(t, j).Plugins; len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("plugins = %+v, want %+v", got, want)
	}

	// The report is what helps when the SDK named cannot be checked.
	r = f.run(t, "doctor", "--report", "alpha").mustFail(t, "doctor --report alpha")
	mustContain(t, "doctor --report alpha", r.output(), "plugins     alpha (does not load), plain 0.0.1\n", "alpha not supported")
	mustHideHome(t, f, "doctor --report alpha", r.output())
}

// A language written without spaces and a compiler flag join a path to a letter.
func TestDoctorReportHidesAHomeJoinedToAWord(t *testing.T) {
	f := newCLIFixture(t, false)
	f.writePlugin(t, "alpha", alphaPlugin+`PLUGIN.legacyFilenames = {".alpha-version"}
function PLUGIN:ParseLegacyFile(ctx)
  error("无法读取" .. ctx.filepath .. " cc -I" .. os.getenv("HOME") .. "/include", 0)
end
`)
	f.writePlugin(t, "beta", `error("找不到" .. os.getenv("HOME") .. "/x")`)
	must(t, os.WriteFile(filepath.Join(f.userHome, ".legacy_filenames"), []byte("alpha true\n"), 0644))
	must(t, os.WriteFile(filepath.Join(f.work, ".alpha-version"), []byte("1.0.0\n"), 0644))

	for _, args := range [][]string{{"doctor", "--report"}, {"doctor", "--report", "--json"}} {
		r := f.run(t, args...).mustFail(t, strings.Join(args, " "))
		mustContain(t, strings.Join(args, " "), r.stdout, "sdk.legacy-parse-failed", "无法读取~", "cc -I~/include", "plugin.load-failed", "找不到~/x")
		mustHideHome(t, f, strings.Join(args, " "), r.output())
	}
}

func TestDoctorReportWithAConfigThatDoesNotLoad(t *testing.T) {
	f := newCLIFixture(t, false)
	for content, reason := range map[string]string{
		"proxy: [":                        "yaml: line",
		"storage:\n  sdkPath: relative\n": "must be an absolute path",
	} {
		f.writeUserConfig(t, content)
		mustContain(t, "doctor", f.run(t, "doctor").mustFail(t, "doctor").stderr, filepath.Join(f.userHome, "config.yaml"))
		for _, args := range [][]string{{"doctor", "--report"}, {"doctor", "--report", "--json"}} {
			r := f.run(t, args...).mustFail(t, strings.Join(args, " "))
			mustContain(t, strings.Join(args, " "), r.stderr, "load config failed", filepath.Join("~", ".vfox", "config.yaml"), reason)
			mustHideHome(t, f, strings.Join(args, " "), r.output())
		}
	}
}

func TestDoctorReportIsNotForAdopt(t *testing.T) {
	f := newCLIFixture(t, false)
	out := f.run(t, "doctor", "--report", "--adopt").mustFail(t, "doctor --report --adopt").output()
	mustContain(t, "doctor --report --adopt", out, "--report and --adopt cannot be used together")
}

func TestReplaceDir(t *testing.T) {
	const dir = "/home/me"
	for s, want := range map[string]string{
		"/home/me":                       "~",
		"/home/me/.vfox":                 "~/.vfox",
		"/home/me:/home/me/bin:/usr/bin": "~:~/bin:/usr/bin",
		`cannot read "/home/me".`:        `cannot read "~".`,
		"It is in /home/me.":             "It is in ~.",
		"It is in /home/me...":           "It is in ~...",
		"/home/me2/bin":                  "/home/me2/bin",
		"/home/me-too":                   "/home/me-too",
		"/home/me.old/bin":               "/home/me.old/bin",
		"/home/me_old":                   "/home/me_old",
		"/mnt/home/me2":                  "/mnt/home/me2",
		// A word can stand right before or after it.
		"无法读取/home/me/w/.x。":    "无法读取~/w/.x。",
		"在/home/me中找不到文件":       "在~中找不到文件",
		"cc -I/home/me/include": "cc -I~/include",
		"/home/me->/opt":        "~->/opt",
		"/mnt/home/me":          "/mnt~",
		"":                      "",
	} {
		if got := replaceDir(s, dir, "~"); got != want {
			t.Errorf("replaceDir(%q) = %q, want %q", s, got, want)
		}
	}
	if runtime.GOOS == "windows" {
		if got := replaceDir(`c:\users\ME\.vfox`, `C:\Users\me`, "~"); got != `~\.vfox` {
			t.Errorf("replaceDir = %q, want it to ignore case on Windows", got)
		}
	}
}

func TestRedactor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HTTPS_PROXY", "you:hidden@corp.example.test:8080")
	r := newRedactor()
	r.addConfig(&config.Config{
		Proxy:    &config.Proxy{Url: "http://proxy:3128/"},
		Registry: &config.Registry{Address: "https://registry.example.test/index/"},
		GitHub:   &config.GitHub{BaseURL: "https://github.com"},
	})
	findings := []sdk.Finding{{
		Message: "Get https://registry.example.test/index/a.json: " + errors.New("dial tcp: lookup registry.example.test").Error(),
		Hints:   []string{"the proxy at proxy:3128", "see https://github.com/version-fox/vfox"},
		Fix:     []string{"rm " + filepath.Join(home, "x")},
		Detail:  map[string]string{"path": home},
	}}
	r.findings(findings)
	got := findings[0]
	if got.Message != "Get [address]/a.json: dial tcp: lookup [address]" {
		t.Errorf("message = %q", got.Message)
	}
	// "proxy" on its own is a word, and github.com is no secret.
	if got.Hints[0] != "the proxy at [address]" || got.Hints[1] != "see https://github.com/version-fox/vfox" {
		t.Errorf("hints = %q", got.Hints)
	}
	if got.Fix[0] != "rm "+filepath.Join("~", "x") || got.Detail["path"] != "~" {
		t.Errorf("fix = %q, detail = %q", got.Fix, got.Detail)
	}

	for message, want := range map[string]string{
		"curl: (7) no route to corp.example.test port 8080, http://you:***@corp.example.test:8080":      "curl: (7) no route to [address] port 8080, [address]",
		"proxyconnect tcp: dial tcp 127.0.0.2:9: connect: connection refused":                           "proxyconnect tcp: dial tcp [address]: connect: connection refused",
		"proxyconnect tcp: dial tcp [2001:db8::2]:9: i/o timeout":                                       "proxyconnect tcp: dial tcp [address]: i/o timeout",
		"proxyconnect tcp: dial tcp: lookup proxy on 10.0.0.53:53: no such host":                        "proxyconnect tcp: dial tcp: lookup [address] on [address]: no such host",
		"proxyconnect tcp: dial tcp: lookup proxy: no such host":                                        "proxyconnect tcp: dial tcp: lookup [address]: no such host",
		"socks connect tcp 10.0.0.1:5000->sdk.test:443: EOF":                                            "socks connect tcp [address]->sdk.test:443: EOF",
		"read tcp 10.0.0.5:5555->10.0.0.2:3128: read: connection reset by peer":                         "read tcp [address]->[address]: read: connection reset by peer",
		"dial tcp: lookup sdk.test: no such host; version 1.2.3.4 is not one of [a:1], see [::1] or :1": "dial tcp: lookup sdk.test: no such host; version 1.2.3.4 is not one of [a:1], see [::1] or :1",
	} {
		if got := r.text(message); got != want || r.text(got) != want {
			t.Errorf("text(%q) = %q, want %q", message, got, want)
		}
	}

	// With / as the home directory every path would change.
	r = &redactor{}
	r.addHome(filepath.VolumeName(home) + string(filepath.Separator))
	if path := filepath.Join(home, "x"); r.path(path) != path {
		t.Errorf("path = %q, want %q", r.path(path), path)
	}
}
