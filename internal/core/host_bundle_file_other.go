//go:build !unix

package core

import "os"

// openHostBundleFile uses the normal read-only open on platforms without
// POSIX FIFOs. Callers must check the opened file's type before reading it.
func openHostBundleFile(path string) (*os.File, error) {
	return os.Open(path)
}
