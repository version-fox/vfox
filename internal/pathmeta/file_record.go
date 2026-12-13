/*
 *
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
 *
 */

package pathmeta

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// FileRecord is a file that contains a map of string to string
type FileRecord struct {
	Record      map[string]string
	Path        string
	isInitEmpty bool
	// order holds the keys of Record in the order the file first lists them.
	order []string
}

func (m *FileRecord) Save() error {
	if m.isInitEmpty && len(m.Record) == 0 {
		return nil
	}
	file, err := os.Create(m.Path)
	if err != nil {
		return fmt.Errorf("failed to create file record %s: %w", m.Path, err)
	}
	// Only for the error paths: the success path closes it and checks the error.
	defer func() { _ = file.Close() }()

	for k, v := range m.Record {
		_, err := fmt.Fprintf(file, "%s %s\n", k, v)
		if err != nil {
			return err
		}
	}
	return file.Close()
}

// NewFileRecord creates a new FileRecord from a file
// if the file does not exist, an empty FileRecord is returned.
// A file that is not a regular file is refused before it is opened: the file
// can come from a project, and opening a link to a FIFO or to a device such as
// /dev/ptmx would never return.
func NewFileRecord(path string) (*FileRecord, error) {
	versionsMap := make(map[string]string)
	var order []string
	// Stat follows symlinks, so a link to a FIFO or a device is caught here.
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", path)
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		scanner := bufio.NewScanner(file)
		for first := true; scanner.Scan(); first = false {
			text := scanner.Text()
			if first {
				// Windows editors and PowerShell can save the file with a
				// UTF-8 byte order mark, which is not part of the first name.
				text = strings.TrimPrefix(text, "\ufeff")
			}
			// A '#' starts a comment and fields may be separated by any run of
			// spaces or tabs. A line with several versions is skipped: asdf
			// runs the first of them that is installed, which can't be known
			// here, and saving the wrong one would pin it in .vfox.toml.
			line, _, _ := strings.Cut(text, "#")
			parts := strings.Fields(line)
			if len(parts) == 2 {
				if _, seen := versionsMap[parts[0]]; !seen {
					order = append(order, parts[0])
				}
				versionsMap[parts[0]] = parts[1]
			}
		}

		if err := scanner.Err(); err != nil {
			return nil, err
		}
	}
	return &FileRecord{
		Record:      versionsMap,
		Path:        path,
		isInitEmpty: len(versionsMap) == 0,
		order:       order,
	}, nil
}
