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

package pathmeta

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
)

// lockedSDKs and lockedText are the same lock, the entries in no order.
var lockedSDKs = []LockedSDK{
	{Name: "java", Version: "21.0.5-tem", Platforms: []LockedPlatform{{OS: "linux", Arch: "amd64"}}},
	{Name: "alpha", Version: "1.1.0", Platforms: []LockedPlatform{
		{OS: "windows", Arch: "amd64", Plugin: "alpha", Sources: []LockedSource{{Name: "alpha"}}},
		{OS: "linux", Arch: "arm64", Plugin: "alpha@0.0.2", Sources: []LockedSource{{Name: "alpha", URL: "https://example.com/arm64.tar.gz"}}},
		{OS: "linux", Arch: "amd64", Plugin: "alpha@0.0.1", Sources: []LockedSource{
			{Name: "alpha", URL: "https://example.com/alpha.tar.gz", Checksum: "sha256:aa"},
			{Name: "addon", Checksum: "md5:bb"},
		}},
	}},
}

const lockedText = "# Written by `vfox lock`. Commit it next to .vfox.toml, and do not edit it by hand.\n" + `version = 1

[[sdk]]
name = "alpha"
version = "1.1.0"

[[sdk.platform]]
os = "linux"
arch = "amd64"
plugin = "alpha@0.0.1"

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
plugin = "alpha@0.0.2"

[[sdk.platform.source]]
name = "alpha"
url = "https://example.com/arm64.tar.gz"

[[sdk.platform]]
os = "windows"
arch = "amd64"
plugin = "alpha"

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

// withTimeout runs fn and fails the test if it does not return, as it would when
// the file behind a link is a FIFO with no writer, or when a call never gives up
// waiting for its turn. fn may still run then, so it must not use t.
func withTimeout(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the call did not return within 5 s")
		return nil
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
	const source = "[[sdk.platform.source]]\nname = \"alpha\"\n"
	for name, tt := range map[string]struct{ content, want string }{
		"newer version":             {"version = 2\nsdk = \"another shape\"\n", "version is 2"},
		"no version":                {entry, "does not say `version = 1`"},
		"empty":                     {"", "does not say `version = 1`"},
		"version of a negative":     {"version = -1\n", "does not say `version = 1`"},
		"merge conflict":            {"version = 1\n<<<<<<< HEAD\n" + entry, "line 2"},
		"entry twice":               {"version = 1\n" + entry + entry, `it has "alpha" twice`},
		"platform twice":            {"version = 1\n" + entry + platform + platform, `it has "linux/amd64" twice for "alpha"`},
		"entry without name":        {"version = 1\n[[sdk]]\nversion = \"1.0.0\"\n", "no name"},
		"entry without version":     {"version = 1\n[[sdk]]\nname = \"alpha\"\n", "no version"},
		"platform without arch":     {"version = 1\n" + entry + "[[sdk.platform]]\nos = \"linux\"\n", `an [[sdk.platform]] of "alpha" has no os or no arch`},
		"version of the wrong type": {"version = 1\n[[sdk]]\nname = \"alpha\"\nversion = 1\n", `"sdk.version"): incompatible types`},
		"source of the wrong type":  {"version = 1\n" + entry + platform + "[[sdk.platform.source]]\nname = 5\n", `"sdk.platform.source.name"): incompatible types`},
		"unknown key":               {"version = 1\nnote = \"x\"\n" + entry, `its key "note"`},
		"unknown table":             {"version = 1\n" + entry + "[note]\nby = \"x\"\n", `its key "note"`},
		"unknown key of an entry":   {"version = 1\n" + entry + "plugin = \"alpha@0.0.1\"\n", `its key "sdk.plugin"`},
		"unknown key of a platform": {"version = 1\n" + entry + platform + "libc = \"musl\"\n", `its key "sdk.platform.libc"`},
		"unknown key of a source":   {"version = 1\n" + entry + platform + source + "chksum = \"sha256:aa\"\n", `its key "sdk.platform.source.chksum"`},
		"unknown table of an entry": {"version = 1\n" + entry + "[[sdk.mirror]]\nurl = \"x\"\n", `its key "sdk.mirror"`},
		"too large":                 {"version = 1\n# " + strings.Repeat("x", maxLockFileSize), "larger than 262144 bytes"},
		"nested too deeply":         {"version = 1\nx = " + strings.Repeat("{a=", 8000) + "1" + strings.Repeat("}", 8000), "nested deeper"},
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
			if readText(t, file) != tt.content {
				t.Error("the file was changed")
			}
		})
	}
}

// What a refused file says does not reach the terminal as an escape sequence.
func TestLockFileErrorsHaveNoControlCharacters(t *testing.T) {
	const alpha = "[[sdk]]\nname = \"alpha\"\nversion = \"1\"\n"
	// U+009B starts a sequence as ESC [ does, and TOML allows it as it is.
	for _, evil := range []string{`\u001b[2J`, `\u009b2J`, "\u009b2J"} {
		entry := "[[sdk]]\nname = \"" + evil + "\"\nversion = \"1\"\n"
		platform := "[[sdk.platform]]\nos = \"" + evil + "\"\narch = \"amd64\"\n"
		key := "\"" + evil + "\" = 1\n"
		quoted := `\x1b[2J`
		if evil != `\u001b[2J` {
			quoted = `\u009b2J`
		}
		for name, tt := range map[string]struct{ content, want string }{
			"entry twice":           {entry + entry, `it has "` + quoted + `" twice`},
			"platform without arch": {entry + "[[sdk.platform]]\nos = \"linux\"\n", `of "` + quoted + `" has no os`},
			"platform twice":        {alpha + platform + platform, `it has "` + quoted + `/amd64" twice for "alpha"`},
			"platform twice for it": {entry + strings.Repeat("[[sdk.platform]]\nos = \"linux\"\narch = \"amd64\"\n", 2), `twice for "` + quoted + `"`},
			"unknown key":           {key, `its key "` + quoted + `"`},
			"key twice":             {key + key, "has already been defined"}, // an error of the TOML decoder
		} {
			file := filepath.Join(t.TempDir(), LockFileName)
			if err := os.WriteFile(file, []byte("version = 1\n"+tt.content), 0644); err != nil {
				t.Fatal(err)
			}
			_, err := ReadLockFile(file)
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.ContainsFunc(err.Error(), unicode.IsControl) {
				t.Errorf("%s: error = %q, want one with %s and no control characters", name, err, tt.want)
			}
		}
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
	// Not os.SameFile, which can go by the name of the file on Windows.
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(file, old, old); err != nil {
		t.Fatal(err)
	}
	updateLock(t, file, func(*LockFile) []LockedSDK { return lockedSDKs })
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Errorf("the file was written again at %v", info.ModTime())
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

// Runs on different platforms can share the directory, and each adds its entry.
// They take turns by a file, so runs of one platform stand for all of them here.
func TestUpdateLockFileKeepsWhatOthersAddAtTheSameTime(t *testing.T) {
	for range 20 {
		file := filepath.Join(t.TempDir(), LockFileName)
		names := []string{"a", "b", "c", "d", "e", "f"}
		var wg sync.WaitGroup
		for _, name := range names {
			wg.Go(func() {
				if err := UpdateLockFile(file, func(old *LockFile) []LockedSDK {
					return append(old.SDKs, LockedSDK{Name: name, Version: "1"})
				}); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		lock, err := parseLockFile([]byte(readText(t, file)))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if _, ok := lock.SDK(name); !ok {
				t.Errorf("the entry of %s is lost", name)
			}
		}
		if entries, err := os.ReadDir(filepath.Dir(file)); err != nil || len(entries) != 1 {
			t.Errorf("the directory holds %v, %v, want the lock file only", entries, err)
		}
		if t.Failed() {
			return
		}
	}
}

// A call waits while the held file of another one is there, and then finds what
// that one wrote.
func TestUpdateLockFileWaitsForItsTurn(t *testing.T) {
	file := filepath.Join(t.TempDir(), LockFileName)
	held := filepath.Join(filepath.Dir(file), ".vfox.lock.held")
	if err := os.WriteFile(held, nil, 0644); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() {
		// The call below misses the entry, or times out, when one of these fails.
		_ = os.WriteFile(file, []byte("version = 1\n[[sdk]]\nname = \"other\"\nversion = \"1\"\n"), 0644)
		_ = os.Remove(held)
	})
	var found [][]LockedSDK
	if err := withTimeout(t, func() error {
		return UpdateLockFile(file, func(old *LockFile) []LockedSDK {
			found = append(found, old.SDKs)
			return append(old.SDKs, LockedSDK{Name: "alpha", Version: "2"})
		})
	}); err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || len(found[0]) != 1 || found[0][0].Name != "other" {
		t.Errorf("the entries were made of %v, want once, of the one the other call wrote", found)
	}
	lock, err := parseLockFile([]byte(readText(t, file)))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alpha", "other"} {
		if _, ok := lock.SDK(name); !ok {
			t.Errorf("the entry of %s is lost", name)
		}
	}
}

// shortenLockFileWait makes calls that wait for their turn give up soon.
func shortenLockFileWait(t *testing.T, turn, denied time.Duration) {
	t.Helper()
	oldTurn, oldDenied := lockFileWait, lockFileDeniedWait
	t.Cleanup(func() { lockFileWait, lockFileDeniedWait = oldTurn, oldDenied })
	lockFileWait, lockFileDeniedWait = turn, denied
}

// A call waits for another one only. When the held file cannot be made at all, it
// goes on at once, and the write reports the cause.
func TestUpdateLockFileDoesNotWaitWithoutAHeldFile(t *testing.T) {
	shortenLockFileWait(t, time.Minute, 0)
	dir := filepath.Join(t.TempDir(), "missing")
	err := withTimeout(t, func() error {
		return UpdateLockFile(filepath.Join(dir, LockFileName), func(*LockFile) []LockedSDK { return lockedSDKs })
	})
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), dir) {
		t.Errorf("error = %v, want one that says the directory does not exist", err)
	}
}

// A read makes no held file, and one that a killed call left does not stop it.
func TestReadLockFileNeedsNoTurn(t *testing.T) {
	file := filepath.Join(t.TempDir(), LockFileName)
	if lock, err := ReadLockFile(file); err != nil || len(lock.SDKs) != 0 {
		t.Errorf("without a file, read %v, %v, want no entries", lock, err)
	}
	updateLock(t, file, func(*LockFile) []LockedSDK { return lockedSDKs })
	if err := os.WriteFile(filepath.Join(filepath.Dir(file), ".vfox.lock.held"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := withTimeout(t, func() error {
		lock, err := ReadLockFile(file)
		if err == nil && len(lock.SDKs) != len(lockedSDKs) {
			t.Errorf("read %v, want the entries", lock.SDKs)
		}
		return err
	}); err != nil {
		t.Error(err)
	}
}

// A run that hangs or was killed does not make the others hang.
func TestUpdateLockFileGivesUpWaiting(t *testing.T) {
	shortenLockFileWait(t, 50*time.Millisecond, 0)
	file := filepath.Join(t.TempDir(), LockFileName)
	held := filepath.Join(filepath.Dir(file), ".vfox.lock.held")
	refused := func() {
		t.Helper()
		waited := true
		err := withTimeout(t, func() error {
			return UpdateLockFile(file, func(*LockFile) []LockedSDK {
				waited = false
				return nil
			})
		})
		if !waited {
			t.Error("a second call did not wait")
		}
		if err == nil || !strings.Contains(err.Error(), "another vfox has been working on "+file) || !strings.Contains(err.Error(), "delete "+held) {
			t.Errorf("error = %v, want one that names both files", err)
		}
	}
	updateLock(t, file, func(*LockFile) []LockedSDK {
		refused()
		return lockedSDKs
	})
	if entries, err := os.ReadDir(filepath.Dir(file)); err != nil || len(entries) != 1 {
		t.Errorf("the directory holds %v, %v, want the lock file only", entries, err)
	}

	// Another build of vfox, or one that was killed, is known by the file alone.
	if err := os.WriteFile(held, nil, 0644); err != nil {
		t.Fatal(err)
	}
	refused()
	if _, err := os.Stat(held); err != nil {
		t.Errorf("a call that had no turn removed the file of the one that has it: %v", err)
	}
	if err := os.Remove(held); err != nil {
		t.Fatal(err)
	}
	updateLock(t, file, func(*LockFile) []LockedSDK { return lockedSDKs })
}

// A lock file that several projects link to is one file, so their calls take turns.
func TestUpdateLockFileTakesTurnsAcrossLinks(t *testing.T) {
	shortenLockFileWait(t, 50*time.Millisecond, 0)
	target := filepath.Join(t.TempDir(), "shared.lock")
	var files [2]string
	for i := range files {
		files[i] = filepath.Join(t.TempDir(), LockFileName)
		if err := os.Symlink(target, files[i]); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("a symlink takes a privilege on Windows: %v", err)
			}
			t.Fatal(err)
		}
	}
	updateLock(t, files[0], func(*LockFile) []LockedSDK {
		err := withTimeout(t, func() error {
			return UpdateLockFile(files[1], func(*LockFile) []LockedSDK { return nil })
		})
		if err == nil || !strings.Contains(err.Error(), "another vfox has been working on "+files[1]) {
			t.Errorf("error through the other link = %v, want one that says the file is held", err)
		}
		return lockedSDKs
	})
}

// A write that fails is reported once, also when the file changed meanwhile.
func TestUpdateLockFileReportsAFailedWrite(t *testing.T) {
	const changed = "version = 1\n[[sdk]]\nname = \"other\"\nversion = \"1\"\n"
	for name, tt := range map[string]struct {
		sdks []LockedSDK
		want string
	}{
		"two names":      {lockedSDKs, "the file has 2 links"}, // which writeFileAtomic refuses
		"too large data": {[]LockedSDK{{Name: strings.Repeat("x", maxLockFileSize), Version: "1"}}, "it would be larger than 262144 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, LockFileName)
			if err := os.WriteFile(file, []byte("version = 1\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(file, filepath.Join(dir, "second name")); err != nil {
				t.Fatal(err)
			}
			calls := 0
			err := UpdateLockFile(file, func(*LockFile) []LockedSDK {
				calls++
				if err := os.WriteFile(file, []byte(changed), 0644); err != nil {
					t.Fatal(err)
				}
				return tt.sdks
			})
			if err == nil || !strings.Contains(err.Error(), "failed to write "+file) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want one that says %q", err, tt.want)
			}
			if got := readText(t, file); got != changed || calls != 1 {
				t.Errorf("after %d calls the file holds %q, want it as it was after one", calls, got)
			}
		})
	}
}

func TestUpdateLockFileRefusesADirectory(t *testing.T) {
	file := filepath.Join(t.TempDir(), LockFileName)
	if err := os.Mkdir(file, 0755); err != nil {
		t.Fatal(err)
	}
	if err := UpdateLockFile(file, func(*LockFile) []LockedSDK { return nil }); err == nil || !strings.Contains(err.Error(), file) {
		t.Errorf("error = %v, want one that names the file", err)
	}
}
