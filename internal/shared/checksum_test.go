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
	"os"
	"path/filepath"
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
			if !c.Verify(path) {
				t.Errorf("%s %s: Verify = false, want true", typ, value)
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
			if c.Verify(path) {
				t.Errorf("%s %s: Verify = true, want false", typ, value)
			}
		}
	}
}

func TestChecksumVerifyNormalisesExpectedValue(t *testing.T) {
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
	// {d} stands for the digest.
	accepted := []string{
		"{d}", "{d}\n", "{d}\r\n", " \t{d} \n",
		"{d}  tool.tar.gz\n", "{d} *tool.tar.gz\r\n", "{d}  my tool (x64).tar.gz\n",
	}
	rejected := []string{
		"", "\n", " \t\r\n",
		"SHA256 (tool.tar.gz) = {d}", "sha256:{d}",
		"{d}  tool.tar.gz\n{d}  other.tar.gz\n", "{d}\n{d}\n",
		"{d}0  tool.tar.gz", "tool.tar.gz  {d}",
	}
	for typ, digest := range digests {
		for _, shape := range accepted {
			for _, d := range []string{digest, strings.ToUpper(digest)} {
				value := strings.ReplaceAll(shape, "{d}", d)
				if !(&Checksum{Type: typ, Value: value}).Verify(path) {
					t.Errorf("%s %q: Verify = false, want true", typ, value)
				}
			}
			// A wrong digest fails in every accepted shape.
			first := "0"
			if digest[0] == '0' {
				first = "1"
			}
			value := strings.ReplaceAll(shape, "{d}", first+digest[1:])
			if (&Checksum{Type: typ, Value: value}).Verify(path) {
				t.Errorf("%s %q: Verify = true, want false", typ, value)
			}
		}
		for _, shape := range rejected {
			value := strings.ReplaceAll(shape, "{d}", digest)
			if (&Checksum{Type: typ, Value: value}).Verify(path) {
				t.Errorf("%s %q: Verify = true, want false", typ, value)
			}
		}
		// A first field one digit short is not taken for a digest.
		c := &Checksum{Type: typ, Value: digest[1:] + "  tool.tar.gz"}
		if got := c.Digest(); got != c.Value {
			t.Errorf("%s: Digest = %q, want the value unchanged", typ, got)
		}
	}
}
