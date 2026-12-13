package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

func SleepGuard() func(bool) error {
	var mu sync.Mutex
	var conn *dbus.Conn
	var inhibitor *os.File
	release := func() error {
		var err error
		if inhibitor != nil {
			err = inhibitor.Close()
			inhibitor = nil
		}
		if conn != nil {
			err = errors.Join(err, conn.Close())
			conn = nil
		}
		return err
	}
	return func(hold bool) error {
		mu.Lock()
		defer mu.Unlock()
		if !hold {
			return release()
		}
		if inhibitor != nil {
			poll := []unix.PollFd{{Fd: int32(inhibitor.Fd())}}
			_, err := unix.Poll(poll, 0)
			if err == nil && conn.Connected() && poll[0].Revents == 0 {
				return nil
			}
			return errors.Join(fmt.Errorf("Linux sleep inhibitor was lost: %w", errors.Join(err, os.ErrClosed)), release())
		}
		var err error
		conn, err = dbus.ConnectSystemBus()
		if err != nil {
			return fmt.Errorf("连接 Linux 电源管理服务失败: %w", err)
		}
		if !conn.SupportsUnixFDs() {
			return errors.Join(errors.New("Linux 电源管理连接不支持文件描述符传递"), release())
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var fd dbus.UnixFD
		err = conn.Object("org.freedesktop.login1", "/org/freedesktop/login1").CallWithContext(ctx, "org.freedesktop.login1.Manager.Inhibit", 0, "idle:sleep", "WingSH", "Active remote operations", "block").Store(&fd)
		if err != nil {
			return errors.Join(fmt.Errorf("申请 Linux 防睡眠锁失败: %w", err), release())
		}
		unix.CloseOnExec(int(fd))
		// logind owns the other end: closing this FD releases the inhibitor,
		// including when the application exits unexpectedly.
		inhibitor = os.NewFile(uintptr(fd), "wingsh-sleep-inhibitor")
		return nil
	}
}
