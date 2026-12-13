package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func stageUpload(t *testing.T, h *sftpTestHarness, key, name string, data []byte) protocol.UploadParams {
	t.Helper()
	workspace, err := h.core.SaveWorkspace(WorkspaceInput{Name: protocol.ID("upload-project"), HostIDs: []string{h.host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := fileHash([]byte(key))
	grantAccess(t, h.core, token, workspace.ID, t.TempDir())
	sum := sha256.Sum256(data)
	p := protocol.UploadParams{FileParams: protocol.FileParams{WorkspaceID: workspace.ID, ConnectionID: h.connID, Path: name, IdempotencyKey: key, Binary: true}, TotalSize: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
	response := accessRPC(h.core, token, "file.upload.init", p)
	if !response.OK {
		t.Fatal(response.Error)
	}
	p.UploadID = response.Data.(protocol.UploadView).ID
	record, err := h.core.db.Upload(p.UploadID)
	if err != nil || record.SessionHash != sessionKey(token) {
		t.Fatal("upload did not retain the authenticated RPC session", record.SessionHash, err)
	}
	for offset := int64(0); offset < int64(len(data)); {
		end := min(offset+protocol.UploadChunkBytes, int64(len(data)))
		chunk := p
		chunk.Offset = offset
		chunk.Data = data[offset:end]
		if response = accessRPC(h.core, token, "file.upload.chunk", chunk); !response.OK {
			t.Fatal(response.Error)
		}
		offset = end
	}
	return p
}

func TestStreamingUploadLargeFileAndReceipt(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires the Linux SSH/SFTP filesystem fixture; APFS provenance metadata is deliberately rejected")
	}
	h := startSFTPLoopbackWithExec(t, "auto", 2, localAgentlessExec)
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("deployment-artifact-fixture"), 850000)
	name := filepath.Join(dir, "application.bin")
	p := stageUpload(t, h, "large-deploy", name, data)
	value, err := h.core.FileUpload(context.Background(), "file.upload.commit", p, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	job := value.(protocol.Job)
	done := waitJob(t, h.core, job.ID)
	if done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" || done.FileEvidence.Transferred != int64(len(data)) {
		t.Fatalf("upload failed: %+v %+v", done, done.FileEvidence)
	}
	got, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("destination mismatch", err)
	}
	usage, err := h.core.FileBackupUsage()
	if err != nil || usage.Count != 0 {
		t.Fatal("deployment entered config backups", usage, err)
	}
	record, err := h.core.db.FileRecord(done.FileApply.ChangeID)
	if err != nil || len(record.Before) != 0 || len(record.Candidate) != 0 {
		t.Fatal("payload retained in record", err)
	}
	if record.Spec.Size <= protocol.MaxFileBytes {
		t.Fatal("fixture did not exceed prior file limit")
	}
	detail, err := h.core.Details(job.ID)
	if err != nil || detail.FileBackupMissing {
		t.Fatal("upload incorrectly reported as missing backup", err)
	}
	p.ConnectionID = "disconnected"
	again, err := h.core.FileUpload(context.Background(), "file.upload.commit", p, "test", false)
	if err != nil || again.(protocol.Job).ID != job.ID {
		t.Fatal("lost idempotent receipt", err)
	}
	// Cancellation of an accepted upload is handled by its job, never by deleting
	// payload out from under a pending/running task.
	if _, err = h.core.FileUpload(context.Background(), "file.upload.abort", p, "test", false); err == nil {
		t.Fatal("accepted upload aborted outside job lifecycle")
	}
}

func TestStreamingUploadCorruptionAndConcurrentEdit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires the Linux SSH/SFTP filesystem fixture")
	}
	for _, kind := range []string{"wrong_hash", "concurrent_edit"} {
		t.Run(kind, func(t *testing.T) {
			h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
			h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
			dir, err := filepath.EvalSymlinks(h.remoteHome)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, "target.bin")
			original := []byte("original deployment")
			if err = os.WriteFile(name, original, 0600); err != nil {
				t.Fatal(err)
			}
			data := []byte("next deployment")
			p := stageUpload(t, h, "failed-"+kind, name, data)
			if kind == "wrong_hash" {
				// Keep authenticated chunks valid but freeze a different expected digest.
				r, err := h.core.db.Upload(p.UploadID)
				if err != nil {
					t.Fatal(err)
				}
				r.View.SHA256 = hex.EncodeToString(make([]byte, 32))
				// Public protocol input is where the incorrect digest enters in production.
				// Restage this case using that digest rather than mutating ciphertext.
				if _, err = h.core.FileUpload(context.Background(), "file.upload.abort", p, "test", false); err != nil {
					t.Fatal(err)
				}
				p.IdempotencyKey += "-bad"
				p.SHA256 = r.View.SHA256
				p.UploadID = ""
				value, err := h.core.FileUpload(context.Background(), "file.upload.init", p, "test", false)
				if err != nil {
					t.Fatal(err)
				}
				p.UploadID = value.(protocol.UploadView).ID
				p.Data = data
				if _, err = h.core.FileUpload(context.Background(), "file.upload.chunk", p, "test", false); err != nil {
					t.Fatal(err)
				}
			}
			value, err := h.core.FileUpload(context.Background(), "file.upload.commit", p, "test", false)
			if err != nil {
				t.Fatal(err)
			}
			job := value.(protocol.Job)
			if job.State != "pending_approval" {
				t.Fatal(job)
			}
			if kind == "concurrent_edit" {
				original = []byte("concurrent operator update")
				if err = os.WriteFile(name, original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			done := approveFile(t, h.core, job)
			if done.State != "failed" || done.FileEvidence == nil || done.FileEvidence.State != "not_applied" {
				t.Fatalf("unsafe outcome: %+v", done)
			}
			got, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatal("failed upload changed target", err)
			}
			leftovers, err := filepath.Glob(filepath.Join(dir, ".wingsh-config-*"))
			if err != nil || len(leftovers) != 0 {
				t.Fatal("temporary files retained", leftovers, err)
			}
		})
	}
}

func TestUploadIdleDeadlineTracksProgress(t *testing.T) {
	ctx, pulse, stop := uploadContext(context.Background(), 100*time.Millisecond)
	defer stop()
	// Total duration exceeds the idle timeout, while real progress keeps moving.
	for n := int64(1); n <= 6; n++ {
		time.Sleep(25 * time.Millisecond)
		pulse("uploading", n, 6)
		if ctx.Err() != nil {
			t.Fatal("active transfer expired", context.Cause(ctx))
		}
	}
	// Repeating the same position is status polling, not progress.
	for ctx.Err() == nil {
		pulse("uploading", 6, 6)
		time.Sleep(10 * time.Millisecond)
	}
	if asError(context.Cause(ctx)).Code != "UPLOAD_STALLED" {
		t.Fatal(context.Cause(ctx))
	}
}

func TestStreamingUploadLostCommitReplyIsVerified(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires the Linux SSH/SFTP filesystem fixture")
	}
	for _, operation := range []string{"hardlink@openssh.com", "posix-rename@openssh.com"} {
		t.Run(operation, func(t *testing.T) {
			var armed, fired atomic.Bool
			h := startSFTPLoopbackWithExec(t, "auto", 2, localAgentlessExec, func(ch ssh.Channel) ssh.Channel {
				return &lostCommitReply{Channel: ch, target: operation, armed: &armed, fired: &fired}
			})
			dir, err := filepath.EvalSymlinks(h.remoteHome)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, "artifact")
			if operation == "posix-rename@openssh.com" {
				if err = os.WriteFile(name, []byte("before"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			data := []byte("confirmed deployment after lost acknowledgement")
			p := stageUpload(t, h, "lost-"+operation, name, data)
			armed.Store(true)
			value, err := h.core.FileUpload(context.Background(), "file.upload.commit", p, "test", false)
			if err != nil {
				t.Fatal(err)
			}
			done := waitJob(t, h.core, value.(protocol.Job).ID)
			if !fired.Load() || done.State != "succeeded" || done.FileEvidence.State != "applied" {
				t.Fatalf("lost response not reconciled: %+v %+v", done, done.FileEvidence)
			}
			got, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal(err)
			}
		})
	}
}

// Pause at the requested upload phase, then replay the original stdin to Python.
func interceptUploadProbe(inspect func(string)) func(string, ssh.Channel) uint32 {
	return func(command string, ch ssh.Channel) uint32 {
		if !strings.Contains(command, "python3") || !strings.Contains(command, "-I -c") {
			return localAgentlessExec(command, ch)
		}
		input, err := io.ReadAll(io.LimitReader(ch, 4096))
		if err != nil || len(input) == 4096 {
			return 1
		}
		if name, ok := bytes.CutPrefix(input, []byte("upload\x00")); ok {
			inspect(string(name))
		}
		return localAgentlessExecInput(command, ch, bytes.NewReader(input))
	}
}

func TestStreamingUploadCancelAndPermissionRevocation(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires the Linux SSH/SFTP filesystem fixture")
	}
	for _, action := range []string{"cancel", "revoke", "revoke_project"} {
		t.Run(action, func(t *testing.T) {
			reached, release := make(chan struct{}), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			var reachedOnce sync.Once
			h := startSFTPLoopbackWithExec(t, "auto", 2, interceptUploadProbe(func(name string) {
				if strings.HasPrefix(filepath.Base(name), ".wingsh-config-") {
					reachedOnce.Do(func() { close(reached) })
					<-release
				}
			}))
			dir, err := filepath.EvalSymlinks(h.remoteHome)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, "artifact")
			original := []byte("original")
			if err = os.WriteFile(name, original, 0600); err != nil {
				t.Fatal(err)
			}
			p := stageUpload(t, h, "cancel-"+action, name, bytes.Repeat([]byte("payload"), 10000))
			value, err := h.core.FileUpload(context.Background(), "file.upload.commit", p, "test", false)
			if err != nil {
				t.Fatal(err)
			}
			job := value.(protocol.Job)
			select {
			case <-reached:
			case <-time.After(5 * time.Second):
				t.Fatal("upload did not reach verification")
			}
			if action == "cancel" {
				if _, err = h.core.Cancel(job.ID, true); err != nil {
					t.Fatal(err)
				}
			} else if action == "revoke_project" {
				if err = h.core.RevokeWorkspaceAccess(p.WorkspaceID); err != nil {
					t.Fatal(err)
				}
			} else {
				h.core.mu.Lock()
				host := h.core.hostState.hosts[h.host.ID]
				host.Policy = "deny"
				h.core.hostState.hosts[host.ID] = host
				h.core.mu.Unlock()
			}
			done := waitJob(t, h.core, job.ID)
			unblock()
			want := "cancelled"
			if action != "cancel" {
				want = "failed"
			}
			if done.State != want || done.FileEvidence == nil || done.FileEvidence.State != "not_applied" {
				t.Fatalf("wrong stopped outcome: %+v", done)
			}
			got, err := os.ReadFile(name)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatal("interrupted upload modified target", err)
			}
		})
	}
}

func TestUploadPreparationAdmission(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires the Linux SSH/SFTP filesystem fixture")
	}
	for _, action := range []string{"concurrent", "abort", "cancel", "revoke_project", "deny_host"} {
		t.Run(action, func(t *testing.T) {
			reached := make(chan struct{}, 2)
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			h := startSFTPLoopbackWithExec(t, "confirm", 4, interceptUploadProbe(func(name string) {
				if filepath.Base(name) == "existing-artifact" {
					reached <- struct{}{}
					<-release
				}
			}))
			// Cleanup must release the fake server before the harness waits for it.
			t.Cleanup(unblock)
			name := filepath.Join(h.remoteHome, "existing-artifact")
			if err := os.WriteFile(name, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			p := stageUpload(t, h, "prepare-"+action, name, []byte("next artifact"))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type result struct {
				value any
				err   error
			}
			results := make(chan result, 2)
			commit := func() {
				v, err := h.core.FileUpload(ctx, "file.upload.commit", p, "test", false)
				results <- result{v, err}
			}
			go commit()
			select {
			case <-reached:
			case <-time.After(5 * time.Second):
				t.Fatal("commit did not reach remote preparation")
			}
			commits := 1
			switch action {
			case "concurrent":
				go commit()
				commits++
				other := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
				if err := h.core.db.SaveHost(other.host); err != nil {
					t.Fatal(err)
				}
				other.core.mu.Lock()
				connection := other.core.connectionState.connections[other.connID]
				other.core.mu.Unlock()
				h.core.mu.Lock()
				h.core.hostState.hosts[other.host.ID] = other.host
				h.core.connectionState.connections[other.connID] = connection
				h.core.mu.Unlock()
				operations := make(chan error, 1)
				go func() {
					params := protocol.UploadParams{FileParams: protocol.FileParams{ConnectionID: other.connID, Path: filepath.Join(other.remoteHome, "other"), IdempotencyKey: "independent-host"}, TotalSize: 3, SHA256: fileHash([]byte("new"))}
					v, err := h.core.FileUpload(context.Background(), "file.upload.init", params, "test", true)
					if err == nil {
						params.UploadID, params.Data = v.(protocol.UploadView).ID, []byte("new")
						for _, method := range []string{"file.upload.chunk", "file.upload.status", "file.upload.abort"} {
							if _, err = h.core.FileUpload(context.Background(), method, params, "test", true); err != nil {
								break
							}
						}
					}
					if err == nil {
						_, err = h.core.FileCreate(context.Background(), protocol.FileParams{ConnectionID: other.connID, Path: filepath.Join(other.remoteHome, "config"), IdempotencyKey: "independent-text", Text: "setting=value\n"}, "test", false)
					}
					operations <- err
				}()
				select {
				case err := <-operations:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("another host's file operations blocked behind the remote hash")
				}
			case "abort":
				stopped := make(chan error, 1)
				go func() {
					_, err := h.core.FileUpload(context.Background(), "file.upload.abort", p, "test", false)
					stopped <- err
				}()
				select {
				case err := <-stopped:
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("abort blocked behind the remote hash")
				}
			case "cancel":
				cancel()
			case "revoke_project":
				if err := h.core.RevokeWorkspaceAccess(p.WorkspaceID); err != nil {
					t.Fatal(err)
				}
			case "deny_host":
				h.core.mu.Lock()
				host := h.core.hostState.hosts[h.host.ID]
				host.Policy = "deny"
				h.core.hostState.hosts[host.ID] = host
				h.core.mu.Unlock()
			}
			if action != "cancel" {
				unblock()
			}
			var jobID string
			for range commits {
				select {
				case got := <-results:
					if action == "concurrent" {
						if got.err != nil {
							t.Fatal(got.err)
						}
						job := got.value.(protocol.Job)
						if jobID != "" && jobID != job.ID {
							t.Fatal("concurrent commits created different jobs")
						}
						jobID = job.ID
					} else if got.err == nil {
						t.Fatal("preparation admitted a stopped or unauthorized upload")
					} else if action == "cancel" && !errors.Is(got.err, context.Canceled) {
						t.Fatalf("unexpected cancellation error: %v", got.err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("commit did not finish or respond to cancellation")
				}
			}
			unblock()
			if action != "concurrent" {
				if _, err := h.core.db.ByKey(p.IdempotencyKey); !store.IsNotFound(err) {
					t.Fatalf("stopped preparation created a job: %v", err)
				}
				if _, err := h.core.db.FileRecord(p.UploadID); !store.IsNotFound(err) {
					t.Fatalf("stopped preparation froze metadata: %v", err)
				}
			}
			if action == "abort" {
				if _, err := h.core.db.Upload(p.UploadID); !store.IsNotFound(err) {
					t.Fatalf("preparation revived the aborted upload: %v", err)
				}
			}
		})
	}
}
