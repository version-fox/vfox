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
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// LookPathInEnv finds the file that command stands for on pathEnv, the value of
// a PATH variable, and nowhere else. pathExtEnv is the value of PATHEXT, which
// only Windows uses. A command with a path separator is not searched for, only
// checked. The result is relative when the entry of pathEnv is.
func LookPathInEnv(command, pathEnv, pathExtEnv string) (string, error) {
	if runtime.GOOS != "windows" {
		// Preserve Unix lookup paths (including '.' entries formatted as './<command>').
		if strings.Contains(command, "/") || strings.Contains(command, "\\") {
			return exec.LookPath(command)
		}
		var permissionErr error
		for _, dir := range strings.Split(pathEnv, string(os.PathListSeparator)) {
			if dir == "" {
				continue
			}
			fullPath := dir + string(os.PathSeparator) + command
			// LookPath checks whether the current user can execute this candidate,
			// including filesystem permissions, without searching PATH again.
			if _, err := exec.LookPath(fullPath); err == nil {
				return fullPath, nil
			} else if permissionErr == nil && errors.Is(err, os.ErrPermission) {
				permissionErr = err
			}
		}
		if permissionErr != nil {
			return "", permissionErr
		}
		return "", &exec.Error{Name: command, Err: exec.ErrNotFound}
	}

	// If command contains path separator, check directly.
	if strings.Contains(command, "/") || strings.Contains(command, "\\") {
		return exec.LookPath(filepath.FromSlash(command))
	}

	// Search in PATH with PATHEXT on Windows.
	if found, ok := findInWindowsPath(command, pathEnv, pathExtEnv); ok {
		return found, nil
	}
	return "", &exec.Error{Name: command, Err: exec.ErrNotFound}
}

// findInWindowsPath walks pathEnv in order and returns the first file that
// command stands for under windowsPathExts(pathExtEnv).
func findInWindowsPath(command, pathEnv, pathExtEnv string) (string, bool) {
	exts := windowsPathExts(pathExtEnv)
	for _, dir := range filepath.SplitList(pathEnv) {
		if dir == "" {
			continue
		}
		if found, ok := findWindowsExecutable(dir, command, exts); ok {
			return found, true
		}
	}
	return "", false
}

// processExts are the PATHEXT entries CreateProcess can start directly. The
// others (.PS1, .VBS, .JS, .WSF, .MSC and so on) need a host program, so a
// bare command name never stands for one of them.
var processExts = []string{".COM", ".EXE", ".BAT", ".CMD"}

// windowsPathExts returns the extensions a bare command name may stand for:
// the PATHEXT entries, in PATHEXT order, spelled as given, kept only when
// CreateProcess can start them. Without a usable PATHEXT it is processExts.
func windowsPathExts(pathExtEnv string) []string {
	var exts []string
	for _, ext := range strings.Split(pathExtEnv, ";") {
		if ext == "" {
			continue
		}
		if ext[0] != '.' {
			ext = "." + ext
		}
		for _, allowed := range processExts {
			if strings.EqualFold(ext, allowed) {
				exts = append(exts, ext)
				break
			}
		}
	}
	if len(exts) == 0 {
		return append([]string(nil), processExts...)
	}
	return exts
}

func joinRelativeExecutable(dir, name string) string {
	fullPath := filepath.Join(dir, name)
	if !filepath.IsAbs(fullPath) && !strings.ContainsAny(fullPath, `/\`) {
		return "." + string(filepath.Separator) + fullPath
	}
	return fullPath
}

func findWindowsExecutable(dir, command string, exts []string) (string, bool) {
	if filepath.Ext(command) != "" {
		fullPath := joinRelativeExecutable(dir, command)
		if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
			return fullPath, true
		}
	}
	for _, ext := range exts {
		fullPath := joinRelativeExecutable(dir, command+ext)
		if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
			return fullPath, true
		}
	}
	return "", false
}
