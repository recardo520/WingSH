//go:build darwin || linux

package sshconn

import (
	"context"
	"errors"
	"net"
	"os"
)

func dialAgent(ctx context.Context, socket string) (net.Conn, error) {
	if socket == "" {
		socket = os.Getenv("SSH_AUTH_SOCK")
	}
	if socket == "" {
		return nil, errors.New("未配置 agent socket，应用也未继承 SSH_AUTH_SOCK")
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", socket)
}
