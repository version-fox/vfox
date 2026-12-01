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

package env

import (
	"path/filepath"
	"strings"
)

func normalizePath(path string) string {
	if path == "" {
		return ""
	}
	cleaned := filepath.Clean(path)
	return strings.ToLower(cleaned)
}

func dedupOrderedPaths(paths []string) []string {
	seen := make(map[string]struct{})
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		trimmed := strings.TrimSpace(path)
		if trimmed == "" {
			continue
		}
		norm := normalizePath(trimmed)
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

func removePaths(existing, toRemove []string) []string {
	if len(existing) == 0 {
		return nil
	}
	removeSet := make(map[string]struct{}, len(toRemove))
	for _, path := range toRemove {
		if path == "" {
			continue
		}
		if norm := normalizePath(path); norm != "" {
			removeSet[norm] = struct{}{}
		}
	}
	result := make([]string, 0, len(existing))
	for _, path := range existing {
		trimmed := strings.TrimSpace(path)
		if trimmed == "" {
			continue
		}
		if norm := normalizePath(trimmed); norm != "" {
			if _, ok := removeSet[norm]; ok {
				continue
			}
		}
		result = append(result, trimmed)
	}
	return result
}

func splitSemicolonSeparated(value string) []string {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ";")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		result = append(result, trimmed)
	}
	return result
}
