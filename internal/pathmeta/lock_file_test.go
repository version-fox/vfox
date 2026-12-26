// Copyright 2026 Han Li and contributors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package pathmeta

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// lockedSDKs and lockedText are the same lock, the entries in no order.
var lockedSDKs = []LockedSDK{
	{Name: "java", Version: "21.0.5-tem", Platforms: []LockedPlatform{{OS: "linux", Arch: "amd64"}}},
	{Name: "alpha", Version: "1.1.0", Plugin: "alpha@0.0.1", Platforms: []LockedPlatform{
		{OS: "windows", Arch: "amd64", Sources: []LockedSource{{Name: "alpha"}}},
		{OS: "linux", Arch: "arm64", Sources: []LockedSource{{Name: "alpha", URL: "https://example.com/arm64.tar.gz"}}},
		{OS: "linux", Arch: "amd64", Sources: []LockedSource{
			{Name: "alpha", URL: "https://example.com/alpha.tar.gz", Checksum: "sha256:aa"},
			{Name: "addon", Checksum: "md5:bb"},
		}},
	}},
}

const lockedText = "# Written by `vfox lock`. Commit it next to .vfox.toml, and do not edit it by hand.\n" + `version = 1

[[sdk]]
name = "alpha"
version = "1.1.0"
plugin = "alpha@0.0.1"

[[sdk.platform]]
os = "linux"
arch = "amd64"

[[sdk.platform.source]]
name = "alpha"
url = "https://example.com/alpha.tar.gz"
checksum = "sha256:aa"

[[sdk.platform.source]]
name = "addon"
checksum = "md5:bb"

[[sdk.platform]]
os = "linux"
arch = "arm64"

[[sdk.platform.source]]
name = "alpha"
url = "https://example.com/arm64.tar.gz"

[[sdk.platform]]
os = "windows"
arch = "amd64"

[[sdk.platform.source]]
name = "alpha"

[[sdk]]
name = "java"
version = "21.0.5-tem"

[[sdk.platform]]
os = "linux"
arch = "amd64"
`

func updateLock(t *testing.T, file string, update func(old *LockFile) []LockedSDK) {
	t.Helper()
	if err := UpdateLockFile(file, update); err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The text is what other vfox versions read, so it is pinned byte for byte.
func TestLockFileFormat(t *testing.T) {
	file := filepath.Join(t.TempDir(), LockFileName)
	updateLock(t, file, func(old *LockFile) []LockedSDK {
		if len(old.SDKs) != 0 {
			t.Errorf("without a file the old entries are %v, want none", old.SDKs)
		}
		return lockedSDKs
	})
	if got := readText(t, file); got != lockedText {
		t.Errorf("lock file:\n%s\nwant:\n%s", got, lockedText)
	}

	// Everything in the file is read back, and writes the same bytes again.
	updateLock(t, file, func(old *LockFile) []LockedSDK {
		slices.Reverse(old.SDKs)
		slices.Reverse(old.SDKs[1].Platforms)
		return old.SDKs
	})
	if got := readText(t, file); got != lockedText {
		t.Errorf("written again, the lock file is:\n%s\nwant:\n%s", got, lockedText)
	}

	updateLock(t, file, func(*LockFile) []LockedSDK { return nil })
	header, _, _ := strings.Cut(lockedText, "\n\n")
	if got := readText(t, file); got != header+"\n" {
		t.Errorf("a lock without entries is %q, want %q", got, header+"\n")
	}
}

// A file that vfox does not understand is refused before anything is made of it.
func TestUpdateLockFileRefusesWhatItDoesNotUnderstand(t *testing.T) {
	const entry = "[[sdk]]\nname = \"alpha\"\nversion = \"1.0.0\"\n"
	const platform = "[[sdk.platform]]\nos = \"linux\"\narch = \"amd64\"\n"
	for name, tt := range map[string]struct{ content, want string }{
		"newer version":             {"version = 2\nsdk = \"another shape\"\n", "version is 2"},
		"no version":                {entry, "does not say `version = 1`"},
		"empty":                     {"", "does not say `version = 1`"},
		"version of a negative":     {"version = -1\n", "does not say `version = 1`"},
		"merge conflict":            {"version = 1\n<<<<<<< HEAD\n" + entry, "line 2"},
		"entry twice":               {"version = 1\n" + entry + entry, "it has alpha twice"},
		"platform twice":            {"version = 1\n" + entry + platform + platform, "it has linux/amd64 twice for alpha"},
		"entry without name":        {"version = 1\n[[sdk]]\nversion = \"1.0.0\"\n", "no name"},
		"entry without version":     {"version = 1\n[[sdk]]\nname = \"alpha\"\n", "no version"},
		"platform without arch":     {"version = 1\n" + entry + "[[sdk.platform]]\nos = \"linux\"\n", "no arch"},
		"version of the wrong type": {"version = 1\n[[sdk]]\nname = \"alpha\"\nversion = 1\n", "version"},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), LockFileName)
			if err := os.WriteFile(file, []byte(tt.content), 0644); err != nil {
				t.Fatal(err)
			}
			err := UpdateLockFile(file, func(*LockFile) []LockedSDK {
				t.Error("the entries were asked for")
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), file) {
				t.Errorf("error = %v, want one that names the file and says %q", err, tt.want)
			}
			if got := readText(t, file); got != tt.content {
				t.Errorf("the file was changed to %q", got)
			}
		})
	}
}

// A link stays one, and the file behind it keeps its mode.
func TestUpdateLockFileKeepsLinkAndMode(t *testing.T) {
	dir := t.TempDir()
	target, file := filepath.Join(dir, "shared.lock"), filepath.Join(dir, LockFileName)
	if err := os.WriteFile(target, []byte("version = 1\n"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0640); err != nil { // whatever the umask is
		t.Fatal(err)
	}
	if err := os.Symlink(target, file); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("a symlink takes a privilege on Windows: %v", err)
		}
		t.Fatal(err)
	}
	updateLock(t, file, func(*LockFile) []LockedSDK { return lockedSDKs })
	if info, err := os.Lstat(file); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the lock file is no link any more: %v, %v", info, err)
	}
	if got := readText(t, target); got != lockedText {
		t.Errorf("the file behind the link is:\n%s", got)
	}
	if info, err := os.Stat(target); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0640 {
		t.Errorf("mode = %v, %v, want it to stay 0640", info, err)
	}
}

// A lock that is right already is not touched, so a read-only checkout is fine.
func TestUpdateLockFileLeavesAnUnchangedFileAlone(t *testing.T) {
	file := filepath.Join(t.TempDir(), LockFileName)
	if err := os.WriteFile(file, []byte(lockedText), 0644); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	updateLock(t, file, func(*LockFile) []LockedSDK { return lockedSDKs })
	after, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("the file was replaced by one with the same content")
	}
}

// What another platform writes while this one makes its entries is not lost.
func TestUpdateLockFileStartsOverWhenTheFileChanged(t *testing.T) {
	file := filepath.Join(t.TempDir(), LockFileName)
	calls := 0
	updateLock(t, file, func(old *LockFile) []LockedSDK {
		if calls++; calls == 1 {
			if err := os.WriteFile(file, []byte("version = 1\n[[sdk]]\nname = \"other\"\nversion = \"1\"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		return append(old.SDKs, LockedSDK{Name: "alpha", Version: "2"})
	})
	if calls != 2 {
		t.Errorf("the entries were made %d times, want 2", calls)
	}
	updateLock(t, file, func(old *LockFile) []LockedSDK {
		if len(old.SDKs) != 2 || old.SDKs[0].Name != "alpha" || old.SDKs[1].Name != "other" {
			t.Errorf("entries = %v, want alpha and other", old.SDKs)
		}
		return old.SDKs
	})
	if entries, err := os.ReadDir(filepath.Dir(file)); err != nil || len(entries) != 1 {
		t.Errorf("the directory holds %v, %v, want the lock file only", entries, err)
	}
}
