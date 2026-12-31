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

package env

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// AbsDirLinkTarget resolves a directory-link target for comparison. Relative
// targets are resolved against the link's directory (as the kernel does), not
// the process working directory. The result must name an existing directory.
func AbsDirLinkTarget(link, target string) (string, error) {
	raw := target
	if !filepath.IsAbs(raw) {
		raw = filepath.Dir(link) + string(filepath.Separator) + raw
	}
	return absDirTarget(raw)
}

// AbsDirTargetFromCwd resolves a plain (non-link) target path for comparison:
// a relative target, such as one built from a relative storage.sdkPath, is
// resolved against the process working directory, as the path itself is used,
// not against any link directory. The result must name an existing directory.
func AbsDirTargetFromCwd(target string) (string, error) {
	return absDirTarget(target)
}

// AbsDirPathText returns an absolute form of path for comparing directory-link
// target *text*: intermediate directory symlinks are resolved (EvalDirLinks on
// the parent), but the final path element is kept as named. That way /var and
// /private/var (macOS) compare equal, while two version directories that are
// themselves symlinks to the same place stay distinct. Relative paths are
// resolved against the process working directory. The path must name an
// existing directory (or a symlink to one). filepath.Abs alone is not enough:
// it cleans without following directory symlinks, so a correct link whose
// text still uses an unresolved prefix looks wrong next to a fully resolved
// expected path (#958).
//
// Order matters: Stat the uncleaned path first (the kernel resolves
// physically), then EvalDirLinks on the uncleaned parent. filepath.Dir is
// not used: it Cleans, which collapses a ".." after a symlink lexically
// (x/hop/../real with hop -> y/sub becomes x/real) instead of the directory
// the kernel reaches (y/real). A trailing "/." or "/.." is handled on the
// leaf after the parent is evaluated, without Cleaning the whole path.
func AbsDirPathText(path string) (string, error) {
	if !filepath.IsAbs(path) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		path = cwd + string(filepath.Separator) + path
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", path)
	}
	rawParent, base := splitDirBaseUncleaned(path)
	parent, err := EvalDirLinks(rawParent)
	if err != nil {
		return "", err
	}
	switch base {
	case ".", "":
		return parent, nil
	case "..":
		return filepath.Dir(parent), nil
	default:
		return parent + string(filepath.Separator) + base, nil
	}
}

// AbsPhysical is filepath.Abs for a path that the system will open. Outside
// Windows the system follows a symlink before it takes a "..", and the working
// directory can be reached through one. filepath.Abs takes the ".." from the
// text instead, as Windows does. What comes after the last ".." stays as given:
// a link there may follow upgrades. The path up to that ".." must name an
// existing directory.
func AbsPhysical(path string) (string, error) {
	i := strings.LastIndex("/"+path+"/", "/../")
	if i < 0 || runtime.GOOS == "windows" {
		return filepath.Abs(path)
	}
	dir, err := AbsDirPathText(path[:i+len("..")])
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, path[i+len(".."):]), nil
}

// splitDirBaseUncleaned splits path into parent and final element without
// Cleaning: filepath.Dir would collapse "hop/.." before EvalDirLinks can
// follow the symlink.
func splitDirBaseUncleaned(path string) (dir, base string) {
	if runtime.GOOS == "windows" {
		// A verbatim UNC share root is its own parent. Splitting off the
		// share would pass just the server to EvalDirLinks, which cannot
		// open it as a directory. Preserve the verbatim namespace.
		const prefix = `\\?\UNC\`
		root := filepath.FromSlash(strings.TrimRight(path, `/\`))
		if len(root) > len(prefix) && strings.EqualFold(root[:len(prefix)], prefix) {
			server, share, ok := strings.Cut(root[len(prefix):], `\`)
			if ok && server != "" && share != "" && !strings.Contains(share, `\`) {
				return root, ""
			}
		}
	}
	vol := filepath.VolumeName(path)
	s := path[len(vol):]
	sep := string(filepath.Separator)
	for len(s) > 1 && (strings.HasSuffix(s, "/") || (runtime.GOOS == "windows" && strings.HasSuffix(s, `\`))) {
		s = s[:len(s)-1]
	}
	i := strings.LastIndexFunc(s, func(r rune) bool {
		return r == '/' || (runtime.GOOS == "windows" && r == '\\')
	})
	if i < 0 {
		return vol + ".", s
	}
	dir = vol + s[:i]
	if dir == vol {
		dir = vol + sep
	}
	return dir, s[i+1:]
}

// Resolution is physical, not lexical: the uncleaned path is Stat'ed first,
// so the kernel traverses it and a "missing/.." chain fails instead of being
// Clean'ed into its tail. EvalDirLinks is then applied to the uncleaned
// path, never to a Clean'ed one: Clean would collapse a ".." after a
// symlink lexically (x/hop/../real with hop -> y/sub becomes x/real)
// instead of reaching the directory the kernel reaches (y/real).
// EvalSymlinks (and, on Windows, opening the path) resolves the components
// in order, so hop/.. lands correctly. The result must still be the same
// file the uncleaned path Stat'ed.
func absDirTarget(raw string) (string, error) {
	if !filepath.IsAbs(raw) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		raw = cwd + string(filepath.Separator) + raw
	}
	if err := checkDotDotPrefixes(raw); err != nil {
		return "", err
	}
	rawInfo, err := os.Stat(raw)
	if err != nil {
		return "", err
	}
	resolved, err := EvalDirLinks(raw)
	if err != nil {
		return "", err
	}
	resolvedInfo, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !os.SameFile(rawInfo, resolvedInfo) {
		return "", fmt.Errorf("%s and %s are not the same directory", raw, resolved)
	}
	if !resolvedInfo.IsDir() {
		return "", fmt.Errorf("%s is not a directory", resolved)
	}
	return resolved, nil
}

// checkDotDotPrefixes is a physical pre-check on the uncleaned path: before
// every ".." segment, each prefix component built so far must be traversable
// by the kernel: os.Stat must succeed (a dangling link does not) and the
// result must be a directory (a file prefix is not). Existence by os.Lstat
// alone would let a dangling link or a file through. A path layer that
// cleans "missing/.." lexically first (as Windows path handling may) would
// otherwise collapse it into its tail and resolve a chain the kernel cannot
// traverse. Segments are split on the platform separator plus '/': '/'
// separates on every platform (forward slashes are separators on Windows
// too, so a '/'-written ".." must be seen there as well as a '\'-written
// one), while '\' separates only on Windows, where it is the platform
// separator. On Unix a backslash is an ordinary filename character and a
// real directory named `a\b` is one segment.
func checkDotDotPrefixes(raw string) error {
	sep := string(filepath.Separator)
	volume := filepath.VolumeName(raw)
	cur := volume
	if filepath.IsAbs(raw) {
		cur += sep
	}
	var prefixes []string
	appendSeg := func(seg string) {
		if cur == "" {
			cur = seg
		} else if strings.HasSuffix(cur, sep) {
			cur += seg
		} else {
			cur += sep + seg
		}
		prefixes = append(prefixes, cur)
	}
	segments := strings.FieldsFunc(raw[len(volume):], func(r rune) bool {
		return r == '/' || (runtime.GOOS == "windows" && r == '\\')
	})
	for _, seg := range segments {
		if seg == "." {
			continue
		}
		if seg == ".." {
			for _, prefix := range prefixes {
				info, err := os.Stat(prefix)
				if err != nil {
					return err
				}
				if !info.IsDir() {
					return fmt.Errorf("%s is not a directory", prefix)
				}
			}
		}
		appendSeg(seg)
	}
	return nil
}
