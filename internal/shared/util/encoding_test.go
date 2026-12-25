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
	"net/http"
	"testing"
)

func TestKeepContentEncoding(t *testing.T) {
	for set, want := range map[string]string{"": "identity", "br": "br"} {
		req, err := http.NewRequest(http.MethodGet, "https://example.com/sdk.tar.gz", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if set != "" {
			req.Header.Set("accept-encoding", set)
		}
		KeepContentEncoding(req)
		if got := req.Header.Values("Accept-Encoding"); len(got) != 1 || got[0] != want {
			t.Errorf("Accept-Encoding %q became %q, want %q", set, got, want)
		}
	}
}
