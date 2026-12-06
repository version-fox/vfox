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

package env

import (
	"os"
	"runtime"
	"testing"
)

func TestPathFormat(t *testing.T) {
	if runtime.GOOS == "windows" {
		testdata := []struct {
			path string
			want string
		}{
			{
				path: "C:\\Program Files\\Git\\bin",
				want: "/c/Program Files/Git/bin",
			},
			{
				path: "D:\\b\\c",
				want: "/d/b/c",
			},
		}

		paths := NewPaths(EmptyPaths)
		for _, v := range testdata {
			paths.Add(v.path)
		}
		result := paths.Slice()
		for i, v := range testdata {
			if result[i] != v.path {
				t.Errorf("want: %s, got: %s", v.want, result[i])
			}
		}

		os.Setenv(HookFlag, "bash")
		paths = NewPaths(EmptyPaths)
		for _, v := range testdata {
			paths.Add(v.path)
		}
		pathStr := paths.String()
		if pathStr != "/c/Program Files/Git/bin:/d/b/c" {
			t.Errorf("want: /c/Program Files/Git/bin:/d/b/c, got: %s", pathStr)
		}

	} else {
		testdata := []struct {
			path string
			want string
		}{
			{
				path: "/bin/bash",
				want: "/bin/bash",
			},
			{
				path: "/usr/bin",
				want: "/usr/bin",
			},
		}

		paths := NewPaths(EmptyPaths)
		for _, v := range testdata {
			paths.Add(v.path)
		}
		result := paths.Slice()
		for i, v := range testdata {
			if result[i] != v.want {
				t.Errorf("want: %s, got: %s", v.want, result[i])
			}
		}
	}
}
