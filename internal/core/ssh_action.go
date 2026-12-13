package core

import (
	"context"
	"time"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
)

const sessionDispatchTimeout = 2 * time.Second

// Dispatch may hold a host/terminal gate. Neither an unanswered request nor a
// blocked transport write may hold that gate until SSH keepalive expires.
func sessionAction(ctx context.Context, session *ssh.Session, action func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- action() }()
	timer := time.NewTimer(sessionDispatchTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		go session.Close()
		return ctx.Err()
	case <-timer.C:
		// Close itself writes to the same transport, so it must not keep the
		// authorization gate blocked. Connection keepalive owns transport teardown.
		go session.Close()
		return protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 请求派发超时，已请求关闭通道，远端送达状态未确认")
	}
}
