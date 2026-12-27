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

package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/version-fox/vfox/internal/shared/filelock"
	"github.com/version-fox/vfox/internal/shared/util"
	"gopkg.in/yaml.v3"
)

// File is a config file that vfox edits, read and written as a YAML document
// and not as a Config. Changing a key changes that key and nothing else: the
// file keeps its other keys and its comments, and a section it does not declare
// stays undeclared, so that it keeps following the shared config. Loading the
// file as a Config and saving that would write every default and every shared
// value into it as if the user had chosen them, and a section the file declares
// replaces the shared one.
type File struct {
	path string
	doc  yaml.Node
	root *yaml.Node // the mapping at the top of doc
	// comments is what a file holds when it has comments and nothing else: the
	// parser keeps no node for them, so they are written back as they were.
	comments []byte
}

// LockFile keeps other processes from changing the config file at path until the
// returned lock is closed. Take it before a LoadFile or LoadAliasFile whose
// result is going to be saved: without it, two processes load the same file, and
// the one that saves last drops the change of the other. It is not reentrant.
func LockFile(path string) (io.Closer, error) {
	lock, err := filelock.Acquire(path + ".lock")
	if err != nil {
		return nil, fmt.Errorf("cannot lock the config: %w", err)
	}
	return lock, nil
}

// LoadFile reads the config file at path. A file that does not exist is an
// empty one, and Save creates it.
func LoadFile(path string) (*File, error) {
	f := &File{path: path}
	content, err := util.ReadReplacedFile(path)
	switch {
	case err == nil:
		if err := yaml.Unmarshal(content, &f.doc); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		if f.doc.Kind == 0 && len(bytes.TrimSpace(content)) > 0 {
			f.comments = content
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	if f.root, err = f.topMapping(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// References must retain their values even if their anchor is changed or
	// removed later. Expand them before either Set or Unset can mutate a node.
	remaining := 100000
	doc, err := copyWithoutAliases(&f.doc, make(map[*yaml.Node]bool), &remaining)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f.doc = *doc
	f.root = f.doc.Content[0]
	return f, nil
}

// copyWithoutAliases creates independent values for YAML references, keeping
// node styles and comments. Bound expansion and detect cycles before allocating
// an unbounded tree from a small document with repeatedly nested aliases.
func copyWithoutAliases(node *yaml.Node, visiting map[*yaml.Node]bool, remaining *int) (*yaml.Node, error) {
	if node == nil || visiting[node] {
		return nil, errors.New("cannot edit a cyclic or missing YAML alias")
	}
	if *remaining == 0 {
		return nil, errors.New("YAML alias expansion exceeds the config editor's node limit")
	}
	*remaining -= 1
	visiting[node] = true
	defer delete(visiting, node)
	if node.Kind == yaml.AliasNode {
		copy, err := copyWithoutAliases(node.Alias, visiting, remaining)
		if err != nil {
			return nil, err
		}
		if node.HeadComment != "" {
			copy.HeadComment = node.HeadComment
		}
		if node.LineComment != "" {
			// Block collections have no opening token on which the emitter
			// can place an inline comment. Keep the alias comment above them.
			if (copy.Kind == yaml.MappingNode || copy.Kind == yaml.SequenceNode) && copy.Style&yaml.FlowStyle == 0 {
				copy.HeadComment = strings.TrimSpace(copy.HeadComment + "\n" + node.LineComment)
			} else {
				copy.LineComment = node.LineComment
			}
		}
		if node.FootComment != "" {
			copy.FootComment = node.FootComment
		}
		return copy, nil
	}
	copy := *node
	copy.Anchor, copy.Alias = "", nil
	copy.Content = make([]*yaml.Node, len(node.Content))
	for i, child := range node.Content {
		var err error
		copy.Content[i], err = copyWithoutAliases(child, visiting, remaining)
		if err != nil {
			return nil, err
		}
	}
	return &copy, nil
}

// Save writes the file. A file that vfox could not load is not written: it
// stays as it was and the error says why. A write that fails, on a full disk
// for example, also leaves the file as it was, and so does a file that the save
// cannot replace while keeping what it is (see writeFileAtomic).
func (f *File) Save() error {
	content, err := yaml.Marshal(&f.doc)
	if err != nil {
		return err
	}
	if _, err := decodeConfig(content); err != nil {
		if errors.Is(err, ErrStoragePathNotAbsolute) {
			return fmt.Errorf("%s would not load after this change, so it is left as it is: %w; set storage.sdkPath to an absolute path or remove the key with `vfox config --unset storage.sdkPath`", f.path, err)
		}
		return fmt.Errorf("%s would not load after this change, so it is left as it is: %w", f.path, err)
	}
	var out []byte
	if len(f.comments) > 0 {
		out = append(out, f.comments...)
		if !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, '\n')
		}
	}
	if err := writeFileAtomic(f.path, append(out, content...)); err != nil {
		return fmt.Errorf("save %s: %w", f.path, err)
	}
	return nil
}

// renameConfigFile moves the written temporary file over the config file.
// Tests replace it to make the rename fail.
var renameConfigFile = util.RenameReplace

// writeFileAtomic replaces the file at path with data. It writes a temporary
// file next to the file, syncs it and renames it over the file, so a write that
// fails leaves the old file as it was. A symlink at path is kept: the file it
// points to is the one replaced.
//
// The file is replaced only when the new file keeps what the old one is: its
// mode, its owner and group, its ACLs and extended attributes on Linux and
// macOS and its access list on Windows (see keepAttributes), and its only name. When that cannot be kept, or
// the file cannot be replaced at all, the save fails before it touches the file
// and the error says why. There is no fallback to writing in place, because
// that is the path that truncates the file (#854).
func writeFileAtomic(path string, data []byte) error {
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		// There is no file to lose: create it, following a dangling symlink
		// to its target as before.
		return os.WriteFile(path, data, 0666)
	}
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	// The rename needs write access to the directory only. Keep the check that
	// writing the file in place made, so that a read-only config stays unchanged.
	probe, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_ = probe.Close() // Opened only to check access; nothing was written.
	links, err := linkCount(target, info)
	if err != nil {
		return err
	}
	if links > 1 {
		return fmt.Errorf("the file has %d links, and replacing it would leave the old content under the other names: remove the other links, then save again", links)
	}

	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("the config is unchanged, because %s does not allow creating the temporary file that the save writes first: %w", dir, err)
	}
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// On macOS the temporary file may have an ACL entry that denies its delete
	// from the start, which applies to its owner too: makeRemovable takes the
	// ACL off, or every failed save would leave one behind.
	cleanup := func() {
		makeRemovable(tmpName)
		_ = os.Remove(tmpName) // Best effort; the original error is returned.
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // Return the write error.
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close() // Return the sync error.
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	// Keep the owner before the mode: a change of owner can clear the setuid
	// and setgid bits.
	if err := keepOwner(tmpName, target, info); err != nil {
		cleanup()
		return err
	}
	// The ACLs and extended attributes go after the owner and before the mode:
	// see keepAttributes.
	finish, err := keepAttributes(tmpName, target)
	if err != nil {
		cleanup()
		return err
	}
	// finish gives up what keepAttributes holds, and first lets a failed save
	// remove the temporary file (see keepAttributes).
	removeTemporaryFile := cleanup
	cleanup = func() {
		finish(true)
		removeTemporaryFile()
	}
	if err := os.Chmod(tmpName, info.Mode().Perm()); err != nil {
		cleanup()
		return err
	}
	if err := renameConfigFile(tmpName, target); err != nil {
		cleanup()
		if errors.Is(err, syscall.EBUSY) {
			// A single file bind-mounted into a container cannot be renamed over.
			return fmt.Errorf("the file is a mount point, which the save cannot replace: edit it on the host, or mount its directory instead: %w", err)
		}
		return err
	}
	finish(false)
	return nil
}

// topMapping returns the mapping at the top of the document. A file without
// content gets an empty one, and so does a file that holds only a null.
func (f *File) topMapping() (*yaml.Node, error) {
	if f.doc.Kind == 0 {
		f.doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if f.doc.Kind != yaml.DocumentNode || len(f.doc.Content) != 1 {
		return nil, errors.New("not a YAML document")
	}
	root := f.doc.Content[0]
	if isNull(root) {
		*root = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: root.HeadComment, FootComment: root.FootComment}
	}
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("the top level of the file is not a mapping")
	}
	return root, nil
}

// put sets the key at path to value, which is encoded as YAML. The sections on
// the way are created when the file lacks them; nothing else changes. A value
// that replaces a scalar keeps the comments around the old one.
func (f *File) put(path []string, value any) error {
	node := &yaml.Node{}
	if err := node.Encode(value); err != nil {
		return err
	}

	mapping := f.root
	for i, name := range path[:len(path)-1] {
		section, _ := entry(mapping, name)
		switch {
		case section == nil:
			section = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			appendEntry(mapping, name, section)
		case isNull(section): // a key with nothing under it
			*section = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", HeadComment: section.HeadComment, LineComment: section.LineComment, FootComment: section.FootComment}
		case section.Kind != yaml.MappingNode:
			return fmt.Errorf("%s: %s is not a section", f.path, strings.Join(path[:i+1], "."))
		}
		mapping = section
	}

	name := path[len(path)-1]
	old, _ := entry(mapping, name)
	switch {
	case old == nil:
		appendEntry(mapping, name, node)
	case old.Kind == yaml.ScalarNode && node.Kind == yaml.ScalarNode:
		node.HeadComment, node.LineComment, node.FootComment = old.HeadComment, old.LineComment, old.FootComment
		*old = *node
	default:
		*old = *node
	}
	return nil
}

// remove takes the key at path out of the file, and the sections that this
// leaves empty: a section without a key is still one the file declares, and it
// would replace the shared one. It reports whether the file had the key.
func (f *File) remove(path []string) bool {
	holders := make([]*yaml.Node, 0, len(path)) // holders[i] is the mapping that holds path[i]
	mapping := f.root
	for i, name := range path {
		holders = append(holders, mapping)
		next, _ := entry(mapping, name)
		if next == nil {
			return false
		}
		if i < len(path)-1 {
			if next.Kind != yaml.MappingNode {
				return false
			}
			mapping = next
		}
	}
	for i := len(path) - 1; i >= 0; i-- {
		_, index := entry(holders[i], path[i])
		holders[i].Content = append(holders[i].Content[:index], holders[i].Content[index+2:]...)
		if len(holders[i].Content) > 0 {
			break
		}
	}
	return true
}

// entry returns the value of a key in a mapping and the index of the key.
func entry(mapping *yaml.Node, name string) (*yaml.Node, int) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if key := mapping.Content[i]; key.Kind == yaml.ScalarNode && key.Value == name {
			return mapping.Content[i+1], i
		}
	}
	return nil, -1
}

// appendEntry adds a key to the end of a mapping. A mapping that is empty (`{}`)
// takes its first key as a block.
func appendEntry(mapping *yaml.Node, name string, value *yaml.Node) {
	if len(mapping.Content) == 0 {
		mapping.Style &^= yaml.FlowStyle
	}
	key := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}
	mapping.Content = append(mapping.Content, key, value)
}

func isNull(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Tag == "!!null"
}
