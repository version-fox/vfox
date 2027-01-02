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

package fs

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/version-fox/vfox/internal/env"
)

func runLua(t *testing.T, root, script string) {
	t.Helper()
	L := lua.NewState()
	defer L.Close()
	Preload(L, root)
	if err := L.DoString(script); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != want {
		t.Fatalf("content of %s = %q, want %q", path, content, want)
	}
}

func assertNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s still exists or stat failed unexpectedly: %v", path, err)
	}
}

func TestRequire(t *testing.T) {
	runLua(t, t.TempDir(), `
		local fs = require("fs")
		assert(type(fs) == "table")
		assert(type(fs.copy) == "function")
		assert(type(fs.remove) == "function")
		assert(type(fs.move) == "function")
		assert(type(fs.symlink) == "function")
		for _, key in ipairs({"list", "exists", "stat", "mkdir", "realpath", "chmod"}) do
			assert(type(fs[key]) == "function", key)
		end
		assert(fs.read == nil)
		assert(fs.write == nil)
		assert(pcall(require, "file") == false)
	`)
}

func TestCopyFilePreservesContentAndMode(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.txt")
	destination := filepath.Join(root, "destination.txt")
	writeFile(t, source, "vfox", 0o700)

	runLua(t, root, `assert(require("fs").copy("source.txt", "destination.txt") == true)`)

	assertFileContent(t, destination, "vfox")
	sourceInfo, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	destinationInfo, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if destinationInfo.Mode().Perm() != sourceInfo.Mode().Perm() {
		t.Fatalf("copied file mode = %v, want %v", destinationInfo.Mode().Perm(), sourceInfo.Mode().Perm())
	}
}

func TestCopyDirectoryRecursively(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "source", "nested", "content.txt"), "nested", 0o600)
	if err := os.MkdirAll(filepath.Join(root, "source", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	runLua(t, root, `assert(require("fs").copy("source", "destination") == true)`)

	assertFileContent(t, filepath.Join(root, "destination", "nested", "content.txt"), "nested")
	if info, err := os.Stat(filepath.Join(root, "destination", "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty directory was not copied: %v", err)
	}
}

func TestRemoveFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "remove.txt")
	writeFile(t, path, "remove", 0o600)

	runLua(t, root, `assert(require("fs").remove("remove.txt") == true)`)
	assertNotExist(t, path)
}

func TestRemoveDirectoryRecursively(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "remove-dir")
	writeFile(t, filepath.Join(path, "nested", "content.txt"), "remove", 0o600)

	runLua(t, root, `assert(require("fs").remove("remove-dir") == true)`)
	assertNotExist(t, path)
}

func TestRemoveDirectorySymlinkKeepsTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "target-link")
	writeFile(t, filepath.Join(target, "content.txt"), "keep", 0o600)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	runLua(t, root, `assert(require("fs").remove("target-link") == true)`)

	assertNotExist(t, link)
	assertFileContent(t, filepath.Join(target, "content.txt"), "keep")
}

func TestMoveRenamesFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "before.txt"), "rename", 0o600)

	runLua(t, root, `assert(require("fs").move("before.txt", "after.txt") == true)`)

	assertNotExist(t, filepath.Join(root, "before.txt"))
	assertFileContent(t, filepath.Join(root, "after.txt"), "rename")
}

func TestMoveRenamesDirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "before", "nested", "content.txt"), "rename", 0o600)

	runLua(t, root, `assert(require("fs").move("before", "after") == true)`)

	assertNotExist(t, filepath.Join(root, "before"))
	assertFileContent(t, filepath.Join(root, "after", "nested", "content.txt"), "rename")
}

func TestMoveIntoExistingDirectory(t *testing.T) {
	tests := []struct {
		name        string
		sourcePath  string
		moveSource  string
		content     string
		destination string
	}{
		{name: "file", sourcePath: "item.txt", moveSource: "item.txt", content: "file", destination: filepath.Join("destination", "item.txt")},
		{name: "directory", sourcePath: filepath.Join("item", "nested.txt"), moveSource: "item", content: "directory", destination: filepath.Join("destination", "item", "nested.txt")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, test.sourcePath), test.content, 0o600)
			if err := os.Mkdir(filepath.Join(root, "destination"), 0o755); err != nil {
				t.Fatal(err)
			}

			runLua(t, root, `assert(require("fs").move("`+test.moveSource+`", "destination") == true)`)

			assertFileContent(t, filepath.Join(root, test.destination), test.content)
		})
	}
}

func TestMoveAcrossFileSystems(t *testing.T) {
	root := t.TempDir()
	stage, err := os.MkdirTemp("/dev/shm", "vfox-fsmove-")
	if err != nil {
		t.Skipf("no /dev/shm: %v", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	// Probe: only meaningful when /dev/shm is another file system.
	probe := filepath.Join(stage, "probe.txt")
	writeFile(t, probe, "probe", 0o600)
	if err := os.Rename(probe, filepath.Join(root, "probe.txt")); err == nil {
		t.Skip("/dev/shm and the temp dir share a file system")
	}
	writeFile(t, filepath.Join(stage, "file.txt"), "hello", 0o600)
	writeFile(t, filepath.Join(stage, "dir", "n.txt"), "nested", 0o600)
	rel, err := filepath.Rel(root, stage)
	if err != nil {
		t.Fatal(err)
	}
	runLua(t, root, `assert(require("fs").move("`+filepath.ToSlash(filepath.Join(rel, "file.txt"))+`", "file.txt") == true)`)
	runLua(t, root, `assert(require("fs").move("`+filepath.ToSlash(filepath.Join(rel, "dir"))+`", "dir") == true)`)
	assertFileContent(t, filepath.Join(root, "file.txt"), "hello")
	assertFileContent(t, filepath.Join(root, "dir", "n.txt"), "nested")
	assertNotExist(t, filepath.Join(stage, "file.txt"))
	assertNotExist(t, filepath.Join(stage, "dir"))
	// A destination file is replaced across file systems too, as a
	// same-file-system rename replaces it.
	writeFile(t, filepath.Join(stage, "again.txt"), "new", 0o600)
	writeFile(t, filepath.Join(root, "again.txt"), "old", 0o600)
	runLua(t, root, `assert(require("fs").move("`+filepath.ToSlash(filepath.Join(rel, "again.txt"))+`", "again.txt") == true)`)
	assertFileContent(t, filepath.Join(root, "again.txt"), "new")
}

func TestMoveReplacesExistingFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "source.txt"), "new", 0o600)
	writeFile(t, filepath.Join(root, "dest.txt"), "old", 0o600)
	runLua(t, root, `assert(require("fs").move("source.txt", "dest.txt") == true)`)
	assertNotExist(t, filepath.Join(root, "source.txt"))
	assertFileContent(t, filepath.Join(root, "dest.txt"), "new")
}

func TestMoveOntoItselfAndHardLinkKeepsFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "file.txt"), "keep", 0o600)
	runLua(t, root, `assert(require("fs").move("file.txt", "file.txt") == true)`)
	assertFileContent(t, filepath.Join(root, "file.txt"), "keep")
	if err := os.Link(filepath.Join(root, "file.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	runLua(t, root, `assert(require("fs").move("file.txt", "link.txt") == true)`)
	assertFileContent(t, filepath.Join(root, "file.txt"), "keep")
	assertFileContent(t, filepath.Join(root, "link.txt"), "keep")
}

func TestMoveDirectoryOntoExistingFileKeepsFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "dir", "nested.txt"), "nested", 0o600)
	writeFile(t, filepath.Join(root, "dest.txt"), "precious", 0o600)
	runLua(t, root, `assert(pcall(require("fs").move, "dir", "dest.txt") == false)`)
	assertFileContent(t, filepath.Join(root, "dest.txt"), "precious")
	assertFileContent(t, filepath.Join(root, "dir", "nested.txt"), "nested")
}

func TestFailedMoveKeepsExistingDestination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows ignores directory permission bits")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "locked", "source.txt"), "new", 0o600)
	writeFile(t, filepath.Join(root, "dest.txt"), "precious", 0o600)
	if err := os.Chmod(filepath.Join(root, "locked"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "locked"), 0o755) })
	runLua(t, root, `assert(pcall(require("fs").move, "locked/source.txt", "dest.txt") == false)`)
	assertFileContent(t, filepath.Join(root, "dest.txt"), "precious")
	assertFileContent(t, filepath.Join(root, "locked", "source.txt"), "new")
}

func TestFailedCrossDeviceMoveKeepsExistingDestination(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	root := t.TempDir()
	stage, err := os.MkdirTemp("/dev/shm", "vfox-fsmove-")
	if err != nil {
		t.Skipf("no /dev/shm: %v", err)
	}
	defer func() { _ = os.RemoveAll(stage) }()
	probe := filepath.Join(stage, "probe.txt")
	writeFile(t, probe, "probe", 0o600)
	if err := os.Rename(probe, filepath.Join(root, "probe.txt")); err == nil {
		t.Skip("/dev/shm and the temp dir share a file system")
	}
	writeFile(t, filepath.Join(stage, "unreadable.txt"), "new", 0o000)
	writeFile(t, filepath.Join(root, "dest.txt"), "precious", 0o600)
	rel, err := filepath.Rel(root, stage)
	if err != nil {
		t.Fatal(err)
	}
	runLua(t, root, `assert(pcall(require("fs").move, "`+filepath.ToSlash(filepath.Join(rel, "unreadable.txt"))+`", "dest.txt") == false)`)
	assertFileContent(t, filepath.Join(root, "dest.txt"), "precious")
}

func TestSymlinkFileAndDirectory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "target.txt"), "file", 0o600)
	writeFile(t, filepath.Join(root, "target-dir", "content.txt"), "directory", 0o600)

	runLua(t, root, `
		local fs = require("fs")
		assert(fs.symlink("target.txt", "file-link") == true)
		assert(fs.symlink("target-dir", "dir-link") == true)
	`)

	assertFileContent(t, filepath.Join(root, "file-link"), "file")
	assertFileContent(t, filepath.Join(root, "dir-link", "content.txt"), "directory")
}

func TestOperationsReportErrors(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "already-exists"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	runLua(t, root, `
		local fs = require("fs")
		local cases = {
			{fs.copy, "missing", "copy"},
			{fs.copy, "already-exists", "missing/copy"},
			{fs.remove, "missing"},
			{fs.move, "missing", "move"},
			{fs.symlink, "target", "already-exists"},
		}
		for _, case in ipairs(cases) do
			local ok, err = pcall(case[1], case[2], case[3])
			assert(ok == false)
			assert(type(err) == "string")
		end
	`)
}

func TestOperationsValidateArguments(t *testing.T) {
	L := lua.NewState()
	defer L.Close()
	Preload(L, t.TempDir())

	for _, operation := range []string{"copy", "remove", "move", "symlink"} {
		err := L.DoString(`require("fs").` + operation + `(nil, "link")`)
		if err == nil {
			t.Fatalf("%s() with a non-string path returned no error", operation)
		}
		if !strings.Contains(err.Error(), "string expected") {
			t.Fatalf("%s() error = %q, want an argument type error", operation, err)
		}
	}
	for _, operation := range []string{"copy", "move", "symlink"} {
		err := L.DoString(`require("fs").` + operation + `("source", nil)`)
		if err == nil || !strings.Contains(err.Error(), "string expected") {
			t.Fatalf("%s() accepted a non-string destination: %v", operation, err)
		}
	}
}

func TestSymlinkRelativeSourceInSubdirectory(t *testing.T) {
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	writeFile(t, "source.txt", "content", 0600)
	if err := os.Mkdir("links", 0755); err != nil {
		t.Fatal(err)
	}
	runLua(t, "", `assert(require("fs").symlink("source.txt", "links/link.txt"))`)
	assertFileContent(t, "links/link.txt", "content")
}

func TestCopyDirectoryPreservesSymlinks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "source", "actual"), "content", 0700)
	if err := os.Symlink("actual", filepath.Join(root, "source", "link")); err != nil {
		t.Fatal(err)
	}
	runLua(t, root, `assert(require("fs").copy("source", "destination"))`)
	assertFileContent(t, filepath.Join(root, "destination", "link"), "content")
	target, err := os.Readlink(filepath.Join(root, "destination", "link"))
	if err != nil {
		t.Fatal(err)
	}
	if target != "actual" {
		t.Fatalf("link target = %q, want actual", target)
	}

}

func TestCopyDirectorySymlinkSourceAndNestedLinks(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "source", "nested", "data"), "keep", 0700)
	for name, target := range map[string]string{"dir-link": "nested", "dangling": "missing"} {
		if err := os.Symlink(target, filepath.Join(root, "source", name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("source", filepath.Join(root, "source-link")); err != nil {
		t.Fatal(err)
	}
	runLua(t, root, `assert(require("fs").copy("source-link", "destination"))`)
	for name, want := range map[string]string{"dir-link": "nested", "dangling": "missing"} {
		got, err := os.Readlink(filepath.Join(root, "destination", name))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s target = %q, want %q", name, got, want)
		}
	}
	assertFileContent(t, filepath.Join(root, "destination", "nested", "data"), "keep")
}

func TestCopyDirectoryPreservesJunctions(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions exist only on Windows")
	}
	root := t.TempDir()
	lib := filepath.Join(root, "source", "lib")
	missing := filepath.Join(root, "missing")
	writeFile(t, filepath.Join(lib, "a.txt"), "a", 0600)
	writeFile(t, filepath.Join(root, "source", "zz", "z.txt"), "z", 0600)
	junction := filepath.Join(root, "source", "lib-link")
	if err := env.CreateDirSymlink(lib, junction); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(root, "source", "dangling-link")
	if err := env.CreateDirSymlink(missing, dangling); err != nil {
		t.Fatal(err)
	}

	runLua(t, root, `assert(require("fs").copy("source", "copied"))`)

	assertFileContent(t, filepath.Join(root, "copied", "lib", "a.txt"), "a")
	assertFileContent(t, filepath.Join(root, "copied", "zz", "z.txt"), "z")
	for _, tc := range []struct {
		name   string
		source string
	}{
		{"lib-link", junction},
		{"dangling-link", dangling},
	} {
		copied := filepath.Join(root, "copied", tc.name)
		got, err := os.Readlink(copied)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.Readlink(tc.source)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("%s target = %q, want %q", tc.name, got, want)
		}
		if info, err := os.Lstat(copied); err != nil || info.Mode()&os.ModeIrregular == 0 {
			t.Fatalf("%s copy is not a junction: mode %v, %v", tc.name, info.Mode(), err)
		}
	}

	existingTarget := filepath.Join(root, "existing-target")
	if err := os.MkdirAll(existingTarget, 0755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, "existing", "lib-link")
	if err := env.CreateDirSymlink(existingTarget, existing); err != nil {
		t.Fatal(err)
	}
	wantExisting, err := os.Readlink(existing)
	if err != nil {
		t.Fatal(err)
	}
	runLua(t, root, `
		local ok = pcall(require("fs").copy, "source", "existing")
		assert(not ok, "expected copy over existing junction to fail")
	`)
	gotExisting, err := os.Readlink(existing)
	if err != nil {
		t.Fatal(err)
	}
	if gotExisting != wantExisting {
		t.Fatalf("existing junction target changed: got %q, want %q", gotExisting, wantExisting)
	}
}

func TestCopyJunctionSourceCopiesTargetContent(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junctions exist only on Windows")
	}
	root := t.TempDir()
	lib := filepath.Join(root, "lib")
	writeFile(t, filepath.Join(lib, "a.txt"), "a", 0600)
	if err := env.CreateDirSymlink(lib, filepath.Join(root, "lib-link")); err != nil {
		t.Fatal(err)
	}

	runLua(t, root, `assert(require("fs").copy("lib-link", "copied"))`)

	assertFileContent(t, filepath.Join(root, "copied", "a.txt"), "a")
	if info, err := os.Lstat(filepath.Join(root, "copied")); err != nil || !info.IsDir() {
		t.Fatalf("copy of a junction source is not a directory: %v", err)
	}
}

func TestCopyDirectoryIntoItselfIsRefused(t *testing.T) {
	for _, paths := range []string{"absolute", "relative"} {
		for _, destination := range []string{"source", "source/copy", "source/new/copy", "source-link/copy", "nested-link/copy"} {
			t.Run(paths+"/"+destination, func(t *testing.T) {
				root := t.TempDir()
				source := filepath.Join(root, "source")
				writeFile(t, filepath.Join(source, "nested", "data"), "keep", 0600)
				for name, target := range map[string]string{"source-link": "source", "nested-link": filepath.Join("source", "nested")} {
					if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
						t.Fatal(err)
					}
				}
				base := root
				if paths == "relative" {
					t.Chdir(root)
					base = ""
				}
				assertCopyIntoItselfRefused(t, base, "source", destination)
				assertEntries(t, source, "nested")
				assertEntries(t, filepath.Join(source, "nested"), "data")
			})
		}
	}
}

// The system follows the link of the working directory before it takes a "..",
// so "../copy" is beside the directory that the link leads to.
func TestCopyDirectoryFromSymlinkedWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows takes .. from the text")
	}
	t.Run("into the source", func(t *testing.T) {
		root := t.TempDir()
		source := filepath.Join(root, "source")
		writeFile(t, filepath.Join(source, "nested", "data"), "keep", 0600)
		link := filepath.Join(root, "link")
		if err := os.Symlink(filepath.Join(source, "nested"), link); err != nil {
			t.Fatal(err)
		}
		t.Chdir(link)
		for _, src := range []string{source, "../../source"} {
			assertCopyIntoItselfRefused(t, "", src, "../copy")
			assertEntries(t, source, "nested")
		}
	})
	t.Run("out of the source", func(t *testing.T) {
		root := t.TempDir()
		source, other := filepath.Join(root, "source"), filepath.Join(root, "other")
		writeFile(t, filepath.Join(source, "data"), "keep", 0600)
		if err := os.MkdirAll(filepath.Join(other, "nested"), 0755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(source, "link")
		if err := os.Symlink(filepath.Join(other, "nested"), link); err != nil {
			t.Fatal(err)
		}
		t.Chdir(link)
		runLua(t, "", fmt.Sprintf(`
			local fs = require("fs")
			assert(fs.copy(%q, "../absolute"))
			assert(fs.copy("../../source", "../relative"))
		`, source))
		assertFileContent(t, filepath.Join(other, "absolute", "data"), "keep")
		assertFileContent(t, filepath.Join(other, "relative", "data"), "keep")
	})
}

func assertCopyIntoItselfRefused(t *testing.T, root, source, destination string) {
	t.Helper()
	runLua(t, root, fmt.Sprintf(`
		local ok, err = pcall(require("fs").copy, %q, %q)
		assert(not ok and err:find("into itself", 1, true), err)
	`, source, destination))
}

func assertEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, want) {
		t.Errorf("entries of %s = %v, want %v", dir, names, want)
	}
}

func TestCopyDirectoryBesideItself(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "source", "data"), "keep", 0600)
	runLua(t, root, `assert(require("fs").copy("source", "source-copy"))`)
	assertFileContent(t, filepath.Join(root, "source-copy", "data"), "keep")
}

func TestCopyDirectoryDoesNotOverwriteFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "source", "data"), "new", 0600)
	writeFile(t, filepath.Join(root, "destination", "data"), "keep", 0600)
	runLua(t, root, `assert(not pcall(require("fs").copy, "source", "destination"))`)
	assertFileContent(t, filepath.Join(root, "destination", "data"), "keep")
}

func TestListAndInspect(t *testing.T) {
	root, err := env.EvalDirLinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "it's $HOME", ".hidden"), "", 0600)
	writeFile(t, filepath.Join(root, "it's $HOME", "z", "file"), "", 0600)
	runLua(t, root, fmt.Sprintf(`
		local fs = require("fs")
		assert(not fs.exists(nil))
		local entries = assert(fs.list("it's $HOME"))
		assert(#entries == 2 and entries[1] == %q and entries[2] == %q)
		assert(fs.exists(entries[1]) and fs.stat(entries[1]).is_file)
		local dir = fs.stat(entries[2])
		assert(dir.is_dir and not dir.is_file and not dir.is_symlink and not dir.executable)
		assert(dir.link_target == nil)
		for _, path in ipairs({"missing", "it's $HOME/.hidden/child", "it's $HOME/.hidden/"}) do
			assert(select("#", fs.stat(path)) == 1)
			assert(fs.stat(path) == nil and not fs.exists(path))
			local files, msg = fs.list(path)
			assert(files == nil and type(msg) == "string")
			local resolved, problem = fs.realpath(path)
			assert(resolved == nil and type(problem) == "string")
		end
	`, filepath.Join(root, "it's $HOME", ".hidden"), filepath.Join(root, "it's $HOME", "z")))
}

func TestExistsConvertsNumericPathsWithoutRaising(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "12"), "", 0o600)
	writeFile(t, filepath.Join(root, "true"), "", 0o600)
	runLua(t, root, `
		local fs = require("fs")
		assert(fs.exists("12") == true and fs.exists(12) == true)
		assert(fs.exists(13) == false)
		assert(fs.exists("true") == true and fs.exists(true) == false)
		assert(fs.exists({}) == false and fs.exists(nil) == false)
		assert(fs.exists() == false)
	`)
}

func TestDirectoryLink(t *testing.T) {
	t.Setenv("GODEBUG", "winsymlink=1")
	root := t.TempDir()
	target := filepath.Join(root, "target")
	writeFile(t, filepath.Join(target, "file"), "", 0600)
	if err := env.CreateDirSymlink(target, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	resolved, err := env.EvalDirLinks(target)
	if err != nil {
		t.Fatal(err)
	}
	runLua(t, root, fmt.Sprintf(`
		local fs = require("fs")
		local st = fs.stat("link")
		assert(st.is_symlink and st.is_dir and not st.is_file and st.link_target == %q)
		assert(fs.realpath("link") == %q)
		local dir = assert(fs.stat(%q))
		assert(dir.is_dir and not dir.is_file and not dir.is_symlink and dir.link_target == nil)
	`, target, resolved, "link"+string(filepath.Separator)))
}

func TestStatDevice(t *testing.T) {
	runLua(t, "", fmt.Sprintf(`
		local device = assert(require("fs").stat(%q))
		assert(device.is_file == false and device.is_dir == false)
	`, os.DevNull))
}

func TestStatMatchesCommands(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATHEXT", ".CMD;.EXE;.CUSTOM")
	for _, name := range []string{"tool.CMD", "exe.exe", "custom.custom", "script.ps1", "plain.txt"} {
		writeFile(t, filepath.Join(root, name), "", 0700)
	}
	writeFile(t, filepath.Join(root, "data"), "", 0600)
	if err := os.Mkdir(filepath.Join(root, "folder.exe"), 0700); err != nil {
		t.Fatal(err)
	}
	runLua(t, root, `assert(require("fs").stat("folder.exe").executable == false)`)
	if runtime.GOOS != "windows" {
		for _, name := range []string{"data", "tool.CMD", "missing"} {
			if err := os.Symlink(name, filepath.Join(root, name+"-link")); err != nil {
				t.Fatal(err)
			}
		}
		runLua(t, root, `
			local fs = require("fs")
			local listed = false
			for _, entry in ipairs(assert(fs.list("."))) do
				if entry:match("/missing%-link$") then listed = true end
			end
			assert(listed)
			local link = fs.stat("missing-link")
			assert(link.is_symlink and link.link_target == "missing" and not fs.exists("missing-link"))
			assert(not link.is_file and not link.is_dir and not link.executable)
			assert(fs.stat("data-link").is_file and fs.exists("data-link"))
		`)
	}
	commands := map[string]bool{}
	for _, c := range env.ListExecutables([]string{root}) {
		commands[c.Path] = true
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		runLua(t, "", fmt.Sprintf(`assert(require("fs").stat(%q).executable == %t, %q)`, path, commands[path], path))
	}
}

func TestQueryUncleanedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix path resolution")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "other", "file"), "", 0600)
	if err := os.Mkdir(filepath.Join(root, "other", "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other/sub", filepath.Join(root, "hop")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("loop", filepath.Join(root, "loop")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	runLua(t, "", `
		local fs = require("fs")
		local path = "hop/../file"
		assert(fs.realpath("") == nil)
		assert(fs.exists(path) and fs.stat(path).is_file)
		assert(fs.realpath(path) == fs.realpath("other/file"))
		local entries = assert(fs.list("hop/.."))
		assert(#entries == 2 and entries[1] == fs.realpath(path))
		assert(not fs.exists("other/file/") and fs.stat("other/file/") == nil)
		local st, message = fs.stat("loop")
		assert(st == nil and type(message) == "string")
	`)
}

// Outside Windows a ".." after a link leads out of the directory the link points
// to. What fs.exists finds there is also what the other operations work on.
func TestChangesFollowLinksBeforeDotDot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows takes the .. from the path as text")
	}
	for _, test := range []struct {
		name, cwd, call string
		want            map[string]string // the changed files, "" for a removed one
	}{
		{"copy from", "work", `copy("hop/../file", "new")`, map[string]string{"work/new": "other"}},
		{"copy to", "work", `copy("file", "hop/../new")`, map[string]string{"other/new": "work"}},
		{"copy directory", "work", `copy("hop/../dir", "hop/../new")`, map[string]string{"other/new/data": "other"}},
		{"copy parent", "work", `copy("hop/..", "new")`, map[string]string{
			"work/new/file": "other", "work/new/dir/data": "other", "work/new/link": "-> dir",
		}},
		{"move from", "work", `move("hop/../file", "new")`, map[string]string{"other/file": "", "work/new": "other"}},
		{"move to", "work", `move("file", "hop/../new")`, map[string]string{"work/file": "", "other/new": "work"}},
		{"move to parent", "work", `move("file", "hop/..")`, map[string]string{"work/file": "", "other/file": "work"}},
		{"remove", "work", `remove("hop/../file")`, map[string]string{"other/file": ""}},
		{"remove directory", "work", `remove("hop/../dir")`, map[string]string{"other/dir/data": ""}},
		{"remove link", "work", `remove("hop/../link/")`, map[string]string{"other/link": ""}},
		{"symlink from", "work", `symlink("hop/../file", "new")`, map[string]string{"work/new": "other"}},
		{"symlink to", "work", `symlink("file", "hop/../new")`, map[string]string{"other/new": "work"}},
		{"symlink from a linked directory", "work/hop", `symlink("../file", "new")`, map[string]string{"other/sub/new": "other"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for _, dir := range []string{"work", "other/sub"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			want := map[string]string{
				"work/file": "work", "work/dir/data": "work", "work/hop": "-> ../other/sub",
				"other/file": "other", "other/dir/data": "other", "other/link": "-> dir",
			}
			for name, content := range want {
				if target, ok := strings.CutPrefix(content, "-> "); !ok {
					writeFile(t, filepath.Join(root, name), content, 0600)
				} else if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
					t.Fatal(err)
				}
			}
			for name, content := range test.want {
				want[name] = content
				if content == "" {
					delete(want, name)
				}
			}
			t.Chdir(filepath.Join(root, test.cwd))

			runLua(t, "", `assert(require("fs").`+test.call+`)`)

			if got := readTree(t, root); !maps.Equal(got, want) {
				t.Errorf("fs.%s left %v, want %v", test.call, got, want)
			}
		})
	}

	t.Run("missing directory before the dots", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, "file"), "keep", 0600)
		runLua(t, root, `
			local fs = require("fs")
			assert(not fs.exists("missing/../file"))
			assert(not pcall(fs.remove, "missing/../file"))
		`)
		assertFileContent(t, filepath.Join(root, "file"), "keep")
	})
}

// Like rm and mv, remove and move refuse a path that ends in "..". It names a
// directory above, often the one the command runs in.
func TestRemoveAndMoveRefuseParentDirectory(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	writeFile(t, filepath.Join(work, "file"), "keep", 0600)
	writeFile(t, filepath.Join(work, "sub", "data"), "keep", 0600)
	want := readTree(t, root)
	t.Chdir(work)

	sep := string(filepath.Separator)
	for _, path := range []string{
		"..", "sub/..", "sub/../", "sub/../.", "sub/.././/", "sub/../..",
		"sub" + sep + "..", "sub" + sep + ".." + sep,
		work + sep + "sub" + sep + "..",
		filepath.VolumeName(work) + "..", // relative to the directory of a Windows drive
	} {
		for _, call := range []string{"remove(%q)", "move(%q, \"../moved\")"} {
			call = fmt.Sprintf(call, path)
			runLua(t, "", fmt.Sprintf(`
				local ok, err = pcall(function() require("fs").%s end)
				assert(not ok and err:find("..", 1, true), err)
			`, call))
			if got := readTree(t, root); !maps.Equal(got, want) {
				t.Fatalf("fs.%s left %v, want %v", call, got, want)
			}
		}
	}

	// A ".." before the end, and one at the end of the destination, are fine.
	runLua(t, "", `
		local fs = require("fs")
		assert(fs.move("sub/../file", "sub/.."))
		assert(fs.move("file", "sub/../.."))
		assert(fs.remove("sub/../sub/."))
	`)
	if got := readTree(t, root); !maps.Equal(got, map[string]string{"file": "keep"}) {
		t.Errorf("left %v, want only file", got)
	}
}

// readTree returns the content of every file below root. A link to a directory
// has "-> " and its target instead.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if target, linkErr := os.Readlink(path); err != nil && linkErr == nil {
			content, err = []byte("-> "+target), nil
		}
		name, relErr := filepath.Rel(root, path)
		tree[filepath.ToSlash(name)] = string(content)
		return errors.Join(err, relErr)
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestMkdirAndChmod(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file")
	writeFile(t, path, "", 0600)
	runLua(t, root, `
		local fs = require("fs")
		assert(fs.mkdir("a/b") and fs.mkdir("a/b") and fs.stat("a/b").is_dir)
		assert(not pcall(fs.mkdir,"file/child"))
		for _, mode in ipairs({755,"888","-1","1000",""}) do
			assert(not pcall(fs.chmod,"file",mode))
		end
		assert(fs.chmod("file","0755"))
	`)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0755 {
			t.Fatalf("mode = %v", info.Mode())
		}
		runLua(t, root, `assert(not pcall(require("fs").chmod,"missing","755"))`)
	} else {
		runLua(t, root, `assert(require("fs").chmod("missing","755"))`)
	}
}

func TestRealpathFromSymlinkedWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix logical working directory")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sdk := filepath.Join(root, "actual", "sdk")
	if err := os.MkdirAll(sdk, 0755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(root, "actual", "tool")
	writeFile(t, tool, "real", 0600)
	writeFile(t, filepath.Join(root, "tool"), "other", 0600)
	current := filepath.Join(root, "current")
	if err := os.Symlink(sdk, current); err != nil {
		t.Fatal(err)
	}
	t.Chdir(current)
	for _, pwd := range []string{current, sdk} {
		t.Run(filepath.Base(pwd), func(t *testing.T) {
			t.Setenv("PWD", pwd)
			runLua(t, "", fmt.Sprintf(`
				local fs = require("fs")
				assert(fs.realpath("../tool") == %q)
				assert(fs.realpath(".") == %q)
			`, tool, sdk))
		})
	}
}

func TestListEmptyPath(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "sentinel"), "", 0600)
	t.Chdir(root)
	runLua(t, "", `
		local fs = require("fs")
		local entries, err = fs.list("")
		assert(entries == nil and type(err) == "string" and #err > 0)
		local cwd = assert(fs.list("."))
		assert(#cwd == 1 and cwd[1]:match("sentinel$"))
	`)
}

func TestDanglingDirectoryLink(t *testing.T) {
	t.Setenv("GODEBUG", "winsymlink=1")
	root := t.TempDir()
	target := filepath.Join(root, "missing")
	if err := env.CreateDirSymlink(target, filepath.Join(root, "broken")); err != nil {
		t.Fatal(err)
	}
	runLua(t, root, fmt.Sprintf(`
		local fs = require("fs")
		local link = assert(fs.stat("broken"))
		assert(link.is_symlink and link.link_target == %q)
		assert(not link.is_dir and not link.is_file and not link.executable)
		assert(not fs.exists("broken"))
		local trailing = %q
		assert(select("#", fs.stat(trailing)) == 1 and fs.stat(trailing) == nil)
		local resolved, err = fs.realpath("broken")
		assert(resolved == nil and type(err) == "string")
	`, target, "broken"+string(filepath.Separator)))
}

func TestListWindowsDrivePaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows drive-relative paths")
	}
	root, err := env.EvalDirLinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	drive := filepath.VolumeName(root)
	if len(drive) != 2 || drive[1] != ':' {
		t.Skip("requires a temporary directory on a drive letter")
	}
	work := filepath.Join(root, "work")
	absolute := filepath.Join(root, "sdks")
	rooted := strings.TrimPrefix(absolute, drive)
	relative := filepath.Join(work, "sdks")
	writeFile(t, filepath.Join(absolute, "ROOT.txt"), "genuine", 0600)
	writeFile(t, filepath.Join(work, strings.TrimLeft(rooted, "\\"), "CWD.txt"), "unrelated", 0600)
	writeFile(t, filepath.Join(relative, "REL.txt"), "relative", 0600)
	t.Chdir(work)

	for _, tc := range []struct{ name, path, wantDir, file string }{
		{"rooted", rooted, absolute, "ROOT.txt"},
		{"drive-relative", drive + "sdks", relative, "REL.txt"},
		{"absolute", absolute, absolute, "ROOT.txt"},
		{"relative", "sdks", relative, "REL.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runLua(t, "", fmt.Sprintf(`
				local fs = require("fs")
				local dir = %q
				assert(fs.stat(dir).is_dir and fs.exists(dir .. "/" .. %q))
				assert(fs.realpath(dir) == %q)
				local entries = assert(fs.list(dir))
				assert(#entries == 1 and entries[1] == %q, entries[1])
			`, tc.path, tc.file, tc.wantDir, filepath.Join(tc.wantDir, tc.file)))
		})
	}
}

func TestListUnixLiteralPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix filenames")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	for _, name := range []string{"C:sdks", "\\sdks"} {
		file := filepath.Join(root, name, "literal.txt")
		writeFile(t, file, "", 0600)
		runLua(t, "", fmt.Sprintf(`
			local entries = assert(require("fs").list(%q))
			assert(#entries == 1 and entries[1] == %q)
		`, name, file))
	}
}

func TestListParentViaLink(t *testing.T) {
	root, err := env.EvalDirLinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work, other := filepath.Join(root, "work"), filepath.Join(root, "other")
	writeFile(t, filepath.Join(work, "WORK.txt"), "work", 0600)
	writeFile(t, filepath.Join(other, "OTHER.txt"), "other", 0600)
	sub := filepath.Join(other, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(sub, filepath.Join(work, "hop")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)

	// Keep hop/.. intact. Win32 cancels the pair before following the
	// junction, whereas Unix follows the symlink before moving up.
	sep := string(filepath.Separator)
	rel := "hop" + sep + ".."
	abs := work + sep + rel
	want := other
	if runtime.GOOS == "windows" {
		want = work
	}
	check := func(name, dir, expected string) {
		t.Run(name, func(t *testing.T) {
			runLua(t, "", fmt.Sprintf(`
				local fs = require("fs")
				local dir, want, marker, sep = %q, %q, %q, %q
				local resolved = assert(fs.realpath(dir))
				assert(resolved == want, resolved)
				local file = dir .. sep .. marker:upper() .. ".txt"
				assert(fs.stat(dir).is_dir and fs.exists(file) and fs.stat(file).is_file)
				local entries = assert(fs.list(dir))
				local via = assert(fs.list(resolved))
				assert(#entries == 2 and #via == 2)
				for i, path in ipairs(entries) do
					assert(path == via[i], path .. " ~= " .. via[i])
				end
				assert(entries[1] == fs.realpath(file), entries[1])
				local f = assert(io.open(entries[1], "r"))
				local content = f:read("*a")
				f:close()
				assert(content == marker, content)
			`, dir, expected, filepath.Base(expected), sep))
		})
	}
	check("relative", rel, want)
	check("absolute", abs, want)
	check("normalized", filepath.Clean(abs), work)
	if drive := filepath.VolumeName(root); len(drive) == 2 && drive[1] == ':' {
		check("rooted", strings.TrimPrefix(abs, drive), work)
		check("drive-relative", drive+rel, work)
	}
}

func TestWindowsListPathPreservesDevicePaths(t *testing.T) {
	for _, path := range []string{`\\?\C:\hop\..`, `\\.\C:\hop\..`, `\??\C:\hop\..`, `\\?\UNC\host\share\hop\..`} {
		got, err := windowsListPath(path)
		if err != nil || got != path {
			t.Errorf("windowsListPath(%q) = %q, %v", path, got, err)
		}
	}
}
