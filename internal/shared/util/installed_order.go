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
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// ExtendsVersion reports whether version is prefix or starts with prefix and a
// dot, so 21.0.8 extends 21 and 210.0.0 does not. No version extends "". It is
// how a partial version stands for an installed one, and plugins reach it as
// has_prefix of the Lua module vfox.version.
func ExtendsVersion(version, prefix string) bool {
	return prefix != "" && (version == prefix || strings.HasPrefix(version, prefix+"."))
}

// CompareInstalled orders two version names the way `vfox list` does: it returns
// 1 when a is newer than b, -1 when it is older, and 0 when they have the same
// place in the order, which does not mean that the names are equal. A leading
// "v" is ignored (v20.1.0 is 20.1.0), a pre-release or other suffix comes
// before its release (2.0.0-rc1 < 2.0.0), the numbers in a suffix compare as
// numbers (rc9 < rc10), and a name that does not start with a number (dev,
// latest) is lower than every numbered one. Missing parts count as 0, so 1.0
// and 1.0.0 compare equal.
//
// Plugins reach this order as compare of the Lua module vfox.version. It is not
// the order of CompareVersion, which follows SemVer and serves minRuntimeVersion
// and plugin updates.
func CompareInstalled(a, b string) int {
	na, sa, oka := splitVersionName(a)
	nb, sb, okb := splitVersionName(b)
	switch {
	case oka != okb:
		if oka {
			return 1
		}
		return -1
	case !oka:
		return 0
	}
	for i := 0; i < len(na) || i < len(nb); i++ {
		var x, y int
		if i < len(na) {
			x = na[i]
		}
		if i < len(nb) {
			y = nb[i]
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	switch {
	case sa == sb:
		return 0
	case sa == "":
		return 1
	case sb == "":
		return -1
	}
	return compareSuffix(sa, sb)
}

// VersionSuffix returns the text that follows the numbers of a version name, without
// the digits in it: "+-amzn" for 21.0.9+10-amzn, "" for 1.2.0. Names whose text differs
// can be different builds, such as those of two vendors: CompareInstalled still orders
// them, but that does not say that one replaces the other. ok is false for a name that
// does not start with a number.
func VersionSuffix(name string) (text string, ok bool) {
	_, suffix, ok := splitVersionName(name)
	if !ok {
		return "", false
	}
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return -1
		}
		return r
	}, suffix), true
}

// suffixParts matches the runs of digits and the runs of anything else.
var suffixParts = regexp.MustCompile(`[0-9]+|[^0-9]+`)

// compareSuffix compares the runs of digits in two suffixes as numbers and the
// rest as text. A number comes before text, and a suffix before a longer one
// that starts with it.
func compareSuffix(a, b string) int {
	pa, pb := suffixParts.FindAllString(a, -1), suffixParts.FindAllString(b, -1)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		x, y := pa[i], pb[i]
		if isDigit(x[0]) && isDigit(y[0]) {
			// Without leading zeros, the longer number is the larger one.
			x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
			if c := cmp.Compare(len(x), len(y)); c != 0 {
				return c
			}
		}
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(pa), len(pb))
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// splitVersionName splits a name such as v2.0.0-rc1 into its numbers [2 0 0]
// and the suffix "-rc1". ok is false when the name does not start with a number.
func splitVersionName(name string) (nums []int, suffix string, ok bool) {
	if len(name) > 1 && (name[0] == 'v' || name[0] == 'V') && name[1] >= '0' && name[1] <= '9' {
		name = name[1:]
	}
	rest := name
	for {
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 0 {
			break
		}
		n, err := strconv.Atoi(rest[:i])
		if err != nil {
			break
		}
		nums = append(nums, n)
		rest = rest[i:]
		if len(rest) < 2 || rest[0] != '.' || rest[1] < '0' || rest[1] > '9' {
			break
		}
		rest = rest[1:]
	}
	return nums, rest, len(nums) > 0
}
