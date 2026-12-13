package ipc

import (
	"fmt"
	"net"
	"os"
	"sync"

	"golang.org/x/sys/unix"
)

func identifyPeer(conn net.Conn) (func() (string, error), func(), error) {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, nil, fmt.Errorf("expected Unix IPC socket")
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return nil, nil, err
	}
	var cred *unix.Ucred
	var queryErr error
	if err = raw.Control(func(fd uintptr) {
		cred, queryErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return nil, nil, err
	}
	if queryErr != nil {
		return nil, nil, queryErr
	}
	if cred.Pid <= 0 || cred.Uid != uint32(os.Geteuid()) {
		return nil, nil, fmt.Errorf("IPC peer user mismatch")
	}
	// Retaining this proc directory binds subsequent reads to this process,
	// rather than looking up a potentially reused PID for each request.
	fd, err := unix.Open(fmt.Sprintf("/proc/%d", cred.Pid), unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	var mu sync.Mutex
	closed := false
	verify := func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return "", os.ErrClosed
		}
		buffer := make([]byte, 64<<10)
		n, err := unix.Readlinkat(fd, "cwd", buffer)
		if err != nil {
			return "", err
		}
		if n == len(buffer) {
			return "", fmt.Errorf("peer directory exceeds path limit")
		}
		directory := string(buffer[:n])
		// A different mount namespace/chroot must not turn a foreign path into
		// a same-named local project. Compare the actual directory identities.
		actual, err := os.Stat(fmt.Sprintf("/proc/self/fd/%d/cwd", fd))
		if err != nil {
			return "", err
		}
		local, err := os.Stat(directory)
		if err != nil || !os.SameFile(actual, local) {
			return "", fmt.Errorf("peer directory is not visible in desktop namespace")
		}
		return directory, nil
	}
	closePeer := func() {
		mu.Lock()
		defer mu.Unlock()
		closed = true
		_ = unix.Close(fd)
	}
	return verify, closePeer, nil
}
