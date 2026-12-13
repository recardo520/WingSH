//go:build darwin || linux

package ipc

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func socketPath(dir string) string { return filepath.Join(dir, "control.sock") }
func listen(dir string) (net.Listener, func() error, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || int(stat.Uid) != os.Getuid() {
		return nil, nil, errors.New("IPC 目录必须为当前用户拥有的真实目录")
	}
	if err = os.Chmod(dir, 0700); err != nil {
		return nil, nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "instance.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, nil, err
	}
	if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, nil, ErrAlreadyRunning
		}
		return nil, nil, err
	}
	unlock := func() error {
		e := unix.Flock(int(file.Fd()), unix.LOCK_UN)
		ce := file.Close()
		if e != nil {
			return e
		}
		return ce
	}
	socket := socketPath(dir)
	if len(socket) > 100 {
		unlock()
		return nil, nil, errors.New("IPC 路径过长，请缩短数据目录")
	}
	if err = os.Remove(socket); err != nil && !os.IsNotExist(err) {
		unlock()
		return nil, nil, err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		unlock()
		return nil, nil, err
	}
	if err = os.Chmod(socket, 0600); err != nil {
		listener.Close()
		unlock()
		return nil, nil, err
	}
	return listener, unlock, nil
}
func dial(ctx context.Context, dir string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", socketPath(dir))
}
func appRunning(dir string) (bool, bool) {
	file, err := os.Open(filepath.Join(dir, "instance.lock"))
	if err != nil {
		if os.IsNotExist(err) {
			return false, true
		}
		return false, false
	}
	defer file.Close()
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return true, true
		}
		return false, false
	}
	_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
	return false, true
}
