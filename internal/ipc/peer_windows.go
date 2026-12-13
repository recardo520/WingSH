package ipc

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func identifyPeer(conn net.Conn) (func() (string, error), func(), error) {
	pipe, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return nil, nil, fmt.Errorf("expected Windows IPC pipe")
	}
	var pid uint32
	if err := windows.GetNamedPipeClientProcessId(windows.Handle(pipe.Fd()), &pid); err != nil {
		return nil, nil, err
	}
	// Retain the process handle for this connection so PID reuse cannot redirect
	// a later read to another process. Reading process parameters needs VM_READ.
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return nil, nil, err
	}
	var mu sync.Mutex
	closed := false
	closePeer := func() {
		mu.Lock()
		defer mu.Unlock()
		closed = true
		_ = windows.CloseHandle(process)
	}
	verify := func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return "", os.ErrClosed
		}
		if state, err := windows.WaitForSingleObject(process, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
			return "", fmt.Errorf("IPC peer process has exited")
		}
		directory, err := windowsPeerDirectory(process)
		if err != nil {
			return "", err
		}
		if state, err := windows.WaitForSingleObject(process, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
			return "", fmt.Errorf("IPC peer exited during directory verification")
		}
		return directory, nil
	}
	return verify, closePeer, nil
}

func readPeerMemory(process windows.Handle, address uintptr, size int) ([]byte, error) {
	if address == 0 || size <= 0 || size > 64<<10 || address+uintptr(size) < address {
		return nil, fmt.Errorf("invalid peer process memory range")
	}
	buffer := make([]byte, size)
	var read uintptr
	if err := windows.ReadProcessMemory(process, address, &buffer[0], uintptr(size), &read); err != nil {
		return nil, err
	}
	if read != uintptr(size) {
		return nil, fmt.Errorf("incomplete peer process parameters")
	}
	return buffer, nil
}

func windowsPeerDirectory(process windows.Handle) (string, error) {
	var targetWOW, selfWOW bool
	if err := windows.IsWow64Process(process, &targetWOW); err != nil {
		return "", err
	}
	if err := windows.IsWow64Process(windows.CurrentProcess(), &selfWOW); err != nil {
		return "", err
	}
	if unsafe.Sizeof(uintptr(0)) == 4 && selfWOW && !targetWOW {
		return "", fmt.Errorf("a 32-bit desktop cannot verify a 64-bit CLI; use matching builds")
	}
	var peb uintptr
	width := int(unsafe.Sizeof(uintptr(0)))
	if width == 8 && targetWOW {
		// A 64-bit desktop may also receive a 32-bit CLI connection.
		if err := windows.NtQueryInformationProcess(process, windows.ProcessWow64Information, unsafe.Pointer(&peb), uint32(unsafe.Sizeof(peb)), nil); err != nil {
			return "", err
		}
		width = 4
	} else {
		var basic windows.PROCESS_BASIC_INFORMATION
		if err := windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&basic), uint32(unsafe.Sizeof(basic)), nil); err != nil {
			return "", err
		}
		peb = uintptr(unsafe.Pointer(basic.PebBaseAddress))
	}
	// PEB/RTL_USER_PROCESS_PARAMETERS follow the layouts supplied by x/sys.
	// Windows treats these as an internal ABI: bounds, lengths, normalization
	// flags and read results are checked, and any failure stops auto-binding.
	parametersOffset, cwdOffset := uintptr(0x10), uintptr(0x24)
	if width == 8 {
		parametersOffset, cwdOffset = 0x20, 0x38
	}
	if peb == 0 {
		return "", fmt.Errorf("missing peer process environment block")
	}
	buffer, err := readPeerMemory(process, peb+parametersOffset, width)
	if err != nil {
		return "", err
	}
	decodePointer := func(b []byte) uintptr {
		if width == 4 {
			return uintptr(binary.LittleEndian.Uint32(b))
		}
		return uintptr(binary.LittleEndian.Uint64(b))
	}
	parameters := decodePointer(buffer)
	header, err := readPeerMemory(process, parameters, int(cwdOffset)+2*width)
	if err != nil {
		return "", err
	}
	if binary.LittleEndian.Uint32(header[4:]) < uint32(len(header)) || binary.LittleEndian.Uint32(header[8:])&1 == 0 {
		return "", fmt.Errorf("unsupported peer process parameters layout")
	}
	descriptor := header[cwdOffset:]
	length := int(binary.LittleEndian.Uint16(descriptor))
	maximum := int(binary.LittleEndian.Uint16(descriptor[2:]))
	if length == 0 || length%2 != 0 || length > maximum {
		return "", fmt.Errorf("invalid peer directory string length")
	}
	buffer, err = readPeerMemory(process, decodePointer(descriptor[width:]), length)
	if err != nil {
		return "", err
	}
	chars := make([]uint16, length/2)
	for i := range chars {
		chars[i] = binary.LittleEndian.Uint16(buffer[2*i:])
		if chars[i] == 0 {
			return "", fmt.Errorf("peer directory contains an embedded NUL")
		}
	}
	return string(utf16.Decode(chars)), nil
}
