//go:build windows

package ipc

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func names(dir string) (string, string, error) {
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return "", "", err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", "", err
	}
	sid := user.User.Sid.String()
	hash := sha256.Sum256([]byte(dir + sid))
	return fmt.Sprintf(`\\.\pipe\wingsh-%x`, hash[:16]), sid, nil
}
func listen(dir string) (net.Listener, func() error, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	name, sid, err := names(dir)
	if err != nil {
		return nil, nil, err
	}
	mutexName, err := windows.UTF16PtrFromString(fmt.Sprintf("Local\\WingSH-%s-%x", sid, sha256.Sum256([]byte(dir))))
	if err != nil {
		return nil, nil, err
	}
	mutex, err := windows.CreateMutex(nil, false, mutexName)
	if err != nil {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, nil, ErrAlreadyRunning
		}
		return nil, nil, err
	}
	listener, err := winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")", InputBufferSize: 65536, OutputBufferSize: 65536})
	if err != nil {
		windows.CloseHandle(mutex)
		return nil, nil, err
	}
	return listener, func() error { return windows.CloseHandle(mutex) }, nil
}
func dial(ctx context.Context, dir string) (net.Conn, error) {
	name, _, err := names(dir)
	if err != nil {
		return nil, err
	}
	return winio.DialPipeContext(ctx, name)
}
func appRunning(string) (bool, bool) { return false, false }
