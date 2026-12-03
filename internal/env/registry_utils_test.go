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
	"reflect"
	"testing"
)

func TestDedupOrderedPaths(t *testing.T) {
	inputs := []string{
		"C:/Foo",
		"C:/Foo/../Foo",
		"C:/Bar",
		"c:/bar",
		"  ",
		"",
	}

	got := dedupOrderedPaths(inputs)
	want := []string{"C:/Foo", "C:/Bar"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Dedup mismatch: got %v want %v", got, want)
	}
}

func TestRemovePaths(t *testing.T) {
	existing := []string{"C:/Foo", "C:/Bar", "C:/Baz"}
	toRemove := []string{"c:/bar", "C:/foo", "  "}

	got := removePaths(existing, toRemove)
	want := []string{"C:/Baz"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Remove mismatch: got %v want %v", got, want)
	}
}

func TestSplitSemicolonSeparated(t *testing.T) {
	value := ";C:/Foo;;C:/Bar ;   C:/Baz;"

	got := splitSemicolonSeparated(value)
	want := []string{"C:/Foo", "C:/Bar", "C:/Baz"}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Split mismatch: got %v want %v", got, want)
	}
}
