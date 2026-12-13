package platform

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
)

// Resolve the system APIs without cgo so the core remains cross-compilable.
func newAssertionSleepGuard() func(bool) error {
	var mu sync.Mutex
	var assertion uint32
	var loaded bool
	var loadErr error
	var createString func(uintptr, string, uint32) uintptr
	var releaseString func(uintptr)
	var create func(uintptr, uint32, uintptr, *uint32) int32
	var release func(uint32) int32
	return func(hold bool) error {
		mu.Lock()
		defer mu.Unlock()
		if !hold && assertion == 0 {
			return nil
		}
		if hold && assertion != 0 {
			return nil
		}
		if !loaded {
			loaded = true
			cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_LOCAL)
			if err != nil {
				loadErr = err
				return err
			}
			kit, err := purego.Dlopen("/System/Library/Frameworks/IOKit.framework/IOKit", purego.RTLD_LAZY|purego.RTLD_LOCAL)
			if err != nil {
				loadErr = err
				return err
			}
			purego.RegisterLibFunc(&createString, cf, "CFStringCreateWithCString")
			purego.RegisterLibFunc(&releaseString, cf, "CFRelease")
			purego.RegisterLibFunc(&create, kit, "IOPMAssertionCreateWithName")
			purego.RegisterLibFunc(&release, kit, "IOPMAssertionRelease")
		}
		if loadErr != nil {
			return loadErr
		}
		if !hold {
			if code := release(assertion); code != 0 {
				return fmt.Errorf("IOPMAssertionRelease: 0x%x", uint32(code))
			}
			assertion = 0
			return nil
		}
		kind := createString(0, "PreventUserIdleSystemSleep", 0x08000100)
		reason := createString(0, "WingSH active remote task", 0x08000100)
		if kind == 0 || reason == 0 {
			if kind != 0 {
				releaseString(kind)
			}
			if reason != 0 {
				releaseString(reason)
			}
			return fmt.Errorf("无法创建电源请求描述")
		}
		defer releaseString(kind)
		defer releaseString(reason)
		var id uint32
		if code := create(kind, 255, reason, &id); code != 0 {
			return fmt.Errorf("IOPMAssertionCreateWithName: 0x%x", uint32(code))
		}
		assertion = id
		return nil
	}
}
