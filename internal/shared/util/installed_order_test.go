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

package util

import (
	"cmp"
	"testing"
)

func TestCompareInstalledTreatsMissingPartsAsZero(t *testing.T) {
	if c := CompareInstalled("1.0", "1.0.0"); c != 0 {
		t.Errorf("CompareInstalled(1.0, 1.0.0) = %d, want 0", c)
	}
}

func TestCompareInstalledOrdersSuffixes(t *testing.T) {
	// Each name comes before the ones after it.
	ascending := []string{"2.0.0-beta", "2.0.0-beta.2", "2.0.0-rc", "2.0.0-rc9", "2.0.0-rc10", "2.0.0-rc10.1", "2.0.0", "2.0.1-rc1"}
	for i, a := range ascending {
		for j, b := range ascending {
			if got := CompareInstalled(a, b); got != cmp.Compare(i, j) {
				t.Errorf("CompareInstalled(%s, %s) = %d, want %d", a, b, got, cmp.Compare(i, j))
			}
		}
	}
}

func TestVersionSuffix(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		ok         bool
	}{
		{"1.2.0", "", true},
		{"v1.2.0", "", true},
		{"21.0.9+10-amzn", "+-amzn", true},
		{"21.0.12.1+1-amzn", "+-amzn", true},
		{"2.0.0-rc1", "-rc", true},
		{"OTP-29.1.2", "", false},
		{"", "", false},
	} {
		got, ok := VersionSuffix(tc.name)
		if got != tc.want || ok != tc.ok {
			t.Errorf("VersionSuffix(%q) = %q, %t; want %q, %t", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestExtendsVersion(t *testing.T) {
	for _, tc := range []struct {
		version, prefix string
		want            bool
	}{
		{"21", "21", true},
		{"21.0.8+9-tem", "21", true},
		{"21.0.8", "21.0", true},
		{"210.0.0", "21", false},
		{"21", "21.0", false},
		{"1.0.0-rc10", "1.0.0", false},
		{"21.0.8", "21.", false},
		{"21.0.8", "", false},
		{".21", "", false},
		{"", "", false},
	} {
		if got := ExtendsVersion(tc.version, tc.prefix); got != tc.want {
			t.Errorf("ExtendsVersion(%q, %q) = %t, want %t", tc.version, tc.prefix, got, tc.want)
		}
	}
}
