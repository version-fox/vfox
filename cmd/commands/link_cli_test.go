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
	"runtime"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
)

// The scenario of #706 and #669: a JDK that is already on the machine.
func TestLinkCommandEndToEnd(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	data := filepath.Join(external, "data")
	must(t, os.WriteFile(data, []byte("precious"), 0644))
	home := filepath.Join(f.shared, "cache", "alpha", "v-sys", "alpha-sys")
	pkg := filepath.Dir(home)

	out := f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link").output()
	mustContain(t, "link output", out, "Linked", "alpha@sys", external, "vfox use alpha@sys")

	t.Run("list marks it", func(t *testing.T) {
		out := f.run(t, "list", "alpha").mustSucceed(t, "list").output()
		mustContain(t, "list", out, "sys (linked → "+external+")")
	})

	t.Run("info tells where it is", func(t *testing.T) {
		info := parseInfo(t, f.run(t, "info", "--json", "alpha@sys").mustSucceed(t, "info --json"))
		if !info.Installed || info.Name != "alpha" || info.Version != "sys" || info.Origin != "linked" ||
			info.Target != external || info.Home != home || info.PackagePath != pkg {
			t.Errorf("info = %+v", info)
		}
		if info.Env == nil || len(info.Env.Paths) != 1 || info.Env.Paths[0] != filepath.Join(home, "bin") {
			t.Errorf("env = %+v, want what the plugin puts on PATH", info.Env)
		}
		if info.Receipt == nil || info.Receipt.Origin != "linked" || info.Receipt.Target != external || info.Receipt.Requested != "sys" {
			t.Errorf("receipt = %+v", info.Receipt)
		}

		// The template gets Home (what JAVA_HOME wants) next to the Path scripts already use.
		out := f.run(t, "info", "--format", "{{.Home}}|{{.Path}}|{{.Origin}}|{{.Target}}", "alpha@sys").mustSucceed(t, "info --format").stdout
		if want := strings.Join([]string{home, pkg, "linked", external}, "|"); out != want {
			t.Errorf("info --format = %q, want %q", out, want)
		}
		// Without options it prints what it always printed.
		if out := strings.TrimSpace(f.run(t, "info", "alpha@sys").mustSucceed(t, "info").stdout); out != pkg {
			t.Errorf("info = %q, want the version directory %q", out, pkg)
		}
	})

	t.Run("installing it again downloads nothing", func(t *testing.T) {
		out := f.run(t, "install", "alpha@sys").mustSucceed(t, "install").output()
		mustContain(t, "install", out, "alpha@sys is already installed")
	})

	t.Run("a healthy link is no problem", func(t *testing.T) {
		out := f.run(t, "doctor").mustSucceed(t, "doctor").output()
		mustContain(t, "doctor", out, "No problems found.")
	})

	t.Run("uninstalling removes the link and nothing else", func(t *testing.T) {
		out := f.run(t, "uninstall", "alpha@sys").mustSucceed(t, "uninstall").output()
		mustContain(t, "uninstall", out, "Unlinked", "alpha@sys", "left untouched")
		if content, err := os.ReadFile(data); err != nil || string(content) != "precious" {
			t.Errorf("the linked SDK's file: %q, %v", content, err)
		}
		if !exists(filepath.Join(external, "bin", commandFile("alphatool"))) {
			t.Error("the linked SDK lost a command")
		}
		if exists(pkg) {
			t.Error("the version is still there")
		}
	})
}

func TestLinkCommandRefusesWhatItCannotDo(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	notAnSDK := f.external(t) // no bin directory

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no version", []string{"link", "alpha", external}, "format: <sdk-name>@<version>"},
		{"no path", []string{"link", "alpha@sys"}, "usage: vfox link"},
		{"too many", []string{"link", "alpha@sys", external, "extra"}, "usage: vfox link"},
		{"no plugin", []string{"link", "nosuch@1", external}, "vfox add nosuch"},
		{"reserved name", []string{"link", "alpha@latest", external}, "not a usable version name"},
		{"name that is a path", []string{"link", "alpha@../x", external}, "not a usable version name"},
		{"missing directory", []string{"link", "alpha@sys", filepath.Join(external, "missing")}, "cannot link"},
		{"not an SDK", []string{"link", "alpha@sys", notAnSDK}, "does not look like"},
		{"detect without an SDK", []string{"link", "--detect"}, "usage: vfox link --detect"},
		{"reinstall with --all", []string{"install", "--all", "--reinstall"}, "--reinstall cannot be combined with --all"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.run(t, tc.args...).mustFail(t, strings.Join(tc.args, " "))
			mustContain(t, "error", r.output(), tc.want)
		})
	}
	// None of the refusals may leave a version behind.
	entries, _ := os.ReadDir(filepath.Join(f.shared, "cache", "alpha"))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "v-") {
			t.Errorf("a refused link left %s behind", entry.Name())
		}
	}
	f.run(t, "list", "alpha").mustFail(t, "list of an SDK without versions")
}

func TestLinkCommandForce(t *testing.T) {
	f := newCLIFixture(t, false)
	first, second := f.external(t, "alphatool"), f.external(t, "alphatool")
	f.run(t, "link", "alpha@sys", first).mustSucceed(t, "link")

	r := f.run(t, "link", "alpha@sys", second).mustFail(t, "link again")
	mustContain(t, "error", r.output(), "already linked", "--force")

	f.run(t, "link", "--force", "alpha@sys", second).mustSucceed(t, "link --force")
	out := f.run(t, "list", "alpha").mustSucceed(t, "list").output()
	mustContain(t, "list", out, "(linked → "+second+")")
	if !exists(filepath.Join(first, "bin", commandFile("alphatool"))) {
		t.Error("the old target must stay as it was")
	}

	// A version vfox installed itself is never replaced, --force or not.
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	r = f.run(t, "link", "--force", "alpha@1.0.0", first).mustFail(t, "link over an installed version")
	mustContain(t, "error", r.output(), "already installed")
}

func TestLinkDetect(t *testing.T) {
	f := newCLIFixture(t, false)
	found := f.external(t, "alphatool")
	f.env["ALPHA_DETECT_DIR"] = found
	resolved := resolvedDirectory(t, found)

	t.Run("it asks first, and cannot in a script", func(t *testing.T) {
		r := f.run(t, "link", "--detect", "alpha").mustFail(t, "link --detect without -y")
		mustContain(t, "output", r.output(), "found-1", resolved, "from the test", "-y")
		if exists(filepath.Join(f.shared, "cache", "alpha", "v-found-1")) {
			t.Error("nothing may be linked without a yes")
		}
	})
	t.Run("it links what the plugin found", func(t *testing.T) {
		out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
		mustContain(t, "output", out, "Linked", "alpha@found-1")
		mustContain(t, "list", f.run(t, "list", "alpha").mustSucceed(t, "list").output(), "found-1 (linked → "+resolved+")")
	})
	t.Run("a second run finds nothing new", func(t *testing.T) {
		out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
		mustContain(t, "output", out, "Skipping found-1", "already installed", "No new alpha installations found.")
	})
	t.Run("the same directory is not linked under a second name", func(t *testing.T) {
		f.installOnDisk(t, "alpha", "unrelated", "alphatool") // does not matter, just a second version
		out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
		mustContain(t, "output", out, "No new alpha installations found.")
	})
	t.Run("a plugin that cannot detect says so", func(t *testing.T) {
		r := f.run(t, "link", "--detect", "-y", "plain").mustFail(t, "link --detect on a plugin without the hook")
		mustContain(t, "output", r.output(), "cannot detect")
	})
	t.Run("what cannot be linked is reported", func(t *testing.T) {
		f2 := newCLIFixture(t, false)
		f2.env["ALPHA_DETECT_DIR"] = f2.external(t) // not an SDK
		out := f2.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect of a directory that is not an SDK").output()
		mustContain(t, "output", out, "Skipping found-1", "does not look like", "No new alpha installations found.")
		mustNotContain(t, "output", out, "Could not link")
	})
	t.Run("a plugin that finds nothing", func(t *testing.T) {
		f3 := newCLIFixture(t, false)
		out := f3.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect with nothing to find").output()
		mustContain(t, "output", out, "No new alpha installations found.")
	})
}

func TestLinkDetectPinsTheDirectoryBehindALink(t *testing.T) {
	f := newCLIFixture(t, false)
	first := f.external(t, "alphatool")
	next := f.external(t, "alphatool")
	current := filepath.Join(f.root, "current")
	linkDirectory(t, first, current)
	f.env["ALPHA_DETECT_DIR"] = current

	out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
	pinned := resolvedDirectory(t, first)
	mustContain(t, "offer", out, "alpha@found-1  "+pinned)

	// An upgrade moves the other manager's link to the new release.
	must(t, env.RemoveDirSymlink(current))
	linkDirectory(t, next, current)
	info := parseInfo(t, f.run(t, "info", "--json", "alpha@found-1").mustSucceed(t, "info"))
	target := resolvedDirectory(t, info.Home)
	if target != pinned || info.Target != pinned {
		t.Errorf("linked to %s (recorded %s), want %s", target, info.Target, pinned)
	}
}

func TestLinkDetectFollowsSymlinksBeforeDotDot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows takes the .. from the path as text")
	}
	f := newCLIFixture(t, false)
	found, other := f.external(t, "alphatool"), f.external(t, "alphatool")
	base, name := filepath.Join(f.root, "base"), filepath.Base(found)
	app := filepath.Join(filepath.Dir(found), "app")
	must(t, os.Mkdir(base, 0755))
	must(t, os.Mkdir(app, 0755))
	must(t, os.Symlink(app, filepath.Join(base, "app")))
	// An SDK of the same name beside the symlink.
	must(t, os.Rename(other, filepath.Join(base, name)))

	f.env["ALPHA_DETECT_DIR"] = base + "/missing/../" + name
	out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
	mustContain(t, "output", out, "Skipping found-1: cannot resolve", "No new alpha installations found.")

	f.env["ALPHA_DETECT_DIR"] = base + "/app/../" + name
	f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y")
	mustContain(t, "list", f.run(t, "list", "alpha").mustSucceed(t, "list").output(), "found-1 (linked → "+resolvedDirectory(t, found)+")")
}

func TestLinkDetectSkipsAnAlreadyLinkedTarget(t *testing.T) {
	f := newCLIFixture(t, false)
	target := f.external(t, "alphatool")
	// The same parent may be spelled two ways, like /var and /private/var on macOS.
	parent := filepath.Join(f.root, "installs")
	linkDirectory(t, filepath.Dir(target), parent)
	f.run(t, "link", "alpha@sys", filepath.Join(parent, filepath.Base(target))).mustSucceed(t, "link")

	current := filepath.Join(f.root, "current")
	linkDirectory(t, target, current)
	f.env["ALPHA_DETECT_DIR"] = current
	out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
	mustContain(t, "output", out, "Skipping found-1", "already linked as sys", "No new alpha installations found.")
}

func TestLinkDetectCanPinAReleaseBehindAnExistingLink(t *testing.T) {
	for _, report := range []string{"version directory", "moving link"} {
		t.Run(report, func(t *testing.T) {
			f := newCLIFixture(t, false)
			first := f.external(t, "alphatool")
			next := f.external(t, "alphatool")
			current := filepath.Join(f.root, "current")
			linkDirectory(t, first, current)
			// A link made explicitly or by --detect in vfox 1.1.1 follows current.
			f.run(t, "link", "alpha@1.25.5", current).mustSucceed(t, "link")
			must(t, env.RemoveDirSymlink(current))
			linkDirectory(t, next, current)

			f.env["ALPHA_DETECT_DIR"] = next
			if report == "moving link" {
				f.env["ALPHA_DETECT_DIR"] = current
			}
			out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
			mustContain(t, "output", out, "Linked", "alpha@found-1")
			info := parseInfo(t, f.run(t, "info", "--json", "alpha@found-1").mustSucceed(t, "info"))
			if want := resolvedDirectory(t, next); info.Target != want {
				t.Errorf("detected target = %s, want %s", info.Target, want)
			}
			old := parseInfo(t, f.run(t, "info", "--json", "alpha@1.25.5").mustSucceed(t, "info"))
			if old.Target != current {
				t.Errorf("existing target = %s, want %s", old.Target, current)
			}
		})
	}
}

func TestLinkDetectSkipsVfoxDirectories(t *testing.T) {
	expectSkipped := func(t *testing.T, f *cliFixture, path, reason string) {
		t.Helper()
		f.env["ALPHA_DETECT_DIR"] = path
		out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
		mustContain(t, "output", out, "Skipping found-1: "+path+" is inside vfox's own "+reason, "No new alpha installations found.")
		f.env["ALPHA_DETECT_DIR"] = ""
		if list := f.run(t, "list", "alpha").output(); strings.Contains(list, "found-1") {
			t.Errorf("%s was linked:\n%s", path, list)
		}
	}

	t.Run("an installed version", func(t *testing.T) {
		f := newCLIFixture(t, false)
		expectSkipped(t, f, f.installOnDisk(t, "alpha", "1.0.0", "alphatool"), "install directory")
	})
	t.Run("an installed version under storage.sdkPath", func(t *testing.T) {
		f := newCLIFixture(t, false)
		storage := filepath.Join(f.root, "storage")
		main := f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		must(t, os.Rename(filepath.Join(f.shared, "cache"), storage))
		f.writeUserConfig(t, "storage:\n  sdkPath: '"+storage+"'\n")
		rel, err := filepath.Rel(filepath.Join(f.shared, "cache"), main)
		must(t, err)
		expectSkipped(t, f, filepath.Join(storage, rel), "install directory")
	})
	t.Run("an installed version reached through a link", func(t *testing.T) {
		f := newCLIFixture(t, false)
		link := filepath.Join(f.root, "elsewhere")
		linkDirectory(t, f.installOnDisk(t, "alpha", "1.0.0", "alphatool"), link)
		expectSkipped(t, f, link, "install directory")
	})
	t.Run("the global link of an installed version", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		f.run(t, "use", "-g", "alpha@1.0.0").mustSucceed(t, "use -g")
		expectSkipped(t, f, filepath.Join(f.userHome, "sdks", "alpha"), "global link directory")
	})
	t.Run("the global link of a linked version", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.run(t, "link", "alpha@sys", f.external(t, "alphatool")).mustSucceed(t, "link")
		f.run(t, "use", "-g", "alpha@sys").mustSucceed(t, "use -g")
		expectSkipped(t, f, filepath.Join(f.userHome, "sdks", "alpha"), "global link directory")
	})
	t.Run("the project link of an installed version", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		f.run(t, "use", "-p", "alpha@1.0.0").mustSucceed(t, "use -p")
		expectSkipped(t, f, filepath.Join(f.work, ".vfox", "sdks", "alpha"), "project link directory")
	})
	t.Run("the session link of an installed version", func(t *testing.T) {
		f := newCLIFixture(t, false)
		f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
		f.run(t, "use", "-s", "alpha@1.0.0").mustSucceed(t, "use -s")
		expectSkipped(t, f, filepath.Join(f.userHome, "tmp", "test-session", "sdks", "alpha"), "session link directory")
	})
	t.Run("the directory of a plugin", func(t *testing.T) {
		f := newCLIFixture(t, false)
		expectSkipped(t, f, filepath.Join(f.shared, "plugin", "alpha"), "plugin directory")
	})
	t.Run("a directory whose name only starts like the install directory", func(t *testing.T) {
		f := newCLIFixture(t, false)
		sibling := filepath.Join(f.shared, "cache-of-mine")
		must(t, os.Rename(f.external(t, "alphatool"), sibling))
		f.env["ALPHA_DETECT_DIR"] = sibling
		out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
		mustContain(t, "output", out, "Linked", "alpha@found-1")
	})
}

func TestLinkDetectSkipsCandidatesThatWouldFailValidation(t *testing.T) {
	f := newCLIFixture(t, false)
	good := f.external(t, "alphatool")
	bad := f.external(t) // bin dir exists but has no command

	f.writePlugin(t, "mixed", `PLUGIN = {name="mixed", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:Detect(ctx)
  return {
    {version="good-1", path="`+filepath.ToSlash(good)+`", note="ok"},
    {version="bad-empty", path="`+filepath.ToSlash(bad)+`", note="empty bin"},
  }
end
`)

	out := f.run(t, "link", "--detect", "-y", "mixed").mustSucceed(t, "link --detect -y").output()
	mustContain(t, "output", out, "Found:", "good-1")
	mustContain(t, "output", out, "Skipping bad-empty", "does not look like")
	mustContain(t, "output", out, "Linked", "mixed@good-1")
	mustNotContain(t, "output", out, "Could not link", "failed to link")

	list := f.run(t, "list", "mixed").mustSucceed(t, "list").output()
	mustContain(t, "list", list, "good-1 (linked → "+resolvedDirectory(t, good)+")")
}

func TestLinkDetectSkipsAFileAndAMissingPath(t *testing.T) {
	f := newCLIFixture(t, false)
	good := f.external(t, "alphatool")
	file := filepath.Join(f.root, "a-file")
	must(t, os.WriteFile(file, nil, 0o644))
	missing := filepath.Join(f.root, "missing")

	// PATH does not depend on ctx.path, so it holds a command whatever the candidate is.
	f.writePlugin(t, "fixed", `PLUGIN = {name="fixed", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value="`+filepath.ToSlash(good)+`/bin"}} end
function PLUGIN:Detect(ctx)
  return {
    {version="file-1", path="`+filepath.ToSlash(file)+`"},
    {version="missing-1", path="`+filepath.ToSlash(missing)+`"},
    {version="good-1", path="`+filepath.ToSlash(good)+`"},
  }
end
`)
	out := f.run(t, "link", "--detect", "-y", "fixed").mustSucceed(t, "link --detect -y").output()
	mustContain(t, "output", out, "Skipping file-1", "is not a directory", "Skipping missing-1", "Linked", "fixed@good-1")
	mustNotContain(t, "output", out, "fixed@file-1  ", "fixed@missing-1  ", "Could not link", "failed to link")
}

func TestLinkDetectSkipsANameThatIsTakenButUnusable(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, f *cliFixture, versions string){
		"a link whose target is gone": func(t *testing.T, f *cliFixture, _ string) {
			target := f.external(t, "alphatool")
			f.run(t, "link", "alpha@found-1", target).mustSucceed(t, "link")
			must(t, os.RemoveAll(target))
		},
		"an interrupted installation": func(t *testing.T, _ *cliFixture, versions string) {
			must(t, os.MkdirAll(filepath.Join(versions, "v-found-1"), 0o755))
			must(t, os.WriteFile(filepath.Join(versions, ".v-found-1.installing"), nil, 0o644))
		},
		"a version directory without a runtime": func(t *testing.T, _ *cliFixture, versions string) {
			must(t, os.MkdirAll(filepath.Join(versions, "v-found-1"), 0o755))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCLIFixture(t, false)
			prepare(t, f, filepath.Join(f.shared, "cache", "alpha"))
			f.env["ALPHA_DETECT_DIR"] = f.external(t, "alphatool")
			out := f.run(t, "link", "--detect", "-y", "alpha").mustSucceed(t, "link --detect -y").output()
			mustContain(t, "output", out, "Skipping found-1: a version of that name exists but cannot be used; uninstall it first", "No new alpha installations found.")
			mustNotContain(t, "output", out, "Could not link")
		})
	}
}

func TestLinkDetectReportsUnusableDetectedNames(t *testing.T) {
	f := newCLIFixture(t, false)
	good := f.external(t, "alphatool")
	f.writePlugin(t, "odd", `PLUGIN = {name="odd", version="0.0.1", description="test", author="test", minRuntimeVersion="0.0.0"}
function PLUGIN:Available(ctx) return {} end
function PLUGIN:PreInstall(ctx) return {version=ctx.version} end
function PLUGIN:EnvKeys(ctx) return {{key="PATH", value=ctx.path .. "/bin"}} end
function PLUGIN:Detect(ctx)
  return {
    {version="good-1", path="`+filepath.ToSlash(good)+`"},
    {version="system", path="`+filepath.ToSlash(good)+`"},
    {version="latest", path="`+filepath.ToSlash(good)+`"},
    {version="has space", path="`+filepath.ToSlash(good)+`"},
    {version="nope", path=""},
  }
end
`)
	out := f.run(t, "link", "--detect", "-y", "odd").mustSucceed(t, "link --detect -y").output()
	mustContain(t, "output", out, "Linked", "odd@good-1")
	mustContain(t, "output", out, `Skipping "system"`, `Skipping "latest"`, `Skipping "has space"`, "Skipping nope")
	mustNotContain(t, "output", out, "No new odd installations found.")
}

func TestLinkedVersionCanBeSelected(t *testing.T) {
	f := newCLIFixture(t, false)
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link")

	out := f.run(t, "use", "-g", "alpha@sys").mustSucceed(t, "use").output()
	mustContain(t, "use", out, "Now using", "alpha@sys")
	mustContain(t, "global config", readFile(t, filepath.Join(f.userHome, ".vfox.toml")), `alpha = "sys"`)

	// The shell gets the linked SDK's commands through the global link.
	link := filepath.Join(f.userHome, "sdks", "alpha")
	if !exists(filepath.Join(link, "bin", commandFile("alphatool"))) {
		t.Errorf("%s does not reach the linked SDK", link)
	}
	// A symlink, or a junction on Windows.
	if !env.IsDirSymlink(link) {
		t.Errorf("%s is not a link", link)
	}

	// And `list` says it is the one in use.
	mustContain(t, "list", f.run(t, "list", "alpha").mustSucceed(t, "list").output(), "sys (linked → "+external+")", "<— current")
}

func TestListShowsEveryInstalledVersion(t *testing.T) {
	f := newCLIFixture(t, false)
	f.installOnDisk(t, "alpha", "1.0.0", "alphatool")
	external := f.external(t, "alphatool")
	f.run(t, "link", "alpha@sys", external).mustSucceed(t, "link")

	out := f.run(t, "list").mustSucceed(t, "list").output()
	mustContain(t, "list", out, "alpha", "1.0.0", "sys (linked → "+external+")")
}
