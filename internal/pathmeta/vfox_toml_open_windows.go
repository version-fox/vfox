//go:build windows

package pathmeta

import "os"

func openVfoxToml(path string) (*os.File, error) {
	return os.Open(path)
}
