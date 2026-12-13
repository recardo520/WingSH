//go:build !windows

package sshconn

import (
	"os"
	"path/filepath"
	"runtime"
)

func agentCandidates(home string) []AgentSocket {
	rows := []AgentSocket{{os.Getenv("SSH_AUTH_SOCK"), "SSH_AUTH_SOCK", ""}, {filepath.Join(home, ".1password/agent.sock"), "1Password", ""}}
	if runtime.GOOS == "darwin" {
		rows = append(rows, AgentSocket{filepath.Join(home, "Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock"), "1Password (macOS)", ""}, AgentSocket{filepath.Join(home, "Library/Containers/com.maxgoedjen.Secretive.SecretAgent/Data/socket.ssh"), "Secretive", ""})
	}
	return rows
}

func agentAvailable(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	return info.Mode()&os.ModeSocket != 0, nil
}
