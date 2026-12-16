//go:build !darwin

package desktop

import (
	"context"
	"errors"
)

func prepareMacUpdate(context.Context, string, string, string) (func(bool) error, error) {
	return nil, errors.New("macOS updates are unavailable on this platform")
}
