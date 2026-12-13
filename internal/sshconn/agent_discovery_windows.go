package sshconn

import (
	"context"
	"os"
	"time"
)

func agentCandidates(string) []AgentSocket {
	return []AgentSocket{{os.Getenv("SSH_AUTH_SOCK"), "SSH_AUTH_SOCK", ""}, {`\\.\pipe\openssh-ssh-agent`, "Windows OpenSSH Agent", ""}}
}

func agentAvailable(path string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	// Connecting only checks pipe availability; discovery sends no signing request.
	conn, err := dialAgent(ctx, path)
	if err != nil {
		return false, err
	}
	return true, conn.Close()
}
