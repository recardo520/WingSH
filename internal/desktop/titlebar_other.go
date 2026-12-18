//go:build !windows

package desktop

import (
	"context"
	"errors"
)

func (s *Service) SetTitleBarTheme(ctx context.Context, dark bool, background, foreground string) error {
	return errors.New("native title bar theme is only available on Windows")
}
