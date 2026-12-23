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

package internal

import (
	"errors"
	"testing"

	"github.com/urfave/cli/v3"
	"github.com/version-fox/vfox/internal/sdk"
)

func TestMissingPluginNonInteractiveHints(t *testing.T) {
	t.Setenv("CI", "true")
	f := newManagerFixture(t)
	const name = "fixture-missing-sdk"
	checks := []struct {
		name   string
		lookup func() (sdk.Sdk, error)
		want   string
	}{
		{"search", func() (sdk.Sdk, error) { return f.LookupSdkForSearch(name) }, "Run 'vfox add <plugin-name>' first"},
		{"install", func() (sdk.Sdk, error) { return f.LookupSdkWithInstall(name, false) }, "Use the -y flag to automatically install plugins in non-interactive environments"},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.lookup()
			var exitErr cli.ExitCoder
			if got != nil || !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || exitErr.Error() != "Plugin "+name+" is not installed. "+tc.want {
				t.Fatalf("lookup = %v, %v; want exit 1 with %q", got, err, tc.want)
			}
		})
	}
}
