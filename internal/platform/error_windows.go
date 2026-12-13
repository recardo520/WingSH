package platform

import (
	"fmt"
	"golang.org/x/sys/windows"
	"unsafe"
)

func StartupError(message string) error {
	text, err := windows.UTF16PtrFromString(message)
	if err != nil {
		return err
	}
	title, _ := windows.UTF16PtrFromString("WingSH 启动失败")
	dialog := windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")
	result, _, callErr := dialog.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
	if result == 0 {
		return fmt.Errorf("MessageBoxW: %w", callErr)
	}
	return nil
}
