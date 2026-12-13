//go:build darwin || linux

package platform

import "golang.org/x/sys/unix"

// AvailableDiskBytes reports space available to the current user.
func AvailableDiskBytes(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}
