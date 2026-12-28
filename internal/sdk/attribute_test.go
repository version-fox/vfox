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

package sdk

import (
	"maps"
	"testing"

	"github.com/version-fox/vfox/internal/pathmeta"
)

func TestToolOptions(t *testing.T) {
	attr := pathmeta.Attr{UnLinkAttrFlag: BoolYes, "vendor": "acme"}
	if got, want := ToolOptions(attr), map[string]string{"vendor": "acme"}; !maps.Equal(got, want) {
		t.Errorf("ToolOptions() = %v, want %v", got, want)
	}
	if !IsUseUnLink(attr) {
		t.Error("ToolOptions() changed the attributes it was given")
	}
}
