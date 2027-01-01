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

package shared

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestChecksumVerifyIgnoresHexCase(t *testing.T) {
	content := []byte("sdk archive content\n")
	path := filepath.Join(t.TempDir(), "sdk.tar.gz")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	sha256Sum := sha256.Sum256(content)
	sha512Sum := sha512.Sum512(content)
	sha1Sum := sha1.Sum(content)
	md5Sum := md5.Sum(content)
	digests := map[string]string{
		"sha256": hex.EncodeToString(sha256Sum[:]),
		"sha512": hex.EncodeToString(sha512Sum[:]),
		"sha1":   hex.EncodeToString(sha1Sum[:]),
		"md5":    hex.EncodeToString(md5Sum[:]),
	}
	for typ, digest := range digests {
		// Get-FileHash on Windows, and some vendors, print the
		// digest in upper case; it names the same bytes.
		for _, value := range []string{digest, strings.ToUpper(digest), strings.ToUpper(digest[:8]) + digest[8:]} {
			c := &Checksum{Type: typ, Value: value}
			actual, ok := c.Verify(path)
			if !ok {
				t.Errorf("%s %s: Verify = false, want true", typ, value)
			}
			if actual != digest {
				t.Errorf("%s %s: Verify computed %q, want %q", typ, value, actual, digest)
			}
		}
		// A different digest still fails, in either case.
		first := "0"
		if digest[0] == '0' {
			first = "1"
		}
		other := first + digest[1:]
		for _, value := range []string{other, strings.ToUpper(other), "", digest + "0"} {
			c := &Checksum{Type: typ, Value: value}
			actual, ok := c.Verify(path)
			if ok {
				t.Errorf("%s %s: Verify = true, want false", typ, value)
			}
			if actual != digest {
				t.Errorf("%s %s: Verify computed %q, want %q", typ, value, actual, digest)
			}
		}
	}
}

func TestChecksumVerifyReadsWholeFile(t *testing.T) {
	// Several times the size of the copy buffer, and no two parts are the same.
	content := make([]byte, 3<<20+1)
	_, _ = rand.NewChaCha8([32]byte{}).Read(content)
	path := filepath.Join(t.TempDir(), "sdk.tar.gz")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	c := &Checksum{Type: "sha256", Value: hex.EncodeToString(sum[:])}
	if _, ok := c.Verify(path); !ok {
		t.Error("Verify = false, want true")
	}
	content[len(content)-1] ^= 1
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Verify(path); ok {
		t.Error("Verify = true after the last byte changed, want false")
	}
}

func TestChecksumVerifyDoesNotLoadFileIntoMemory(t *testing.T) {
	const size = 64 << 20
	path := filepath.Join(t.TempDir(), "sdk.tar.gz")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"sha256", "sha512", "sha1", "md5", "none"} {
		c := &Checksum{Type: typ}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		c.Verify(path)
		runtime.ReadMemStats(&after)
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated > size/8 {
			t.Errorf("%s: Verify allocated %d bytes for a file of %d bytes", typ, allocated, size)
		}
	}
}

func TestChecksumVerifyFileThatCannotBeRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.tar.gz")
	if actual, ok := (&Checksum{Type: "sha256", Value: strings.Repeat("0", 64)}).Verify(path); ok || actual != "" {
		t.Errorf("sha256: Verify = %q, %v for a missing file, want no digest and false", actual, ok)
	}
	// A directory can be opened but not read. The digest of no bytes must not
	// match when the read fails.
	empty := sha256.Sum256(nil)
	if actual, ok := (&Checksum{Type: "sha256", Value: hex.EncodeToString(empty[:])}).Verify(t.TempDir()); ok || actual != "" {
		t.Errorf("sha256: Verify = %q, %v for a directory, want no digest and false", actual, ok)
	}
	// There is nothing to compare without a checksum, so the file is not read.
	if _, ok := NoneChecksum.Verify(path); !ok {
		t.Error("none: Verify = false, want true")
	}
}
