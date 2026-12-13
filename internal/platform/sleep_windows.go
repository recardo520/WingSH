package platform

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Requests are process-owned kernel handles, not goroutine/thread-local flags.
func SleepGuard() func(bool) error {
	var mu sync.Mutex
	var handle windows.Handle
	dll := windows.NewLazySystemDLL("kernel32.dll")
	create := dll.NewProc("PowerCreateRequest")
	set := dll.NewProc("PowerSetRequest")
	clear := dll.NewProc("PowerClearRequest")
	return func(hold bool) error {
		mu.Lock()
		defer mu.Unlock()
		if hold && handle != 0 {
			return nil
		}
		if !hold && handle == 0 {
			return nil
		}
		if !hold {
			result, _, err := clear.Call(uintptr(handle), 1)
			if result == 0 {
				return fmt.Errorf("PowerClearRequest: %w", err)
			}
			if err := windows.CloseHandle(handle); err != nil {
				return err
			}
			handle = 0
			return nil
		}
		reason, err := windows.UTF16PtrFromString("WingSH active remote task")
		if err != nil {
			return err
		}
		context := struct {
			Version            uint32
			Flags              uint32
			SimpleReasonString *uint16
			UnionPadding       [2]uintptr
		}{Version: 0, Flags: 1, SimpleReasonString: reason}
		result, _, callErr := create.Call(uintptr(unsafe.Pointer(&context)))
		runtime.KeepAlive(context)
		runtime.KeepAlive(reason)
		if windows.Handle(result) == windows.InvalidHandle || result == 0 {
			return fmt.Errorf("PowerCreateRequest: %w", callErr)
		}
		h := windows.Handle(result)
		ok, _, callErr := set.Call(uintptr(h), 1)
		if ok == 0 {
			windows.CloseHandle(h)
			return fmt.Errorf("PowerSetRequest: %w", callErr)
		}
		handle = h
		return nil
	}
}
