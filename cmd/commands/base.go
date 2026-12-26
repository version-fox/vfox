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

package commands

import (
	"fmt"
	"strings"

	"github.com/urfave/cli/v3"
)

const CategorySDK = "SDK"
const CategoryPlugin = "Plugin"

// forEachArg keeps the original error for a single argument. For a list, try
// every argument in order and report all failures before returning.
func forEachArg(cmd *cli.Command, run func(string) error) error {
	args := cmd.Args()
	if args.Len() == 1 {
		return run(args.First())
	}
	var failed []string
	for _, arg := range args.Slice() {
		if err := run(arg); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrWriter, "Could not %s %s: %v\n", cmd.Name, arg, err)
			failed = append(failed, arg)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed to %s: %s", cmd.Name, strings.Join(failed, ", "))
	}
	return nil
}
