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
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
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
		assert(type(fs.list) == "function")
		assert(type(fs.exists) == "function")
		assert(type(fs.stat) == "function")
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

	for _, operation := range []string{"copy", "remove", "move", "symlink", "list", "exists", "stat"} {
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

func TestCopyDirectoryDoesNotOverwriteFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "source", "data"), "new", 0600)
	writeFile(t, filepath.Join(root, "destination", "data"), "keep", 0600)
	runLua(t, root, `assert(not pcall(require("fs").copy, "source", "destination"))`)
	assertFileContent(t, filepath.Join(root, "destination", "data"), "keep")
}

// evalLua runs script and returns the values it returns.
func evalLua(t *testing.T, root, script string) []lua.LValue {
	t.Helper()
	L := lua.NewState()
	t.Cleanup(L.Close)
	Preload(L, root)
	top := L.GetTop()
	if err := L.DoString(script); err != nil {
		t.Fatal(err)
	}
	values := make([]lua.LValue, 0, L.GetTop()-top)
	for i := top + 1; i <= L.GetTop(); i++ {
		values = append(values, L.Get(i))
	}
	return values
}

func luaStrings(t *testing.T, value lua.LValue) []string {
	t.Helper()
	table, ok := value.(*lua.LTable)
	if !ok {
		t.Fatalf("got %s, want a table", value.Type())
	}
	var result []string
	table.ForEach(func(_, v lua.LValue) {
		result = append(result, v.String())
	})
	return result
}

// statFields returns the fields of what fs.stat returned, as Go values.
func statFields(t *testing.T, value lua.LValue) map[string]any {
	t.Helper()
	table, ok := value.(*lua.LTable)
	if !ok {
		t.Fatalf("fs.stat returned %s, want a table", value.Type())
	}
	fields := map[string]any{}
	table.ForEach(func(k, v lua.LValue) {
		switch v := v.(type) {
		case lua.LBool:
			fields[k.String()] = bool(v)
		default:
			fields[k.String()] = v.String()
		}
	})
	return fields
}

// writeCommand puts something a shell would run in dir.
func writeCommand(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".cmd"
	}
	path := filepath.Join(dir, name)
	writeFile(t, path, "echo", 0o755)
	return path
}

func TestListReturnsEntryPathsSortedByName(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sdks")
	writeFile(t, filepath.Join(dir, "b"), "", 0o600)
	writeFile(t, filepath.Join(dir, "a"), "", 0o600)
	writeFile(t, filepath.Join(dir, ".hidden"), "", 0o600)
	writeFile(t, filepath.Join(dir, "sub", "nested"), "", 0o600)

	var want []string
	for _, name := range []string{".hidden", "a", "b", "sub"} {
		want = append(want, filepath.Join(dir, name))
	}
	values := evalLua(t, root, `return require("fs").list("sdks")`)
	if got := luaStrings(t, values[0]); !reflect.DeepEqual(got, want) {
		t.Fatalf("fs.list(\"sdks\") = %q, want %q", got, want)
	}
	values = evalLua(t, "", `return require("fs").list("`+filepath.ToSlash(dir)+`/")`)
	if got := luaStrings(t, values[0]); len(got) != 4 || got[1] != filepath.ToSlash(dir)+"/a" {
		t.Fatalf("fs.list with a trailing slash = %q, want the directory as given followed by each name", got)
	}
}

func TestListReportsMissingDirectoryAndFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a-file"), "", 0o600)
	for _, path := range []string{"missing", "a-file"} {
		values := evalLua(t, root, `return require("fs").list("`+path+`")`)
		if len(values) != 2 || values[0] != lua.LNil || values[1].Type() != lua.LTString || values[1].String() == "" {
			t.Fatalf("fs.list(%q) = %v, want nil and a message", path, values)
		}
	}
}

func TestExists(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a-file"), "", 0o600)
	if err := os.Mkdir(filepath.Join(root, "a-directory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "target"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A junction on Windows, which needs no privilege.
	if err := env.CreateDirSymlink(filepath.Join(root, "target"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(filepath.Join(root, "gone"), filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]bool{
		"a-file":        true,
		"a-directory":   true,
		"link":          true,
		"dangling":      false,
		"missing":       false,
		"a-file/below":  false,
		"missing/below": false,
	} {
		values := evalLua(t, root, `return require("fs").exists("`+path+`")`)
		if len(values) != 1 || values[0] != lua.LBool(want) {
			t.Errorf("fs.exists(%q) = %v, want %v", path, values, want)
		}
	}
}

func TestStat(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a-file"), "", 0o644)
	command := writeCommand(t, root, "tool")
	if err := os.Mkdir(filepath.Join(root, "a-directory"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "a-directory")
	if err := env.CreateDirSymlink(target, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(root, "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := env.CreateDirSymlink(gone, filepath.Join(root, "dangling")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		path string
		want map[string]any
	}{
		{"a-file", map[string]any{"is_dir": false, "is_file": true, "is_symlink": false, "executable": false}},
		{filepath.Base(command), map[string]any{"is_dir": false, "is_file": true, "is_symlink": false, "executable": true}},
		{"a-directory", map[string]any{"is_dir": true, "is_file": false, "is_symlink": false, "executable": false}},
		{"link", map[string]any{"is_dir": true, "is_file": false, "is_symlink": true, "executable": false, "link_target": target}},
		{"dangling", map[string]any{"is_dir": false, "is_file": false, "is_symlink": true, "executable": false, "link_target": gone}},
	}
	for _, tt := range tests {
		values := evalLua(t, root, `return require("fs").stat("`+tt.path+`")`)
		if len(values) != 1 {
			t.Fatalf("fs.stat(%q) returned %v, want one table", tt.path, values)
		}
		if got := statFields(t, values[0]); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("fs.stat(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}

	for _, path := range []string{"missing", "a-file/below", "missing/below"} {
		values := evalLua(t, root, `return require("fs").stat("`+path+`")`)
		if len(values) != 1 || values[0] != lua.LNil {
			t.Errorf("fs.stat(%q) = %v, want nil alone", path, values)
		}
	}
}

// fs.stat must not clean the path: with hop a link, "hop/../y" is where the
// kernel goes from the link's target, not "y" next to hop.
func TestStatKeepsPathAsGiven(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows resolves .. before it follows links")
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "elsewhere", "y"), "", 0o600)
	if err := os.MkdirAll(filepath.Join(root, "elsewhere", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "here"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere", "sub"), filepath.Join(root, "here", "hop")); err != nil {
		t.Fatal(err)
	}
	values := evalLua(t, root, `local fs = require("fs"); return fs.stat("here/hop/../y"), fs.exists("here/hop/../y")`)
	if values[0] == lua.LNil || values[1] != lua.LTrue {
		t.Fatalf("fs.stat and fs.exists of here/hop/../y = %v, want the file in elsewhere", values)
	}
}

func TestStatReportsWhatItCannotTell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix permissions")
	}
	if os.Geteuid() == 0 {
		t.Skip("root reads a directory with mode 000")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	writeFile(t, filepath.Join(locked, "inside"), "", 0o600)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	values := evalLua(t, root, `return require("fs").stat("locked/inside")`)
	if len(values) != 2 || values[0] != lua.LNil || !strings.Contains(values[1].String(), "permission denied") {
		t.Fatalf("fs.stat of a file in an unreadable directory = %v, want nil and the reason", values)
	}
	values = evalLua(t, root, `return require("fs").exists("locked/inside")`)
	if values[0] != lua.LFalse {
		t.Fatalf("fs.exists of a file in an unreadable directory = %v, want false", values)
	}
}

// fs.stat(path).executable gives the answer vfox link uses to decide that a
// directory holds commands (env.ListExecutables).
func TestStatExecutableAgreesWithListExecutables(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "bin")
	command := writeCommand(t, dir, "tool")
	writeFile(t, filepath.Join(dir, "notes.txt"), "", 0o644)
	if err := os.MkdirAll(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		for _, name := range []string{"a.exe", "b.bat", "c.com", "d.ps1", "e.CMD", "f.sh", "noextension"} {
			writeFile(t, filepath.Join(dir, name), "", 0o644)
		}
		if err := os.Mkdir(filepath.Join(dir, "folder.exe"), 0o755); err != nil {
			t.Fatal(err)
		}
		// A symlink takes a privilege on Windows; a hard link needs none.
		if err := os.Link(command, filepath.Join(dir, "linked.exe")); err != nil {
			t.Fatal(err)
		}
	} else {
		writeFile(t, filepath.Join(dir, "script-without-x"), "#!/bin/sh\n", 0o644)
		if err := os.Symlink(command, filepath.Join(dir, "link-to-command")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, "notes.txt"), filepath.Join(dir, "link-to-notes")); err != nil {
			t.Fatal(err)
		}
	}

	var want []string
	for _, exe := range env.ListExecutables([]string{dir}) {
		want = append(want, exe.Path)
	}
	values := evalLua(t, root, `
		local fs = require("fs")
		local commands = {}
		for _, path in ipairs(assert(fs.list("bin"))) do
			if fs.stat(path).executable then
				commands[#commands + 1] = path
			end
		end
		return commands
	`)
	got := luaStrings(t, values[0])
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fs.stat executable = %q, env.ListExecutables = %q", got, want)
	}
	if len(want) < 2 {
		t.Fatalf("env.ListExecutables found %q, want the command and its link", want)
	}
}
