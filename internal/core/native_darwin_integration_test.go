//go:build darwin

package core

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/unix"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// Some APFS volumes attach provenance xattrs even to newly created fixtures.
// Those files must exercise the metadata rejection contract; write lifecycles
// are exercised separately on the Linux fixture with plain file metadata.
func nativeMetadataRejection(t *testing.T, err error, name, before string) bool {
	t.Helper()
	if err == nil || asError(err).Code != "CAPABILITY_UNSUPPORTED" {
		return false
	}
	count, attrErr := unix.Listxattr(name, nil)
	if attrErr != nil || count == 0 {
		return false
	}
	data, readErr := os.ReadFile(name)
	if readErr != nil || string(data) != before {
		t.Fatal("metadata rejection changed the original file", readErr)
	}
	t.Log("APFS xattrs detected: safely rejected editing; plain-metadata file lifecycle is covered on Linux")
	return true
}

// A loopback SSH/SFTP fixture runs the actual Darwin executable as the current
// user inside a temporary HOME. It never uses the user's SSH daemon or hosts.
func TestDarwinSSHIntegration(t *testing.T) {
	// Keep the historical switch working for existing developer commands.
	if os.Getenv("WINGSH_NATIVE_SSH") != "1" {
		t.Skip("set WINGSH_NATIVE_SSH=1")
	}
	home := t.TempDir()
	secret := protocol.ID("fixture")
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if string(pass) != secret {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	acceptDone := make(chan struct{})
	t.Cleanup(func() { ln.Close(); <-acceptDone; workers.Wait() })
	go func() {
		defer close(acceptDone)
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			workers.Add(1)
			go func() {
				defer workers.Done()
				conn, chans, reqs, err := ssh.NewServerConn(raw, config)
				if err != nil {
					raw.Close()
					return
				}
				defer conn.Close()
				go func() {
					for req := range reqs {
						req.Reply(true, nil)
					}
				}()
				for channel := range chans {
					if channel.ChannelType() == "direct-tcpip" {
						var target struct {
							Host       string
							Port       uint32
							Origin     string
							OriginPort uint32
						}
						if ssh.Unmarshal(channel.ExtraData(), &target) != nil || target.Host != "127.0.0.1" {
							channel.Reject(ssh.Prohibited, "fixture only permits loopback")
							continue
						}
						upstream, e := net.DialTimeout("tcp", net.JoinHostPort(target.Host, strconv.Itoa(int(target.Port))), time.Second)
						if e != nil {
							channel.Reject(ssh.ConnectionFailed, e.Error())
							continue
						}
						ch, requests, e := channel.Accept()
						if e != nil {
							upstream.Close()
							continue
						}
						go ssh.DiscardRequests(requests)
						workers.Add(1)
						go func() {
							defer workers.Done()
							defer upstream.Close()
							defer ch.Close()
							done := make(chan struct{})
							go func() {
								io.Copy(upstream, ch)
								if tcp, ok := upstream.(*net.TCPConn); ok {
									tcp.CloseWrite()
								} else {
									upstream.Close()
								}
								close(done)
							}()
							io.Copy(ch, upstream)
							ch.Close()
							upstream.Close()
							<-done
						}()
						continue
					}
					if channel.ChannelType() != "session" {
						channel.Reject(ssh.UnknownChannelType, "only session")
						continue
					}
					ch, requests, err := channel.Accept()
					if err != nil {
						continue
					}
					workers.Add(1)
					go func() {
						defer workers.Done()
						defer ch.Close()
						ptyRequested := false
						for req := range requests {
							switch req.Type {
							case "pty-req":
								ptyRequested = true
								req.Reply(true, nil)
							case "subsystem":
								var p struct{ Name string }
								if ssh.Unmarshal(req.Payload, &p) != nil || p.Name != "sftp" {
									req.Reply(false, nil)
									continue
								}
								req.Reply(true, nil)
								server, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(home))
								if err == nil {
									server.Serve()
									server.Close()
								}
								return
							case "exec", "shell":
								var p struct{ Command string }
								if req.Type == "exec" && ssh.Unmarshal(req.Payload, &p) != nil || req.Type == "shell" && !ptyRequested {
									req.Reply(false, nil)
									continue
								}
								cmd := exec.Command("/bin/sh", "-c", p.Command)
								shell := req.Type == "shell"
								if shell {
									// macOS script allocates a real controlling PTY. The
									// fixture tests input/echo/signals, not SSH resize.
									cmd = exec.Command("/usr/bin/script", "-q", "/dev/null", "/bin/sh", "-c", "stty -echo; exec /bin/sh -i")
								}
								cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "TERM=xterm-256color", "LC_ALL=en_US.UTF-8", "PS1=", "PS2="}
								cmd.Stdout = ch
								cmd.Stderr = ch.Stderr()
								stdin, err := cmd.StdinPipe()
								if err != nil {
									req.Reply(false, nil)
									return
								}
								if err = cmd.Start(); err != nil {
									req.Reply(false, nil)
									return
								}
								req.Reply(true, nil)
								go func() {
									io.Copy(stdin, ch)
									stdin.Close()
									if shell {
										// script keeps its PTY alive after pipe EOF. SSH
										// channel closure must release this fixture too.
										_ = cmd.Process.Kill()
									}
								}()
								err = cmd.Wait()
								code := uint32(0)
								if err != nil {
									code = 1
									if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() >= 0 {
										code = uint32(cmd.ProcessState.ExitCode())
									}
								}
								ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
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
	c := securityCore(t)
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	host, portText, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	currentUser, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	h, err := c.SaveHost(HostInput{Name: "isolated Darwin", Address: host, Port: port, User: currentUser.Username, Password: secret, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	opened, err := c.Open(h.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	awaitConnection(t, c, opened.ID, "awaiting_user_action")
	c.mu.Lock()
	fp := c.connectionState.connections[opened.ID].trust.Fingerprint
	c.mu.Unlock()
	opened, err = c.AcceptTrust(opened.ID, fp)
	if err != nil {
		t.Fatal(err)
	}
	v := awaitConnection(t, c, opened.ID, "ready")
	if !strings.HasPrefix(v.Platform, "darwin/") {
		t.Fatalf("platform: %+v", v)
	}

	t.Run("structured inspection", func(t *testing.T) {
		j, e := c.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("inspect"), Inspection: &protocol.InspectSpec{Kind: "disk"}}, "codex")
		if e != nil {
			t.Fatal(e)
		}
		done := waitJob(t, c, j.ID)
		if done.State != "succeeded" {
			t.Fatalf("inspection: %+v", done)
		}
	})
	t.Run("pulse", func(t *testing.T) {
		p, e := c.Pulse(context.Background(), protocol.PulseParams{ConnectionID: opened.ID}, false)
		if e != nil || p.State != "ok" || !strings.Contains(p.Text, "cpu") {
			t.Fatal(p, e)
		}
	})
	t.Run("desktop SFTP saves retain metadata and AI approval boundaries", func(t *testing.T) {
		defer func() {
			c.mu.Lock()
			target := c.hostState.hosts[h.ID]
			target.Policy = "auto"
			c.hostState.hosts[h.ID] = target
			c.mu.Unlock()
		}()
		realHome, e := filepath.EvalSymlinks(home)
		if e != nil {
			t.Fatal(e)
		}
		name := filepath.Join(realHome, "desktop-config")
		before := "before=desktop\n"
		if e = os.WriteFile(name, []byte(before), 0600); e != nil {
			t.Fatal(e)
		}
		for _, policy := range []string{"confirm", "deny"} {
			c.mu.Lock()
			target := c.hostState.hosts[h.ID]
			target.Policy = policy
			c.hostState.hosts[h.ID] = target
			c.mu.Unlock()
			p := protocol.FileParams{ConnectionID: opened.ID, Path: name, Text: "after=" + policy + "\n", ExpectedSHA256: fileHash([]byte(before)), IdempotencyKey: protocol.ID("desktop-file")}
			j, e := c.FileCreate(context.Background(), p, "desktop", true)
			if nativeMetadataRejection(t, e, name, before) {
				if j.ID != "" {
					t.Fatal("metadata rejection admitted a file job", j)
				}
				return
			}
			if e != nil || j.State == "pending_approval" {
				t.Fatal("desktop save requires AI approval", j, e)
			}
			done := waitJob(t, c, j.ID)
			if done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
				t.Fatalf("desktop apply: %+v", done)
			}
			record, e := c.db.ExecutionRecord(j.ID)
			if e != nil || !record.Execution.DesktopFile {
				t.Fatal("desktop authorization was not frozen", record, e)
			}
			b, e := os.ReadFile(name)
			info, statErr := os.Stat(name)
			if e != nil || string(b) != p.Text || statErr != nil || info.Mode().Perm() != 0600 {
				t.Fatal("content or permissions changed incorrectly", string(b), e, statErr)
			}
			reused, e := c.FileCreate(context.Background(), p, "desktop", true)
			if e != nil || !reused.Reused || reused.ID != j.ID {
				t.Fatal("save replayed", reused, e)
			}
			p.IdempotencyKey = protocol.ID("desktop-conflict")
			if _, e = c.FileCreate(context.Background(), p, "desktop", true); asError(e).Code != "FILE_CONFLICT" {
				t.Fatal("stale hash accepted", e)
			}
			rollback, e := c.FileRollback(context.Background(), protocol.FileParams{ConnectionID: opened.ID, ID: j.FileApply.ChangeID, IdempotencyKey: protocol.ID("desktop-rollback")}, "desktop", true)
			if e != nil || rollback.State == "pending_approval" {
				t.Fatal(rollback, e)
			}
			if done = waitJob(t, c, rollback.ID); done.State != "succeeded" {
				t.Fatalf("desktop rollback: %+v", done)
			}
			if b, e = os.ReadFile(name); e != nil || string(b) != before {
				t.Fatal("rollback failed", string(b), e)
			}
		}
		c.mu.Lock()
		target := c.hostState.hosts[h.ID]
		target.Policy = "confirm"
		c.hostState.hosts[h.ID] = target
		c.mu.Unlock()
		p := protocol.FileParams{ConnectionID: opened.ID, Path: name, Text: "AI candidate\n", IdempotencyKey: protocol.ID("spoofed-desktop")}
		j, e := c.FileCreate(context.Background(), p, "desktop", false)
		if e != nil || j.State != "pending_approval" {
			t.Fatal("AI caller spoof bypassed approval", j, e)
		}
		if b, e := os.ReadFile(name); e != nil || string(b) != before {
			t.Fatal("AI wrote before approval", string(b), e)
		}
		if _, e = c.Approve(j.ID, j.ExecutionDigest, false); e != nil {
			t.Fatal(e)
		}
		c.mu.Lock()
		target = c.hostState.hosts[h.ID]
		target.Policy = "auto"
		c.hostState.hosts[h.ID] = target
		c.mu.Unlock()
	})
	t.Run("file diff apply conflict rollback and upload", func(t *testing.T) {
		c.mu.Lock()
		target := c.hostState.hosts[h.ID]
		target.Policy = "confirm"
		c.hostState.hosts[h.ID] = target
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			target := c.hostState.hosts[h.ID]
			target.Policy = "auto"
			c.hostState.hosts[h.ID] = target
			c.mu.Unlock()
		}()
		realHome, e := filepath.EvalSymlinks(home)
		if e != nil {
			t.Fatal(e)
		}
		name := filepath.Join(realHome, "file-config-"+strings.Repeat("x", 140))
		if e = os.WriteFile(name, []byte("before=fixture\n"), 0600); e != nil {
			t.Fatal(e)
		}
		p := protocol.FileParams{ConnectionID: opened.ID, Path: name, Text: "after=fixture\n", IdempotencyKey: protocol.ID("file")}
		j, e := c.FileCreate(context.Background(), p, "codex", false)
		if nativeMetadataRejection(t, e, name, "before=fixture\n") {
			if j.ID != "" {
				t.Fatal("metadata rejection admitted a file job", j)
			}
			return
		}
		if e != nil || j.State != "pending_approval" || len([]rune(j.Name)) > 100 {
			t.Fatal(j, e)
		}
		d, e := c.Details(j.ID)
		if e != nil || d.FileBefore != "before=fixture\n" || d.FileAfter != p.Text {
			t.Fatal(d, e)
		}
		if _, e = c.Approve(j.ID, j.ExecutionDigest, true); e != nil {
			t.Fatal(e)
		}
		done := waitJob(t, c, j.ID)
		if done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
			t.Fatalf("file: %+v", done)
		}
		b, _ := os.ReadFile(name)
		if string(b) != p.Text {
			t.Fatal(string(b))
		}
		rollback, e := c.FileRollback(context.Background(), protocol.FileParams{ID: j.FileApply.ChangeID, ConnectionID: opened.ID, IdempotencyKey: protocol.ID("rollback")}, "codex", false)
		if e != nil || rollback.State != "pending_approval" {
			t.Fatal(rollback, e)
		}
		if _, e = c.Approve(rollback.ID, rollback.ExecutionDigest, true); e != nil {
			t.Fatal(e)
		}
		done = waitJob(t, c, rollback.ID)
		if done.State != "succeeded" {
			t.Fatalf("rollback: %+v", done)
		}
		b, _ = os.ReadFile(name)
		if string(b) != "before=fixture\n" {
			t.Fatal(string(b))
		}
		p.IdempotencyKey = protocol.ID("conflict")
		j, e = c.FileCreate(context.Background(), p, "codex", false)
		if e != nil {
			t.Fatal(e)
		}
		os.WriteFile(name, []byte("external=change\n"), 0600)
		if _, e = c.Approve(j.ID, j.ExecutionDigest, true); e != nil {
			t.Fatal(e)
		}
		done = waitJob(t, c, j.ID)
		if done.State != "failed" || done.FileEvidence == nil || done.FileEvidence.State != "not_applied" || done.Error == nil || done.Error.Code != "FILE_CONFLICT" {
			t.Fatalf("conflict: %+v", done)
		}
		content := []byte{0, 1, 2, 3, 4, 255}
		upload := protocol.UploadParams{FileParams: protocol.FileParams{ConnectionID: opened.ID, Path: filepath.Join(realHome, "binary"), IdempotencyKey: protocol.ID("upload")}, TotalSize: int64(len(content)), SHA256: fileHash(content)}
		value, e := c.FileUpload(context.Background(), "file.upload.init", upload, "codex", false)
		if e != nil {
			t.Fatal(e)
		}
		view := value.(protocol.UploadView)
		upload.UploadID = view.ID
		upload.Data = content
		if _, e = c.FileUpload(context.Background(), "file.upload.chunk", upload, "codex", false); e != nil {
			t.Fatal(e)
		}
		value, e = c.FileUpload(context.Background(), "file.upload.commit", upload, "codex", false)
		if e != nil {
			t.Fatal(e)
		}
		j = value.(protocol.Job)
		if j.State != "pending_approval" {
			t.Fatal(j)
		}
		c.Approve(j.ID, j.ExecutionDigest, true)
		done = waitJob(t, c, j.ID)
		if done.State != "succeeded" {
			t.Fatalf("upload %+v", done)
		}
	})

	t.Run("binary pages reuse one bounded snapshot", func(t *testing.T) {
		dir, e := filepath.EvalSymlinks(home)
		if e != nil {
			t.Fatal(e)
		}
		name := filepath.Join(dir, "paged-file")
		original := strings.Repeat("x", 400<<10)
		if e = os.WriteFile(name, []byte(original), 0600); e != nil {
			t.Fatal(e)
		}
		p := protocol.FileParams{ConnectionID: opened.ID, Path: name, Binary: true}
		page, e := c.FileRead(t.Context(), p, false)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(name, []byte(strings.Repeat("z", len(original))), 0600); e != nil {
			t.Fatal(e)
		}
		got := string(page.Data)
		p.ExpectedSHA256 = page.SHA256
		for page.HasMore {
			p.After = page.NextAfter
			page, e = c.FileRead(t.Context(), p, false)
			if e != nil {
				t.Fatal(e)
			}
			got += string(page.Data)
		}
		if got != original {
			t.Fatal("pagination reread changed remote bytes")
		}
	})

	t.Run("privacy forbids AI binary download", func(t *testing.T) {
		config := store.DefaultPrivacy()
		config.Mode = "rules"
		if _, err := c.SaveAppPrivacy(config); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := c.SaveAppPrivacy(store.DefaultPrivacy()); err != nil {
				t.Error(err)
			}
		}()
		realHome, err := filepath.EvalSymlinks(home)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(realHome, "privacy-file")
		if err := os.WriteFile(name, []byte("PASSWORD=fictional-file-secret\n"), 0600); err != nil {
			t.Fatal(err)
		}
		params := protocol.FileParams{ConnectionID: opened.ID, Path: name, Binary: true}
		if _, err := c.FileRead(context.Background(), params, false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
			t.Fatal("binary privacy bypass", err)
		}
		if page, err := c.FileRead(context.Background(), params, true); err != nil || len(page.Data) == 0 {
			t.Fatal("GUI binary denied", page, err)
		}
		params.Binary = false
		if page, err := c.FileRead(context.Background(), params, false); err != nil || strings.Contains(page.Text, "fictional-file-secret") || !page.Redacted {
			t.Fatal("text privacy bypass", page, err)
		}
	})

	t.Run("privacy file patch round trip", func(t *testing.T) {
		config := store.DefaultPrivacy()
		config.Mode = "rules"
		if _, err := c.SaveAppPrivacy(config); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := c.SaveAppPrivacy(store.DefaultPrivacy()); err != nil {
				t.Error(err)
			}
		}()
		realHome, err := filepath.EvalSymlinks(home)
		if err != nil {
			t.Fatal(err)
		}
		for _, ending := range []string{"\n", "\r\n"} {
			name := filepath.Join(realHome, protocol.ID("private-config"))
			original := strings.Join([]string{"color=\x1b[31mred\x1b[0m", "PASSWORD=fixture-file-password-A93", "-----BEGIN PRIVATE KEY-----", "fictional-pem-first-line", "AQ==", "-----END PRIVATE KEY-----", "PORT=8080", ""}, ending)
			if err := os.WriteFile(name, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			response := rpcPrivacy(c, "file.read", protocol.FileParams{ConnectionID: opened.ID, Path: name})
			if !response.OK {
				t.Fatal("AI file read failed", response.Error)
			}
			page := response.Data.(protocol.FilePage)
			if !page.Redacted || strings.Contains(page.Text, "fixture-file-password-A93") || strings.Contains(page.Text, "fictional-pem-") || strings.Count(page.Text, "\n") != strings.Count(original, "\n") || strings.Count(page.Text, "\r") != strings.Count(original, "\r") {
				t.Fatal("AI file read exposed secrets or changed line structure", page)
			}
			lines := strings.Split(strings.TrimSuffix(page.Text, "\n"), "\n")
			patch := fmt.Sprintf("@@ -1,%d +1,%d @@\n", len(lines), len(lines))
			for _, line := range lines {
				if line == "PORT=8080" || line == "PORT=8080\r" {
					patch += "-" + line + "\n+" + strings.Replace(line, "8080", "9090", 1) + "\n"
				} else {
					patch += " " + line + "\n"
				}
			}
			response = rpcPrivacy(c, "file.change.create", protocol.FileParams{ConnectionID: opened.ID, Path: page.Path, Patch: patch, ExpectedSHA256: page.SHA256, IdempotencyKey: protocol.ID("private-patch")})
			if !response.OK && nativeMetadataRejection(t, response.Error, name, original) {
				return
			}
			if !response.OK {
				t.Fatal("AI patch failed", response.Error)
			}
			job := response.Data.(protocol.Job)
			if job.State != "pending_approval" {
				t.Fatal("privacy patch bypassed approval", job)
			}
			if before, err := os.ReadFile(name); err != nil || string(before) != original {
				t.Fatal("file changed before approval", err)
			}
			if _, err := c.Approve(job.ID, job.ExecutionDigest, true); err != nil {
				t.Fatal(err)
			}
			if done := waitJob(t, c, job.ID); done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
				t.Fatal("approved privacy patch did not apply", done)
			}
			got, err := os.ReadFile(name)
			info, statErr := os.Stat(name)
			if err != nil || string(got) != strings.Replace(original, "PORT=8080", "PORT=9090", 1) || statErr != nil || info.Mode().Perm() != 0600 {
				t.Fatal("applied patch changed unrelated bytes or permissions", err, statErr)
			}
			const ordinary = "if (a == b) ok=true; AQ== g= k=\n"
			echo, err := c.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("after-private-patch"), Script: "printf '%s\\n' 'if (a == b) ok=true; AQ== g= k='"}, "test")
			if err != nil {
				t.Fatal(err)
			}
			if done := waitJob(t, c, echo.ID); done.State != "succeeded" {
				t.Fatal("post-patch command failed", done)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				page, err := c.Output(protocol.ListParams{ID: echo.ID}, false)
				if err != nil {
					t.Fatal(err)
				}
				if !page.Preparing && (page.Log == nil || !page.Log.Pending && page.Log.State != "recording") {
					if outputText(page) != ordinary {
						t.Fatal("PEM patch polluted later AI output", outputText(page))
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("post-patch output archive did not commit", page)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	})

	t.Run("terminal history lifecycle over SSH", func(t *testing.T) {
		terminal, err := c.TerminalOpen(protocol.TerminalParams{ConnectionID: opened.ID, Columns: 80, Rows: 12}, true)
		if err != nil {
			t.Fatal(err)
		}
		awaitTerminal(t, c, terminal.ID)
		// A nonzero shell exit is an execution outcome, not missing output evidence.
		if err = c.TerminalWrite(protocol.TerminalParams{ID: terminal.ID, Data: []byte("printf 'HISTORY_SESSION_中文\\n'; exit 7\n")}, true); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(8 * time.Second)
		for {
			c.mu.Lock()
			closed := c.terminalState.terminals[terminal.ID].view.State == "closed"
			c.mu.Unlock()
			if closed {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("PTY did not close")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err = c.db.FlushOutput(); err != nil {
			t.Fatal(err)
		}
		if err = c.TerminalForget(terminal.ID); err != nil {
			t.Fatal(err)
		}
		replay, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.ID}, true)
		if err != nil || replay.Log == nil || replay.Log.State != "complete" || replay.Terminal.State != "closed" || !strings.Contains(strings.Join(replay.Screen.Lines, "\n"), "HISTORY_SESSION_中文") {
			t.Fatalf("SSH terminal history: %+v %v", replay, err)
		}
		if replay.Terminal.Error == nil {
			t.Fatal("nonzero exit outcome was lost")
		}
	})
	for _, cancelJob := range []bool{false, true} {
		script := "printf 'Darwin 中文'; printf err >&2"
		if cancelJob {
			script = "sleep 1"
		}
		j, err := c.Start(protocol.StartParams{Name: "原生任务验证", ConnectionID: opened.ID, IdempotencyKey: protocol.ID("key"), Script: script}, "codex")
		if err != nil {
			t.Fatal(err)
		}
		if cancelJob {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			for {
				c.mu.Lock()
				started := c.jobState.tasks[j.ID].job.Started
				changed := c.changed
				c.mu.Unlock()
				if started {
					break
				}
				select {
				case <-changed:
				case <-ctx.Done():
					t.Fatal("Darwin task did not start")
				}
			}
			cancel()
			if _, err = c.Cancel(j.ID, false); err != nil {
				t.Fatal(err)
			}
		}
		done := waitJob(t, c, j.ID)
		want := "succeeded"
		if cancelJob {
			want = "unknown"
		}
		if j.Name != "原生任务验证" || done.Name != j.Name || done.State != want || done.ExecEvidence == nil || done.ExecEvidence.Supervisor != "ssh" || done.ExecEvidence.ProcessTreeCleared != nil {
			data, _ := json.Marshal(done)
			t.Fatalf("Darwin result: %s", data)
		}
		if cancelJob && (done.TerminationReason != "user" || done.RemoteExitCode != nil) {
			t.Fatal("cancelled SSH command claimed a remote exit", done)
		}
		if !cancelJob && (done.RemoteExitCode == nil || *done.RemoteExitCode != 0) {
			t.Fatal("natural SSH exit code missing", done)
		}
	}
	// Round-trip opaque aliases over real SSH/SFTP and stdin execution.
	// All values and directories are synthetic and confined to this fixture HOME.
	t.Run("privacy alias execution", func(t *testing.T) {
		// Task completion and asynchronous log commitment are separate states.
		// Wait only on the explicit pending/preparing contract; real errors fail now.
		readCompleteOutput := func(id string, gui bool) protocol.OutputPage {
			t.Helper()
			deadline := time.Now().Add(5 * time.Second)
			for {
				page, err := c.Output(protocol.ListParams{ID: id}, gui)
				if err != nil {
					t.Fatal(err)
				}
				if !page.Preparing && (page.Log == nil || !page.Log.Pending && page.Log.State != "recording") {
					return page
				}
				if time.Now().After(deadline) {
					t.Fatal("output archive did not commit", page)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}

		privateDir := "fixture-private-project"
		if err := os.Mkdir(filepath.Join(home, privateDir), 0700); err != nil {
			t.Fatal(err)
		}
		privacy := store.DefaultPrivacy()
		privacy.Mode = "rules"
		privacy.Network = true
		privacy.CustomTerms = []string{privateDir}
		if _, err := c.SaveAppPrivacy(privacy); err != nil {
			t.Fatal(err)
		}
		initial, err := c.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("privacy"), Script: "printf '%s\\n' '10.44.55.66' '" + privateDir + "'"}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if done := waitJob(t, c, initial.ID); done.State != "succeeded" {
			t.Fatal(done)
		}
		page := readCompleteOutput(initial.ID, false)
		aliases := strings.Split(strings.TrimSpace(outputText(page)), "\n")
		if len(aliases) != 2 || strings.Contains(outputText(page), privateDir) || strings.Contains(outputText(page), "10.44.55.66") {
			t.Fatal("output not protected", page)
		}
		p := protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("privacy"), Script: "printf '%s\\n' \"$VALUE\"; pwd", Cwd: filepath.Join(home, aliases[1]), Env: map[string]string{"VALUE": aliases[0]}}
		job, err := c.Start(p, "test")
		if err != nil {
			t.Fatal(err)
		}
		if done := waitJob(t, c, job.ID); done.State != "succeeded" {
			t.Fatal(done)
		}
		gui := readCompleteOutput(job.ID, true)
		if !strings.Contains(outputText(gui), "10.44.55.66") || !strings.Contains(outputText(gui), privateDir) {
			t.Fatal("SSH did not execute real values", gui, err)
		}
		ai := readCompleteOutput(job.ID, false)
		if strings.Contains(outputText(ai), privateDir) || strings.Contains(outputText(ai), "10.44.55.66") {
			t.Fatal("restored value leaked", ai, err)
		}
		if again, err := c.Start(p, "test"); err != nil || !again.Reused || again.ID != job.ID {
			t.Fatal("idempotency failed", again, err)
		}
		detail, err := c.Details(job.ID)
		if err != nil || detail.RestoredAliases != 2 || detail.Execution.Cwd != filepath.Join(home, privateDir) {
			t.Fatal("real approval mismatch", detail, err)
		}
		if _, err := c.SaveAppPrivacy(store.DefaultPrivacy()); err != nil {
			t.Fatal(err)
		}
	})
	if os.Getenv("WINGSH_CONVERSION_EXECUTION") == "1" {
		// E36: exercise metacharacters only in the fixture's temporary HOME.
		// Environment values are data; shell-source substitutions must not
		// silently turn the same opaque alias into an additional command.
		t.Run("conversion shell semantics E36", func(t *testing.T) {
			for _, name := range []string{"dollar", "backtick", "single-quote", "double-quote", "semicolon"} {
				for _, channel := range []string{"env", "script"} {
					t.Run(name+"/"+channel, func(t *testing.T) {
						sentinel := filepath.Join(home, "sentinel-"+name+"-"+channel)
						var payload, template string
						switch name {
						case "dollar":
							payload = "$(printf FICTIONAL>" + sentinel + ")"
							template = "printf '%s\\n' \"ALIAS\""
						case "backtick":
							payload = "`printf FICTIONAL>" + sentinel + "`"
							template = "printf '%s\\n' \"ALIAS\""
						case "single-quote":
							payload = "x';printf FICTIONAL>" + sentinel + ";printf '"
							template = "printf '%s\\n' 'ALIAS'"
						case "double-quote":
							payload = "x\";printf FICTIONAL>" + sentinel + ";printf \""
							template = "printf '%s\\n' \"ALIAS\""
						case "semicolon":
							payload = "x;printf FICTIONAL>" + sentinel + ";printf x"
							template = "printf '%s\\n' ALIAS"
						}
						config := store.DefaultPrivacy()
						config.Mode, config.CustomTerms = "rules", []string{payload}
						if _, err := c.SaveAppPrivacy(config); err != nil {
							t.Fatal(err)
						}
						seed, err := c.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("seed"), Script: "printf '%s\\n' \"$VALUE\"", Env: map[string]string{"VALUE": payload}}, "test")
						if err != nil {
							t.Fatal(err)
						}
						if done := waitJob(t, c, seed.ID); done.State != "succeeded" {
							t.Fatal(done)
						}
						page, err := c.Output(protocol.ListParams{ID: seed.ID}, false)
						if err != nil {
							t.Fatal(err)
						}
						alias := strings.TrimSpace(outputText(page))
						if !strings.HasPrefix(alias, "sx-") || strings.ContainsAny(alias, " \n\r") {
							t.Fatal("did not obtain a single complete alias", alias)
						}
						p := protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("execute"), Script: strings.ReplaceAll(template, "ALIAS", alias)}
						if channel == "env" {
							p.Script = "printf '%s\\n' \"$VALUE\""
							p.Env = map[string]string{"VALUE": alias}
						}
						j, err := c.Start(p, "test")
						if err != nil {
							if channel != "script" || asError(err).Code != "REDACTION_ALIAS_UNSAFE_CONTEXT" {
								t.Fatal(err)
							}
							if _, statErr := os.Stat(sentinel); !os.IsNotExist(statErr) {
								t.Fatalf("rejected script has side effect: %v", statErr)
							}
							t.Logf("E36 %s/%s rejected safely: %s", name, channel, asError(err).Code)
							return
						}
						if done := waitJob(t, c, j.ID); done.State != "succeeded" {
							t.Errorf("execution failed: %+v", done)
						}
						gui, err := c.Output(protocol.ListParams{ID: j.ID}, true)
						if err != nil {
							t.Fatal(err)
						}
						if outputText(gui) != payload+"\n" {
							t.Errorf("opaque reference changed argument bytes: got %q want %q", outputText(gui), payload+"\n")
						}
						if _, err := os.Stat(sentinel); err == nil {
							t.Errorf("E36 unexpected additional command executed: sentinel created (%s/%s)", name, channel)
						} else if !os.IsNotExist(err) {
							t.Fatal(err)
						}
						ai, err := c.Output(protocol.ListParams{ID: j.ID}, false)
						if err != nil {
							t.Fatal(err)
						}
						if strings.Contains(outputText(ai), payload) {
							t.Error("restored synthetic value leaked back to AI")
						}
						t.Logf("E36 name=%s channel=%s job_id=%s", name, channel, j.ID)
					})
				}
			}
			if _, err := c.SaveAppPrivacy(store.DefaultPrivacy()); err != nil {
				t.Fatal(err)
			}
		})
		t.Run("conversion CLI over IPC SSH and PTY", func(t *testing.T) {
			testConversionCLI(t, c, opened.ID, h.ID, home)
		})
	}
	// Exercise the approval grant through real SSH, durable completion, archive
	// and purge. This fixture is isolated from the running desktop process.
	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := c.SetApprovalGrant(h.ID, 15)
	if err != nil {
		t.Fatal(err)
	}
	params := protocol.StartParams{ConnectionID: opened.ID, Name: "临时授权集成验证", IdempotencyKey: protocol.ID("grant-key"), Script: "printf grant-ok"}
	granted, err := c.Start(params, "codex")
	if err != nil || granted.ApprovalGrantID != grant.ID {
		t.Fatalf("grant not used: %+v %v", granted, err)
	}
	completed := waitJob(t, c, granted.ID)
	if completed.State != "succeeded" {
		t.Fatalf("grant execution failed: %+v", completed)
	}
	if err = c.RevokeApprovalGrant(h.ID); err != nil {
		t.Fatal(err)
	}
	// History changes require the execution worker to finish after its durable commit.
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		busy := c.jobState.tasks[granted.ID].busy
		c.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("execution worker did not settle")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err = c.ChangeHistory(granted.ID, true, false); err != nil {
		t.Fatal(err)
	}
	if err = c.ChangeHistory(granted.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Start(params, "codex"); err == nil || asError(err).Code != "JOB_PURGED" {
		t.Fatal("purged native task replayed", err)
	}
	for _, dir := range []string{filepath.Join(home, ".cache", "wingsh"), filepath.Join(home, "Library", "Caches", "wingsh")} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("unexpected remote deployment directory", dir, err)
		}
	}

}
