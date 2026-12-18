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

package luai

import (
	"sync"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestConcurrentPreloadIsolation(t *testing.T) {
	var functions [64]*lua.LFunction
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range functions {
		wg.Go(func() {
			vm := NewLuaVM()
			defer vm.Close()
			<-start
			if err := vm.Prepare(nil); err != nil {
				t.Error(err)
				return
			}
			fn, ok := vm.Instance.GetGlobal("printTable").(*lua.LFunction)
			if !ok || fn.Env != vm.Instance.Env {
				t.Error("printTable must belong to this VM")
				return
			}
			functions[i] = fn
			if err := vm.Instance.DoString(`
				local lines = 0
				print = function() lines = lines + 1 end
				printTable({a = {b = 1}})
				assert(lines == 2)
				printTable = nil
			`); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()

	seen := make(map[*lua.LFunction]bool)
	for _, fn := range functions {
		if fn == nil {
			continue // Preparation already failed.
		}
		if seen[fn] {
			t.Fatal("two VMs shared a printTable function")
		}
		seen[fn] = true
	}
}
