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

package filelock

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAcquireWaitsForTheHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.lock")
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan error, 1)
	go func() {
		second, err := Acquire(path)
		if err == nil {
			err = second.Close()
		}
		acquired <- err
	}()
	select {
	case err := <-acquired:
		t.Fatalf("a second Acquire returned (%v) while the lock was held", err)
	case <-time.After(100 * time.Millisecond):
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-acquired; err != nil {
		t.Fatalf("Acquire after the release: %v", err)
	}
}

func TestAcquireGivesUpOnAHeldLock(t *testing.T) {
	prev := acquireWait
	acquireWait = 50 * time.Millisecond
	t.Cleanup(func() { acquireWait = prev })

	path := filepath.Join(t.TempDir(), "file.lock")
	held, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if _, err := Acquire(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("Acquire of a held lock = %v, want an error that names %s", err, path)
	}
}
