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

package archiver

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

func TestDecompress(t *testing.T) {
	const str = `
	local archiver = require("vfox.archiver")
	local err = archiver.decompress("testdata/test.zip", "testdata/test")
	assert(err == nil, "strings.decompress()")
	local f = io.open("testdata/test/test.txt", "r")
	if f then 
		f:close()
	else
		error("file not found")
	end
	`
	defer func() {
		_ = os.RemoveAll("testdata/test")
	}()
	eval(str, t)
}

func TestDecompressKeepsArchiveTimes(t *testing.T) {
	stored := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	dir := t.TempDir()
	archive, dest := filepath.Join(dir, "sdk.zip"), filepath.Join(dir, "dest")
	file, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(file)
	if _, err := zw.CreateHeader(&zip.FileHeader{Name: "sdk/tool", Modified: stored}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	eval(fmt.Sprintf(`
	local archiver = require("vfox.archiver")
	local err = archiver.decompress(%q, %q)
	assert(err == nil, err)
	`, archive, dest), t)

	info, err := os.Stat(filepath.Join(dest, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(stored) {
		t.Fatalf("tool has the time %v, want the stored %v", info.ModTime(), stored)
	}
}

func eval(str string, t *testing.T) {
	s := lua.NewState()
	defer s.Close()

	Preload(s)
	if err := s.DoString(str); err != nil {
		t.Error(err)
	}
}

func TestDecompressUnsupportedType(t *testing.T) {
	const str = `
	local archiver = require("vfox.archiver")
	local err = archiver.decompress("testdata/not-an-archive.dat", "testdata/out")
	assert(err == "unsupported archive type: .dat", "unexpected error: " .. tostring(err))
	`
	eval(str, t)
}
