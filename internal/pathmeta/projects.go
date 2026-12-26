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

package pathmeta

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The projects file lists the projects vfox knows of, one absolute path per
// line, so that `vfox prune` can keep the versions they select. `vfox use -p`
// and `vfox install --all` add to it, `vfox prune` takes out the projects that are
// gone when it removes versions, and nothing else writes it.

// RecordProject adds the project in dir to the projects file, unless it is
// there already. A line is only ever appended, so two shells that record a
// project at the same time do not lose one of them.
func RecordProject(file, dir string) error {
	if !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\r\n") {
		return fmt.Errorf("%q cannot be written as a line of %s", dir, file)
	}
	data, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	projects, err := parseProjects(file, data)
	if err != nil {
		return err
	}
	dir = filepath.Clean(dir)
	if slices.Contains(projects, dir) {
		return nil
	}
	line := dir + "\n"
	if len(data) > 0 && data[len(data)-1] != '\n' {
		line = "\n" + line // edited by hand, without a newline at the end
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line); err != nil {
		_ = f.Close() // the write error is the one to report
		return err
	}
	return f.Close()
}

// ForgetProjects takes the lines of the projects in dirs out of the projects file
// and leaves the others as they are.
func ForgetProjects(file string, dirs []string) error {
	return rewriteFile(file, func(data []byte) []byte {
		var kept []byte
		for line := range bytes.Lines(data) {
			dir := strings.TrimRight(strings.TrimPrefix(string(line), "\ufeff"), "\r\n")
			if dir == "" || !slices.Contains(dirs, filepath.Clean(dir)) {
				kept = append(kept, line...)
			}
		}
		return kept
	})
}

// rewriteFile gives file the content edit makes of the one it has. The file is
// replaced as a whole, so an interruption does not cut it short, and edit starts
// over when another shell wrote to it meanwhile. A symlink stays one, and what it
// points to is replaced.
func rewriteFile(file string, edit func(data []byte) []byte) error {
	target, err := filepath.EvalSymlinks(file)
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	for {
		data, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		edited := edit(data)
		if bytes.Equal(edited, data) {
			return nil
		}
		replaced, err := replaceUnchanged(target, data, edited, info.Mode().Perm())
		if replaced || err != nil {
			return err
		}
	}
}

// replaceUnchanged gives file the content data, unless it no longer holds old.
func replaceUnchanged(file string, old, data []byte, mode fs.FileMode) (bool, error) {
	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".tmp-*")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // it is gone after the rename
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return false, err
	}
	if current, err := os.ReadFile(file); err != nil || !bytes.Equal(current, old) {
		return false, err
	}
	return true, os.Rename(tmp.Name(), file)
}

// LoadProjects returns the paths in the projects file, each once, in the order
// they were recorded. Without the file there are none.
func LoadProjects(file string) ([]string, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseProjects(file, data)
}

// parseProjects refuses a line that is not an absolute path rather than skip
// it: the versions of the project it stands for would no longer be kept.
func parseProjects(file string, data []byte) ([]string, error) {
	var projects []string
	// Windows editors can add a byte order mark and end lines with \r\n.
	text := strings.TrimPrefix(string(data), "\ufeff")
	number := 0
	for line := range strings.SplitSeq(text, "\n") {
		number++
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		if !filepath.IsAbs(line) {
			return nil, fmt.Errorf("line %d of %s is not an absolute path: %q", number, file, line)
		}
		if dir := filepath.Clean(line); !slices.Contains(projects, dir) {
			projects = append(projects, dir)
		}
	}
	return projects, nil
}
