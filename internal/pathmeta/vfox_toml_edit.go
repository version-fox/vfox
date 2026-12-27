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
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

// editTools returns source with the [tools] entries changed from saved to tools,
// touching only the lines of the tools that changed: a changed tool gets its
// new value on its own line, a removed tool loses its line, and a new tool is
// added after the last tool of [tools]. Every other line, comment and blank
// line stays as it is. It returns false when the tools in source are not
// written one per line in a [tools] table (a [tools.java] table, a dotted key
// or a value over several lines), and when the result would not decode to
// tools, so that the caller writes the file anew: a spelling it does not
// foresee can cost the formatting, but never leaves a broken file.
func editTools(source []byte, saved, tools Tools) ([]byte, bool) {
	// A byte order mark is not part of the first line; it is put back.
	text, hasBOM := strings.CutPrefix(string(source), utf8BOM)
	lines := strings.SplitAfter(text, "\n")
	continued := continuedLines(text)
	eol := "\n"
	if strings.Contains(text, "\r\n") {
		eol = "\r\n"
	}

	lineOf := make(map[string]int, len(saved))
	nameAt := make(map[int]string, len(saved))
	inTools := false
	// insertAt is the line after which new tools go: the last tool of
	// [tools], else its header; -1 while there is no [tools] table.
	insertAt := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case continued[i]:
			// The rest of a multiline string or array, not a key or header.
		case trimmed == "" || strings.HasPrefix(trimmed, "#"):
		case strings.HasPrefix(trimmed, "["):
			md, err := toml.Decode(line, &map[string]interface{}{})
			if err != nil {
				return nil, false
			}
			keys := md.Keys()
			inTools = !strings.HasPrefix(trimmed, "[[") && len(keys) == 1 && len(keys[0]) == 1 && keys[0][0] == "tools"
			if inTools {
				insertAt = i
			}
		case inTools:
			name, ok := toolLineName(line)
			if !ok {
				return nil, false
			}
			if _, dup := lineOf[name]; dup {
				return nil, false
			}
			lineOf[name] = i
			nameAt[i] = name
			insertAt = i
		}
	}
	if len(lineOf) != len(saved) {
		return nil, false
	}
	for name := range saved {
		if _, ok := lineOf[name]; !ok {
			return nil, false
		}
	}

	// Another spelling of a tool the file has goes right before its entry,
	// where an older vfox, which wrote the tools sorted, put it (a rollback
	// writes it back); other new tools go after the last tool.
	var added []string
	addedBefore := make(map[int][]string)
	for _, name := range tools.SortedKeys() {
		if _, ok := saved[name]; ok {
			continue
		}
		line := toolLine(name, tools[name]) + eol
		if i, ok := spellingLine(name, lineOf, tools); ok {
			addedBefore[i] = append(addedBefore[i], line)
		} else {
			added = append(added, line)
		}
	}

	var b strings.Builder
	if hasBOM {
		b.WriteString(utf8BOM)
	}
	for i, line := range lines {
		if name, ok := nameAt[i]; ok {
			current, kept := tools[name]
			switch {
			case !kept:
				line = ""
			case !sameToolConfig(current, saved[name]):
				if updated, ok := editInlineTool(line, saved[name], current); ok {
					line = updated
				} else {
					line = replaceToolValue(line, current.MarshalInline())
				}
			}
		}
		b.WriteString(strings.Join(addedBefore[i], ""))
		b.WriteString(line)
		if i == insertAt && len(added) > 0 {
			endLine(&b, eol)
			b.WriteString(strings.Join(added, ""))
		}
	}
	if insertAt == -1 && len(added) > 0 {
		// Without a [tools] table, new tools go into one at the end of the file.
		endLine(&b, eol)
		b.WriteString("[tools]" + eol + strings.Join(added, ""))
	}

	// Check the result: a tools table the scan above did not see, such as
	// tools = {} at the top of the file, would otherwise be defined twice.
	edited := &VfoxToml{}
	md, err := toml.Decode(b.String(), edited)
	if err != nil || !maps.EqualFunc(edited.Tools, tools, sameToolConfig) {
		return nil, false
	}
	// Keys match struct fields in any case, so a [Tools] table would decode
	// into Tools as well and compete with the [tools] table added above.
	for _, key := range md.Keys() {
		if key[0] != "tools" && strings.EqualFold(key[0], "tools") {
			return nil, false
		}
	}
	return []byte(b.String()), true
}

// utf8BOM is the byte order mark some editors put at the start of a file.
const utf8BOM = "\ufeff"

// continuedLines reports for each line of text (split after "\n") whether it
// starts inside a multiline string or an array, so that a "[" at its start is
// not a table header and a "key =" is not a key.
func continuedLines(text string) []bool {
	data := []byte(text)
	continued := make([]bool, strings.Count(text, "\n")+1)
	line, depth := 0, 0
	for i := 0; i < len(data); i++ {
		switch c := data[i]; c {
		case '#':
			for i+1 < len(data) && data[i+1] != '\n' {
				i++
			}
		case '"', '\'':
			end := min(skipTomlString(data, i), len(data))
			for _, c := range data[i:end] {
				if c == '\n' {
					line++
					continued[line] = true
				}
			}
			// An unterminated string ends at its line's "\n", counted below.
			i = end
			if i < len(data) && data[i] == '\n' {
				i--
			}
		case '[', '{':
			depth++
		case ']', '}':
			if depth > 0 {
				depth--
			}
		case '\n':
			line++
			continued[line] = depth > 0
		}
	}
	return continued
}

// endLine ends the last line written to b, if it has no line ending yet.
func endLine(b *strings.Builder, eol string) {
	if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
		b.WriteString(eol)
	}
}

// spellingLine returns the line of the entry that tools keeps for another
// spelling of name, if the file has one.
func spellingLine(name string, lineOf map[string]int, tools Tools) (int, bool) {
	for _, key := range tools.keys(name) {
		if i, ok := lineOf[key]; ok && key != name {
			return i, true
		}
	}
	return 0, false
}

// toolLineName returns the name of the tool that line sets, if line is a
// whole `name = value` entry with a name that is not dotted.
func toolLineName(line string) (string, bool) {
	entry := map[string]interface{}{}
	md, err := toml.Decode(line, &entry)
	if err != nil || len(entry) != 1 {
		return "", false
	}
	// A dotted key such as java.version = "21" names a tool too, but its line
	// holds only part of the tool's value.
	key, err := toml.Decode(line[:equalsSign(line)]+"= 0", &map[string]interface{}{})
	if err != nil || len(key.Keys()) != 1 {
		return "", false
	}
	return md.Keys()[0][0], true
}

// equalsSign returns the index of the `=` that ends the key of an entry line.
func equalsSign(line string) int {
	i := 0
	for ; i < len(line) && line[i] != '='; i++ {
		if line[i] == '"' || line[i] == '\'' {
			i = skipTomlString([]byte(line), i)
		}
	}
	return i
}

// replaceToolValue returns line with the value after its `=` replaced by
// value, keeping the key, the spacing and a comment after the value.
func replaceToolValue(line, value string) string {
	data := []byte(line)
	i := equalsSign(line) + 1
	for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
		i++
	}
	start := i
	depth := 0
	for ; i < len(data); i++ {
		c := data[i]
		if c == '"' || c == '\'' {
			i = skipTomlString(data, i)
			if depth == 0 {
				i++
				break
			}
			continue
		}
		if c == '{' || c == '[' {
			depth++
		} else if c == '}' || c == ']' {
			depth--
			if depth == 0 {
				i++
				break
			}
		} else if depth == 0 && (c == ' ' || c == '\t' || c == '#' || c == '\r' || c == '\n') {
			break
		}
	}
	return line[:start] + value + line[min(i, len(line)):]
}

// UnLinkAttrFlag is the attribute that keeps a project's selection from making
// links (`vfox use -p --unlink`). It is vfox's own attribute of a tool entry;
// every other attribute belongs to the user.
const UnLinkAttrFlag = "unlink"

// inlineMember is one `key = value` pair of an inline table on a line, with
// the byte offsets of its key and value in that line.
type inlineMember struct {
	key      string
	keyStart int
	valStart int
	valEnd   int
}

// isBareKeyChar reports whether c can be part of a bare TOML key.
func isBareKeyChar(c byte) bool {
	return c == '_' || c == '-' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// inlineToolMembers returns the members of the inline table that is the whole
// value of a tool line, and the offset of its closing brace. It reports false
// when the value is not an inline table on this line or cannot be read.
func inlineToolMembers(line string) (members []inlineMember, close int, ok bool) {
	data := []byte(line)
	i := equalsSign(line) + 1
	for i < len(data) && (data[i] == ' ' || data[i] == '\t') {
		i++
	}
	if i >= len(data) || data[i] != '{' {
		return nil, 0, false
	}
	open := i
	close = -1
	depth := 0
	for ; i < len(data); i++ {
		switch c := data[i]; c {
		case '"', '\'':
			i = skipTomlString(data, i)
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				if c != '}' {
					return nil, 0, false
				}
				close = i
			}
		}
		if close >= 0 {
			break
		}
	}
	if close < 0 || depth != 0 {
		return nil, 0, false
	}
	for j := close + 1; j < len(data); j++ {
		switch data[j] {
		case ' ', '\t', '\r', '\n':
		case '#':
			j = len(data)
		default:
			return nil, 0, false
		}
	}

	pos := open + 1
	for {
		for pos < close && (data[pos] == ' ' || data[pos] == '\t') {
			pos++
		}
		if pos >= close {
			break
		}
		keyStart := pos
		var key string
		switch data[pos] {
		case '"':
			end := skipTomlString(data, pos)
			if end >= close || data[end] != '"' {
				return nil, 0, false
			}
			decoded, err := strconv.Unquote(line[pos : end+1])
			if err != nil {
				return nil, 0, false
			}
			key = decoded
			pos = end + 1
		case '\'':
			end := skipTomlString(data, pos)
			if end >= close || data[end] != '\'' {
				return nil, 0, false
			}
			key = line[pos+1 : end]
			pos = end + 1
		default:
			for pos < close && isBareKeyChar(data[pos]) {
				pos++
			}
			if pos == keyStart {
				return nil, 0, false
			}
			key = line[keyStart:pos]
		}
		for pos < close && (data[pos] == ' ' || data[pos] == '\t') {
			pos++
		}
		if pos >= close || data[pos] != '=' {
			return nil, 0, false
		}
		pos++
		for pos < close && (data[pos] == ' ' || data[pos] == '\t') {
			pos++
		}
		if pos >= close {
			return nil, 0, false
		}
		valStart := pos
		depth = 0
		for pos < close {
			c := data[pos]
			if c == '"' || c == '\'' {
				end := skipTomlString(data, pos)
				if end >= close {
					return nil, 0, false
				}
				pos = end + 1
				continue
			}
			if c == '{' || c == '[' {
				depth++
			} else if c == '}' || c == ']' {
				if depth == 0 {
					return nil, 0, false
				}
				depth--
			} else if c == ',' && depth == 0 {
				break
			}
			pos++
		}
		if depth != 0 {
			return nil, 0, false
		}
		valEnd := pos
		for valEnd > valStart && (data[valEnd-1] == ' ' || data[valEnd-1] == '\t') {
			valEnd--
		}
		if valEnd == valStart {
			return nil, 0, false
		}
		members = append(members, inlineMember{key: key, keyStart: keyStart, valStart: valStart, valEnd: valEnd})
		if pos < close {
			if data[pos] != ',' {
				return nil, 0, false
			}
			pos++
			continue
		}
		break
	}
	return members, close, true
}

// editInlineTool returns line with the version and the unlink flag of its
// inline table changed from before to after, and every other value left as
// written. Attr holds the attributes as text printed from their decoded
// values, so writing the whole table again would change the TOML type and
// spelling of values that did not change: an array or a date would become a
// quoted string, 1.50 would become "1.5", and the strings "true" and "5" would
// become a boolean and an integer. It reports false unless the line is an
// inline table with attributes and the attributes other than unlink are the
// same in before and after, so that the caller writes the value anew the
// usual way.
func editInlineTool(line string, before, after *ToolConfig) (string, bool) {
	if before == nil || after == nil || len(after.Attr) == 0 {
		return "", false
	}
	for key, value := range before.Attr {
		if key == UnLinkAttrFlag {
			continue
		}
		if other, ok := after.Attr[key]; !ok || other != value {
			return "", false
		}
	}
	for key := range after.Attr {
		if key == UnLinkAttrFlag {
			continue
		}
		if _, ok := before.Attr[key]; !ok {
			return "", false
		}
	}

	members, close, ok := inlineToolMembers(line)
	if !ok || len(members) == 0 {
		return "", false
	}
	versionAt, unlinkAt := -1, -1
	for i, member := range members {
		switch member.key {
		case "version":
			if versionAt >= 0 {
				return "", false
			}
			versionAt = i
		case UnLinkAttrFlag:
			if unlinkAt >= 0 {
				return "", false
			}
			unlinkAt = i
		}
	}

	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	add := func(start, end int, text string) {
		edits = append(edits, edit{start: start, end: end, text: text})
	}

	if after.Version != before.Version {
		switch {
		case versionAt >= 0:
			member := members[versionAt]
			add(member.valStart, member.valEnd, quoteTOMLString(after.Version))
		case after.Version != "":
			add(members[0].keyStart, members[0].keyStart, "version = "+quoteTOMLString(after.Version)+", ")
		}
	}

	beforeUnlink, hadUnlink := before.Attr[UnLinkAttrFlag]
	afterUnlink, hasUnlink := after.Attr[UnLinkAttrFlag]
	switch {
	case hasUnlink && (!hadUnlink || beforeUnlink != afterUnlink):
		if unlinkAt >= 0 {
			add(members[unlinkAt].valStart, members[unlinkAt].valEnd, formatAttributeValue(afterUnlink))
		} else {
			last := members[len(members)-1]
			add(last.valEnd, last.valEnd, ", unlink = "+formatAttributeValue(afterUnlink))
		}
	case !hasUnlink && hadUnlink:
		if unlinkAt < 0 || len(members) == 1 {
			return "", false
		}
		var start, end int
		if unlinkAt == 0 {
			start, end = members[0].keyStart, members[1].keyStart
		} else {
			start, end = members[unlinkAt-1].valEnd, members[unlinkAt].valEnd
		}
		add(start, end, "")
	}

	slices.SortFunc(edits, func(a, b edit) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return a.end - b.end
	})
	var b strings.Builder
	at := 0
	for _, e := range edits {
		if e.start < at || e.end < e.start || e.end > close {
			return "", false
		}
		b.WriteString(line[at:e.start])
		b.WriteString(e.text)
		at = e.end
	}
	b.WriteString(line[at:])
	return b.String(), true
}

// sameToolConfig reports whether a and b configure the same version and attributes.
func sameToolConfig(a, b *ToolConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Version == b.Version && maps.Equal(a.Attr, b.Attr)
}

// clone returns a copy of the tools that changing t does not change.
func (t Tools) clone() Tools {
	c := make(Tools, len(t))
	for name, config := range t {
		if config != nil {
			c[name] = &ToolConfig{Version: config.Version, Attr: maps.Clone(config.Attr)}
		}
	}
	return c
}
