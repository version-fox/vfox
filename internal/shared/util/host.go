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

import "fmt"

// ValidateHostHeader checks that value can be sent as an HTTP Host header.
// It matches net/http's validHostByte rules and also rejects empty values so
// invalid overrides fail explicitly instead of sending an empty Host header.
func ValidateHostHeader(value string) error {
	if value == "" {
		return fmt.Errorf("invalid Host header %q", value)
	}
	for i := 0; i < len(value); i++ {
		if !validHostByte(value[i]) {
			return fmt.Errorf("invalid Host header %q", value)
		}
	}
	return nil
}

// validHostByte matches golang.org/x/net/http/httpguts.ValidHostHeader.
func validHostByte(b byte) bool {
	if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') {
		return true
	}
	switch b {
	case '!', '$', '%', '&', '(', ')', '*', '+', ',', '-', '.', ':', ';', '=', '[', '\'', ']', '_', '~':
		return true
	default:
		return false
	}
}
