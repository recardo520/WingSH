//go:build unix

package core

import (
	"os"

	"golang.org/x/sys/unix"
)

// openHostBundleFile opens a path without waiting for a FIFO writer. Callers
// must check the opened file's type with Stat before reading from it.
func openHostBundleFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
