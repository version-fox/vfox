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
	"os"
	"strings"

	"github.com/pterm/pterm"
)

type Checksum struct {
	Value string
	Type  string
}

// Digest returns the expected digest without the text that published checksum
// files put around it: blanks at both ends, and the file name of a single
// sha256sum-style line ("<digest>  <name>" or "<digest> *<name>"). The name is
// not compared. Anything else, such as a listing of several files or a tagged
// form, is returned trimmed and does not match.
func (c *Checksum) Digest() string {
	value := strings.Trim(c.Value, " \t\r\n")
	if strings.ContainsAny(value, "\r\n") {
		return value
	}
	fields := strings.Fields(value)
	if len(fields) > 1 && isHexDigest(fields[0], c.Type) {
		return fields[0]
	}
	return value
}

// isHexDigest reports whether s has the form of a digest of the given type.
func isHexDigest(s, checksumType string) bool {
	sizes := map[string]int{"sha256": sha256.Size, "sha512": sha512.Size, "sha1": sha1.Size, "md5": md5.Size}
	decoded, err := hex.DecodeString(s)
	return err == nil && len(decoded) > 0 && len(decoded) == sizes[checksumType]
}

func (c *Checksum) Verify(path string) bool {
	fileData, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var hash []byte
	switch c.Type {
	case "sha256":
		hashValue := sha256.Sum256(fileData)
		hash = hashValue[:]
	case "sha512":
		hashValue := sha512.Sum512(fileData)
		hash = hashValue[:]
	case "sha1":
		hashValue := sha1.Sum(fileData)
		hash = hashValue[:]
	case "md5":
		hashValue := md5.Sum(fileData)
		hash = hashValue[:]
	case "none":
		pterm.Printf("%s: Checksum is not provided, skip verify...\n", pterm.LightYellow("WARNING"))
		return true
	default:
		return false
	}
	checksum := hex.EncodeToString(hash)
	// Hex digits name the same bytes in either case, and a digest is often
	// published in upper case (Get-FileHash on Windows prints it so).
	return strings.EqualFold(checksum, c.Digest())
}

var NoneChecksum = &Checksum{
	Value: "",
	Type:  "none",
}
