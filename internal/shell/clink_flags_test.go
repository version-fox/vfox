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

package shell_test

import (
	"slices"
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/version-fox/vfox/cmd/commands"
	"github.com/version-fox/vfox/internal/shell"
)

// The Clink script keeps its own list of flags, so a flag that is added to
// one of these commands has to be added there too.
func TestClinkOffersEveryFlag(t *testing.T) {
	for _, command := range []*cli.Command{commands.Install, commands.Uninstall} {
		// The library adds the help flag when the command runs.
		want := []string{"--help", "-h"}
		for _, flag := range command.Flags {
			for _, name := range flag.Names() {
				if len(name) == 1 {
					want = append(want, "-"+name)
				} else {
					want = append(want, "--"+name)
				}
			}
		}
		slices.Sort(want)

		for _, name := range append([]string{command.Name}, command.Aliases...) {
			if got := shell.ClinkMatches(t, "vfox "+name+" -"); !slices.Equal(got, want) {
				t.Errorf("Clink offers %q for vfox %s, want %q: update internal/shell/clink_vfox.lua", got, name, want)
			}
		}
	}
}
