//go:build !windows

package sshconn

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"wingsh/internal/protocol"
)

func TestAgentSelectionWithManyKeys(t *testing.T) {
	keyring := agent.NewKeyring()
	var selected ssh.PublicKey
	for i := range 12 {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if err = keyring.Add(agent.AddedKey{PrivateKey: key}); err != nil {
			t.Fatal(err)
		}
		if i == 11 {
			s, _ := ssh.NewSignerFromKey(key)
			selected = s.PublicKey()
		}
	}
	dir, err := os.MkdirTemp("", "sd-agent-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "agent.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); agent.ServeAgent(keyring, c) }()
		}
	}()
	config := &ssh.ServerConfig{MaxAuthTries: 2, PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if string(key.Marshal()) != string(selected.Marshal()) {
			return nil, errors.New("wrong key")
		}
		return nil, nil
	}}
	h := authServer(t, config, testSigner(t))
	h.AuthMethod = "agent"
	h.AgentSocket = socket
	h.AgentFingerprint = ssh.FingerprintSHA256(selected)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	keys, err := ListAgentKeys(ctx, socket)
	if err != nil || len(keys) != 12 {
		t.Fatalf("list: %d %v", len(keys), err)
	}
	if err = testHandshake(t, h, AuthOptions{}); err != nil {
		t.Fatal(err)
	}
	h.AgentFingerprint = "SHA256:missing"
	if err = testHandshake(t, h, AuthOptions{}); err == nil {
		t.Fatal("missing selected key accepted")
	}
	// An unconfigured identity must request selection before contacting the
	// agent, rather than signing with unrelated keys or prompting for Touch ID.
	h.AgentFingerprint = ""
	h.AgentSocket = filepath.Join(dir, "does-not-exist.sock")
	_, cleanup, err := authentication(ctx, h, AuthOptions{})
	defer cleanup()
	var failure *protocol.Error
	if !errors.As(err, &failure) || failure.Code != "AUTH_USER_ACTION_REQUIRED" {
		t.Fatalf("missing identity did not request user selection: %v", err)
	}
}
