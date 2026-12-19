//go:build !darwin && !linux && !windows

package sshconn

import (
	"errors"
	"net"
	"os"
)

func resolveProxy(string) (string, error) {
	return "", errors.New("当前系统尚不支持安全启动代理")
}

func executable(os.FileInfo) bool { return false }
func startProxy(*ProxyProgram) (net.Conn, error) {
	return nil, errors.New("当前系统尚不支持安全启动代理")
}
