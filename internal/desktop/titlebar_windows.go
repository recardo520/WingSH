package desktop

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

func titleBarColor(color string) (uint32, error) {
	if len(color) != 7 || color[0] != '#' {
		return 0, errors.New("expected #RRGGBB title bar color")
	}
	rgb, err := strconv.ParseUint(color[1:], 16, 24)
	if err != nil {
		return 0, fmt.Errorf("invalid title bar color: %w", err)
	}
	return w32.RGB(byte(rgb>>16), byte(rgb>>8), byte(rgb)), nil
}

func (s *Service) SetTitleBarTheme(ctx context.Context, dark bool, background, foreground string) error {
	caption, err := titleBarColor(background)
	if err != nil {
		return err
	}
	text, err := titleBarColor(foreground)
	if err != nil {
		return err
	}
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if !ok {
		return errors.New("missing calling window")
	}
	return application.InvokeSyncWithError(func() error {
		hwnd := windows.HWND(uintptr(window.NativeWindow()))
		if hwnd == 0 {
			return errors.New("window is closed")
		}
		highContrast := w32.IsCurrentlyHighContrastMode()
		if !w32.IsWindowsVersionAtLeast(10, 0, 22000) {
			// Older Windows builds support only the native light/dark switch.
			w32.SetTheme(uintptr(hwnd), dark && !highContrast)
			return nil
		}

		var immersive uint32
		if highContrast {
			const systemColor = 0xffffffff
			caption, text = systemColor, systemColor
		} else if dark {
			immersive = 1
		}
		set := func(attr, value uint32) error {
			if err := windows.DwmSetWindowAttribute(hwnd, attr, unsafe.Pointer(&value), uint32(unsafe.Sizeof(value))); err != nil {
				return fmt.Errorf("set title bar attribute %d: %w", attr, err)
			}
			return nil
		}
		return errors.Join(
			set(windows.DWMWA_USE_IMMERSIVE_DARK_MODE, immersive),
			set(windows.DWMWA_CAPTION_COLOR, caption),
			set(windows.DWMWA_TEXT_COLOR, text),
		)
	})
}
