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
	return strings.EqualFold(checksum, c.Value)
}

var NoneChecksum = &Checksum{
	Value: "",
	Type:  "none",
}
