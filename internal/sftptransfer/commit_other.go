//go:build !darwin && !linux && !windows

package sftptransfer

import (
	"errors"
	"os"
)

var errAtomicNoClobberUnsupported = errors.New("platform lacks atomic no-clobber rename")

func localAtomicNoClobberRename(_, _ string) (bool, error) {
	return false, errAtomicNoClobberUnsupported
}

func rootAtomicNoClobberRename(_ *os.File, _, _ string) (bool, error) {
	return false, errAtomicNoClobberUnsupported
}
