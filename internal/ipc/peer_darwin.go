package ipc

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// These fixed-size ABI layouts are defined in the macOS SDK sys/proc_info.h.
// Keeping libproc dynamically loaded preserves builds without cgo.
type peerBSDInfo struct {
	Flags, Status, ExitStatus, PID, ParentPID                uint32
	UID, GID, RealUID, RealGID, SavedUID, SavedGID, Reserved uint32
	Command                                                  [16]byte
	Name                                                     [32]byte
	Files, ProcessGroup, JobCount, Device, ForegroundGroup   uint32
	Nice                                                     int32
	StartSec, StartUsec                                      uint64
}

type peerVnodePath struct {
	// vnode_info is opaque here; only its following MAXPATHLEN path is read.
	Info [152]byte
	Path [1024]byte
}

var loadPeerProcInfo = sync.OnceValues(func() (func(int32, int32, uint64, unsafe.Pointer, int32) int32, error) {
	lib, err := purego.Dlopen("/usr/lib/libproc.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	address, err := purego.Dlsym(lib, "proc_pidinfo")
	if err != nil {
		_ = purego.Dlclose(lib)
		return nil, err
	}
	var query func(int32, int32, uint64, unsafe.Pointer, int32) int32
	purego.RegisterFunc(&query, address)
	return query, nil
})

func identifyPeer(conn net.Conn) (func() (string, error), func(), error) {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, nil, fmt.Errorf("expected Unix IPC socket")
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return nil, nil, err
	}
	var pid int
	var queryErr error
	if err = raw.Control(func(fd uintptr) {
		pid, queryErr = unix.GetsockoptInt(int(fd), 0, unix.LOCAL_PEERPID)
	}); err != nil {
		return nil, nil, err
	}
	if queryErr != nil || pid <= 0 {
		return nil, nil, fmt.Errorf("cannot identify IPC peer: %v", queryErr)
	}
	query, err := loadPeerProcInfo()
	if err != nil {
		return nil, nil, err
	}
	identity := func() (peerBSDInfo, error) {
		var info peerBSDInfo
		if query(int32(pid), 3, 0, unsafe.Pointer(&info), int32(unsafe.Sizeof(info))) != int32(unsafe.Sizeof(info)) {
			return info, fmt.Errorf("cannot read IPC peer process identity")
		}
		if info.PID != uint32(pid) || info.UID != uint32(os.Geteuid()) || info.Status == 5 { // SZOMB
			return info, fmt.Errorf("IPC peer user mismatch or exited process")
		}
		return info, nil
	}
	initial, err := identity()
	if err != nil {
		return nil, nil, err
	}
	verify := func() (string, error) {
		before, err := identity()
		if err != nil {
			return "", err
		}
		if before.StartSec != initial.StartSec || before.StartUsec != initial.StartUsec {
			return "", fmt.Errorf("IPC peer process was replaced")
		}
		var paths [2]peerVnodePath
		if query(int32(pid), 9, 0, unsafe.Pointer(&paths), int32(unsafe.Sizeof(paths))) != int32(unsafe.Sizeof(paths)) {
			return "", fmt.Errorf("cannot read IPC peer working directory")
		}
		after, err := identity()
		if err != nil || after.StartSec != initial.StartSec || after.StartUsec != initial.StartUsec {
			return "", fmt.Errorf("IPC peer exited or was replaced during verification")
		}
		end := bytes.IndexByte(paths[0].Path[:], 0)
		if end <= 0 {
			return "", fmt.Errorf("invalid IPC peer working directory")
		}
		directory := string(paths[0].Path[:end])
		info, err := os.Stat(directory)
		if err != nil {
			return "", err
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || uint32(stat.Dev) != binary.LittleEndian.Uint32(paths[0].Info[:4]) || stat.Ino != binary.LittleEndian.Uint64(paths[0].Info[8:16]) {
			return "", fmt.Errorf("peer directory was replaced during verification")
		}
		return directory, nil
	}
	return verify, nil, nil
}
