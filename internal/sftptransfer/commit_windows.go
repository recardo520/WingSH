//go:build windows

package sftptransfer

import (
	"errors"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func localAtomicNoClobberRename(tmpPath, targetPath string) (existed bool, err error) {
	from, err := windows.UTF16PtrFromString(tmpPath)
	if err != nil {
		return false, err
	}
	to, err := windows.UTF16PtrFromString(targetPath)
	if err != nil {
		return false, err
	}
	// Flags = 0 (no MOVEFILE_REPLACE_EXISTING): atomically fails if destination exists.
	err = windows.MoveFileEx(from, to, 0)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
		return true, nil
	}
	return false, err
}

// Both source and destination are relative to the pinned directory handle.
// ReplaceIfExists stays false, including on filesystems without hard links.
func rootAtomicNoClobberRename(parentDir *os.File, tmpBase, targetBase string) (bool, error) {
	if !isSingleSegment(tmpBase) || !isSingleSegment(targetBase) {
		return false, os.ErrInvalid
	}
	for _, name := range []string{tmpBase, targetBase} {
		if err := validateLocalSegment(name, true); err != nil {
			return false, err
		}
	}
	defer runtime.KeepAlive(parentDir)
	name, err := windows.NewNTUnicodeString(tmpBase)
	if err != nil {
		return false, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(parentDir.Fd()),
		ObjectName:    name,
		Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.DELETE|windows.SYNCHRONIZE|windows.FILE_READ_ATTRIBUTES, &attributes, &status, nil, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN, windows.FILE_OPEN_REPARSE_POINT|windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return false, ntFileError(err)
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &info); err != nil {
		return false, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return false, os.ErrInvalid
	}
	encoded, err := windows.UTF16FromString(targetBase)
	if err != nil {
		return false, err
	}
	type renameInformation struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [1]uint16
	}
	var layout renameInformation
	length := len(encoded) - 1
	buffer := make([]byte, max(int(unsafe.Sizeof(layout)), int(unsafe.Offsetof(layout.FileName))+length*2))
	rename := (*renameInformation)(unsafe.Pointer(&buffer[0]))
	rename.RootDirectory = windows.Handle(parentDir.Fd())
	rename.FileNameLength = uint32(length * 2)
	copy(unsafe.Slice(&rename.FileName[0], length), encoded[:length])
	err = ntFileError(windows.NtSetInformationFile(handle, &status, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
		return true, nil
	}
	return false, err
}

func ntFileError(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}
