package sshconn

import (
	"os"
	"testing"

	"github.com/Microsoft/go-winio"
)

func TestWindowsAgentDiscoveryUsesNamedPipes(t *testing.T) {
	pipe := `\\.\pipe\wingsh-test-agent-` + t.Name()
	listener, err := winio.ListenPipe(pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("SSH_AUTH_SOCK", pipe)
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			var b [1]byte
			n, readErr := conn.Read(b[:])
			if n != 0 || readErr == nil {
				done <- os.ErrInvalid
				return
			}
		}
		done <- err
	}()
	rows, err := DiscoverAgents()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, row := range rows {
		if row.Path == pipe && row.Error == "" {
			found = true
		}
	}
	if !found {
		t.Fatal("configured named pipe not discovered", rows)
	}
	if err := <-done; err != nil {
		t.Fatal("discovery sent data to agent", err)
	}
}
