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

package sdk

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin"
)

func TestSdkNameIsTheOneOfThePlugin(t *testing.T) {
	if got := (&impl{Name: "Configured"}).sdkName(); got != "Configured" {
		t.Errorf("sdkName without a plugin = %q, want the configured name", got)
	}
	withoutMetadata := &impl{Name: "Configured", plugin: &plugin.Wrapper{}}
	if got := withoutMetadata.sdkName(); got != "Configured" {
		t.Errorf("sdkName without plugin metadata = %q, want the configured name", got)
	}
	s := newTestSDK(t, &testPlugin{})
	s.Name = "Configured"
	if got := s.sdkName(); got != "test-sdk" {
		t.Errorf("sdkName = %q, want the name the plugin lays its directories out under", got)
	}
}

// A receipt only informs, so one that cannot be read is no reason to fail.
func TestInstallationIgnoresAReceiptItCannotRead(t *testing.T) {
	s := newTestSDK(t, (&testPlugin{}).withCommand(t, "tool"))
	mustInstall(t, s, "1.0.0")
	if err := os.WriteFile(receiptPath(s.packagePath("1.0.0")), []byte("{not json"), 0644); err != nil {
		t.Fatal(err)
	}

	inst, err := s.Installation("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if inst.Receipt != nil || inst.Origin != OriginInstalled {
		t.Errorf("installation = %+v, want a version without a receipt that counts as installed", inst)
	}
	if target, linked := s.linkedTarget("1.0.0"); linked || target != "" {
		t.Errorf("linkedTarget = (%q, %v), want a plain installation", target, linked)
	}
}

// Everything a plugin has vfox download is a source, the additional packages
// too.
func TestInstallRecordsEveryPackageAsASource(t *testing.T) {
	p := (&testPlugin{preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		return &plugin.PreInstallHookResult{
			PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: ctx.Version},
			Addition:              []*plugin.PreInstallPackageItem{{Name: "extra", Version: ctx.Version}},
		}, nil
	}}).withCommand(t, "tool")
	s := newTestSDK(t, p)
	mustInstall(t, s, "1.0.0")

	inst, err := s.Installation("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if inst.Receipt == nil || len(inst.Receipt.Sources) != 2 ||
		inst.Receipt.Sources[0].Name != "test-sdk" || inst.Receipt.Sources[1].Name != "extra" || inst.Receipt.Sources[1].Version != "1.0.0" {
		t.Errorf("receipt = %+v, want the main package and the additional one", inst.Receipt)
	}
	if len(inst.Additions) != 1 {
		t.Fatalf("additions = %+v, want the additional runtime", inst.Additions)
	}
	if _, err := os.Stat(filepath.Join(s.packagePath("1.0.0"), "add-extra-1.0.0")); err != nil {
		t.Errorf("the additional runtime has no directory: %v", err)
	}
}

// listedSDK is an SDK that lists versions, whatever is on disk by the time they are described.
type listedSDK struct {
	*impl
	versions []Version
}

func (s listedSDK) InstalledList() []Version { return s.versions }

// Another process may uninstall a version after it was listed, which is no error. A
// version that is still there and cannot be described is one.
func TestInstallationsLeavesOutWhatItCannotDescribe(t *testing.T) {
	s := installedSDK(t)
	mustInstall(t, s, "3.0.0")

	installed, err := Installations(listedSDK{s, []Version{"3.0.0", "gone", "1.0.0"}})
	if err != nil {
		t.Errorf("Installations with a version that is gone: %v", err)
	}
	if len(installed) != 2 || installed[0].Version != "3.0.0" || installed[1].Version != "1.0.0" {
		t.Errorf("Installations = %+v, want 3.0.0 and 1.0.0", installed)
	}

	if err := os.Mkdir(s.packagePath("2.0.0"), 0755); err != nil {
		t.Fatal(err)
	}
	installed, err = Installations(listedSDK{s, []Version{"3.0.0", "2.0.0", "1.0.0"}})
	if !errors.Is(err, ErrRuntimeNotFound) || !strings.Contains(err.Error(), "cannot read 2.0.0: ") {
		t.Errorf("Installations: %v, want the reason why 2.0.0 cannot be read", err)
	}
	if len(installed) != 2 || installed[0].Version != "3.0.0" || installed[1].Version != "1.0.0" {
		t.Errorf("Installations = %+v, want 3.0.0 and 1.0.0", installed)
	}
}

func TestRequestedAs(t *testing.T) {
	installation := func(version Version, receipt *Receipt) *Installation {
		return &Installation{RuntimePackage: &RuntimePackage{Runtime: &Runtime{Version: version}}, Receipt: receipt}
	}
	installed := []*Installation{
		installation("stable", &Receipt{Requested: "lts"}),
		installation("db", &Receipt{Requested: "stable", Resolved: "3.3.0"}),
		installation("3.3.0", &Receipt{Requested: "stable"}),
		installation("3.2.0", &Receipt{Requested: "lts"}),
		installation("3.1.0", &Receipt{Requested: "stable"}),
		installation("3.0.0", &Receipt{Requested: "3.0.0"}),
		installation("2.0.0", nil),
	}
	for _, tt := range []struct {
		names, want []Version
	}{
		{names: []Version{"stable"}, want: []Version{"3.3.0", "3.1.0"}},
		{names: []Version{"lts"}, want: []Version{"stable", "3.2.0"}},
		// Not in the order of the names, and without the version called stable.
		{names: []Version{"lts", "stable"}, want: []Version{"3.3.0", "3.2.0", "3.1.0"}},
		{names: []Version{"3.0.0"}},
		{names: []Version{"beta"}},
		{},
	} {
		if got := RequestedAs(installed, tt.names...); !slices.Equal(got, tt.want) {
			t.Errorf("RequestedAs(%q) = %q, want %q", tt.names, got, tt.want)
		}
	}
}

// channelSDK is an SDK whose plugin resolves channels, such as stable, to releases.
type channelSDK struct {
	*impl
	channels map[string]string
}

// newChannelSDK returns an SDK with 3.2.0 installed as stable.
func newChannelSDK(t *testing.T) channelSDK {
	t.Helper()
	channels := make(map[string]string)
	p := (&testPlugin{preInstall: func(ctx *plugin.PreInstallHookCtx) (*plugin.PreInstallHookResult, error) {
		version := ctx.Version
		if release, ok := channels[version]; ok {
			version = release
		}
		return &plugin.PreInstallHookResult{PreInstallPackageItem: &plugin.PreInstallPackageItem{Version: version}}, nil
	}}).withCommand(t, "tool")
	s := channelSDK{newTestSDK(t, p), channels}
	s.installAs(t, "stable", "3.2.0")
	return s
}

// installAs installs channel while it points to release.
func (s channelSDK) installAs(t *testing.T, channel, release string) {
	t.Helper()
	s.channels[channel] = release
	mustInstall(t, s.impl, Version(channel))
	if !s.CheckRuntimeExist(Version(release)) {
		t.Fatalf("%s was not installed as %s", channel, release)
	}
}

func (s channelSDK) copyAs(t *testing.T, name Version) {
	t.Helper()
	if _, err := s.InstallAs("stable", name); err != nil {
		t.Fatalf("InstallAs(stable, %s): %v", name, err)
	}
}

func setRequested(t *testing.T, s *impl, version Version, requested string) {
	t.Helper()
	receipt, err := readReceipt(s.packagePath(version))
	if err != nil {
		t.Fatal(err)
	}
	receipt.Requested = requested
	if err := writeReceipt(s.packagePath(version), receipt); err != nil {
		t.Fatal(err)
	}
}

// linkToNowhere replaces path with a link whose target is gone.
func linkToNowhere(t *testing.T, path string) {
	t.Helper()
	target := newExternalSDK(t)
	mustRemove(t, path)
	if err := env.CreateDirSymlink(target, path); err != nil {
		t.Fatal(err)
	}
	mustRemove(t, target)
}

func TestInstalledAs(t *testing.T) {
	for _, tt := range []struct {
		name  string
		names []Version // stable if there are none
		setup func(t *testing.T, s channelSDK)
		want  []Version
		err   string // "" if there must be none
	}{
		{name: "one version", want: []Version{"3.2.0"}},
		{name: "the newest first", want: []Version{"3.10.0", "3.3.0", "3.2.0"}, setup: func(t *testing.T, s channelSDK) {
			s.installAs(t, "stable", "3.10.0")
			s.installAs(t, "stable", "3.3.0")
			s.installAs(t, "beta", "4.0.0")
		}},
		{name: "several names", names: []Version{"stable", "beta"}, want: []Version{"4.0.0", "3.2.0"}, setup: func(t *testing.T, s channelSDK) {
			s.installAs(t, "beta", "4.0.0")
		}},
		{name: "another name", names: []Version{"beta"}},
		{name: "a copy", want: []Version{"3.2.0"}, setup: func(t *testing.T, s channelSDK) {
			s.copyAs(t, "3.2.0-db")
		}},
		{name: "no receipt", setup: func(t *testing.T, s channelSDK) {
			mustRemove(t, receiptPath(s.packagePath("3.2.0")))
		}},
		{name: "latest", names: []Version{"latest"}, setup: func(t *testing.T, s channelSDK) {
			setRequested(t, s.impl, "3.2.0", "latest")
		}},
		{name: "system", names: []Version{SystemVersion}, setup: func(t *testing.T, s channelSDK) {
			setRequested(t, s.impl, "3.2.0", string(SystemVersion))
		}},
		{name: "no name", names: []Version{""}, setup: func(t *testing.T, s channelSDK) {
			setRequested(t, s.impl, "3.2.0", "") // as in the receipt that Adopt writes
		}},

		// What is on disk under the name comes first.
		{name: "a version called like the name", names: []Version{"beta", "stable"}, setup: func(t *testing.T, s channelSDK) {
			mustLink(t, s.impl, "stable", newExternalSDK(t, "tool"))
		}},
		{name: "a link called like the name whose target is gone", setup: func(t *testing.T, s channelSDK) {
			external := newExternalSDK(t, "tool")
			mustLink(t, s.impl, "stable", external)
			mustRemove(t, external)
		}},
		{name: "an incomplete installation called like the name", err: "the installation of test-sdk@stable is not complete", setup: func(t *testing.T, s channelSDK) {
			if err := os.Mkdir(s.packagePath("stable"), 0755); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a version called like the name that cannot be entered", err: "permission denied", setup: func(t *testing.T, s channelSDK) {
			if err := os.Mkdir(s.packagePath("stable"), 0755); err != nil {
				t.Fatal(err)
			}
			unreadable(t, s.impl, "stable", 0000)
		}},

		// A receipt that tells nothing may be that of a version installed as the name.
		{name: "a damaged receipt", err: "cannot read the receipt of test-sdk@3.2.0: parse ", setup: func(t *testing.T, s channelSDK) {
			mustWrite(t, receiptPath(s.packagePath("3.2.0")), "{")
		}},
		{name: "a damaged receipt of another version", want: []Version{"3.2.0"}, err: "cannot read the receipt of test-sdk@4.0.0: parse ", setup: func(t *testing.T, s channelSDK) {
			s.installAs(t, "beta", "4.0.0")
			mustWrite(t, receiptPath(s.packagePath("4.0.0")), "{")
		}},
		{name: "an empty receipt", err: "is empty", setup: func(t *testing.T, s channelSDK) {
			mustWrite(t, receiptPath(s.packagePath("3.2.0")), "null")
		}},
		{name: "a receipt without a schema", want: []Version{"3.2.0"}, err: "is empty", setup: func(t *testing.T, s channelSDK) {
			s.installAs(t, "beta", "4.0.0")
			mustWrite(t, receiptPath(s.packagePath("4.0.0")), "{}")
		}},
		{name: "a receipt that is a broken link", err: "is a broken link", setup: func(t *testing.T, s channelSDK) {
			linkToNowhere(t, receiptPath(s.packagePath("3.2.0")))
		}},
		{name: "a damaged receipt of a copy", want: []Version{"3.2.0"}, setup: func(t *testing.T, s channelSDK) {
			s.copyAs(t, "3.2.0-db")
			mustWrite(t, receiptPath(s.packagePath("3.2.0-db")), "{")
		}},
		{name: "a version that cannot be listed", want: []Version{"3.2.0"}, err: "cannot read 4.0.0: ", setup: func(t *testing.T, s channelSDK) {
			s.installAs(t, "beta", "4.0.0")
			unreadable(t, s.impl, "4.0.0", 0311)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newChannelSDK(t)
			if tt.setup != nil {
				tt.setup(t, s)
			}
			if tt.names == nil {
				tt.names = []Version{"stable"}
			}
			got, err := s.InstalledAs(tt.names...)
			if !slices.Equal(got, tt.want) {
				t.Errorf("InstalledAs(%q) = %q, want %q", tt.names, got, tt.want)
			}
			if tt.err == "" && err != nil || tt.err != "" && (err == nil || !strings.Contains(err.Error(), tt.err)) {
				t.Errorf("InstalledAs(%q): %v, want the error %q", tt.names, err, tt.err)
			}
		})
	}

	t.Run("nothing installed", func(t *testing.T) {
		if got, err := newTestSDK(t, &testPlugin{}).InstalledAs("stable"); got != nil || err != nil {
			t.Errorf("InstalledAs(stable) = %q, %v, want nothing", got, err)
		}
	})
}

// The version stable moved to may be the one that cannot be used. InstalledAs says so
// beside the version it finds, unless nothing suggests that it was installed as stable.
func TestInstalledAsReportsAVersionThatCannotBeUsed(t *testing.T) {
	const incomplete = "the installation of test-sdk@3.3.0 is not complete"
	interrupt := func(t *testing.T, s channelSDK, version Version) {
		t.Helper()
		mustWrite(t, s.installMarkerPath(version), "")
	}
	// interruptReinstall leaves what a reinstall does that was interrupted before it had a
	// receipt: the one it kept.
	interruptReinstall := func(t *testing.T, s channelSDK, version Version) {
		t.Helper()
		if err := os.Rename(receiptPath(s.packagePath(version)), s.keptReceiptPath(version)); err != nil {
			t.Fatal(err)
		}
		interrupt(t, s, version)
	}
	// failReinstall leaves what a reinstall does that failed: only the receipt it kept.
	failReinstall := func(t *testing.T, s channelSDK, version Version) {
		t.Helper()
		interruptReinstall(t, s, version)
		mustRemove(t, s.installMarkerPath(version))
		mustRemove(t, s.packagePath(version))
	}
	// moveAway makes the directory of version a link to where its files are now, which it returns.
	moveAway := func(t *testing.T, s channelSDK, version Version) string {
		t.Helper()
		moved := filepath.Join(t.TempDir(), "moved")
		if err := os.Rename(s.packagePath(version), moved); err != nil {
			t.Fatal(err)
		}
		if err := env.CreateDirSymlink(moved, s.packagePath(version)); err != nil {
			t.Fatal(err)
		}
		return moved
	}

	for _, tt := range []struct {
		name   string
		damage func(t *testing.T, s channelSDK)
		err    string // "" if there must be none
	}{
		{"an interrupted installation", func(t *testing.T, s channelSDK) {
			mustRemove(t, receiptPath(s.packagePath("3.3.0")))
			interrupt(t, s, "3.3.0")
		}, incomplete},
		{"an installation interrupted before it made its directory", func(t *testing.T, s channelSDK) {
			mustRemove(t, s.packagePath("3.3.0"))
			interrupt(t, s, "3.3.0")
		}, incomplete},
		{"an interrupted reinstallation", func(t *testing.T, s channelSDK) {
			interruptReinstall(t, s, "3.3.0")
		}, incomplete},
		{"an interrupted reinstallation of another channel", func(t *testing.T, s channelSDK) {
			setRequested(t, s.impl, "3.3.0", "beta")
			interruptReinstall(t, s, "3.3.0")
		}, ""},
		{"an interrupted reinstallation with a damaged receipt", func(t *testing.T, s channelSDK) {
			interruptReinstall(t, s, "3.3.0")
			mustWrite(t, s.keptReceiptPath("3.3.0"), "{")
		}, "cannot read the receipt of test-sdk@3.3.0: parse "},
		{"a failed reinstallation", func(t *testing.T, s channelSDK) {
			failReinstall(t, s, "3.3.0")
		}, incomplete},
		{"a failed reinstallation of another channel", func(t *testing.T, s channelSDK) {
			setRequested(t, s.impl, "3.3.0", "beta")
			failReinstall(t, s, "3.3.0")
		}, ""},
		{"an interrupted copy", func(t *testing.T, s channelSDK) {
			s.copyAs(t, "db")
			interrupt(t, s, "db")
		}, ""},

		{"lost files", func(t *testing.T, s channelSDK) {
			mustRemove(t, s.mainRuntimePath("3.3.0"))
		}, incomplete},
		{"lost files and no receipt", func(t *testing.T, s channelSDK) {
			mustRemove(t, s.mainRuntimePath("3.3.0"))
			mustRemove(t, receiptPath(s.packagePath("3.3.0")))
		}, incomplete},
		{"lost files and an empty receipt", func(t *testing.T, s channelSDK) {
			mustRemove(t, s.mainRuntimePath("3.3.0"))
			mustWrite(t, receiptPath(s.packagePath("3.3.0")), "{}")
		}, incomplete},
		{"lost files of another channel", func(t *testing.T, s channelSDK) {
			setRequested(t, s.impl, "3.3.0", "beta")
			mustRemove(t, s.mainRuntimePath("3.3.0"))
		}, ""},
		{"lost files of a copy", func(t *testing.T, s channelSDK) {
			s.copyAs(t, "db")
			mustRemove(t, s.mainRuntimePath("db"))
			mustRemove(t, receiptPath(s.packagePath("db")))
		}, ""},
		{"lost files of a copy without a mark", func(t *testing.T, s channelSDK) {
			s.copyAs(t, "db")
			mustRemove(t, s.mainRuntimePath("db"))
			mustRemove(t, s.copyMarkerPath("db"))
		}, ""},
		{"lost files behind a link", func(t *testing.T, s channelSDK) {
			linkToNowhere(t, s.mainRuntimePath("3.3.0"))
		}, incomplete},
		{"a linked version whose target is gone", func(t *testing.T, s channelSDK) {
			external := newExternalSDK(t, "tool")
			mustLink(t, s.impl, "mine", external)
			mustRemove(t, external)
		}, ""},
		{"a link made by hand whose target is gone", func(t *testing.T, s channelSDK) {
			if err := os.MkdirAll(s.mainRuntimePath("mine"), 0755); err != nil {
				t.Fatal(err)
			}
			linkToNowhere(t, s.mainRuntimePath("mine"))
		}, ""},

		{"a version directory that is a link", func(t *testing.T, s channelSDK) {
			moveAway(t, s, "3.3.0")
		}, "v-3.3.0 is a link"},
		{"a version directory of another channel that is a link", func(t *testing.T, s channelSDK) {
			setRequested(t, s.impl, "3.3.0", "beta")
			moveAway(t, s, "3.3.0")
		}, ""},
		{"a version directory that is a link to nowhere", func(t *testing.T, s channelSDK) {
			mustRemove(t, moveAway(t, s, "3.3.0"))
		}, "v-3.3.0 is a link, and there is no receipt behind it"},
		{"a version directory that is a link, with a damaged receipt", func(t *testing.T, s channelSDK) {
			mustWrite(t, receiptPath(moveAway(t, s, "3.3.0")), "{")
		}, "v-3.3.0 is a link: parse "},
		{"a version directory that is a link, with an empty receipt", func(t *testing.T, s channelSDK) {
			mustWrite(t, receiptPath(moveAway(t, s, "3.3.0")), "{}")
		}, ".vfox-receipt.json is empty"},
		{"a version directory that is a link, with a receipt that is a broken link", func(t *testing.T, s channelSDK) {
			linkToNowhere(t, receiptPath(moveAway(t, s, "3.3.0")))
		}, ".vfox-receipt.json is a broken link"},
		{"a version directory that is a link, without a receipt", func(t *testing.T, s channelSDK) {
			mustRemove(t, receiptPath(moveAway(t, s, "3.3.0")))
		}, ""},
		{"a copy whose directory is a link", func(t *testing.T, s channelSDK) {
			s.copyAs(t, "db")
			moveAway(t, s, "db")
			mustRemove(t, s.copyMarkerPath("db"))
		}, ""},
		{"a copy whose directory is a link to nowhere", func(t *testing.T, s channelSDK) {
			s.copyAs(t, "db")
			mustRemove(t, moveAway(t, s, "db"))
		}, ""},
		{"a version directory that cannot be entered", func(t *testing.T, s channelSDK) {
			unreadable(t, s.impl, "3.3.0", 0000)
		}, "permission denied"},
		{"directories without a version", func(t *testing.T, s channelSDK) {
			if err := os.Mkdir(s.packagePath(""), 0755); err != nil {
				t.Fatal(err)
			}
			interrupt(t, s, "")
		}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newChannelSDK(t)
			s.installAs(t, "stable", "3.3.0")
			tt.damage(t, s)

			got, err := s.InstalledAs("stable")
			if !slices.Contains(got, "3.2.0") {
				t.Errorf("InstalledAs(stable) = %q, want 3.2.0 among them", got)
			}
			if tt.err == "" {
				if err != nil {
					t.Errorf("InstalledAs(stable): %v", err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), "vfox cannot tell what every version of test-sdk was installed as: ") ||
				!strings.Contains(err.Error(), tt.err) {
				t.Errorf("InstalledAs(stable): %v, want the error %q", err, tt.err)
			}
			if slices.Contains(got, "3.3.0") {
				t.Errorf("InstalledAs(stable) = %q, although 3.3.0 cannot be used", got)
			}
		})
	}

	t.Run("an SDK directory that cannot be read", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows says that a directory which is a file does not exist")
		}
		s := newTestSDK(t, &testPlugin{})
		if err := os.MkdirAll(filepath.Dir(s.InstallPath), 0755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, s.InstallPath, "not a directory")
		if got, err := s.InstalledAs("stable"); got != nil || err == nil {
			t.Errorf("InstalledAs(stable) = %q, %v, want an error", got, err)
		}
	})
}

// The SDK package must exercise the receipt refresh itself, not just the CLI
// caller: the default Go CI coverage instruments each package separately.
func TestPostMigrateReceiptFacts(t *testing.T) {
	for _, tc := range []struct {
		name                                                                                                     string
		snapshot, preDrift, beforeFail, afterFail, hookFail, removeReceipt, replaceReceipt, noReceipt, unchanged bool
		wantRepair, wantRefresh                                                                                  string
	}{
		{name: "old root snapshot refresh", snapshot: true, beforeFail: true},
		{name: "pre-existing drift preserved", snapshot: true, preDrift: true},
		{name: "ordinary before and after"},
		{name: "no receipt", noReceipt: true},
		{name: "failed hook", hookFail: true, wantRepair: "repair failed"},
		{name: "after fingerprint fails", afterFail: true, wantRefresh: "fingerprint after repair"},
		{name: "no before and changed facts", beforeFail: true, wantRefresh: "fingerprint before repair"},
		{name: "no before but unchanged facts", beforeFail: true, unchanged: true},
		{name: "receipt removed", removeReceipt: true, wantRefresh: "receipt changed"},
		{name: "receipt replaced", replaceReceipt: true, wantRefresh: "receipt changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			phase := "installed"
			p := (&testPlugin{}).withCommand(t, "tool")
			p.fingerprint = func(ctx *plugin.FingerprintHookCtx) (*plugin.FingerprintHookResult, error) {
				if phase == "before" && tc.beforeFail || phase == "after" && tc.afterFail {
					return nil, errors.New("unavailable")
				}
				data, err := os.ReadFile(filepath.Join(ctx.Path, "fact"))
				if err != nil {
					return nil, err
				}
				return &plugin.FingerprintHookResult{Facts: map[string]string{"launcher": string(data)}}, nil
			}
			install := p.postInstall
			p.postInstall = func(ctx *plugin.PostInstallHookCtx) error {
				if err := install(ctx); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(ctx.SdkInfo["test-sdk"].Path, "fact"), []byte("original"), 0644)
			}
			p.postMigrate = func(ctx *plugin.PostMigrateHookCtx) error {
				if tc.hookFail {
					return errors.New("repair failed")
				}
				phase = "after"
				if !tc.unchanged {
					if err := os.WriteFile(filepath.Join(ctx.SdkInfo["test-sdk"].Path, "fact"), []byte("repaired"), 0644); err != nil {
						return err
					}
				}
				if tc.removeReceipt {
					return os.Remove(receiptPath(ctx.RootPath))
				}
				if tc.replaceReceipt {
					r, err := readReceipt(ctx.RootPath)
					if err != nil {
						return err
					}
					r.Facts = map[string]string{"replacement": "kept"}
					return writeReceipt(ctx.RootPath, r)
				}
				return nil
			}
			sdk := newTestSDK(t, p)
			version := Version("1.0.0")
			mustInstall(t, sdk, version)
			pkg := sdk.packagePath(version)
			if tc.preDrift {
				if err := os.WriteFile(filepath.Join(sdk.mainRuntimePath(version), "fact"), []byte("user change"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.noReceipt {
				if err := os.Remove(receiptPath(pkg)); err != nil {
					t.Fatal(err)
				}
			}
			var snapshot *MigrationFingerprint
			if tc.snapshot {
				snapshot = sdk.CaptureMigrationFingerprint(version)
				if snapshot == nil || !snapshot.Matches(pkg) {
					t.Fatal("missing source snapshot")
				}
			}
			phase = "before"
			repairErr, refreshErr := sdk.PostMigrate(version, pkg, snapshot)
			check := func(err error, want string) {
				t.Helper()
				if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
					t.Errorf("error = %v, want %q", err, want)
				}
			}
			check(repairErr, tc.wantRepair)
			check(refreshErr, tc.wantRefresh)
			r, err := readReceipt(pkg)
			if err != nil {
				t.Fatal(err)
			}
			if tc.removeReceipt || tc.noReceipt {
				if r != nil {
					t.Fatal("unexpected receipt")
				}
				return
			}
			if r == nil {
				t.Fatal("receipt missing")
			}
			expected := map[string]string{"launcher": "original"}
			if tc.replaceReceipt {
				expected = map[string]string{"replacement": "kept"}
			} else if tc.wantRepair == "" && tc.wantRefresh == "" && !tc.preDrift && !tc.unchanged {
				expected["launcher"] = "repaired"
			}
			if !maps.Equal(r.Facts, expected) {
				t.Errorf("facts = %v, want %v", r.Facts, expected)
			}
		})
	}
}

func TestMigrationFingerprintRejectsChangedReceiptAndDirectory(t *testing.T) {
	p := (&testPlugin{}).withCommand(t, "tool")
	p.fingerprint = func(*plugin.FingerprintHookCtx) (*plugin.FingerprintHookResult, error) {
		return &plugin.FingerprintHookResult{Facts: map[string]string{"version": "1"}}, nil
	}
	p.postMigrate = func(*plugin.PostMigrateHookCtx) error { return nil }
	sdk := newTestSDK(t, p)
	version := Version("1.0.0")
	mustInstall(t, sdk, version)
	pkg := sdk.packagePath(version)
	f := sdk.CaptureMigrationFingerprint(version)
	if f == nil || !f.Matches(pkg) {
		t.Fatal("missing snapshot")
	}
	r, err := readReceipt(pkg)
	if err != nil {
		t.Fatal(err)
	}
	r.Facts["version"] = "2"
	if err := writeReceipt(pkg, r); err != nil {
		t.Fatal(err)
	}
	if f.Matches(pkg) {
		t.Fatal("snapshot accepted a changed receipt")
	}
	if err := os.Rename(pkg, pkg+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(pkg, 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeReceipt(pkg, f.receipt); err != nil {
		t.Fatal(err)
	}
	if f.Matches(pkg) {
		t.Fatal("snapshot accepted a replacement directory")
	}
	if (*MigrationFingerprint)(nil).Matches(pkg) {
		t.Fatal("nil snapshot matched")
	}
}

func TestMigrationFingerprintSkipsUnusableInstallations(t *testing.T) {
	for _, mode := range []string{"missing", "no hook", "no fingerprint", "no receipt", "bad receipt", "linked", "fingerprint error"} {
		t.Run(mode, func(t *testing.T) {
			p := (&testPlugin{}).withCommand(t, "tool")
			p.fingerprint = func(*plugin.FingerprintHookCtx) (*plugin.FingerprintHookResult, error) {
				return &plugin.FingerprintHookResult{Facts: map[string]string{"version": "1"}}, nil
			}
			p.postMigrate = func(*plugin.PostMigrateHookCtx) error { return nil }
			sdk := newTestSDK(t, p)
			version := Version("1.0.0")
			if mode != "missing" {
				mustInstall(t, sdk, version)
			}
			pkg := sdk.packagePath(version)
			switch mode {
			case "no hook":
				p.postMigrate = nil
			case "no fingerprint":
				p.fingerprint = nil
			case "no receipt":
				if err := os.Remove(receiptPath(pkg)); err != nil {
					t.Fatal(err)
				}
			case "bad receipt":
				if err := os.WriteFile(receiptPath(pkg), []byte("{bad"), 0644); err != nil {
					t.Fatal(err)
				}
			case "linked":
				r, err := readReceipt(pkg)
				if err != nil {
					t.Fatal(err)
				}
				r.Origin = OriginLinked
				if err := writeReceipt(pkg, r); err != nil {
					t.Fatal(err)
				}
			case "fingerprint error":
				p.fingerprint = func(*plugin.FingerprintHookCtx) (*plugin.FingerprintHookResult, error) {
					return nil, errors.New("unavailable")
				}
			}
			if f := sdk.CaptureMigrationFingerprint(version); f != nil {
				t.Fatal("unusable snapshot accepted")
			}
			if mode == "no hook" || mode == "missing" || mode == "linked" || mode == "bad receipt" {
				repair, refresh := sdk.PostMigrate(version, pkg, nil)
				if repair != nil || (mode != "bad receipt" && refresh != nil) || (mode == "bad receipt" && refresh == nil) {
					t.Fatalf("repair=%v, refresh=%v", repair, refresh)
				}
			}
		})
	}
}

// The hook may invoke another command or replace the installation. These
// tests exercise the real locks, on-disk files and receipts as the guard runs.
func TestPostMigrateReceiptGuard(t *testing.T) {
	for _, mode := range []string{"root locked", "version locked", "removed", "replaced", "invalid receipt"} {
		t.Run(mode, func(t *testing.T) {
			version := Version("1.0.0")
			p := (&testPlugin{}).withCommand(t, "tool")
			fact := "original"
			p.fingerprint = func(*plugin.FingerprintHookCtx) (*plugin.FingerprintHookResult, error) {
				return &plugin.FingerprintHookResult{Facts: map[string]string{"version": fact}}, nil
			}
			sdk := newTestSDK(t, p)
			mustInstall(t, sdk, version)
			pkg := sdk.packagePath(version)
			old, err := os.ReadFile(receiptPath(pkg))
			if err != nil {
				t.Fatal(err)
			}
			var locked *os.File
			defer func() {
				if locked != nil {
					_ = locked.Close()
				}
			}()
			p.postMigrate = func(ctx *plugin.PostMigrateHookCtx) error {
				fact = "modified"
				switch mode {
				case "root locked":
					locked, err = AcquireInstallLock(sdk.rootLockPath(), sdk.envContext.PathMeta.Shared.DirAuth())
					return err
				case "version locked":
					locked, err = AcquireInstallLock(sdk.versionLockPath(version), sdk.envContext.PathMeta.Shared.DirAuth())
					return err
				case "removed":
					return os.Rename(pkg, pkg+"-old")
				case "replaced":
					if err := os.Rename(pkg, pkg+"-old"); err != nil {
						return err
					}
					if err := os.MkdirAll(sdk.mainRuntimePath(version), 0755); err != nil {
						return err
					}
					return os.WriteFile(receiptPath(pkg), old, 0644)
				case "invalid receipt":
					return os.WriteFile(receiptPath(pkg), []byte("{broken"), 0644)
				}
				return nil
			}
			repair, refresh := sdk.PostMigrate(version, pkg, nil)
			if repair != nil || refresh == nil {
				t.Fatalf("expected receipt-only refusal: repair=%v refresh=%v", repair, refresh)
			}
			if mode == "removed" {
				if exists(pkg) {
					t.Fatal("removed installation was recreated")
				}
				return
			}
			now, err := os.ReadFile(receiptPath(pkg))
			if err != nil {
				t.Fatal(err)
			}
			want := string(old)
			if mode == "invalid receipt" {
				want = "{broken"
			}
			if string(now) != want {
				t.Fatal("receipt was overwritten by refresh")
			}
		})
	}
}
