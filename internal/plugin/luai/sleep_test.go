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
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// runSleep runs script in a prepared VM with ctx, unless ctx is nil, and
// returns how long it took. Call it in a synctest bubble: the clock there only
// moves while everything waits, so the time is exact, and the bubble fails if
// a goroutine is left behind.
func runSleep(t *testing.T, ctx context.Context, script string) (time.Duration, error) {
	t.Helper()
	vm := NewLuaVM()
	defer vm.Close()
	if ctx != nil {
		vm.Instance.SetContext(ctx)
	}
	if err := vm.Prepare(nil); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err := vm.Instance.DoString(script)
	return time.Since(start), err
}

func TestSleepWaits(t *testing.T) {
	for _, tc := range []struct {
		argument string
		want     time.Duration
	}{
		{"2", 2 * time.Second},
		{"0.25", 250 * time.Millisecond},
		{"0", 0},
		// Lua converts a numeric string for a number argument.
		{`"1.5"`, 1500 * time.Millisecond},
	} {
		for _, withContext := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/context=%t", tc.argument, withContext), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var ctx context.Context
					if withContext {
						ctx = t.Context()
					}
					got, err := runSleep(t, ctx, `assert(select("#", os.sleep(`+tc.argument+`)) == 0)`)
					if err != nil || got != tc.want {
						t.Errorf("took %s, %v, want %s", got, err, tc.want)
					}
				})
			})
		}
	}
}

func TestSleepRejectsArgument(t *testing.T) {
	for _, tc := range []struct{ argument, want string }{
		{"-1", "must not be negative"},
		{"-0.001", "must not be negative"},
		{"-math.huge", "must not be negative"},
		{"0/0", "must not be NaN"},
		{`"nan"`, "must not be NaN"},
		{"math.huge", "too large"},
		{"1e10", "too large"},
		{`"abc"`, "number expected, got string"},
		{"{}", "number expected, got table"},
		{"true", "number expected, got boolean"},
		{"nil", "number expected, got nil"},
		{"", "number expected, got nil"},
	} {
		t.Run(tc.argument, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got, err := runSleep(t, nil, "os.sleep("+tc.argument+")")
				if err == nil || !strings.Contains(err.Error(), "bad argument #1 to sleep") || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error = %v, want %q", err, tc.want)
				}
				if got != 0 {
					t.Errorf("waited %s before the error", got)
				}
			})
		})
	}
}

func TestSleepStopsWithContext(t *testing.T) {
	for _, tc := range []struct{ name, script string }{
		{"main", `os.sleep(3600)`},
		{"pcall", `pcall(os.sleep, 3600); os.sleep(3600)`},
		{"coroutine", `assert(coroutine.resume(coroutine.create(function() os.sleep(3600) end)))`},
	} {
		t.Run("deadline/"+tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				got, err := runSleep(t, ctx, tc.script)
				if err == nil || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
					t.Errorf("error = %v, want %q", err, context.DeadlineExceeded)
				}
				if got != time.Second {
					t.Errorf("stopped after %s, want 1s", got)
				}
			})
		})
	}
	t.Run("cancel", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			time.AfterFunc(time.Second, cancel)
			got, err := runSleep(t, ctx, `os.sleep(3600)`)
			if err == nil || !strings.Contains(err.Error(), context.Canceled.Error()) || got != time.Second {
				t.Errorf("stopped after %s with %v, want 1s and %q", got, err, context.Canceled)
			}
		})
	})
}
