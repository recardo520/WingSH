package ipc

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"wingsh/internal/workspacepath"
)

func TestWindowsPeerDirectoryNativeLayout(t *testing.T) {
	parameters, directory := uintptr(0x10), uintptr(0x24)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		parameters, directory = 0x20, 0x38
	}
	if unsafe.Offsetof(windows.PEB{}.ProcessParameters) != parameters || unsafe.Offsetof(windows.RTL_USER_PROCESS_PARAMETERS{}.CurrentDirectory) != directory {
		t.Fatal("Windows process ABI does not match x/sys layouts")
	}
	got, err := windowsPeerDirectory(windows.CurrentProcess())
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.Getwd()
	a, err := workspacepath.Normalize(got)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := workspacepath.Normalize(want)
	if a != b {
		t.Fatal("incorrect Windows process directory", a, b)
	}
}
