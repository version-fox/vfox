//go:build !windows

package pathmeta

import (
	"os"

	"golang.org/x/sys/unix"
)

// openVfoxToml opens path for reading without blocking. Opening a FIFO with no writer, or a
// terminal-like device, waits until the other side is ready, and the size limit cannot help with
// a read that never starts.
func openVfoxToml(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
