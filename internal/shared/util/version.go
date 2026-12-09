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

package util

import (
	"strconv"
	"strings"
)

// versionPart returns the leading number of one dot-separated version part,
// so "3x" counts as 3. A part without a leading number is 0.
func versionPart(s string) int {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(s[:end])
	return n
}

// splitVersion cuts a version into its numeric core and its pre-release.
// A leading "v" is a prefix, build metadata after "+" is ignored, and the
// pre-release starts at the first "-" ("1.2.3-rc.1+build5" is "1.2.3" and "rc.1").
// Text right after a number in the core is a pre-release too, with or without
// a hyphen ("1.2.3rc1", "1.2.3~rc1" and "1.2.3-rc1" are all "1.2.3" and "rc1").
func splitVersion(v string) (core, pre string) {
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if i := strings.IndexByte(v, '-'); i >= 0 {
		core, pre = v[:i], v[i+1:]
	} else {
		core = v
	}
	partStart := 0
	for i := 0; i < len(core); i++ {
		c := core[i]
		switch {
		case c == '.':
			partStart = i + 1
		case c >= '0' && c <= '9':
		case i > partStart:
			// Text after the number of this part: it and everything after it
			// belongs to the pre-release. A part with no number stays 0.
			rest := strings.TrimLeft(core[i:], "~_")
			if pre != "" {
				rest += "-" + pre
			}
			return core[:i], rest
		default:
			// Skip the rest of a part that has no leading number.
			next := strings.IndexByte(core[i:], '.')
			if next < 0 {
				return core, pre
			}
			i += next - 1
		}
	}
	return core, pre
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// comparePreRelease orders two non-empty pre-release strings as SemVer 2.0.0
// section 11 describes: dot-separated identifiers are compared left to right,
// numbers numerically and below text, text in ASCII order, and a shorter list
// below a longer one when all its identifiers are equal.
func comparePreRelease(a, b string) int {
	ids1 := strings.Split(a, ".")
	ids2 := strings.Split(b, ".")
	for i := 0; i < len(ids1) && i < len(ids2); i++ {
		x, y := ids1[i], ids2[i]
		if x == y {
			continue
		}
		xNum, yNum := isNumeric(x), isNumeric(y)
		switch {
		case xNum && yNum:
			// Compare by length first so very long numbers do not overflow.
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if len(x) != len(y) {
				if len(x) > len(y) {
					return 1
				}
				return -1
			}
			if x > y {
				return 1
			} else if x < y {
				return -1
			}
		case xNum:
			return -1
		case yNum:
			return 1
		case x > y:
			return 1
		default:
			return -1
		}
	}
	switch {
	case len(ids1) > len(ids2):
		return 1
	case len(ids1) < len(ids2):
		return -1
	}
	return 0
}

func CompareVersion(v1, v2 string) int {
	core1, pre1 := splitVersion(v1)
	core2, pre2 := splitVersion(v2)
	parts1 := strings.Split(core1, ".")
	parts2 := strings.Split(core2, ".")

	len1 := len(parts1)
	len2 := len(parts2)

	// Get the maximum length between two versions
	maxLen := len1
	if len2 > maxLen {
		maxLen = len2
	}

	for i := 0; i < maxLen; i++ {
		// Because the length of v1 or v2 may be less than maxLen
		// We assume the missing part as 0
		part1 := 0
		if i < len1 {
			part1 = versionPart(parts1[i])
		}

		part2 := 0
		if i < len2 {
			part2 = versionPart(parts2[i])
		}

		if part1 != part2 {
			if part1 > part2 {
				return 1
			} else {
				return -1
			}
		}
	}

	// The numbers are equal: a pre-release is older than its release.
	switch {
	case pre1 == "" && pre2 == "":
		return 0
	case pre1 == "":
		return 1
	case pre2 == "":
		return -1
	}
	return comparePreRelease(pre1, pre2)
}
