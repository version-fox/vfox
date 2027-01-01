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

package shared

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"hash"
	"io"
	"os"
	"strings"

	"github.com/pterm/pterm"
)

type Checksum struct {
	Value string
	Type  string
}

// Verify compares the digest of the file at path with the expected one. It also
// returns the digest it computed, which is empty when there was nothing to compare
// or the file could not be read.
func (c *Checksum) Verify(path string) (actual string, ok bool) {
	var h hash.Hash
	switch c.Type {
	case "sha256":
		h = sha256.New()
	case "sha512":
		h = sha512.New()
	case "sha1":
		h = sha1.New()
	case "md5":
		h = md5.New()
	case "none":
		pterm.Printf("%s: Checksum is not provided, skip verify...\n", pterm.LightYellow("WARNING"))
		return "", true
	default:
		return "", false
	}
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = file.Close() }()
	// Stream the file: an SDK archive can be larger than the free memory.
	if _, err := io.Copy(h, file); err != nil {
		return "", false
	}
	actual = hex.EncodeToString(h.Sum(nil))
	// Hex digits name the same bytes in either case, and a digest is often
	// published in upper case (Get-FileHash on Windows prints it so).
	return actual, strings.EqualFold(actual, c.Value)
}

var NoneChecksum = &Checksum{
	Value: "",
	Type:  "none",
}
