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

package printer

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// syncBuffer lets the test read what the spinner wrote while it may still be writing.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// #853: run with -race. Changing the text while the spinner draws, and stopping
// it, must not race with its goroutine.
func TestSpinnerTextCanChangeWhileItRuns(t *testing.T) {
	var out syncBuffer
	s := StartSpinner(&out, "Installing...", "a ", "b ")
	for i := 1; i <= 50; i++ {
		s.UpdateText(fmt.Sprintf("[%d/50] installing", i))
	}
	s.UpdateText("done")
	s.Stop()
	s.Stop() // a second Stop does nothing

	got := out.String()
	if !strings.Contains(got, "[50/50] installing") || !strings.Contains(got, "done") {
		t.Errorf("output %q does not show the updates", got)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Errorf("output %q does not end the spinner line", got)
	}
}
