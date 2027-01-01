/*
 *    Copyright 2027 Han Li and contributors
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

package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pterm/pterm"
)

// BenchmarkProjectUse switches between two installed versions. Each iteration
// creates a fresh command and manager in the same process on a warm filesystem.
func BenchmarkProjectUse(b *testing.B) {
	if runtime.GOOS == "windows" && os.Getenv("VFOX_TEST_WINDOWS_REGISTRY") != "1" {
		b.Skip("run on a disposable Windows runner")
	}
	for _, tc := range []struct {
		plugins, versions int
		hook              bool
	}{
		{1, 2, false}, {16, 2, false}, {32, 2, false}, {64, 2, false},
		{1, 16, false}, {1, 64, false}, {1, 64, true},
	} {
		b.Run(fmt.Sprintf("plugins=%d/versions=%d/preuse=%t", tc.plugins, tc.versions, tc.hook), func(b *testing.B) {
			f := newEmptyCLIFixture(b, false)
			for i := 0; i < tc.plugins; i++ {
				name := fmt.Sprintf("tool%d", i)
				source := strings.Replace(plainPlugin, "plain", name, 1)
				if i == 0 && tc.hook {
					source += "\nfunction PLUGIN:PreUse(ctx) return {version=ctx.version} end\n"
				}
				f.writePlugin(b, name, source)
			}
			for i := 0; i < tc.versions; i++ {
				v := fmt.Sprintf("1.0.%d", i)
				bin := filepath.Join(f.shared, "cache", "tool0", "v-"+v, "tool0-"+v, "bin")
				must(b, os.MkdirAll(bin, 0755))
				must(b, os.WriteFile(filepath.Join(bin, commandFile("tool0")), []byte("test"), 0755))
			}
			f.enter(b)
			pterm.SetDefaultOutput(io.Discard)
			b.Cleanup(func() { pterm.SetDefaultOutput(os.Stdout) })
			args := [2]string{"tool0@1.0.0", "tool0@1.0.1"}
			b.ReportAllocs()
			for i := 0; b.Loop(); i++ {
				app := newTestApp()
				useStreams(app, io.Discard, io.Discard)
				if err := app.Run(context.Background(), []string{"vfox", "use", "-p", args[i%2]}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
