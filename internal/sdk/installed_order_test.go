/*
 *    Copyright 2027 Han Li and contributors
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
	"slices"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/env"
	"github.com/version-fox/vfox/internal/plugin/luai/module/version"
)

func TestInstalledListIsNewestFirst(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	capturePterm(t)
	for _, v := range []Version{"dev", "18.0.0", "v20.1.0", "2.0.0-rc1", "9.0.0", "v22.0.0", "2.0.0", "10.0.0", "latest", "2.0.0-rc2"} {
		mustInstall(t, s, v)
	}
	want := []Version{"v22.0.0", "v20.1.0", "18.0.0", "10.0.0", "9.0.0", "2.0.0", "2.0.0-rc2", "2.0.0-rc1", "latest", "dev"}
	if got := s.InstalledList(); !slices.Equal(got, want) {
		t.Errorf("InstalledList() = %v, want %v", got, want)
	}
}

func TestInstalledListComparesTheNumbersInASuffix(t *testing.T) {
	s := newTestSDK(t, &testPlugin{})
	capturePterm(t)
	for _, v := range []Version{"2.0.0-rc9", "2.0.0", "2.0.0-rc10", "2.0.0-beta.2", "2.0.0-beta.11", "2.0.0-beta"} {
		mustInstall(t, s, v)
	}
	want := []Version{"2.0.0", "2.0.0-rc10", "2.0.0-rc9", "2.0.0-beta.11", "2.0.0-beta.2", "2.0.0-beta"}
	if got := s.InstalledList(); !slices.Equal(got, want) {
		t.Errorf("InstalledList() = %v, want %v", got, want)
	}
}

// compare of the Lua module vfox.version is documented as the order of
// `vfox list`, so both are checked on the same pairs.
func TestLuaVersionCompareIsTheOrderOfInstalledList(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"3.14.0", "3.9.4", 1},
		{"v2.0.0", "1.5.0", 1},
		{"1.0", "1.0.0", 0},
		{"23.0.1.2", "23.0.1", 1},
		{"2.0.0-rc1", "2.0.0", -1},
		{"4.5.0-rc3", "4.5.0", -1},
		{"0.18.0-dev.1260+833623422", "0.18.0", -1},
		{"0.18.0-dev.1260+833623422", "0.17.1", 1},
		{"1.0.0-rc.2", "1.0.0-rc.10", -1},
		{"dev", "1.0.0", -1},
		{"nightly", "dev", 0},
		// util.CompareVersion orders these four in another way.
		{"1.0.0-rc9", "1.0.0-rc10", -1},
		{"4.0.0-alpha-2", "4.0.0-alpha-13", -1},
		{"21.0.8+9-tem", "21.0.8+10-tem", -1},
		{"21.0.8+9-tem", "21.0.8+9-amzn", 1},
	} {
		t.Run(tc.a+" and "+tc.b, func(t *testing.T) {
			if got := luaCompare(t, tc.a, tc.b); got != tc.want {
				t.Errorf("compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
			if got := luaCompare(t, tc.b, tc.a); got != -tc.want {
				t.Errorf("compare(%q, %q) = %d, want %d", tc.b, tc.a, got, -tc.want)
			}

			s := newTestSDK(t, &testPlugin{})
			capturePterm(t)
			mustInstall(t, s, Version(tc.a))
			mustInstall(t, s, Version(tc.b))
			// Names with the same place in the order are listed by name.
			aFirst := tc.want > 0 || tc.want == 0 && tc.a > tc.b
			want := []Version{Version(tc.b), Version(tc.a)}
			if aFirst {
				want = []Version{Version(tc.a), Version(tc.b)}
			}
			if got := s.InstalledList(); !slices.Equal(got, want) {
				t.Errorf("InstalledList() = %v, want %v", got, want)
			}
		})
	}
}

func luaCompare(t *testing.T, a, b string) int {
	t.Helper()
	L := lua.NewState()
	defer L.Close()
	version.Preload(L)
	L.SetGlobal("a", lua.LString(a))
	L.SetGlobal("b", lua.LString(b))
	if err := L.DoString(`return require("vfox.version").compare(a, b)`); err != nil {
		t.Fatal(err)
	}
	return L.CheckInt(-1)
}

// A partial version stands for the newest installed version that extends it,
// in the same order as InstalledList.
func TestPreUsePicksTheNewestVersion(t *testing.T) {
	for _, tc := range []struct {
		name      string
		installed []Version
		want      Version
	}{
		{"pre-releases only", []Version{"2.0.0-rc9", "2.0.0-rc10"}, "2.0.0-rc10"},
		{"a release and its pre-releases", []Version{"2.0.0-rc9", "2.0.0", "2.0.0-rc10"}, "2.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSDK(t, &testPlugin{})
			capturePterm(t)
			for _, v := range tc.installed {
				mustInstall(t, s, v)
			}
			if got, err := s.preUse("2", env.Global, nil); err != nil || got != tc.want {
				t.Errorf("preUse(2) = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}
