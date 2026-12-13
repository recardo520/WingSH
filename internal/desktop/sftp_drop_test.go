package desktop

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/crypto/ssh"
	"wingsh/internal/core"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func setupDropTestEnv(t *testing.T) (*Service, *core.Core, protocol.Host, string, string) {
	t.Helper()
	remoteHome := t.TempDir()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	srvCfg := &ssh.ServerConfig{NoClientAuth: true}
	srvCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	t.Cleanup(func() { _ = ln.Close(); wg.Wait() })
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				sc, chans, reqs, err := ssh.NewServerConn(raw, srvCfg)
				if err != nil {
					_ = raw.Close()
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, chReqs, err := nc.Accept()
					if err != nil {
						continue
					}
					wg.Add(1)
					go func() {
						defer wg.Done()
						defer ch.Close()
						for req := range chReqs {
							switch req.Type {
							case "exec":
								_ = req.Reply(true, nil)
								_, _ = fmt.Fprintf(ch, "%s\x00tester\nLinux x86_64\nC.UTF-8\nSSH DESK_LOCALE=ok\n", remoteHome)
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
								return
							case "subsystem":
								_ = req.Reply(true, nil)
								srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(remoteHome))
								if err != nil {
									return
								}
								_ = srv.Serve()
								_ = srv.Close()
								return
							default:
								_ = req.Reply(false, nil)
							}
						}
					}()
				}
			}()
		}
	}()

	cipher, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir(), cipher)
	if err != nil {
		t.Fatal(err)
	}
	c, err := core.New(db, nil, nil)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); db.Close() })

	hostAddr, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	pub := signer.PublicKey()
	h, err := c.SaveHost(core.HostInput{
		Name:     "drop-host-A",
		Address:  hostAddr,
		Port:     port,
		User:     "tester",
		Policy:   "confirm",
		Password: "pw",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.TrustedKey = base64.StdEncoding.EncodeToString(pub.Marshal())
	h.Fingerprint = ssh.FingerprintSHA256(pub)
	if err := db.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	// Reload via Open -> AcceptTrust or reconnect through SaveHost + Connect.
	// SaveHost preserves TrustedKey when address/port unchanged.
	if _, err := c.SaveHost(core.HostInput{
		ID:       h.ID,
		Name:     h.Name,
		Address:  h.Address,
		Port:     h.Port,
		User:     h.User,
		Policy:   h.Policy,
		Password: "pw",
	}); err != nil {
		t.Fatal(err)
	}
	svc := New(c)
	conn, err := svc.Connect(h.ID, "pw")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := c.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range snap.Connections {
			if item.ID == conn.ID && item.State == "awaiting_user_action" {
				conn, err = svc.AcceptTrust(conn.ID, h.Fingerprint)
				if err != nil {
					t.Fatal(err)
				}
			}
			if item.ID == conn.ID && item.State == "ready" {
				return svc, c, h, conn.ID, remoteHome
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("connection %s did not reach ready", conn.ID)
	return nil, nil, protocol.Host{}, "", ""
}

func TestHandleWindowFilesDroppedTargetFreezingAndFiltering(t *testing.T) {
	svc, c, hostA, connA, remoteHome := setupDropTestEnv(t)

	localDir := t.TempDir()
	localFile := filepath.Join(localDir, "hello.txt")
	if err := os.WriteFile(localFile, []byte("from-drop"), 0600); err != nil {
		t.Fatal(err)
	}
	localFolder := filepath.Join(localDir, "folder")
	if err := os.MkdirAll(localFolder, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localFolder, "nested.txt"), []byte("nested"), 0644); err != nil {
		t.Fatal(err)
	}
	localFiles := []string{localFile, localFolder}
	if runtime.GOOS != "windows" {
		linkPath := filepath.Join(localDir, "skip-link")
		if err := os.Symlink(localFile, linkPath); err != nil {
			t.Fatal(err)
		}
		localFiles = append(localFiles, linkPath)
	}

	var emitted []protocol.SFTPDropBatch
	svc.dropSink = func(b protocol.SFTPDropBatch) { emitted = append(emitted, b) }

	// 1. Drops on non-SFTP targets (terminal, modal, nil details) MUST be ignored.
	if _, ok := HandleWindowFilesDropped(svc, "main", localFiles, nil); ok {
		t.Fatal("nil drop details should be ignored")
	}
	if _, ok := HandleWindowFilesDropped(svc, "main", localFiles, &application.DropTargetDetails{
		Attributes: map[string]string{"data-file-drop-target": "terminal"},
	}); ok {
		t.Fatal("terminal drop should be ignored")
	}
	if _, ok := HandleWindowFilesDropped(svc, "main", localFiles, &application.DropTargetDetails{
		Attributes: map[string]string{
			"data-file-drop-target":   "sftp-dir",
			"data-sftp-host-id":       "wrong-host",
			"data-sftp-connection-id": connA,
			"data-sftp-remote-dir":    remoteHome,
		},
	}); ok {
		t.Fatal("mismatched host/connection drop should be ignored")
	}

	// 2. Valid drop onto hostA freezes exact (window, hostA, connA, remoteSubDir).
	remoteSub := filepath.Join(remoteHome, "target-sub")
	if err := os.MkdirAll(remoteSub, 0755); err != nil {
		t.Fatal(err)
	}
	batch, ok := HandleWindowFilesDropped(svc, "main", localFiles, &application.DropTargetDetails{
		Attributes: map[string]string{
			"data-file-drop-target":   "sftp-dir",
			"data-sftp-host-id":       hostA.ID,
			"data-sftp-connection-id": connA,
			"data-sftp-remote-dir":    remoteSub,
		},
	})
	if !ok || len(emitted) != 1 {
		t.Fatalf("expected valid drop accepted and emitted, ok=%v emitted=%d", ok, len(emitted))
	}
	if batch.HostID != hostA.ID || batch.ConnectionID != connA || batch.RemoteDir != remoteSub {
		t.Fatalf("frozen drop target mismatch: %+v", batch)
	}
	if runtime.GOOS != "windows" {
		foundSkipLink := false
		for _, item := range batch.Items {
			if item.Name == "skip-link" && !item.Supported && item.Kind == "symlink" {
				foundSkipLink = true
			}
		}
		if !foundSkipLink {
			t.Fatalf("expected symlink marked unsupported in drop batch: %+v", batch.Items)
		}
	}

	// 3. Commit drop uploads strictly into frozen remoteSub; second commit fails NOT_FOUND.
	res, err := svc.SFTPCommitDrop(batch.DropID, "overwrite")
	if err != nil || len(res.Transfers) != 2 || len(res.Errors) != 0 {
		t.Fatalf("SFTPCommitDrop failed: res=%+v err=%v", res, err)
	}
	if _, err := svc.SFTPCommitDrop(batch.DropID, "overwrite"); err == nil {
		t.Fatal("reusing consumed dropID succeeded")
	}

	// Wait for both file and directory uploads to complete into remoteSub.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		snap := c.SFTPTransfers(hostA.ID)
		completed := 0
		for _, tr := range snap.Items {
			if tr.State == "completed" {
				completed++
			}
		}
		if completed == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got, err := os.ReadFile(filepath.Join(remoteSub, "hello.txt")); err != nil || string(got) != "from-drop" {
		t.Fatalf("dropped file did not land in frozen remoteSub: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(remoteSub, "folder", "nested.txt")); err != nil || string(got) != "nested" {
		t.Fatalf("dropped folder did not land in frozen remoteSub: %q %v", got, err)
	}

	// Ensure unused import context check stays clean via SFTPHome call.
	if home, err := c.SFTPHome(context.Background(), connA); err != nil || !strings.HasPrefix(remoteSub, home) {
		t.Fatalf("SFTPHome check failed: %q %v", home, err)
	}
}
