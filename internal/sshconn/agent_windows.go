package sshconn

import (
	"context"
	"github.com/Microsoft/go-winio"
	"net"
)

func dialAgent(ctx context.Context, socket string) (net.Conn, error) {
	if socket == "" {
		socket = `\\.\pipe\openssh-ssh-agent`
	}
	return winio.DialPipeContext(ctx, socket)
}
