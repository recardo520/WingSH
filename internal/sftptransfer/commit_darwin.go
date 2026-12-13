//go:build darwin

package sftptransfer

import (
	"errors"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"
)

func localAtomicNoClobberRename(tmpPath, targetPath string) (existed bool, err error) {
	err = unix.RenamexNp(tmpPath, targetPath, unix.RENAME_EXCL)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, syscall.EEXIST) {
		return true, nil
	}
	return false, err
}

func rootAtomicNoClobberRename(parentDir *os.File, tmpBase, targetBase string) (existed bool, err error) {
	if parentDir == nil {
		return false, syscall.EINVAL
	}
	fd := int(parentDir.Fd())
	err = unix.RenameatxNp(fd, tmpBase, fd, targetBase, unix.RENAME_EXCL)
	runtime.KeepAlive(parentDir)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, syscall.EEXIST) {
		return true, nil
	}
	return false, err
}
