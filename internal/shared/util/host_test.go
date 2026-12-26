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
	"strings"
	"testing"
)

func TestValidateHostHeader(t *testing.T) {
	for _, valid := range []string{
		"example.test",
		"example.test:8443",
		"[::1]:8443",
		"sub-1.example.com",
		"127.0.0.1:8080",
	} {
		if err := ValidateHostHeader(valid); err != nil {
			t.Errorf("ValidateHostHeader(%q) = %v, want nil", valid, err)
		}
	}
	for _, invalid := range []string{
		"",
		"   ",
		"  a.test  ",
		"a.test\r\nX-Evil: 1",
		"a.test\n",
		"a.test/path",
		"user@a.test",
		"https://user:TOKEN@mirror.corp",
		"a.test?x=1",
		"a.test#frag",
		"exämple.test",
	} {
		err := ValidateHostHeader(invalid)
		if err == nil {
			t.Errorf("ValidateHostHeader(%q) = nil, want error", invalid)
			continue
		}
		if strings.Contains(err.Error(), "TOKEN") || strings.Contains(err.Error(), "mirror.corp") || strings.Contains(err.Error(), "X-Evil") {
			t.Errorf("ValidateHostHeader(%q) leaked value in error: %v", invalid, err)
		}
	}
}
