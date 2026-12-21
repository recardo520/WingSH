//go:build darwin || linux || windows

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

// Use the test binary as a real, non-interactive stdio proxy on every OS.
// No external netcat, shell or remote test server is required.
func proxyFixture(t *testing.T, mode, value string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%q -test.run=^TestProxyFixture -- %s %q", filepath.ToSlash(exe), mode, filepath.ToSlash(value))
}

func TestProxyFixture(t *testing.T) {
	if len(os.Args) != 5 || os.Args[2] != "--" {
		return
	}
	switch os.Args[3] {
	case "marker":
		if err := os.WriteFile(os.Args[4], []byte("started"), 0600); err != nil {
			t.Fatal(err)
		}
	case "relay":
		if os.Getenv("WINGSH_PROXY_TEST_PRIVATE") != "" {
			t.Fatal("inherited private environment")
		}
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", os.Args[4]), 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintln(os.Stderr, "proxy diagnostic must not enter SSH")
		go func() {
			io.Copy(conn, os.Stdin)
			conn.Close()
		}()
		io.Copy(os.Stdout, conn)
	case "stall":
		time.Sleep(30 * time.Second)
	default:
		os.Exit(1)
	}
	os.Exit(0)
}

func TestProxyImportIsInertAndPrivate(t *testing.T) {
	c := securityCore(t)
	dir := t.TempDir()
	config := filepath.Join(dir, "config")
	marker := filepath.ToSlash(filepath.Join(dir, "proxy-never-launched"))
	if err := os.WriteFile(config, []byte(fmt.Sprintf("Host fixture\n  HostName 127.0.0.1\n  User tester\n  ProxyCommand %s\n", proxyFixture(t, "marker", marker))), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := c.SSHImportPreview(config)
	if err != nil || len(preview.Candidates) != 1 || !preview.Candidates[0].HasProxy {
		t.Fatal(err)
	}
	result, err := c.SSHImportApply(config, preview.Digest, []string{"fixture"})
	if err != nil || len(result) != 1 || result[0].Error != "" {
		t.Fatal(err, result)
	}
	id := result[0].HostID
	c.mu.Lock()
	h := c.hostState.hosts[id]
	c.mu.Unlock()
	if h.ProxyVersion == "" || h.ProxyTrusted {
		t.Fatal("import must require review")
	}
	b, err := json.Marshal([]any{preview, result, h})
	if err != nil || strings.Contains(string(b), marker) {
		t.Fatal("proxy command in public data")
	}
	input, err := c.EditProxy(id, h.ProxyVersion)
	if err != nil || !strings.Contains(input.Command, marker) {
		t.Fatal("encrypted proxy not loaded", err)
	}
	if _, _, err = c.ExportHostBundle([]string{id}, "fixture-password"); err == nil {
		t.Fatal("lossy export accepted")
	}
	waiter, err := c.EnsureConnection(context.Background(), protocol.ConnectParams{Host: id, Method: "test"}, "fixture")
	if err != nil || waiter.Request.State != "pending" || waiter.Connection != nil {
		t.Fatal("unreviewed proxy must wait", waiter, err)
	}
	if _, err = c.RespondConnectRequest(waiter.Request.RequestID, "connect_once"); err == nil {
		t.Fatal("connection approval granted proxy trust")
	}
	if _, err = c.RespondConnectRequest(waiter.Request.RequestID, "reject"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Open(id, true); err == nil {
		t.Fatal("untrusted route accepted")
	}
	if _, err = c.TestHostConnection(HostInput{ID: id, Address: h.Address, User: h.User, Proxy: &input, SSH: &h.SSHSettings}); err == nil {
		t.Fatal("draft executed without review")
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("program ran during import or unapproved connection")
	}
	if _, err = c.SaveHost(HostInput{ID: id, Name: h.Name, Address: h.Address, User: h.User, SSH: &protocol.SSHSettings{}}); err == nil {
		t.Fatal("stale form dropped proxy")
	}
}

func TestProxyReviewBoundToBinaryAndTarget(t *testing.T) {
	c := securityCore(t)
	// Windows temp paths can contain a short name with ~, which proxy templates reject.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "proxy.exe")
	if err := os.WriteFile(name, []byte("fixture-v1"), 0700); err != nil {
		t.Fatal(err)
	}
	in := HostInput{Name: "proxy", Address: "localhost", Port: 22, User: "tester", Policy: "confirm", Proxy: &ProxyInput{Command: fmt.Sprintf("%q --host=%%h", name)}}
	r, err := c.InspectProxy(*in.Proxy, in.Address, 22, in.User)
	if err != nil {
		t.Fatal(err)
	}
	in.Proxy.Trust = true
	in.Proxy.Review = r.Digest
	h, err := c.SaveHost(in)
	if err != nil || !h.ProxyTrusted {
		t.Fatal(err)
	}
	if _, err = c.savedProxy(h); err != nil {
		t.Fatal(err)
	}
	in.ID = h.ID
	in.SSH = &h.SSHSettings
	in.Port = 23
	if _, err = c.SaveHost(in); err == nil {
		t.Fatal("target changed without review")
	}
	in.Port = 22
	if err = os.WriteFile(name, []byte("fixture-v2"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = c.savedProxy(h); err == nil {
		t.Fatal("changed executable accepted")
	}
	in.Proxy.Trust = false
	revoked, err := c.SaveHost(in)
	if err != nil || revoked.ProxyVersion == h.ProxyVersion || revoked.ProxyTrusted {
		t.Fatal("revocation failed", err)
	}
	if _, err = c.EditProxy(h.ID, h.ProxyVersion); err == nil {
		t.Fatal("old revision readable")
	}
	in.SSH = &revoked.SSHSettings
	in.Proxy = nil
	in.RemoveProxy = true
	direct, err := c.SaveHost(in)
	if err != nil || direct.ProxyVersion != "" {
		t.Fatal(err)
	}
	if _, err = c.db.HostProxy(h.ID, revoked.ProxyVersion); err == nil {
		t.Fatal("ciphertext not removed")
	}
}

func TestProxyLoopbackSSH(t *testing.T) {
	t.Setenv("WINGSH_PROXY_TEST_PRIVATE", "must-not-inherit")
	peer, _, _ := stalledSessionServer(t)
	peer.ProxyVersion = protocol.ID("proxy1")
	// The SSH endpoint is deliberately not the loopback server. Only the proxy
	// can reach the fixture; cancellation after handshake must not kill it.
	command := proxyFixture(t, "relay", strconv.Itoa(peer.Port))
	peer.Address = "example.invalid"
	program, err := inspectProxy(peer, ProxyInput{Command: command})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	untrusted := peer
	untrusted.TrustedKey = ""
	_, err = sshconn.DialWithOptions(ctx, untrusted, sshconn.AuthOptions{Proxy: program})
	var trust *sshconn.TrustError
	if !errors.As(err, &trust) || trust.Key != peer.TrustedKey {
		t.Fatal("missing fingerprint review", err)
	}
	remote, err := sshconn.DialWithOptions(ctx, peer, sshconn.AuthOptions{Proxy: program})
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	cancel()
	if remote.User != "tester" || remote.Platform != "linux/amd64" {
		t.Fatal("missing probe")
	}
	check, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if _, err = remote.Fixed(check, "SSH DESK_LOCALE", 4096); err != nil {
		t.Fatal(err)
	}
}

func TestProxyFailureNeverFallsBack(t *testing.T) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	h := protocol.Host{Address: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "test", SSHSettings: protocol.SSHSettings{ProxyVersion: protocol.ID("proxy1")}}
	for _, cmd := range []string{"", proxyFixture(t, "fail", "-"), proxyFixture(t, "stall", "-")} {
		var p *sshconn.ProxyProgram
		if cmd != "" {
			p, err = inspectProxy(h, ProxyInput{Command: cmd})
			if err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		start := time.Now()
		_, err = sshconn.DialWithOptions(ctx, h, sshconn.AuthOptions{Proxy: p})
		cancel()
		if err == nil || time.Since(start) > 3*time.Second {
			t.Fatal("proxy did not stop", err)
		}
	}
	if err = ln.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if conn, e := ln.Accept(); e == nil {
		conn.Close()
		t.Fatal("unexpected direct connection")
	} else if !os.IsTimeout(e) {
		t.Fatal(e)
	}
}
