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

package sdk

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/pathmeta"
	"github.com/version-fox/vfox/internal/plugin"
)

// A global version that another process selects while Uninstall runs stays, at
// whichever point of it that happens.
func TestUninstallKeepsAGlobalVersionSelectedMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		name      string
		fallbacks []Version
		refuse    bool // PreUninstall fails, so the global setting would be set back
	}{
		{"while a fallback is resolved", []Version{"1.0.0"}, false},
		{"after a fallback took over", []Version{"1.0.0"}, true},
		{"after the setting was removed", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s *impl
			selected := false
			selectOther := func() {
				if selected {
					return
				}
				selected = true
				if _, err := s.apply("3.0.0", env.Global, nil, false); err != nil {
					t.Errorf("select 3.0.0: %v", err)
				}
			}
			p := &testPlugin{}
			s = newTestSDK(t, p)
			stubShellAndRegistry(t)
			capturePterm(t)
			for _, v := range []Version{"1.0.0", "2.0.0", "3.0.0"} {
				mustInstall(t, s, v)
			}
			mustMakeGlobal(t, s, "2.0.0")
			if tc.refuse {
				p.preUninstall = func(*plugin.PreUninstallHookCtx) error {
					selectOther()
					return errors.New("PreUninstall refused")
				}
			} else {
				p.preUse = func(ctx *plugin.PreUseHookCtx) (*plugin.PreUseHookResult, error) {
					selectOther()
					return &plugin.PreUseHookResult{Version: ctx.Version}, nil
				}
			}

			err := s.Uninstall("2.0.0", tc.fallbacks...)
			if tc.refuse && (err == nil || err.Error() != "PreUninstall refused") {
				t.Errorf("Uninstall(2.0.0) = %v, want the PreUninstall error alone", err)
			}
			if !tc.refuse && err != nil {
				t.Errorf("Uninstall(2.0.0): %v", err)
			}
			if installed := s.CheckRuntimeExist("2.0.0"); installed != tc.refuse {
				t.Errorf("2.0.0 installed = %v, want %v", installed, tc.refuse)
			}
			if got := s.globalVersion(); got != "3.0.0" {
				t.Errorf("global version = %q, want 3.0.0, which was selected meanwhile", got)
			}
			links, err := s.linksOfScope(env.Global)
			if err != nil || !strings.Contains(links["test-sdk"], "3.0.0") {
				t.Errorf("links = %v (%v), want test-sdk to lead to 3.0.0", links, err)
			}
		})
	}
}

// Nor does Uninstall set a global version that was unset while it ran, or remove
// the directory that the one selected meanwhile is linked into.
func TestUninstallLooksAtTheGlobalVersionAgain(t *testing.T) {
	setUp := func(t *testing.T, meanwhile func(s *impl) error) *impl {
		p := &testPlugin{}
		s := newTestSDK(t, p)
		stubShellAndRegistry(t)
		capturePterm(t)
		mustInstall(t, s, "1.0.0")
		mustInstall(t, s, "2.0.0")
		dependentSetups[0].setup(t, s)
		mustMakeGlobal(t, s, "2.0.0")
		p.preUse = func(ctx *plugin.PreUseHookCtx) (*plugin.PreUseHookResult, error) {
			if err := meanwhile(s); err != nil {
				t.Error(err)
			}
			return &plugin.PreUseHookResult{Version: ctx.Version}, nil
		}
		return s
	}
	t.Run("unset", func(t *testing.T) {
		s := setUp(t, func(s *impl) error { _, err := s.unuse(env.Global); return err })
		if err := s.Uninstall("2.0.0", "1.0.0"); err != nil {
			t.Errorf("Uninstall(2.0.0): %v", err)
		}
		if got := s.globalVersion(); got != "" || s.CheckRuntimeExist("2.0.0") {
			t.Errorf("global version = %q, 2.0.0 installed = %v, want none and false", got, s.CheckRuntimeExist("2.0.0"))
		}
	})
	t.Run("dependent", func(t *testing.T) {
		s := setUp(t, func(s *impl) error {
			_, err := s.apply("x", env.Global, nil, false)
			return err
		})
		if err := s.Uninstall("2.0.0", "1.0.0"); err == nil || !strings.Contains(err.Error(), "the global version test-sdk@x is linked into the directory of") {
			t.Errorf("Uninstall(2.0.0) = %v, want it refused", err)
		}
		if got := s.globalVersion(); got != "x" || !s.CheckRuntimeExist("2.0.0") {
			t.Errorf("global version = %q, 2.0.0 installed = %v, want x and true", got, s.CheckRuntimeExist("2.0.0"))
		}
	})
}

// The links into the removed version go last. If another process is changing the
// global version by then, Uninstall waits for it before it looks at the links, or it
// could remove one that the other process has just pointed at another version.
func TestUninstallWaitsBeforeItRemovesTheLinks(t *testing.T) {
	p := &testPlugin{}
	s := newTestSDK(t, p)
	stubShellAndRegistry(t)
	capturePterm(t)
	mustInstall(t, s, "1.0.0")
	mustInstall(t, s, "2.0.0")
	mustMakeGlobal(t, s, "2.0.0")
	link := func() string {
		links, err := s.linksOfScope(env.Global)
		if err != nil {
			t.Error(err)
		}
		return links["test-sdk"]
	}
	selected := make(chan error, 1)
	p.preUninstall = func(*plugin.PreUninstallHookCtx) error {
		change, err := s.prepareChange("1.0.0", env.Global, nil)
		if err != nil {
			return err
		}
		unlock, err := s.envContext.LockVfoxToml(env.Global)
		if err != nil {
			return err
		}
		go func() {
			defer unlock()
			time.Sleep(200 * time.Millisecond)
			if got := link(); !strings.Contains(got, "2.0.0") {
				t.Errorf("the link leads to %q while the config is locked, want it left at 2.0.0", got)
			}
			_, err := s.applyLocked(change, false)
			selected <- err
		}()
		return nil
	}

	if err := s.Uninstall("2.0.0"); err != nil {
		t.Errorf("Uninstall(2.0.0): %v", err)
	}
	if err := <-selected; err != nil {
		t.Errorf("select 1.0.0: %v", err)
	}
	if got := link(); s.globalVersion() != "1.0.0" || !strings.Contains(got, "1.0.0") {
		t.Errorf("global version = %q, link to %q, want both 1.0.0", s.globalVersion(), got)
	}
}

// editMeanwhile changes the global config as another vfox process does: it holds
// the lock from the load, which has happened when it returns, to the save a moment
// later. A step that does not take the lock saves in between, and its change is
// lost. wait waits for the save.
func editMeanwhile(t *testing.T, s *impl) (wait func()) {
	t.Helper()
	unlock, err := s.envContext.LockVfoxToml(env.Global)
	if err != nil {
		t.Fatal(err)
	}
	config, err := s.envContext.LoadVfoxTomlByScope(env.Global)
	if err != nil {
		unlock()
		t.Fatal(err)
	}
	saved := make(chan error)
	go func() {
		time.Sleep(200 * time.Millisecond)
		config.SetTool("other", "9.9.9")
		err := config.Save()
		unlock()
		saved <- err
	}()
	return func() {
		t.Helper()
		if err := <-saved; err != nil {
			t.Error(err)
		}
	}
}

// Every step that changes the global config waits for a process that is changing
// it, and keeps that change.
func TestStepsWaitForTheGlobalConfig(t *testing.T) {
	prepare := func(t *testing.T, s *impl) *PreparedUnuse {
		t.Helper()
		prepared, err := s.PrepareUnuse(env.Global)
		if err != nil {
			t.Fatal(err)
		}
		return prepared
	}
	for _, tc := range []struct {
		name string
		// step returns what is to run while the config is being changed.
		step func(t *testing.T, s *impl) func() error
		want string
	}{
		{"use", func(_ *testing.T, s *impl) func() error {
			return func() error { _, err := s.apply("1.0.0", env.Global, nil, false); return err }
		}, "1.0.0"},
		{"use system", func(_ *testing.T, s *impl) func() error {
			return func() error { return s.useSystem(env.Global) }
		}, string(SystemVersion)},
		{"unuse", func(_ *testing.T, s *impl) func() error {
			return func() error { _, err := s.unuse(env.Global); return err }
		}, ""},
		{"uninstall", func(_ *testing.T, s *impl) func() error {
			return func() error { return s.Uninstall("2.0.0") }
		}, ""},
		{"uninstall with a fallback", func(_ *testing.T, s *impl) func() error {
			return func() error { return s.Uninstall("2.0.0", "1.0.0") }
		}, "1.0.0"},
		{"undo an uninstall", func(t *testing.T, s *impl) func() error {
			before, tookOver, err := s.releaseGlobal("2.0.0", nil)
			if err != nil {
				t.Fatal(err)
			}
			return func() error { return s.restoreGlobal("2.0.0", tookOver, before) }
		}, "2.0.0"},
		{"clear the config for remove", func(t *testing.T, s *impl) func() error {
			return prepare(t, s).ClearConfig
		}, ""},
		{"undo a remove", func(t *testing.T, s *impl) func() error {
			prepared := prepare(t, s)
			if err := prepared.ClearConfig(); err != nil {
				t.Fatal(err)
			}
			return prepared.RestoreConfig
		}, "2.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSDK(t, &testPlugin{})
			stubShellAndRegistry(t)
			capturePterm(t)
			mustInstall(t, s, "1.0.0")
			mustInstall(t, s, "2.0.0")
			mustMakeGlobal(t, s, "2.0.0")
			step := tc.step(t, s)

			wait := editMeanwhile(t, s)
			if err := step(); err != nil {
				t.Error(err)
			}
			wait()

			config, err := pathmeta.LoadConfig(s.envContext.PathMeta.User.Home)
			if err != nil {
				t.Fatal(err)
			}
			tools := config.GetAllTools()
			if tools["other"] != "9.9.9" || tools[s.Name] != tc.want {
				t.Errorf("the config asks for %v, want other 9.9.9 and %s %q", tools, s.Name, tc.want)
			}
		})
	}
}
