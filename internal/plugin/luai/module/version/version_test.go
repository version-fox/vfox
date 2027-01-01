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

package version

import (
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func run(t *testing.T, script string) error {
	t.Helper()
	L := lua.NewState()
	defer L.Close()
	Preload(L)
	return L.DoString("local version = require(\"vfox.version\")\n" + script)
}

func TestCompare(t *testing.T) {
	if err := run(t, `
	assert(version.compare("3.14.0", "3.9.4") == 1)
	assert(version.compare("3.9.4", "3.14.0") == -1)
	assert(version.compare("1.0.0-rc10", "1.0.0-rc9") == 1)
	assert(version.compare("2.0.0-rc1", "2.0.0") == -1)
	assert(version.compare("1.0", "1.0.0") == 0)
	assert(version.compare("v20.1.0", "20.1.0") == 0)
	`); err != nil {
		t.Fatal(err)
	}
}

func TestCompareSortsNewestFirst(t *testing.T) {
	if err := run(t, `
	local items = {
		{version = "3.9.4"}, {version = "3.14.0-rc2"}, {version = "3.9.12"},
		{version = "3.14.0"}, {version = "3.14.0-rc10"},
	}
	table.sort(items, function(a, b) return version.compare(a.version, b.version) > 0 end)
	local got = {}
	for i, item in ipairs(items) do got[i] = item.version end
	got = table.concat(got, " ")
	assert(got == "3.14.0 3.14.0-rc10 3.14.0-rc2 3.9.12 3.9.4", got)
	`); err != nil {
		t.Fatal(err)
	}
}

func TestHasPrefix(t *testing.T) {
	if err := run(t, `
	assert(version.has_prefix("21.0.8+9-tem", "21") == true)
	assert(version.has_prefix("21", "21") == true)
	assert(version.has_prefix("210.0.0", "21") == false)
	assert(version.has_prefix("1.0.0-rc10", "1.0.0") == false)
	assert(version.has_prefix("21.0.8", "") == false)
	`); err != nil {
		t.Fatal(err)
	}
}

func TestArgumentsHaveToBeStrings(t *testing.T) {
	for _, call := range []string{
		`version.compare(3.10, "3.9")`,
		`version.compare("3.9", 3.10)`,
		`version.compare("3.9")`,
		`version.compare(nil, "3.9")`,
		`version.compare({version = "3.9"}, "3.9")`,
		`version.has_prefix(3.10, "3")`,
		`version.has_prefix("3.10", 3)`,
		`version.has_prefix("3.10")`,
	} {
		if err := run(t, call); err == nil || !strings.Contains(err.Error(), "string expected") {
			t.Errorf("%s: error = %v, want \"string expected\"", call, err)
		}
	}
}
