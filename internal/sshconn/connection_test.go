package sshconn

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
)

func fixtureSSH(t *testing.T, signer ssh.Signer, onSubsystem func(ssh.Channel)) (string, *ssh.Client) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				conn, channels, requests, err := ssh.NewServerConn(raw, config)
				if err != nil {
					raw.Close()
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					ch, reqs, err := channel.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range reqs {
							switch req.Type {
							case "subsystem":
								req.Reply(true, nil)
								if onSubsystem != nil {
									onSubsystem(ch)
								} else {
									io.Copy(io.Discard, ch) // Deliberately withhold SFTP handshake.
								}
								return
							case "exec":
								req.Reply(true, nil)
								ch.Write([]byte("healthy"))
								ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
								return
							default:
								req.Reply(false, nil)
							}
						}
					}()
				}
			}()
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return listener.Addr().String(), client
}
func TestSFTPTimeoutPreservesOtherChannels(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	_, client := fixtureSSH(t, signer, nil)
	c := &Connection{Client: client, done: make(chan struct{})}
	defer c.Close()
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		err = c.WithOrdinarySFTP(ctx, false, func(*sftp.Client) error { t.Error("ran callback before SFTP handshake"); return nil })
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout %v", err)
		}
		ctx, cancel = context.WithTimeout(context.Background(), time.Second)
		out, err := c.Fixed(ctx, "check", 1024)
		cancel()
		if err != nil || string(out) != "healthy" || !c.Alive() {
			t.Fatalf("SFTP timeout damaged transport: %q %v", out, err)
		}
	}
}
func TestHostKeyTypeChangeReachesTrustReview(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	address, _ := fixtureSSH(t, signer, nil)
	old, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	oldKey, err := ssh.NewPublicKey(old)
	if err != nil {
		t.Fatal(err)
	}
	host, portText, _ := net.SplitHostPort(address)
	port, _ := strconv.Atoi(portText)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := DialWithOptions(ctx, protocol.Host{Address: host, Port: port, User: "test", TrustedKey: base64.StdEncoding.EncodeToString(oldKey.Marshal())}, AuthOptions{})
	if conn != nil {
		conn.Close()
		t.Fatal("untrusted key authenticated")
	}
	var trust *TrustError
	if !errors.As(err, &trust) || !trust.TypeChanged || trust.Fingerprint != ssh.FingerprintSHA256(signer.PublicKey()) {
		t.Fatalf("type change bypassed trust review: %v", err)
	}
}

func TestProbeRunsPOSIXInsideExplicitShell(t *testing.T) {
	tested := 0
	for _, shell := range []string{"/bin/sh", "/bin/bash", "/bin/tcsh", "/opt/homebrew/bin/fish"} {
		if _, err := os.Stat(shell); os.IsNotExist(err) {
			continue
		}
		cmd := exec.Command(shell, "-c", "/bin/sh -c "+Quote(probe))
		home := t.TempDir()
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CACHE_HOME="+home+"/cache")
		out, err := cmd.CombinedOutput()
		if err != nil || !bytes.HasPrefix(out, []byte(home+"\x00")) || !bytes.Contains(out, []byte("SSH DESK_LOCALE=")) {
			t.Fatalf("login shell %s: %q %v", shell, out, err)
		}
		tested++
		t.Logf("probe wrapper verified with %s", shell)
	}
	if tested == 0 {
		t.Fatal("no supported shell available for probe regression")
	}
}
