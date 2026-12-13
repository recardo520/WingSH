package sshconn

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
)

func testSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func authServer(t *testing.T, config *ssh.ServerConfig, signer ssh.Signer) protocol.Host {
	t.Helper()
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				conn, chans, reqs, err := ssh.NewServerConn(raw, config)
				if err != nil {
					raw.Close()
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					ch.Reject(ssh.UnknownChannelType, "unused")
				}
			}()
		}
	}()
	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var p int
	for _, c := range port {
		p = p*10 + int(c-'0')
	}
	return protocol.Host{ID: "fixture", Address: host, Port: p, User: "tester", TrustedKey: base64.StdEncoding.EncodeToString(signer.PublicKey().Marshal())}
}
func testHandshake(t *testing.T, h protocol.Host, options AuthOptions) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(h.Address, strconv.Itoa(h.Port)))
	if err != nil {
		return err
	}
	defer raw.Close()
	client, err := handshake(ctx, h, options, raw)
	if err == nil {
		client.Close()
	}
	return err
}
func TestEncryptedPrivateKeyAuthentication(t *testing.T) {
	signer := testSigner(t)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	clientSigner, _ := ssh.NewSignerFromKey(key)
	config := &ssh.ServerConfig{MaxAuthTries: 2, PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if string(key.Marshal()) != string(clientSigner.PublicKey().Marshal()) {
			return nil, errors.New("unexpected key")
		}
		return nil, nil
	}}
	h := authServer(t, config, signer)
	h.AuthMethod = "private_key"
	block, err := ssh.MarshalPrivateKeyWithPassphrase(key, "fixture", []byte("passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	h.PrivateKeyPath = filepath.Join(t.TempDir(), "key")
	if err = os.WriteFile(h.PrivateKeyPath, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	if err := testHandshake(t, h, AuthOptions{}); err == nil {
		t.Fatal("missing passphrase accepted")
	} else {
		var missing *AuthenticationError
		var prompt *protocol.Error
		if !errors.As(err, &missing) || missing.HostID != h.ID || !errors.As(err, &prompt) || prompt.Code != "AUTH_USER_ACTION_REQUIRED" || prompt.Details["reason"] != "missing" {
			t.Fatalf("missing passphrase lost authentication context: %v", err)
		}
	}
	if err := testHandshake(t, h, AuthOptions{Passphrase: "wrong"}); err == nil {
		t.Fatal("wrong passphrase accepted")
	} else {
		var rejected *AuthenticationError
		var prompt *protocol.Error
		if !IsAuthenticationError(err) || !errors.As(err, &rejected) || rejected.HostID != h.ID || !errors.As(err, &prompt) || prompt.Code != "AUTH_USER_ACTION_REQUIRED" {
			t.Fatalf("wrong passphrase lost authentication context: %v", err)
		}
	}
	if err := testHandshake(t, h, AuthOptions{Passphrase: "passphrase"}); err != nil {
		t.Fatal(err)
	}
	// Stored in-memory private key bytes work without any file on disk.
	pemBytes := pem.EncodeToMemory(block)
	h.PrivateKeyPath = ""
	if err := testHandshake(t, h, AuthOptions{Passphrase: "passphrase"}); err == nil {
		t.Fatal("missing private key accepted")
	} else {
		var prompt *protocol.Error
		if !errors.As(err, &prompt) || prompt.Code != "AUTH_USER_ACTION_REQUIRED" || prompt.Details["reason"] != "missing_key" {
			t.Fatalf("missing private key error unexpected: %v", err)
		}
	}
	if err := testHandshake(t, h, AuthOptions{PrivateKey: pemBytes, Passphrase: "passphrase"}); err != nil {
		t.Fatal(err)
	}
}
func TestKeyboardInteractiveAndCancellation(t *testing.T) {
	config := &ssh.ServerConfig{KeyboardInteractiveCallback: func(conn ssh.ConnMetadata, challenge ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		a, err := challenge(conn.User(), "MFA", []string{"code"}, []bool{false})
		if err != nil {
			return nil, err
		}
		if len(a) != 1 || a[0] != "123456" {
			return nil, errors.New("invalid MFA")
		}
		return nil, nil
	}}
	h := authServer(t, config, testSigner(t))
	h.AuthMethod = "keyboard_interactive"
	if err := testHandshake(t, h, AuthOptions{Challenge: func(string, string, []string, []bool) ([]string, error) { return []string{"123456"}, nil }}); err != nil {
		t.Fatal(err)
	}
	if err := testHandshake(t, h, AuthOptions{Challenge: func(string, string, []string, []bool) ([]string, error) { return nil, context.Canceled }}); err == nil {
		t.Fatal("cancel accepted")
	}
}
