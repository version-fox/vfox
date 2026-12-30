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
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/version-fox/vfox/internal/shared/util"
)

// Attr is a type alias for map[string]string, used for tool attributes
type Attr map[string]string

// ToolVersions is a type alias for map of tool name to version
type ToolVersions map[string]string

// ToolConfig represents a tool configuration with version and optional attributes
// Supports two formats:
// 1. Simple: nodejs = "21.5.1"
// 2. Complex: java = { version = "21", vendor = "openjdk" }
type ToolConfig struct {
	Version string
	Attr    Attr // Additional attributes (e.g., vendor, dist)
	// LegacyFile is the legacy version file (.nvmrc and the like) that set the
	// version, or "" for a tool of the config file itself. It is never saved.
	LegacyFile string
}

// UnmarshalTOML custom unmarshaling to support both simple and complex formats
func (t *ToolConfig) UnmarshalTOML(data interface{}) error {
	t.Attr = make(Attr)

	switch v := data.(type) {
	case string:
		// Simple format: nodejs = "21.5.1"
		t.Version = v
	case map[string]interface{}:
		// Complex format: java = { version = "21", vendor = "openjdk" }
		for key, val := range v {
			switch key {
			case "version":
				version, ok := val.(string)
				if !ok {
					return fmt.Errorf("version must be a string, not %T", val)
				}
				t.Version = version
			default:
				// Convert other attributes to strings
				t.Attr[key] = fmt.Sprintf("%v", val)
			}
		}

		// If no explicit version field, check Attr. A table with no version
		// names none: its version stays blank, as an empty version string is,
		// so the tool configures nothing instead of asking for "unknown".
		if t.Version == "" {
			if version, ok := t.Attr["version"]; ok {
				t.Version = version
				delete(t.Attr, "version") // Avoid duplication
			}
		}
	default:
		return fmt.Errorf("invalid tool config format: %T", data)
	}

	return nil
}

// Tools is a map of tool name to tool configuration. SDK names are not
// case-sensitive (a plugin is looked up by the lower-cased name), so Get, Set
// and Remove match a name however the file spells it.
type Tools map[string]*ToolConfig

// keys returns the keys of the entries for a tool, the one that counts first:
// the lower-case spelling, which is what vfox writes, else the first in sorted
// order. A file can hold several: vfox used to add its lower-case name next to
// a capitalized one.
func (t Tools) keys(name string) []string {
	var keys []string
	for _, key := range t.SortedKeys() {
		switch {
		case !strings.EqualFold(key, name):
		case key == strings.ToLower(name):
			keys = append([]string{key}, keys...)
		default:
			keys = append(keys, key)
		}
	}
	return keys
}

// UnmarshalTOML implements the toml.Unmarshaler interface
func (t *Tools) UnmarshalTOML(data interface{}) error {
	*t = make(Tools)

	switch v := data.(type) {
	case map[string]interface{}:
		for key, val := range v {
			config := &ToolConfig{}
			if err := config.UnmarshalTOML(val); err != nil {
				return fmt.Errorf("failed to unmarshal tool %s: %w", key, err)
			}
			(*t)[key] = config
		}
	default:
		return fmt.Errorf("invalid tools format: %T", data)
	}

	return nil
}

// MarshalTOML implements the toml.Marshaler interface
func (t *Tools) MarshalTOML() ([]byte, error) {
	if *t == nil {
		*t = make(Tools)
	}

	lines := []string{"[tools]"}

	for _, name := range t.SortedKeys() {
		lines = append(lines, toolLine(name, (*t)[name]))
	}

	return []byte(strings.Join(lines, "\n") + "\n"), nil
}

// toolLine returns the line of a [tools] table that sets the tool.
func toolLine(name string, config *ToolConfig) string {
	return fmt.Sprintf("%s = %s", toml.Key{name}, config.MarshalInline())
}

// Entries returns a copy of every entry of a tool, under the spellings the
// file has, for Restore to put back.
func (t Tools) Entries(name string) Tools {
	entries := make(Tools)
	for _, key := range t.keys(name) {
		if config := t[key]; config != nil {
			entries[key] = &ToolConfig{Version: config.Version, Attr: maps.Clone(config.Attr)}
		}
	}
	return entries
}

// Restore makes the entries of a tool the ones Entries returned.
func (t *Tools) Restore(name string, entries Tools) {
	t.Remove(name)
	if *t == nil {
		*t = make(Tools)
	}
	maps.Copy(*t, entries)
}

// Set adds or updates a tool configuration (simple version only)
func (t *Tools) Set(name, version string) {
	t.SetWithAttr(name, version, nil)
}

// SetWithAttr adds or updates a tool configuration with attributes
func (t *Tools) SetWithAttr(name, version string, attr Attr) {
	if *t == nil {
		*t = make(Tools)
	}
	config := &ToolConfig{
		Version: version,
		Attr:    make(Attr),
	}
	for k, v := range attr {
		config.Attr[k] = v
	}
	// The tool keeps one entry, in the spelling of the one that counts.
	if keys := t.keys(name); len(keys) > 0 {
		t.Remove(name)
		name = keys[0]
	}
	(*t)[name] = config
}

// Get retrieves a tool configuration
func (t *Tools) Get(name string) (*ToolConfig, bool) {
	keys := t.keys(name)
	if len(keys) == 0 || (*t)[keys[0]] == nil {
		return nil, false
	}
	return (*t)[keys[0]], true
}

// GetVersion retrieves only the version of a tool
func (t *Tools) GetVersion(name string) (string, bool) {
	config, ok := t.Get(name)
	if !ok {
		return "", false
	}
	return config.Version, true
}

// Remove removes a tool from the collection
func (t *Tools) Remove(name string) {
	for _, key := range t.keys(name) {
		delete(*t, key)
	}
}

// List returns all tools as a map of name -> version
func (t *Tools) List() ToolVersions {
	if *t == nil {
		return make(ToolVersions)
	}

	result := make(ToolVersions, len(*t))
	for name, config := range *t {
		result[name] = config.Version
	}
	return result
}

// SortedKeys returns a sorted list of tool names
func (t *Tools) SortedKeys() []string {
	if *t == nil {
		return []string{}
	}

	names := make([]string, 0, len(*t))
	for name := range *t {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Len returns the number of tools
func (t *Tools) Len() int {
	if *t == nil {
		return 0
	}
	return len(*t)
}

// VfoxToml represents the vfox.toml configuration file
// Example:
//
//	[tools]
//	nodejs = "21.5.1"
//	java = { version = "21", vendor = "openjdk" }
type VfoxToml struct {
	Tools Tools `toml:"tools"`
	// Path is the config file's own path (empty for new configs). It is never read from the file:
	// the file belongs to the project, and a path key in it must not choose where Save writes.
	Path string `toml:"-"`
	// ReadFrom is the file the tools were read from ("" if there was none). It is not always Path:
	// tools read from .tool-versions are saved to a TOML file.
	ReadFrom string `toml:"-"`
	// ModTime is the modification time of the file in nanoseconds, from just
	// before it was read (0 if there was no file). A change written after that
	// gets a later time, so a state that stores this one sees the change.
	ModTime int64 `toml:"-"`

	// source is the file as it was read (nil if there was none), and saved
	// its tools, so that saving changes only the lines of the tools that
	// differ from it, and putting a tool back as it was restores its lines.
	// A config read from .tool-versions has no TOML source, but saved holds
	// the tools that file selected.
	source []byte
	saved  Tools
	// fromToolVersions is true for a config whose tools were read from
	// .tool-versions. Removing all of them still writes an empty .vfox.toml
	// (or reports why it could not), so the removal is not reported as done
	// while .tool-versions keeps the tool selected.
	fromToolVersions bool
	// order is the order to write the tools of a new file in, such as that
	// of the .tool-versions it is made from; other tools follow, sorted.
	order []string
}

// NewVfoxToml creates a new empty VfoxToml instance
func NewVfoxToml() *VfoxToml {
	return &VfoxToml{
		Tools: make(Tools),
		Path:  "",
	}
}

// IsNew checks if this is a new config (never saved before)
func (v *VfoxToml) IsNew() bool {
	return v.Path == ""
}

// IsEmpty checks if the config has no tools
func (v *VfoxToml) IsEmpty() bool {
	return v.Tools.Len() == 0
}

// Save saves the config to the recorded Path
// Returns error if Path is empty or config is empty
func (v *VfoxToml) Save() error {
	if v.Path == "" {
		return fmt.Errorf("cannot save: path is empty, use SaveTo(dir) or SaveToPath(path) instead")
	}
	return v.SaveToPath(v.Path)
}

// SaveTo saves the config to the specified directory (auto-selects filename)
// Prefers .vfox.toml, uses vfox.toml if it already exists
// Does not create a file if the config is empty
func (v *VfoxToml) SaveTo(dir string) error {
	path := DetermineConfigPath(dir)
	return v.SaveToPath(path)
}

// SaveToPath saves the config to the specified full path
// A path named .tool-versions is refused: that file is only read, never written as TOML.
// If the config is empty:
//   - If file doesn't exist: do nothing (don't create file), unless tools read
//     from .tool-versions were removed: then an empty file records the removal
//   - If file exists: update it with empty [tools] section
func (v *VfoxToml) SaveToPath(path string) error {
	if isToolVersionsFile(path) {
		return fmt.Errorf("refusing to write TOML to %s: .tool-versions is only read as a source", path)
	}

	// If config is empty
	if v.IsEmpty() {
		// Check if file exists
		if _, err := os.Stat(path); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("failed to inspect %s: %w", path, err)
			}
			// File doesn't exist. Normally there is nothing to write, but
			// removing every tool that .tool-versions selected still has to
			// leave an empty .vfox.toml: it takes precedence over the retained
			// .tool-versions, and if it cannot be written the removal failed
			// instead of being reported done. saved holds the tools that file
			// read, so len(v.saved) == 0 means none was removed.
			if len(v.saved) == 0 || !v.fromToolVersions {
				return nil
			}
		}
		// File exists, need to update it with empty config
	}

	return v.write(path, false)
}

// write writes the config to path. With onlyNew it leaves a file that is already
// there as it is, and the error is fs.ErrExist.
func (v *VfoxToml) write(path string, onlyNew bool) error {
	data, err := v.MarshalTOML()
	if err != nil {
		return err
	}

	if err := writeFileAtomic(path, data, onlyNew); err != nil {
		return fmt.Errorf("failed to write vfox.toml: %w", err)
	}

	v.Path = path
	return nil
}

// isMountPoint reports whether the file is mounted on its own name. It is
// a variable so that a test can report a mount without the privileges
// mounting one needs, as config.yaml does for its rename and chown.
var isMountPoint = checkMountPoint

// renameNew is a variable so that a test can let another process create the
// file just before the rename.
var renameNew = util.RenameNew

// writeFileAtomic replaces the file at path with data. It writes a temporary
// file next to the file, syncs it and renames it over the file, so a write
// that fails (a full disk, for example) leaves the old file as it was instead
// of truncating it first (#1009), as config.yaml already does (#854). A file
// that does not exist yet is created the same way, so a failed first save
// leaves no empty or partial file behind, with the mode the umask gives a
// new file. A symlink at path is kept: the file it points to is the one
// replaced or created, so a .vfox.toml that lives in a dotfiles repository
// stays a link. The mode, owner and group of the old file are kept, a
// read-only file stays unchanged, and a file with several hard links is
// refused, as config.yaml is, because the rename would leave the old
// content under the other names. A file that is a mount point, whose owner
// or group the replacement cannot keep, or in a directory that does not
// allow creating the temporary file also refuses the save, leaving the
// file unchanged, rather than falling back to the truncating write. With
// onlyNew a file that exists, even since a moment ago, is not replaced either,
// and the error is fs.ErrExist.
func writeFileAtomic(path string, data []byte, onlyNew bool) error {
	return writeFileAtomicIf(path, data, onlyNew, func() error { return nil })
}

// writeFileAtomicIf is writeFileAtomic with a last check: ready runs when
// everything but the rename is done, and its error leaves the file as it is.
func writeFileAtomicIf(path string, data []byte, onlyNew bool, ready func() error) error {
	target, info, err := resolveSaveTarget(path)
	if err != nil {
		return err
	}
	if onlyNew && info != nil {
		return &fs.PathError{Op: "create", Path: target, Err: fs.ErrExist}
	}
	if info != nil {
		mount, err := isMountPoint(target, info)
		if err != nil {
			return err
		}
		if mount {
			return fmt.Errorf("the file is a mount point, and another file cannot be renamed over it: unmount it, or edit the file mounted there, then save again")
		}
		links, err := linkCount(target, info)
		if err != nil {
			return err
		}
		if links > 1 {
			return fmt.Errorf("the file has %d links, and replacing it would leave the old content under the other names: remove the other links, then save again", links)
		}
		// The rename needs write access to the directory only. Keep the
		// check that writing the file in place made, so that a
		// read-only file stays unchanged.
		probe, err := os.OpenFile(target, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_ = probe.Close() // Opened only to check access; nothing was written.
	}
	dir := filepath.Dir(target)
	tmp, err := createSaveTemp(dir, filepath.Base(target), info == nil)
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("the file is unchanged, because %s does not allow creating the temporary file that the save writes first: %w", dir, err)
	}
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) } // Best effort; the original error is returned.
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
	if info != nil {
		// The replacement keeps the old file's owner, group and mode. A
		// file created here keeps the mode its creation gave it, so the
		// umask decides, as it did when the file was written in place.
		if err := keepOwnership(tmpName, info); err != nil {
			cleanup()
			return err
		}
		if err := os.Chmod(tmpName, info.Mode().Perm()); err != nil {
			cleanup()
			return err
		}
	}
	if err := ready(); err != nil {
		cleanup()
		return err
	}
	rename := util.RenameReplace
	if onlyNew {
		rename = renameNew
	}
	if err := rename(tmpName, target); err != nil {
		cleanup()
		return err
	}
	return nil
}

// createSaveTemp creates the temporary file the save writes first, next to
// the file it will replace. A save that replaces an old file starts from a
// private file and takes the old mode before the rename, so the content is
// never readable more widely than the old file was. A save that creates the
// file asks for 0644 and lets the umask narrow it, as writing the new file
// in place did, instead of setting 0644 whatever the umask says.
func createSaveTemp(dir, base string, newFile bool) (*os.File, error) {
	perm := os.FileMode(0600)
	if newFile {
		perm = 0644
	}
	for range 10000 {
		var suffix [6]byte
		if _, err := rand.Read(suffix[:]); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, "."+base+".tmp-"+hex.EncodeToString(suffix[:]))
		file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return file, err
	}
	return nil, fmt.Errorf("cannot create a temporary file in %s", dir)
}

// resolveSaveTarget follows symlinks at path, including a dangling symlink
// whose target does not exist yet, and returns the file the save replaces
// or creates. The returned info is nil when that file does not exist yet.
func resolveSaveTarget(path string) (string, os.FileInfo, error) {
	target := path
	for range 40 {
		info, err := os.Lstat(target)
		if errors.Is(err, fs.ErrNotExist) {
			return target, nil, nil
		}
		if err != nil {
			return "", nil, err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return target, info, nil
		}
		link, err := os.Readlink(target)
		if err != nil {
			return "", nil, err
		}
		if filepath.IsAbs(link) {
			target = link
		} else {
			target = filepath.Join(filepath.Dir(target), link)
		}
	}
	return "", nil, fmt.Errorf("too many levels of symbolic links: %s", path)
}

// LoadVfoxToml loads vfox.toml from the specified path
// Returns an empty VfoxToml if the file doesn't exist
func LoadVfoxToml(path string) (*VfoxToml, error) {
	config := NewVfoxToml()
	config.Path = path // Always set path so Save() knows where to save

	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		// File doesn't exist, return empty config with path set
		return config, nil
	}
	// Stat follows symlinks, so a link to a FIFO or a device such as /dev/ptmx is caught here.
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("failed to read vfox.toml: %s is not a regular file", path)
	}
	if err == nil {
		config.ModTime = info.ModTime().UnixNano()
	}

	data, err := readRegularFile(path, maxVfoxTomlSize)
	if err != nil {
		return nil, fmt.Errorf("failed to read vfox.toml: %w", err)
	}

	if err := checkVfoxTomlLimits(data); err != nil {
		return nil, fmt.Errorf("failed to parse vfox.toml: %w", err)
	}

	if _, err := toml.Decode(string(data), config); err != nil {
		return nil, fmt.Errorf("failed to parse vfox.toml: %w", err)
	}
	config.source = data
	config.saved = config.Tools.clone()
	config.ReadFrom = path

	return config, nil
}

const (
	// maxVfoxTomlSize is the largest vfox.toml that is parsed. A real file lists a few tools.
	maxVfoxTomlSize = 64 << 10
	// maxVfoxTomlDepth is the deepest nesting of tables, inline tables and arrays that is parsed.
	// A real file nests three levels at most ([tools], a tool, its attributes).
	maxVfoxTomlDepth = 32
)

// checkVfoxTomlLimits rejects a file that is too large or nested too deeply before it is decoded.
// The file belongs to the project, not to the person who runs vfox in it, and the decoder takes
// quadratic time for deeply nested inline tables, which would keep the shell prompt hook busy.
func checkVfoxTomlLimits(data []byte) error {
	if len(data) > maxVfoxTomlSize {
		return fmt.Errorf("file is larger than %d bytes", maxVfoxTomlSize)
	}
	return checkTomlDepth(data)
}

// checkTomlDepth rejects a file that is nested deeper than maxVfoxTomlDepth.
func checkTomlDepth(data []byte) error {
	depth := 0
	// parts counts the dot-separated parts of the key or table header being read.
	parts := 1
	for i := 0; i < len(data); i++ {
		switch c := data[i]; c {
		case '#':
			for i+1 < len(data) && data[i+1] != '\n' {
				i++
			}
		case '"', '\'':
			i = skipTomlString(data, i)
		case '.':
			parts++
			if parts > maxVfoxTomlDepth {
				return fmt.Errorf("a key or table header has more than %d dotted parts", maxVfoxTomlDepth)
			}
		case '=', ',', '\n':
			parts = 1
		case '{', '[':
			parts = 1
			depth++
			if depth > maxVfoxTomlDepth {
				return fmt.Errorf("tables or arrays are nested deeper than %d levels", maxVfoxTomlDepth)
			}
		case '}', ']':
			parts = 1
			if depth > 0 {
				depth--
			}
		}
	}
	return nil
}

// readRegularFile reads at most maxSize+1 bytes, so a huge file or a symlink to an endless source
// such as /dev/zero is refused without being read into memory. The caller refuses a result that
// is longer than maxSize.
func readRegularFile(path string, maxSize int64) ([]byte, error) {
	f, err := openVfoxToml(path)
	if err != nil {
		return nil, err
	}
	// LoadVfoxToml also checks before it opens the path, which may have changed since then.
	if info, statErr := f.Stat(); statErr == nil && !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return data, err
}

// skipTomlString returns the index of the last byte of the string that starts at data[start].
// An unterminated string ends at the end of the data; the decoder reports it.
func skipTomlString(data []byte, start int) int {
	quote := data[start]
	multiline := start+2 < len(data) && data[start+1] == quote && data[start+2] == quote
	i := start + 1
	if multiline {
		i = start + 3
	}
	for ; i < len(data); i++ {
		switch {
		case data[i] == '\\' && quote == '"':
			i++
		case data[i] == quote && !multiline:
			return i
		case data[i] == quote && i+2 < len(data) && data[i+1] == quote && data[i+2] == quote:
			// a run of more than three quotes ends the string at its last three
			for i+3 < len(data) && data[i+3] == quote {
				i++
			}
			return i + 2
		case data[i] == '\n' && !multiline:
			return i
		}
	}
	return len(data)
}

// MarshalTOML serializes the configuration to TOML format. A config read
// from a file keeps that file as it was written, except for the lines of the
// tools that were set or removed (see editTools); a new one lists its tools in
// order, then sorted.
func (v *VfoxToml) MarshalTOML() ([]byte, error) {
	if v.source != nil {
		if data, ok := editTools(v.source, v.saved, v.Tools); ok {
			return data, nil
		}
	}
	if len(v.order) == 0 {
		return v.Tools.MarshalTOML()
	}

	lines := []string{"[tools]"}
	written := make(map[string]bool, len(v.order))
	for _, name := range slices.Concat(v.order, v.Tools.SortedKeys()) {
		if config, ok := v.Tools[name]; ok && !written[name] {
			written[name] = true
			lines = append(lines, toolLine(name, config))
		}
	}
	return []byte(strings.Join(lines, "\n") + "\n"), nil
}

// SetTool sets or updates a tool configuration (simple version only)
func (v *VfoxToml) SetTool(name, version string) {
	v.Tools.Set(name, version)
}

// SetToolWithAttr sets or updates a tool configuration with attributes
func (v *VfoxToml) SetToolWithAttr(name, version string, attr Attr) {
	v.Tools.SetWithAttr(name, version, attr)
}

// GetToolVersion retrieves only the version of a tool
func (v *VfoxToml) GetToolVersion(name string) (string, bool) {
	return v.Tools.GetVersion(name)
}

// GetToolConfig retrieves the complete tool configuration (including attributes)
func (v *VfoxToml) GetToolConfig(name string) (*ToolConfig, bool) {
	return v.Tools.Get(name)
}

// RemoveTool removes a tool from the configuration
func (v *VfoxToml) RemoveTool(name string) {
	v.Tools.Remove(name)
}

// GetAllTools returns all tools as a ToolVersions map (name -> version)
func (v *VfoxToml) GetAllTools() ToolVersions {
	return v.Tools.List()
}

// MarshalInline serializes the tool configuration to an inline TOML value
// Returns just the value part (without the key), e.g.:
//   - "21.5.1" (for simple format)
//   - {version = "21", vendor = "openjdk"} (for complex format)
func (t *ToolConfig) MarshalInline() string {
	if len(t.Attr) == 0 {
		// Simple format: "21.5.1"
		return quoteTOMLString(t.Version)
	}

	// Complex format: {version = "21", vendor = "openjdk"}
	attrKeys := make([]string, 0, len(t.Attr))
	for key := range t.Attr {
		attrKeys = append(attrKeys, key)
	}
	sort.Strings(attrKeys)

	parts := make([]string, 0, len(attrKeys)+1)
	parts = append(parts, fmt.Sprintf("version = %s", quoteTOMLString(t.Version)))
	for _, key := range attrKeys {
		parts = append(parts, fmt.Sprintf("%s = %s", toml.Key{key}, formatAttributeValue(t.Attr[key])))
	}

	return fmt.Sprintf("{%s}", strings.Join(parts, ", "))
}

// formatAttributeValue formats an attribute value based on its type.
// Only booleans and canonical integers are written bare; every other value is
// quoted, because a bare "17.0", "007" or "nan" would be read back as a
// different value (or fail to parse) instead of the string it was.
func formatAttributeValue(value string) string {
	if value == "true" || value == "false" {
		return value
	}

	if n, err := strconv.ParseInt(value, 10, 64); err == nil && strconv.FormatInt(n, 10) == value {
		return value
	}

	return quoteTOMLString(value)
}

// quoteTOMLString formats s as a TOML 1.0 basic string.
// Unlike strconv.Quote, it never emits Go-only escapes (\a, \v, \xNN) that
// TOML 1.0 parsers reject.
func quoteTOMLString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
