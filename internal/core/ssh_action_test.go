package core

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	vtmodel "wingsh/internal/terminal"
)

// This real SSH peer answers preparation but deliberately withholds exec/shell
// replies. No Docker, business host, or timing-dependent packet loss is needed.
func stalledSessionServer(t *testing.T) (protocol.Host, ssh.PublicKey, <-chan string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 8)
	var workers sync.WaitGroup
	accepted := make(chan struct{})
	t.Cleanup(func() { ln.Close(); <-accepted; workers.Wait() })
	go func() {
		defer close(accepted)
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer raw.Close()
				conn, chans, reqs, err := ssh.NewServerConn(raw, config)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for channel := range chans {
					ch, reqs, err := channel.Accept()
					if err != nil {
						continue
					}
					workers.Add(1)
					go func() {
						defer workers.Done()
						defer ch.Close()
						for req := range reqs {
							if req.Type == "exec" {
								var message struct{ Command string }
								if ssh.Unmarshal(req.Payload, &message) == nil && strings.HasPrefix(message.Command, "/usr/bin/systemd-run") {
									req.Reply(true, nil)
									io.Copy(io.Discard, ch)
									ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{127}))
									return
								}
								if ssh.Unmarshal(req.Payload, &message) == nil && strings.Contains(message.Command, "SSH DESK_LOCALE") {
									req.Reply(true, nil)
									io.WriteString(ch, "/tmp\x00tester\nLinux x86_64\nC.utf8\nSSH DESK_LOCALE=ok\n")
									ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
									return
								}
							}
							if req.Type == "pty-req" {
								req.Reply(true, nil)
								continue
							}
							requests <- req.Type
						}
					}()
				}
			}()
		}
	}()
	address, portText, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Host{Address: address, Port: port, User: "tester", TrustedKey: base64.StdEncoding.EncodeToString(signer.PublicKey().Marshal())}, signer.PublicKey(), requests
}

func TestStalledSessionDispatchReleasesTargetAndJumpGates(t *testing.T) {
	for _, mode := range []string{"exec", "shell"} {
		t.Run(mode, func(t *testing.T) {
			peer, _, requests := stalledSessionServer(t)
			c := securityCore(t)
			jump, err := c.SaveHost(HostInput{Name: "jump", Address: "jump.test", User: "tester", Policy: "deny"})
			if err != nil {
				t.Fatal(err)
			}
			settings := protocol.SSHSettings{JumpHostID: jump.ID}
			h, err := c.SaveHost(HostInput{Name: "fixture", Address: peer.Address, Port: peer.Port, User: peer.User, Policy: "auto", SSH: &settings})
			if err != nil {
				t.Fatal(err)
			}
			h.TrustedKey = peer.TrustedKey
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// Forwarding itself is covered by the Docker jump tests. This fixture
			// exercises both gates with an otherwise direct, responsive transport.
			remote, err := sshconn.DialWithOptions(ctx, h, sshconn.AuthOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { remote.Close() })
			c.mu.Lock()
			c.hostState.hosts[h.ID] = h
			c.connectionState.connections["conn"] = &liveConnection{conn: remote, view: protocol.Connection{ID: "conn", HostID: h.ID, State: "ready"}, cancel: func() {}}
			c.mu.Unlock()
			var job protocol.Job
			var terminal protocol.TerminalView
			if mode == "exec" {
				job, err = c.Start(protocol.StartParams{ConnectionID: "conn", IdempotencyKey: protocol.ID("key"), Script: "stalled", Mode: "exec"}, "codex")
			} else {
				terminal, err = c.TerminalOpen(protocol.TerminalParams{ConnectionID: "conn"}, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-requests:
				if got != mode {
					t.Fatalf("request=%s want=%s", got, mode)
				}
			case <-time.After(time.Second):
				t.Fatal("dispatch did not start")
			}
			done := make(chan error, 2)
			start := time.Now()
			for _, host := range []protocol.Host{h, jump} {
				go func() {
					_, err := c.SaveHost(HostInput{ID: host.ID, Name: host.Name, Address: host.Address, Port: host.Port, User: host.User, Policy: "deny"})
					done <- err
				}()
			}
			for range 2 {
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(sessionDispatchTimeout + time.Second):
					t.Fatal("unanswered dispatch froze policy revocation")
				}
			}
			if time.Since(start) > sessionDispatchTimeout+time.Second {
				t.Fatalf("policy revocation took %s", time.Since(start))
			}
			if mode == "exec" {
				if got := waitJob(t, c, job.ID); got.State != "unknown" {
					t.Fatalf("unanswered exec fabricated terminal result: %+v", got)
				}
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				for {
					c.mu.Lock()
					state, changed := c.terminalState.terminals[terminal.ID].view.State, c.changed
					c.mu.Unlock()
					if state == "closed" {
						break
					}
					select {
					case <-changed:
					case <-ctx.Done():
						t.Fatalf("timed-out shell state=%s", state)
					}
				}
			}
		})
	}
}

type barrierConn struct {
	net.Conn
	blocked atomic.Bool
	entered chan struct{}
	release chan struct{}
	enter   sync.Once
	unblock sync.Once
}

func (c *barrierConn) Write(data []byte) (int, error) {
	if c.blocked.Load() {
		c.enter.Do(func() { close(c.entered) })
		<-c.release
	}
	return c.Conn.Write(data)
}
func (c *barrierConn) Close() error {
	c.unblock.Do(func() { close(c.release) })
	return c.Conn.Close()
}

func TestBlockedResizeIsBoundedAndDoesNotBlockClose(t *testing.T) {
	for _, closeEarly := range []bool{false, true} {
		t.Run(strconv.FormatBool(closeEarly), func(t *testing.T) {
			peer, key, _ := stalledSessionServer(t)
			raw, err := net.DialTimeout("tcp", net.JoinHostPort(peer.Address, strconv.Itoa(peer.Port)), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			conn := &barrierConn{Conn: raw, entered: make(chan struct{}), release: make(chan struct{})}
			t.Cleanup(func() { conn.Close() })
			transport, channels, reqs, err := ssh.NewClientConn(conn, raw.RemoteAddr().String(), &ssh.ClientConfig{User: "tester", HostKeyCallback: ssh.FixedHostKey(key)})
			if err != nil {
				t.Fatal(err)
			}
			client := ssh.NewClient(transport, channels, reqs)
			t.Cleanup(func() { client.Close() })
			session, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			c := securityCore(t)
			h, err := c.SaveHost(HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "auto"})
			if err != nil {
				t.Fatal(err)
			}
			model, err := vtmodel.New(80, 24)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(model.Close)
			ctx, cancel := context.WithCancel(c.ctx)
			t.Cleanup(cancel)
			c.mu.Lock()
			c.terminalState.terminals = map[string]*liveTerminal{"t": {view: protocol.TerminalView{ID: "t", HostID: h.ID, State: "ready", InputOwner: "ai", InputLease: "lease", CreatedByAI: true}, model: model, session: session, cancel: cancel}}
			c.mu.Unlock()
			conn.blocked.Store(true)
			done := make(chan error, 1)
			go func() { done <- c.TerminalResize("t", 100, 30) }()
			select {
			case <-conn.entered:
			case <-time.After(time.Second):
				t.Fatal("resize write did not reach barrier")
			}
			if closeEarly {
				closed := make(chan error, 1)
				go func() { _, err := c.TerminalClose("t", true); closed <- err }()
				select {
				case err := <-closed:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(500 * time.Millisecond):
					t.Fatal("close waited for blocked resize gate")
				}
			} else {
				access := make(chan error, 1)
				go func() { _, err := c.TerminalRevokeAI("t"); access <- err }()
				select {
				case err := <-access:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(sessionDispatchTimeout + time.Second):
					t.Fatal("takeover waited beyond resize deadline")
				}
			}
			select {
			case err := <-done:
				if err == nil || asError(err).Code != "CONNECTION_UNAVAILABLE" {
					t.Fatalf("resize timeout=%v", err)
				}
			case <-time.After(sessionDispatchTimeout + time.Second):
				t.Fatal("resize ignored dispatch deadline")
			}
			select {
			case <-ctx.Done():
			default:
				t.Fatal("blocked resize left terminal running")
			}
		})
	}
}
