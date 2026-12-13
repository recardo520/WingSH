//go:build !darwin && !linux && !windows

package platform

import "errors"

func AvailableDiskBytes(string) (uint64, error) {
	return 0, errors.New("disk capacity inspection is unsupported on this platform")
}
