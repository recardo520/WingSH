package core

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"wingsh/internal/protocol"
	"wingsh/internal/sftptransfer"
	"wingsh/internal/sshconn"
)

const sftpTestChunkSize = 256 << 10

type sftpTestHarness struct {
	execLog    func() []string
	core       *Core
	host       protocol.Host
	connID     string
	remote     *sshconn.Connection
	remoteHome string
	localDir   string
	closeSrv   func()
}

func startSFTPLoopback(t *testing.T, policy string, budget int) *sftpTestHarness {
	return startSFTPLoopbackWithExec(t, policy, budget, nil)
}

func startSFTPLoopbackWithExec(t *testing.T, policy string, budget int, execute func(string, ssh.Channel) uint32, sftpChannel ...func(ssh.Channel) ssh.Channel) *sftpTestHarness {
	t.Helper()
	remoteHome := t.TempDir()
	localDir := t.TempDir()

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

	var commandsMu sync.Mutex
	var commands []string
	var wg sync.WaitGroup
	var srvConnsMu sync.Mutex
	var srvConns []*ssh.ServerConn
	closeSrv := sync.OnceFunc(func() {
		_ = ln.Close()
		srvConnsMu.Lock()
		conns := append([]*ssh.ServerConn(nil), srvConns...)
		srvConnsMu.Unlock()
		for _, sc := range conns {
			_ = sc.Close()
		}
		wg.Wait()
	})
	t.Cleanup(closeSrv)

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
				srvConnsMu.Lock()
				srvConns = append(srvConns, sc)
				srvConnsMu.Unlock()
				defer sc.Close()
				go func() {
					for req := range reqs {
						_ = req.Reply(true, nil)
					}
				}()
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
								var payload struct{ Cmd string }
								_ = ssh.Unmarshal(req.Payload, &payload)
								commandsMu.Lock()
								commands = append(commands, payload.Cmd)
								commandsMu.Unlock()
								_ = req.Reply(true, nil)
								code := uint32(0)
								if strings.Contains(payload.Cmd, "SSH DESK_LOCALE") {
									_, _ = fmt.Fprintf(ch, "%s\x00tester\nLinux x86_64\nC.UTF-8\nSSH DESK_LOCALE=ok\n", remoteHome)
								} else if execute != nil {
									code = execute(payload.Cmd, ch)
								} else if strings.HasPrefix(payload.Cmd, "/usr/bin/systemd-run") {
									code = 127
								} else {
									_, _ = io.Copy(io.Discard, ch)
									_, _ = ch.Write([]byte("healthy"))
								}
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
								return
							case "subsystem":
								var payload struct{ Name string }
								_ = ssh.Unmarshal(req.Payload, &payload)
								if payload.Name != "sftp" {
									_ = req.Reply(false, nil)
									return
								}
								_ = req.Reply(true, nil)
								transport := ch
								if len(sftpChannel) > 0 {
									transport = sftpChannel[0](ch)
								}
								srv, err := sftp.NewServer(transport, sftp.WithServerWorkingDirectory(remoteHome))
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

	hostAddr, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	pubKey := signer.PublicKey()
	trustedKey := base64.StdEncoding.EncodeToString(pubKey.Marshal())
	fingerprint := ssh.FingerprintSHA256(pubKey)

	c := securityCore(t)
	h, err := c.SaveHost(HostInput{
		Name:    "sftp-loopback",
		Address: hostAddr,
		Port:    port,
		User:    "tester",
		Policy:  policy,
		SSH:     &protocol.SSHSettings{ChannelBudget: budget},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.TrustedKey = trustedKey
	h.Fingerprint = fingerprint
	if err := c.db.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.hostState.hosts[h.ID] = h
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	remote, err := sshconn.DialWithOptions(ctx, h, sshconn.AuthOptions{})
	if err != nil {
		t.Fatalf("dial loopback ssh: %v", err)
	}
	t.Cleanup(func() { remote.Close() })

	connID := protocol.ID("conn")
	_, connCancel := context.WithCancel(c.ctx)
	c.mu.Lock()
	c.connectionState.connections[connID] = &liveConnection{
		view: protocol.Connection{
			ID:        connID,
			HostID:    h.ID,
			State:     "ready",
			Platform:  remote.Platform,
			CreatedAt: time.Now().UTC(),
		},
		conn:   remote,
		cancel: connCancel,
	}
	c.mu.Unlock()

	return &sftpTestHarness{
		execLog: func() []string {
			commandsMu.Lock()
			defer commandsMu.Unlock()
			return append([]string(nil), commands...)
		},
		core:       c,
		host:       h,
		connID:     connID,
		remote:     remote,
		remoteHome: remoteHome,
		localDir:   localDir,
		closeSrv:   closeSrv,
	}
}

func waitTransferState(t *testing.T, c *Core, hostID, transferID string, want ...string) protocol.SFTPTransferView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		snap := c.SFTPTransfers(hostID)
		for _, item := range snap.Items {
			if item.ID != transferID {
				continue
			}
			for _, w := range want {
				if item.State == w {
					return item
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	snap := c.SFTPTransfers(hostID)
	t.Fatalf("transfer %s did not reach %v; snapshot=%+v", transferID, want, snap.Items)
	return protocol.SFTPTransferView{}
}

func TestSFTPListSingleEntryOpsAndAIIsolation(t *testing.T) {
	// Use policy "deny" to verify desktop SFTP works on AI-denied hosts while AI IPC cannot reach it.
	h := startSFTPLoopback(t, "deny", 6)
	ctx := context.Background()

	// AI IPC must never expose SFTP endpoints.
	for _, method := range []string{"sftp.list", "sftp.upload", "sftp.download", "sftp.remove", "sftp.mkdir"} {
		resp := h.core.RPC(ctx, protocol.Request{
			ProtocolVersion: protocol.Version,
			RequestID:       protocol.ID("req"),
			Caller:          "codex",
			Method:          method,
		})
		if resp.OK || resp.Error == nil || resp.Error.Code != "CAPABILITY_UNSUPPORTED" {
			t.Fatalf("AI RPC admitted SFTP method %s: %+v", method, resp)
		}
	}

	// Seed files, subdir, valid symlink, broken symlink.
	if err := os.WriteFile(filepath.Join(h.remoteHome, "hello.txt"), []byte("hello"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(h.remoteHome, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.remoteHome, "sub", "child.txt"), []byte("child"), 0644); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(h.remoteHome, "hello.txt"), filepath.Join(h.remoteHome, "link-ok")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(h.remoteHome, "missing-target"), filepath.Join(h.remoteHome, "link-broken")); err != nil {
			t.Fatal(err)
		}
	}

	home, err := h.core.SFTPHome(ctx, h.connID)
	if err != nil || home != h.remoteHome {
		t.Fatalf("SFTPHome = %q, %v (want %q)", home, err, h.remoteHome)
	}
	listed, err := h.core.SFTPList(ctx, protocol.SFTPListParams{ConnectionID: h.connID})
	if err != nil || listed.Path != h.remoteHome {
		t.Fatalf("SFTPList failed: %+v, %v", listed, err)
	}
	byName := map[string]protocol.SFTPEntry{}
	for _, e := range listed.Entries {
		byName[e.Name] = e
	}
	if byName["hello.txt"].Type != "file" || byName["sub"].Type != "dir" {
		t.Fatalf("unexpected entries: %+v", byName)
	}
	if runtime.GOOS != "windows" {
		if byName["link-ok"].Type != "symlink" || byName["link-ok"].TargetType != "file" {
			t.Fatalf("expected valid symlink metadata, got %+v", byName["link-ok"])
		}
		if byName["link-broken"].Type != "symlink" || byName["link-broken"].TargetType != "broken" {
			t.Fatalf("expected broken symlink metadata, got %+v", byName["link-broken"])
		}
	}

	// Mkdir, conflict mkdir, rename (no overwrite), chmod (reject special bits & symlink).
	newDir := path.Join(h.remoteHome, "empty-dir")
	if err := h.core.SFTPMkdir(ctx, protocol.SFTPMkdirParams{ConnectionID: h.connID, Path: newDir}); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}
	if err := h.core.SFTPMkdir(ctx, protocol.SFTPMkdirParams{ConnectionID: h.connID, Path: newDir}); err == nil {
		t.Fatal("duplicate mkdir succeeded")
	}
	if err := h.core.SFTPRename(ctx, protocol.SFTPRenameParams{
		ConnectionID: h.connID,
		OldPath:      path.Join(h.remoteHome, "hello.txt"),
		NewPath:      newDir,
	}); err == nil {
		t.Fatal("rename onto existing target succeeded")
	}
	renamed := path.Join(h.remoteHome, "hello-renamed.txt")
	if err := h.core.SFTPRename(ctx, protocol.SFTPRenameParams{
		ConnectionID: h.connID,
		OldPath:      path.Join(h.remoteHome, "hello.txt"),
		NewPath:      renamed,
	}); err != nil {
		t.Fatalf("rename failed: %v", err)
	}
	if err := h.core.SFTPChmod(ctx, protocol.SFTPChmodParams{
		ConnectionID: h.connID,
		Path:         renamed,
		Mode:         04755,
	}); err == nil {
		t.Fatal("chmod accepted setuid special bit")
	}
	if err := h.core.SFTPChmod(ctx, protocol.SFTPChmodParams{
		ConnectionID: h.connID,
		Path:         renamed,
		Mode:         0600,
	}); err != nil {
		t.Fatalf("chmod 0600 failed: %v", err)
	}

	// Remove non-empty dir must be rejected; empty dir & symlink remove cleanly without deleting target.
	if err := h.core.SFTPRemove(ctx, protocol.SFTPRemoveParams{
		ConnectionID: h.connID,
		Path:         path.Join(h.remoteHome, "sub"),
	}); err == nil {
		t.Fatal("non-empty directory was removed by a non-recursive operation")
	}
	if err := h.core.SFTPRemove(ctx, protocol.SFTPRemoveParams{
		ConnectionID: h.connID,
		Path:         newDir,
	}); err != nil {
		t.Fatalf("empty dir removal failed: %v", err)
	}
	if runtime.GOOS != "windows" {
		targetFile := filepath.Join(h.remoteHome, "keep.txt")
		linkFile := filepath.Join(h.remoteHome, "keep-link")
		if err := os.WriteFile(targetFile, []byte("keep"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(targetFile, linkFile); err != nil {
			t.Fatal(err)
		}
		if err := h.core.SFTPRemove(ctx, protocol.SFTPRemoveParams{ConnectionID: h.connID, Path: linkFile}); err != nil {
			t.Fatalf("symlink remove failed: %v", err)
		}
		if _, err := os.Stat(targetFile); err != nil {
			t.Fatalf("removing symlink deleted its target: %v", err)
		}
	}
}

func TestSFTPCancelPreservesOtherChannelsAndCleansTemp(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 6)

	// Seed an existing remote file to verify canceling an overwrite leaves it untouched.
	remoteTarget := filepath.Join(h.remoteHome, "payload.bin")
	origContent := []byte("original-precious-data")
	if err := os.WriteFile(remoteTarget, origContent, 0600); err != nil {
		t.Fatal(err)
	}
	localSrc := filepath.Join(h.localDir, "payload.bin")
	big := bytes.Repeat([]byte("A"), 2*sftpTestChunkSize+1234)
	if err := os.WriteFile(localSrc, big, 0644); err != nil {
		t.Fatal(err)
	}

	paused := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.OnChunkHook = func(_ protocol.SFTPTransferView, n int64) error {
			if n > 0 {
				once.Do(func() { close(paused) })
				<-release
			}
			return nil
		}
	})

	tr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      localSrc,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-paused

	// Cancel transfer mid-flight and unblock the hook.
	if _, err := h.core.SFTPCancelTransfer(tr.ID); err != nil {
		t.Fatal(err)
	}
	close(release)

	final := waitTransferState(t, h.core, h.host.ID, tr.ID, "canceled", "completed", "failed")
	if final.State != "canceled" {
		t.Fatalf("expected canceled, got %+v", final)
	}

	// Verify original remote file is untouched and no .wingsh-up-*.tmp remains.
	got, err := os.ReadFile(remoteTarget)
	if err != nil || !bytes.Equal(got, origContent) {
		t.Fatalf("original file damaged after canceled upload: %q %v", got, err)
	}
	entries, _ := os.ReadDir(h.remoteHome)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".wingsh-up-") {
			t.Fatalf("leftover remote temp file after cancel: %s", e.Name())
		}
	}

	// Verify both ordinary exec channel and SFTP remain healthy!
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := h.remote.Fixed(ctx, "check", 1024)
	if err != nil || string(out) != "healthy" || !h.remote.Alive() {
		t.Fatalf("ordinary channel damaged after transfer cancel: %q %v", out, err)
	}
	if err := h.remote.WithOrdinarySFTP(ctx, false, func(f *sftp.Client) error {
		_, e := f.Lstat(remoteTarget)
		return e
	}); err != nil {
		t.Fatalf("SFTP damaged after transfer cancel: %v", err)
	}

	// Also verify canceling a mid-flight download cleans local .part temp file.
	remoteBig := filepath.Join(h.remoteHome, "download.bin")
	if err := os.WriteFile(remoteBig, big, 0644); err != nil {
		t.Fatal(err)
	}
	localDst := filepath.Join(h.localDir, "download.bin")
	dlPaused := make(chan struct{})
	dlRelease := make(chan struct{})
	var dlOnce sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.OnChunkHook = func(_ protocol.SFTPTransferView, n int64) error {
			if n > 0 {
				dlOnce.Do(func() { close(dlPaused) })
				<-dlRelease
			}
			return nil
		}
	})
	dlTr, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteBig,
		LocalPath:      localDst,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-dlPaused
	if _, err := h.core.SFTPCancelTransfer(dlTr.ID); err != nil {
		t.Fatal(err)
	}
	close(dlRelease)
	dlFinal := waitTransferState(t, h.core, h.host.ID, dlTr.ID, "canceled", "completed", "failed")
	if dlFinal.State != "canceled" {
		t.Fatalf("expected download canceled, got %+v", dlFinal)
	}
	if _, err := os.Lstat(localDst); !os.IsNotExist(err) {
		t.Fatalf("canceled download created target file: %v", err)
	}
	localEntries, _ := os.ReadDir(h.localDir)
	for _, e := range localEntries {
		if strings.HasPrefix(e.Name(), ".wingsh-dl-") {
			t.Fatalf("leftover local .part temp file after cancel: %s", e.Name())
		}
	}
}

func TestSFTPBudgetSchedulingAndReservedSFTPIsolation(t *testing.T) {
	// Budget = 2 -> 1 reserved sftpGate + 1 ordinary channel -> max 1 concurrent transfer.
	h := startSFTPLoopback(t, "confirm", 2)

	src1 := filepath.Join(h.localDir, "one.bin")
	src2 := filepath.Join(h.localDir, "two.bin")
	data := bytes.Repeat([]byte("X"), sftpTestChunkSize+10)
	if err := os.WriteFile(src1, data, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src2, data, 0644); err != nil {
		t.Fatal(err)
	}

	started1 := make(chan struct{})
	release1 := make(chan struct{})
	var running atomic.Int32
	var maxObserved atomic.Int32
	var firstOnce sync.Once

	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.OnChunkHook = func(tr protocol.SFTPTransferView, _ int64) error {
			cur := running.Add(1)
			defer running.Add(-1)
			for {
				prev := maxObserved.Load()
				if cur <= prev || maxObserved.CompareAndSwap(prev, cur) {
					break
				}
			}
			if tr.FileName == "one.bin" {
				firstOnce.Do(func() { close(started1) })
				<-release1
			}
			return nil
		}
	})

	t1, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      src1,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started1

	t2, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      src2,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	if t2.State != "queued" {
		t.Fatalf("with budget=2, second transfer should remain queued while first runs, got %s", t2.State)
	}

	// While transfer 1 holds the sole ordinary channel, the reserved control slot must remain unblocked!
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := h.remote.ControlFixed(ctx, "check", 1024); err != nil || string(out) != "healthy" {
		t.Fatalf("reserved control slot blocked during active desktop transfer: %q %v", out, err)
	}

	close(release1)
	waitTransferState(t, h.core, h.host.ID, t1.ID, "completed")
	waitTransferState(t, h.core, h.host.ID, t2.ID, "completed")
	if maxObserved.Load() > 1 {
		t.Fatalf("budget=2 exceeded max 1 concurrent transfer: observed %d", maxObserved.Load())
	}
}

func TestSFTPOverwriteProtocolsNonAtomicAndConcurrentConflict(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 6)

	// 1. Atomic overwrite preserves existing remote permissions (0600).
	target := filepath.Join(h.remoteHome, "secret.conf")
	if err := os.WriteFile(target, []byte("old-secret"), 0600); err != nil {
		t.Fatal(err)
	}
	localNew := filepath.Join(h.localDir, "secret.conf")
	if err := os.WriteFile(localNew, []byte("new-secret-v2"), 0644); err != nil {
		t.Fatal(err)
	}

	// Upload with policy "ask" must detect conflict & release channel.
	tr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      localNew,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitTransferState(t, h.core, h.host.ID, tr.ID, "awaiting_conflict")
	if waiting.Conflict == nil || waiting.Conflict.Kind != "exists" {
		t.Fatalf("expected exists conflict, got %+v", waiting)
	}

	// Verify channel slot was released during awaiting_conflict.
	h.core.mu.Lock()
	runningCount := h.core.sftpState.RunningCountLocked(h.connID)
	h.core.mu.Unlock()
	if runningCount != 0 {
		t.Fatalf("expected 0 running slots while awaiting_conflict, got %d", runningCount)
	}

	// Stale version conflict resolve must be rejected.
	if _, err := h.core.SFTPResolveConflict(protocol.SFTPResolveConflictParams{
		TransferID: waiting.ID,
		Version:    waiting.Version + 99,
		Action:     "overwrite",
	}); err == nil {
		t.Fatal("stale version conflict resolution succeeded")
	}

	// Resolve overwrite -> atomic PosixRename, preserves 0600 mode.
	if _, err := h.core.SFTPResolveConflict(protocol.SFTPResolveConflictParams{
		TransferID: waiting.ID,
		Version:    waiting.Version,
		Action:     "overwrite",
	}); err != nil {
		t.Fatal(err)
	}
	waitTransferState(t, h.core, h.host.ID, tr.ID, "completed")
	gotBytes, _ := os.ReadFile(target)
	if string(gotBytes) != "new-secret-v2" {
		t.Fatalf("overwrite content mismatch: %q", gotBytes)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(target)
		if info.Mode().Perm() != 0600 {
			t.Fatalf("expected preserved mode 0600, got %04o", info.Mode().Perm())
		}
	}

	// 2. Failure before commit leaves original file 100% intact and cleans temp file.
	if err := os.WriteFile(localNew, []byte("corrupted-attempt"), 0644); err != nil {
		t.Fatal(err)
	}
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(_ protocol.SFTPTransferView, _ *sftp.Client) error {
			return errors.New("injected pre-commit failure")
		}
	})
	failTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      localNew,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitTransferState(t, h.core, h.host.ID, failTr.ID, "failed", "completed")
	if failed.State != "failed" {
		t.Fatalf("expected failed, got %+v", failed)
	}
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.BeforeCommitHook = nil })
	gotBytes, _ = os.ReadFile(target)
	if string(gotBytes) != "new-secret-v2" {
		t.Fatalf("pre-commit failure damaged original file: %q", gotBytes)
	}

	// 3. Server without posix-rename@openssh.com must NOT silently truncate; requires explicit confirmation.
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.DisablePosixRename = true })
	if err := os.WriteFile(localNew, []byte("non-atomic-v3"), 0644); err != nil {
		t.Fatal(err)
	}
	naTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      localNew,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	naWait := waitTransferState(t, h.core, h.host.ID, naTr.ID, "awaiting_conflict")
	if naWait.Conflict == nil || naWait.Conflict.Kind != "non_atomic_overwrite" || naWait.Conflict.SupportsPosixRename {
		t.Fatalf("expected non_atomic_overwrite conflict, got %+v", naWait)
	}
	// Plain "overwrite" must be rejected for non_atomic_overwrite.
	if _, err := h.core.SFTPResolveConflict(protocol.SFTPResolveConflictParams{
		TransferID: naWait.ID,
		Version:    naWait.Version,
		Action:     "overwrite",
	}); err == nil {
		t.Fatal("plain overwrite accepted when non_atomic_overwrite required")
	}
	// Original file still intact while waiting.
	gotBytes, _ = os.ReadFile(target)
	if string(gotBytes) != "new-secret-v2" {
		t.Fatalf("original file changed before non-atomic confirmation: %q", gotBytes)
	}
	// Explicitly approve non-atomic overwrite.
	if _, err := h.core.SFTPResolveConflict(protocol.SFTPResolveConflictParams{
		TransferID: naWait.ID,
		Version:    naWait.Version,
		Action:     "overwrite_non_atomic",
	}); err != nil {
		t.Fatal(err)
	}
	waitTransferState(t, h.core, h.host.ID, naTr.ID, "completed")
	gotBytes, _ = os.ReadFile(target)
	if string(gotBytes) != "non-atomic-v3" {
		t.Fatalf("non-atomic overwrite mismatch: %q", gotBytes)
	}
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.DisablePosixRename = false })

	// 4. TOCTOU race protection for skip & rename: file appears concurrently right before commit!
	raceSrc := filepath.Join(h.localDir, "race.txt")
	if err := os.WriteFile(raceSrc, []byte("from-upload"), 0644); err != nil {
		t.Fatal(err)
	}
	raceTarget := filepath.Join(h.remoteHome, "race.txt")

	// 4a. skip must NOT overwrite concurrently appearing file.
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(_ protocol.SFTPTransferView, _ *sftp.Client) error {
			return os.WriteFile(raceTarget, []byte("concurrent-winner"), 0644)
		}
	})
	skipTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      raceSrc,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	skipFinal := waitTransferState(t, h.core, h.host.ID, skipTr.ID, "skipped", "completed", "failed")
	if skipFinal.State != "skipped" {
		t.Fatalf("expected skipped on concurrent target creation, got %+v", skipFinal)
	}
	gotBytes, _ = os.ReadFile(raceTarget)
	if string(gotBytes) != "concurrent-winner" {
		t.Fatalf("skip clobbered concurrently created file: %q", gotBytes)
	}

	// 4b. rename must pick "race (1).txt" without clobbering "race.txt".
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.BeforeCommitHook = nil })
	renameTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      raceSrc,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "rename",
	})
	if err != nil {
		t.Fatal(err)
	}
	renameFinal := waitTransferState(t, h.core, h.host.ID, renameTr.ID, "completed", "failed")
	if renameFinal.State != "completed" || renameFinal.FileName != "race (1).txt" {
		t.Fatalf("expected renamed completion to 'race (1).txt', got %+v", renameFinal)
	}
	gotOrig, _ := os.ReadFile(raceTarget)
	gotRenamed, _ := os.ReadFile(filepath.Join(h.remoteHome, "race (1).txt"))
	if string(gotOrig) != "concurrent-winner" || string(gotRenamed) != "from-upload" {
		t.Fatalf("rename damaged files: orig=%q renamed=%q", gotOrig, gotRenamed)
	}

	// 4c. Download TOCTOU race with skip: local file appears before commit -> must not clobber!
	localRaceDst := filepath.Join(h.localDir, "dl-race.txt")
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(_ protocol.SFTPTransferView, _ *sftp.Client) error {
			return os.WriteFile(localRaceDst, []byte("local-concurrent"), 0644)
		}
	})
	dlSkip, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID:   h.connID,
		RemotePath:     raceTarget,
		LocalPath:      localRaceDst,
		ConflictPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	dlSkipFinal := waitTransferState(t, h.core, h.host.ID, dlSkip.ID, "skipped", "completed", "failed")
	if dlSkipFinal.State != "skipped" {
		t.Fatalf("expected local download skipped on race, got %+v", dlSkipFinal)
	}
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.BeforeCommitHook = nil })
	gotLocal, _ := os.ReadFile(localRaceDst)
	if string(gotLocal) != "local-concurrent" {
		t.Fatalf("download skip clobbered concurrent local file: %q", gotLocal)
	}
}

func TestSFTPShutdownNotificationCanReenterCore(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 6)
	if err := os.WriteFile(filepath.Join(h.remoteHome, "reenter.txt"), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(h.localDir, "reenter.txt")
	if err := os.WriteFile(src, []byte("after"), 0600); err != nil {
		t.Fatal(err)
	}
	tr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{ConnectionID: h.connID, LocalPath: src, RemoteDir: h.remoteHome, ConflictPolicy: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	waitTransferState(t, h.core, h.host.ID, tr.ID, "awaiting_conflict")
	var callbackMu sync.Mutex
	callbacks := 0
	blocked := false
	h.core.SetSFTPTransferSink(func(_ protocol.SFTPTransferEvent) {
		done := make(chan struct{})
		go func() {
			h.core.ActiveCount()
			h.core.ConnectionSummaries(h.host.ID)
			close(done)
		}()
		// Bound the callback itself so a lock regression reports failure instead
		// of leaving Close and test cleanup waiting on one another indefinitely.
		select {
		case <-done:
			callbackMu.Lock()
			callbacks++
			callbackMu.Unlock()
		case <-time.After(2 * time.Second):
			callbackMu.Lock()
			blocked = true
			callbackMu.Unlock()
		}
	})
	if err := h.core.Close(); err != nil {
		t.Fatal(err)
	}
	callbackMu.Lock()
	defer callbackMu.Unlock()
	if blocked || callbacks == 0 {
		t.Fatalf("shutdown notification could not reenter: blocked=%v callbacks=%d", blocked, callbacks)
	}
}

func TestSFTPLifecycleActiveCountCloseConnectionTrustAndExit(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 6)

	// Create existing file so upload enters awaiting_conflict.
	remoteTarget := filepath.Join(h.remoteHome, "life.txt")
	if err := os.WriteFile(remoteTarget, []byte("existing"), 0644); err != nil {
		t.Fatal(err)
	}
	localSrc := filepath.Join(h.localDir, "life.txt")
	if err := os.WriteFile(localSrc, []byte("updated"), 0644); err != nil {
		t.Fatal(err)
	}

	tr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      localSrc,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitTransferState(t, h.core, h.host.ID, tr.ID, "awaiting_conflict")

	// While awaiting_conflict: ActiveCount > 0, CloseConnection & DeleteHost blocked!
	if got := h.core.ActiveCount(); got < 1 {
		t.Fatalf("ActiveCount must include awaiting_conflict transfers, got %d", got)
	}
	if _, err := h.core.CloseConnection(h.connID, true); err == nil {
		t.Fatal("CloseConnection succeeded while transfer was awaiting_conflict")
	}
	if err := h.core.DeleteHost(h.host.ID); err == nil {
		t.Fatal("DeleteHost succeeded while transfer was awaiting_conflict")
	}

	// Simulate trust key change -> awaiting_conflict transfer must be invalidated to failed.
	h.core.mu.Lock()
	hostCopy := h.core.hostState.hosts[h.host.ID]
	hostCopy.TrustedKey = "changed-trusted-key"
	h.core.hostState.hosts[h.host.ID] = hostCopy
	events := h.core.sftpState.InvalidateHostTrustLocked(h.host.ID, "主机密钥已变化，文件传输已中止")
	h.core.mu.Unlock()
	if len(events) == 0 {
		t.Fatal("expected trust invalidation event")
	}
	failed := waitTransferState(t, h.core, h.host.ID, tr.ID, "failed")
	if failed.Error == nil || failed.Error.Code != "CONNECTION_UNAVAILABLE" {
		t.Fatalf("expected CONNECTION_UNAVAILABLE after trust change, got %+v", failed)
	}

	// Restore trust key and test Core.Close() cleanly cancels running download & cleans .part file.
	h.core.mu.Lock()
	hostCopy.TrustedKey = h.host.TrustedKey
	h.core.hostState.hosts[h.host.ID] = hostCopy
	h.core.mu.Unlock()

	remoteBig := filepath.Join(h.remoteHome, "exit.bin")
	big := bytes.Repeat([]byte("Z"), 2*sftpTestChunkSize)
	if err := os.WriteFile(remoteBig, big, 0644); err != nil {
		t.Fatal(err)
	}
	localExitDst := filepath.Join(h.localDir, "exit.bin")
	paused := make(chan struct{})
	var pOnce sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.OnChunkHook = func(_ protocol.SFTPTransferView, n int64) error {
			if n > 0 {
				pOnce.Do(func() { close(paused) })
				// Block until canceled by Core.Close() -> session close or context cancel.
				time.Sleep(5 * time.Second)
			}
			return nil
		}
	})
	exitTr, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteBig,
		LocalPath:      localExitDst,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-paused

	if err := h.core.Close(); err != nil {
		t.Fatalf("Core.Close() failed with active transfer: %v", err)
	}
	if h.core.ActiveCount() != 0 {
		t.Fatalf("ActiveCount after Core.Close() = %d, want 0", h.core.ActiveCount())
	}
	snap := h.core.SFTPTransfers(h.host.ID)
	foundExit := false
	for _, item := range snap.Items {
		if item.ID == exitTr.ID {
			foundExit = true
			if item.State != "canceled" {
				t.Fatalf("expected canceled after Core.Close(), got %+v", item)
			}
		}
	}
	if !foundExit {
		t.Fatal("exit transfer missing from snapshot")
	}
	localEntries, _ := os.ReadDir(h.localDir)
	for _, e := range localEntries {
		if strings.HasPrefix(e.Name(), ".wingsh-dl-") {
			t.Fatalf("Core.Close() left behind .part file: %s", e.Name())
		}
	}
}

func TestSFTPExactWhitespacePathsNotTrimmed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("trailing space filenames are invalid on Windows")
	}
	h := startSFTPLoopback(t, "confirm", 6)
	ctx := context.Background()

	// Seed victim and "victim " (trailing space), plus chmod & rename & dir variants.
	victim := filepath.Join(h.remoteHome, "victim")
	victimSpace := filepath.Join(h.remoteHome, "victim ")
	if err := os.WriteFile(victim, []byte("keep-victim"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victimSpace, []byte("delete-me"), 0644); err != nil {
		t.Fatal(err)
	}

	chmodClean := filepath.Join(h.remoteHome, "modefile")
	chmodSpace := filepath.Join(h.remoteHome, "modefile ")
	if err := os.WriteFile(chmodClean, []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chmodSpace, []byte("b"), 0644); err != nil {
		t.Fatal(err)
	}

	renClean := filepath.Join(h.remoteHome, "ren")
	renSpace := filepath.Join(h.remoteHome, "ren ")
	if err := os.WriteFile(renClean, []byte("keep-ren"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(renSpace, []byte("move-ren-space"), 0644); err != nil {
		t.Fatal(err)
	}

	dirSpace := filepath.Join(h.remoteHome, "dir ")
	if err := os.Mkdir(dirSpace, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirSpace, "inside.txt"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}

	// Delete "victim " must delete ONLY "victim ", never "victim".
	if err := h.core.SFTPRemove(ctx, protocol.SFTPRemoveParams{
		ConnectionID: h.connID,
		Path:         victimSpace,
	}); err != nil {
		t.Fatalf("remove trailing-space file failed: %v", err)
	}
	if got, err := os.ReadFile(victim); err != nil || string(got) != "keep-victim" {
		t.Fatalf("victim was damaged or deleted: %q %v", got, err)
	}
	if _, err := os.Lstat(victimSpace); !os.IsNotExist(err) {
		t.Fatalf("victim (trailing space) still exists: %v", err)
	}

	// Chmod on "modefile " must leave "modefile" untouched.
	if err := h.core.SFTPChmod(ctx, protocol.SFTPChmodParams{
		ConnectionID: h.connID,
		Path:         chmodSpace,
		Mode:         0600,
	}); err != nil {
		t.Fatalf("chmod trailing-space file failed: %v", err)
	}
	infoClean, _ := os.Stat(chmodClean)
	infoSpace, _ := os.Stat(chmodSpace)
	if infoClean.Mode().Perm() != 0644 || infoSpace.Mode().Perm() != 0600 {
		t.Fatalf("chmod targeted wrong file: clean=%04o space=%04o", infoClean.Mode().Perm(), infoSpace.Mode().Perm())
	}

	// Rename "ren " -> "ren-moved " must leave "ren" untouched.
	renMovedSpace := filepath.Join(h.remoteHome, "ren-moved ")
	if err := h.core.SFTPRename(ctx, protocol.SFTPRenameParams{
		ConnectionID: h.connID,
		OldPath:      renSpace,
		NewPath:      renMovedSpace,
	}); err != nil {
		t.Fatalf("rename trailing-space file failed: %v", err)
	}
	if got, err := os.ReadFile(renClean); err != nil || string(got) != "keep-ren" {
		t.Fatalf("ren was affected by rename of 'ren ': %q %v", got, err)
	}
	if got, err := os.ReadFile(renMovedSpace); err != nil || string(got) != "move-ren-space" {
		t.Fatalf("renamed trailing-space file missing: %q %v", got, err)
	}

	// List "dir " must list its exact contents.
	listed, err := h.core.SFTPList(ctx, protocol.SFTPListParams{
		ConnectionID: h.connID,
		Path:         dirSpace,
	})
	if err != nil || listed.Path != dirSpace || len(listed.Entries) != 1 || listed.Entries[0].Name != "inside.txt" {
		t.Fatalf("list trailing-space dir failed: %+v %v", listed, err)
	}

	// Upload into "dir " with trailing-space filename and download it back.
	localSrc := filepath.Join(h.localDir, "up ")
	if err := os.WriteFile(localSrc, []byte("spaced-payload"), 0600); err != nil {
		t.Fatal(err)
	}
	upTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID: h.connID,
		LocalPath:    localSrc,
		RemoteDir:    dirSpace,
	})
	if err != nil {
		t.Fatalf("upload with trailing-space dir/name failed: %v", err)
	}
	waitTransferState(t, h.core, h.host.ID, upTr.ID, "completed")
	if got, err := os.ReadFile(filepath.Join(dirSpace, "up ")); err != nil || string(got) != "spaced-payload" {
		t.Fatalf("uploaded trailing-space file missing: %q %v", got, err)
	}

	localDst := filepath.Join(h.localDir, "dl ")
	dlTr, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID: h.connID,
		RemotePath:   filepath.Join(dirSpace, "up "),
		LocalPath:    localDst,
	})
	if err != nil {
		t.Fatalf("download with trailing-space path failed: %v", err)
	}
	waitTransferState(t, h.core, h.host.ID, dlTr.ID, "completed")
	if got, err := os.ReadFile(localDst); err != nil || string(got) != "spaced-payload" {
		t.Fatalf("downloaded trailing-space file missing: %q %v", got, err)
	}
}

func TestSFTPNewFilePreservesRestrictivePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits test")
	}

	h := startSFTPLoopback(t, "confirm", 6)

	cases := []struct {
		name     string
		srcMode  os.FileMode
		wantMode os.FileMode
	}{
		{name: "key-0600", srcMode: 0600, wantMode: 0600},
		{name: "script-0700", srcMode: 0700, wantMode: 0700},
		{name: "group-0640", srcMode: 0640, wantMode: 0640},
		{name: "world-0777", srcMode: 0777, wantMode: 0755},
	}

	for _, tc := range cases {
		// Upload new file
		localSrc := filepath.Join(h.localDir, "up-"+tc.name)
		if err := os.WriteFile(localSrc, []byte("secret"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(localSrc, tc.srcMode); err != nil {
			t.Fatal(err)
		}
		upTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
			ConnectionID: h.connID,
			LocalPath:    localSrc,
			RemoteDir:    h.remoteHome,
		})
		if err != nil {
			t.Fatalf("upload %s: %v", tc.name, err)
		}
		waitTransferState(t, h.core, h.host.ID, upTr.ID, "completed")
		rinfo, err := os.Stat(filepath.Join(h.remoteHome, "up-"+tc.name))
		if err != nil {
			t.Fatal(err)
		}
		if rinfo.Mode().Perm() != tc.wantMode {
			t.Fatalf("upload %s widened/wrong perm: got %04o want %04o", tc.name, rinfo.Mode().Perm(), tc.wantMode)
		}

		// Download new file
		remoteSrc := filepath.Join(h.remoteHome, "dl-"+tc.name)
		if err := os.WriteFile(remoteSrc, []byte("secret-remote"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(remoteSrc, tc.srcMode); err != nil {
			t.Fatal(err)
		}
		localDst := filepath.Join(h.localDir, "dl-"+tc.name)
		dlTr, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
			ConnectionID: h.connID,
			RemotePath:   remoteSrc,
			LocalPath:    localDst,
		})
		if err != nil {
			t.Fatalf("download %s: %v", tc.name, err)
		}
		waitTransferState(t, h.core, h.host.ID, dlTr.ID, "completed")
		linfo, err := os.Stat(localDst)
		if err != nil {
			t.Fatal(err)
		}
		if linfo.Mode().Perm() != tc.wantMode {
			t.Fatalf("download %s widened/wrong perm: got %04o want %04o", tc.name, linfo.Mode().Perm(), tc.wantMode)
		}
	}
}

func TestSFTPConcurrentOverwritePreservesPermissionsOrFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits test")
	}
	for _, tc := range []struct {
		name      string
		direction string
		policy    string
	}{
		{name: "atomic_upload", direction: "upload", policy: "overwrite"},
		{name: "non_atomic_upload", direction: "upload", policy: "overwrite_non_atomic"},
		{name: "download", direction: "download", policy: "overwrite"},
	} {
		for _, failChmod := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/chmod_failure=%t", tc.name, failChmod), func(t *testing.T) {
				h := startSFTPLoopback(t, "confirm", 6)
				h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.DisablePosixRename = tc.policy == "overwrite_non_atomic" })
				srcDir, dstDir := h.localDir, h.remoteHome
				tmpPrefix := ".wingsh-up-"
				if tc.direction == "download" {
					srcDir, dstDir = h.remoteHome, h.localDir
					tmpPrefix = ".wingsh-dl-"
				}
				srcPath := filepath.Join(srcDir, "concurrent.conf")
				targetPath := filepath.Join(dstDir, "concurrent.conf")
				if err := os.WriteFile(srcPath, []byte("incoming-content"), 0644); err != nil {
					t.Fatal(err)
				}
				if tc.policy == "overwrite_non_atomic" {
					// Non-atomic overwrite must be approved through conflict resolution.
					if err := os.WriteFile(targetPath, []byte("initial-conflict"), 0600); err != nil {
						t.Fatal(err)
					}
				}

				h.core.sftpState.Configure(func(o *sftptransfer.Options) {
					o.BeforeCommitHook = func(_ protocol.SFTPTransferView, _ *sftp.Client) error {
						if err := os.WriteFile(targetPath, []byte("concurrent-original"), 0600); err != nil {
							return err
						}
						if !failChmod {
							return nil
						}
						entries, err := os.ReadDir(dstDir)
						if err != nil {
							return err
						}
						for _, entry := range entries {
							if !strings.HasPrefix(entry.Name(), tmpPrefix) {
								continue
							}
							tmpPath := filepath.Join(dstDir, entry.Name())
							if err := os.Remove(tmpPath); err != nil {
								return err
							}
							// A dangling link makes the real Chmod fail while rename/remove
							// would still succeed, exposing an ignored permission error.
							return os.Symlink(filepath.Join(dstDir, "missing-chmod-target"), tmpPath)
						}
						return errors.New("transfer temporary file not found")
					}
				})

				var tr protocol.SFTPTransferView
				var err error
				if tc.direction == "upload" {
					tr, err = h.core.SFTPUpload(protocol.SFTPUploadParams{
						ConnectionID: h.connID, LocalPath: srcPath,
						RemoteDir: h.remoteHome, ConflictPolicy: "overwrite",
					})
				} else {
					tr, err = h.core.SFTPDownload(protocol.SFTPDownloadParams{
						ConnectionID: h.connID, RemotePath: srcPath,
						LocalPath: targetPath, ConflictPolicy: tc.policy,
					})
				}
				if err != nil {
					t.Fatal(err)
				}
				if tc.policy == "overwrite_non_atomic" {
					waiting := waitTransferState(t, h.core, h.host.ID, tr.ID, "awaiting_conflict", "failed")
					if waiting.Conflict == nil || waiting.Conflict.Kind != "non_atomic_overwrite" {
						t.Fatalf("expected non-atomic overwrite confirmation, got %+v", waiting)
					}
					if err := os.Remove(targetPath); err != nil {
						t.Fatal(err)
					}
					if _, err := h.core.SFTPResolveConflict(protocol.SFTPResolveConflictParams{
						TransferID: tr.ID, Version: waiting.Version, Action: "overwrite_non_atomic",
					}); err != nil {
						t.Fatal(err)
					}
				}
				final := waitTransferState(t, h.core, h.host.ID, tr.ID, "completed", "failed")
				wantState, wantContent := "completed", "incoming-content"
				if failChmod {
					wantState, wantContent = "failed", "concurrent-original"
				}
				if final.State != wantState {
					t.Fatalf("expected %s, got %+v", wantState, final)
				}
				if failChmod && (final.Error == nil || !strings.Contains(final.Error.Message, "权限失败")) {
					t.Fatalf("expected permission preservation error, got %+v", final.Error)
				}
				if got, err := os.ReadFile(targetPath); err != nil || string(got) != wantContent {
					t.Fatalf("target content: got %q err=%v, want %q", got, err, wantContent)
				}
				info, err := os.Lstat(targetPath)
				if err != nil {
					t.Fatal(err)
				}
				if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
					t.Fatalf("target must remain a regular 0600 file, got %v", info.Mode())
				}
				entries, err := os.ReadDir(dstDir)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), tmpPrefix) {
						t.Fatalf("temporary file leaked: %s", entry.Name())
					}
				}
			})
		}
	}
}

func TestSFTPLocalNoClobberDoesNotDegradeToUnsafeRename(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 6)

	remoteSrc := filepath.Join(h.remoteHome, "nocl.txt")
	if err := os.WriteFile(remoteSrc, []byte("from-remote"), 0644); err != nil {
		t.Fatal(err)
	}

	// Part A: os.Link unsupported -> uses OS atomic no-clobber rename; concurrent target still protected!
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.LocalLinkFn = func(_, _ string) error { return syscall.ENOTSUP } })
	dstAtomic := filepath.Join(h.localDir, "atomic.txt")
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(_ protocol.SFTPTransferView, _ *sftp.Client) error {
			return os.WriteFile(dstAtomic, []byte("local-winner"), 0600)
		}
	})
	trSkip, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteSrc,
		LocalPath:      dstAtomic,
		ConflictPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	skipRes := waitTransferState(t, h.core, h.host.ID, trSkip.ID, "skipped", "completed", "failed")
	if skipRes.State != "skipped" {
		t.Fatalf("expected skipped via platform atomic no-clobber, got %+v", skipRes)
	}
	if got, _ := os.ReadFile(dstAtomic); string(got) != "local-winner" {
		t.Fatalf("atomic no-clobber clobbered existing local file: %q", got)
	}

	// Part B: BOTH os.Link and platform atomic no-clobber unsupported -> MUST fail explicitly, NEVER fall back to os.Rename!
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.LocalNoClobberFn = func(_, _ string) (bool, error) { return false, syscall.ENOTSUP }
	})
	dstUnsafe := filepath.Join(h.localDir, "unsafe.txt")
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(_ protocol.SFTPTransferView, _ *sftp.Client) error {
			return os.WriteFile(dstUnsafe, []byte("must-survive"), 0600)
		}
	})
	trFail, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteSrc,
		LocalPath:      dstUnsafe,
		ConflictPolicy: "skip",
	})
	if err != nil {
		t.Fatal(err)
	}
	failRes := waitTransferState(t, h.core, h.host.ID, trFail.ID, "failed", "completed", "skipped")
	if failRes.State != "failed" || failRes.Error == nil || failRes.Error.Code != "CAPABILITY_UNSUPPORTED" {
		t.Fatalf("expected CAPABILITY_UNSUPPORTED when atomic no-clobber unavailable, got %+v", failRes)
	}
	if got, _ := os.ReadFile(dstUnsafe); string(got) != "must-survive" {
		t.Fatalf("fallback clobbered existing file: %q", got)
	}
	// Verify no .part temp file leaked.
	entries, _ := os.ReadDir(h.localDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".wingsh-dl-") {
			t.Fatalf("leaked .part file after CAPABILITY_UNSUPPORTED failure: %s", e.Name())
		}
	}
}

func TestSFTPCancelAtCommitBoundaryCoordinatesDeterministically(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 6)

	// 1. Download: cancel accepted in before-commit hook must NOT overwrite original file and must end canceled.
	remoteSrc := filepath.Join(h.remoteHome, "dl-commit.txt")
	if err := os.WriteFile(remoteSrc, []byte("remote-new-content"), 0644); err != nil {
		t.Fatal(err)
	}
	localTarget := filepath.Join(h.localDir, "dl-commit.txt")
	if err := os.WriteFile(localTarget, []byte("local-original"), 0600); err != nil {
		t.Fatal(err)
	}
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(tr protocol.SFTPTransferView, _ *sftp.Client) error {
			v, err := h.core.SFTPCancelTransfer(tr.ID)
			if err != nil || v.State != "canceling" {
				t.Errorf("expected cancel accepted as canceling before commit, got %+v err=%v", v, err)
			}
			return nil
		}
	})
	dlTr, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteSrc,
		LocalPath:      localTarget,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	dlFinal := waitTransferState(t, h.core, h.host.ID, dlTr.ID, "canceled", "completed", "failed")
	if dlFinal.State != "canceled" {
		t.Fatalf("accepted cancel before download commit must end canceled, got %+v", dlFinal)
	}
	if got, _ := os.ReadFile(localTarget); string(got) != "local-original" {
		t.Fatalf("accepted cancel still overwrote local target: %q", got)
	}
	localEntries, _ := os.ReadDir(h.localDir)
	for _, e := range localEntries {
		if strings.HasPrefix(e.Name(), ".wingsh-dl-") {
			t.Fatalf("leaked .part temp file after pre-commit cancel: %s", e.Name())
		}
	}

	// 2. Upload: cancel accepted in before-commit hook must NOT overwrite remote file and must end canceled.
	localUploadSrc := filepath.Join(h.localDir, "up-commit.txt")
	if err := os.WriteFile(localUploadSrc, []byte("upload-new-content"), 0644); err != nil {
		t.Fatal(err)
	}
	remoteTarget := filepath.Join(h.remoteHome, "up-commit.txt")
	if err := os.WriteFile(remoteTarget, []byte("remote-original"), 0600); err != nil {
		t.Fatal(err)
	}
	upTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      localUploadSrc,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	upFinal := waitTransferState(t, h.core, h.host.ID, upTr.ID, "canceled", "completed", "failed")
	if upFinal.State != "canceled" {
		t.Fatalf("accepted cancel before upload commit must end canceled, got %+v", upFinal)
	}
	if got, _ := os.ReadFile(remoteTarget); string(got) != "remote-original" {
		t.Fatalf("accepted cancel still overwrote remote target: %q", got)
	}
	remoteEntries, _ := os.ReadDir(h.remoteHome)
	for _, e := range remoteEntries {
		if strings.HasPrefix(e.Name(), ".wingsh-up-") {
			t.Fatalf("leaked remote .tmp file after pre-commit cancel: %s", e.Name())
		}
	}

	// 3. Cancel attempted AFTER commit critical point is entered must be rejected with RESOURCE_BUSY, and transfer completes cleanly.
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.BeforeCommitHook = nil })
	var cancelErrAfterCommit error
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.AfterCommitEnter = func(tr protocol.SFTPTransferView) {
			_, cancelErrAfterCommit = h.core.SFTPCancelTransfer(tr.ID)
		}
	})
	dlCommitTr, err := h.core.SFTPDownload(protocol.SFTPDownloadParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteSrc,
		LocalPath:      localTarget,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	dlCommitFinal := waitTransferState(t, h.core, h.host.ID, dlCommitTr.ID, "completed", "canceled", "failed")
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.AfterCommitEnter = nil })
	if dlCommitFinal.State != "completed" {
		t.Fatalf("transfer past commit point should complete, got %+v", dlCommitFinal)
	}
	var protoErr *protocol.Error
	if !errors.As(cancelErrAfterCommit, &protoErr) || protoErr.Code != "RESOURCE_BUSY" {
		t.Fatalf("expected RESOURCE_BUSY rejecting cancel after commit entered, got %v", cancelErrAfterCommit)
	}
	if got, _ := os.ReadFile(localTarget); string(got) != "remote-new-content" {
		t.Fatalf("committed download content mismatch: %q", got)
	}
}
