//go:build !windows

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

package pathmeta

import (
	"os"

	"golang.org/x/sys/unix"
)

// openVfoxToml opens path for reading without blocking. Opening a FIFO with no writer, or a
// terminal-like device, waits until the other side is ready, and the size limit cannot help with
// a read that never starts.
func openVfoxToml(path string) (*os.File, error) {
	// os.OpenFile passes O_NONBLOCK on to open and, unlike unix.Open, retries an open that
	// fails with EINTR, as os.Open and os.ReadFile do.
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
