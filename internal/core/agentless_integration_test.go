package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

// Executes the fixed SSH requests against a local shell while retaining a real
// SSH transport and real SFTP server. Only test-owned files are mutated.
func localAgentlessExec(command string, ch ssh.Channel) uint32 {
	return localAgentlessExecInput(command, ch, ch)
}

func localAgentlessExecInput(command string, ch ssh.Channel, input io.Reader) uint32 {
	if strings.Contains(command, "systemd-run") {
		_, _ = io.WriteString(ch.Stderr(), "systemd unavailable in local fixture")
		return 127
	}
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, ch, ch.Stderr()
	err := cmd.Run()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return uint32(exit.ExitCode())
	}
	return 127
}

func approveFile(t *testing.T, c *Core, j protocol.Job) protocol.Job {
	t.Helper()
	if j.State == "pending_approval" {
		if _, err := c.Approve(j.ID, j.ExecutionDigest, true); err != nil {
			t.Fatal(err)
		}
	}
	return waitJob(t, c, j.ID)
}

func TestAgentlessStdinInspectionAndFileLifecycle(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
	// Commands run on this test host rather than the fixture's synthetic Linux.
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	value := "quote' $HOME; $(touch injected)\n{\"a\":1}"
	p := protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "stdin-env", Script: "printf '%s' \"$SPECIAL\"; if read answer; then exit 12; fi\nprintf ' EOF'", Env: map[string]string{"SPECIAL": value}, Cwd: dir}
	j, err := h.core.Start(p, "test")
	if err != nil {
		t.Fatal(err)
	}
	record, err := h.core.db.ExecutionRecord(j.ID)
	if err != nil || record.Execution.ExecProtocol != "stdin_v1" || record.Execution.Supervision != "auto_systemd" {
		t.Fatal(record, err)
	}
	finished := approveFile(t, h.core, j)
	if finished.State != "succeeded" || finished.ExecEvidence == nil || finished.ExecEvidence.Supervisor != "ssh" {
		t.Fatal(finished)
	}
	out, err := h.core.Output(protocol.ListParams{ID: j.ID}, true)
	if err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for _, event := range out.Events {
		output.WriteString(event.Text)
	}
	if !strings.Contains(output.String(), value+" EOF") {
		t.Fatal(output.String())
	}
	large, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "full-env", Env: map[string]string{"BIG": strings.Repeat("'", (64<<10)-4)}, Script: `printf '%s' "$BIG" | /usr/bin/wc -c`}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, h.core, large); done.State != "succeeded" {
		t.Fatal(done)
	}
	page, err := h.core.Output(protocol.ListParams{ID: large.ID}, true)
	if err != nil {
		t.Fatal(err)
	}
	var count strings.Builder
	for _, event := range page.Events {
		count.WriteString(event.Text)
	}
	if strings.TrimSpace(count.String()) != "65532" {
		t.Fatal("full environment was truncated", count.String())
	}

	for _, kind := range []string{"disk", "memory", "processes", "pulse"} {
		job, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, Mode: "exec", IdempotencyKey: "inspect-" + kind, Inspection: &protocol.InspectSpec{Kind: kind}}, "test")
		if err != nil {
			t.Fatal(err)
		}
		if done := approveFile(t, h.core, job); done.State != "succeeded" {
			t.Fatal(kind, done)
		}
		page, err := h.core.Output(protocol.ListParams{ID: job.ID}, true)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for _, event := range page.Events {
			text.WriteString(event.Text)
		}
		var result protocol.InspectResult
		if err = json.Unmarshal([]byte(text.String()), &result); err != nil || result.Kind != kind || result.State != "ok" {
			t.Fatal(text.String(), err)
		}
		if _, ok := result.Data.(string); ok {
			t.Fatal("resource inspection lost structured fields", kind, result.Data)
		}
	}
}

func TestAgentlessFileLifecycle(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "confirm", 2, func(command string, ch ssh.Channel) uint32 {
		if strings.Contains(command, "metadata-probe") {
			t.Error("file path appeared in the SSH command")
		}
		return localAgentlessExec(command, ch)
	})
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join(dir, "metadata-probe 中文 ' $HOME; config")
	if err = os.WriteFile(probe, []byte("metadata"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = h.remote.ReadEditableFile(context.Background(), probe); err != nil {
		if runtime.GOOS == "darwin" && asError(err).Code == "CAPABILITY_UNSUPPORTED" {
			t.Skip("native filesystem attaches extended metadata; rejection is enforced, full lifecycle runs on Linux")
		}
		t.Fatal(err)
	}
	name := filepath.Join(dir, "config")
	j, err := h.core.FileCreate(context.Background(), protocol.FileParams{ConnectionID: h.connID, Path: name, Text: "first", IdempotencyKey: "create-file"}, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if reused, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, Mode: "exec", IdempotencyKey: "create-file", FileApply: j.FileApply}, "test"); err != nil || reused.ID != j.ID || !reused.Reused {
		t.Fatal("explicit exec retry must reuse frozen file task", reused, err)
	}
	if done := approveFile(t, h.core, j); done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
		t.Fatal(done)
	}
	created := j.FileApply.ChangeID
	beforeCreateRollback, metadata, err := h.remote.ReadEditableFile(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	wrongDelete := protocol.FileApply{ChangeID: "conflicting-delete", Path: name, BeforeSHA256: fileHash([]byte("different")), Mode: 0600, Delete: true, Metadata: metadata}
	var dispatched bool
	deleteEvidence, deleteErr := h.remote.ApplyFileSFTP(context.Background(), wrongDelete, nil, func(dispatch func() error) error { dispatched = true; return dispatch() })
	if deleteErr == nil || asError(deleteErr).Code != "FILE_CONFLICT" || dispatched || deleteEvidence.State != "not_applied" {
		t.Fatal(deleteEvidence, deleteErr, dispatched)
	}
	if data, err := os.ReadFile(name); err != nil || fileHash(data) != beforeCreateRollback.SHA256 {
		t.Fatal(string(data), err)
	}
	// A candidate for a new file must never overwrite a racing creator.
	racePath := filepath.Join(dir, "concurrent-create")
	spec := protocol.FileApply{ChangeID: "new-race", Path: racePath, AfterSHA256: fileHash([]byte("candidate")), Size: 9, Mode: 0600}
	evidence, raceErr := h.remote.ApplyFileSFTP(context.Background(), spec, []byte("candidate"), func(dispatch func() error) error {
		if err := os.WriteFile(racePath, []byte("concurrent"), 0600); err != nil {
			return err
		}
		return dispatch()
	})
	if raceErr == nil || evidence.State == "applied" {
		t.Fatal(evidence, raceErr)
	}
	if data, err := os.ReadFile(racePath); err != nil || string(data) != "concurrent" {
		t.Fatal(string(data), err)
	}
	j, err = h.core.FileCreate(context.Background(), protocol.FileParams{ConnectionID: h.connID, Path: name, Text: "second", ExpectedSHA256: fileHash([]byte("first")), IdempotencyKey: "replace-file"}, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, h.core, j); done.State != "succeeded" {
		t.Fatal(done)
	}
	rollback, err := h.core.FileRollback(context.Background(), protocol.FileParams{ConnectionID: h.connID, ID: j.FileApply.ChangeID, IdempotencyKey: "rollback-replace"}, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, h.core, rollback); done.State != "succeeded" {
		t.Fatal(done)
	}
	got, err := os.ReadFile(name)
	if err != nil || string(got) != "first" {
		t.Fatal(string(got), err)
	}
	rollback, err = h.core.FileRollback(context.Background(), protocol.FileParams{ConnectionID: h.connID, ID: created, IdempotencyKey: "rollback-create"}, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, h.core, rollback); done.State != "succeeded" {
		t.Fatal(done)
	}
	if _, err = os.Stat(name); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "injected")); !os.IsNotExist(err) {
		t.Fatal("shell injection", err)
	}
}

func TestAgentlessFileConflictAndMetadataRejection(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "config")
	if err = os.WriteFile(name, []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = h.remote.ReadEditableFile(context.Background(), name); err != nil {
		if runtime.GOOS == "darwin" && asError(err).Code == "CAPABILITY_UNSUPPORTED" {
			t.Skip("native filesystem attaches extended metadata; Linux verifies hash conflicts")
		}
		t.Fatal(err)
	}
	j, err := h.core.FileCreate(context.Background(), protocol.FileParams{ConnectionID: h.connID, Path: name, Text: "after!", IdempotencyKey: "conflict-file"}, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(name, []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, h.core, j); done.State != "failed" || done.Error == nil || done.Error.Code != "FILE_CONFLICT" {
		t.Fatal(done)
	}
	if got, _ := os.ReadFile(name); string(got) != "edited" {
		t.Fatal(string(got))
	}
	link := filepath.Join(dir, "hardlink")
	if err = os.Link(name, link); err != nil {
		t.Fatal(err)
	}
	if _, err = h.core.FileCreate(context.Background(), protocol.FileParams{ConnectionID: h.connID, Path: name, Text: "no", IdempotencyKey: "hardlink-deny"}, "test", false); err == nil || asError(err).Code != "CAPABILITY_UNSUPPORTED" {
		t.Fatal(err)
	}
}

func TestAgentlessRemoteExitNonzero(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "auto", 2, localAgentlessExec)
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	for _, code := range []int{17, 124, 255} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: fmt.Sprintf("exit-%d", code), Script: fmt.Sprintf("exit %d", code)}, "test")
			if err != nil {
				t.Fatal(err)
			}
			done := waitJob(t, h.core, j.ID)
			saved, err := h.core.db.JobContext(context.Background(), j.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, job := range []protocol.Job{done, saved} {
				if job.State != "failed" || job.TerminationReason != "natural" || job.WaitTimedOut || job.RemoteExitCode == nil || *job.RemoteExitCode != code || job.ExecEvidence == nil || job.ExecEvidence.CommandExitCode == nil || *job.ExecEvidence.CommandExitCode != code {
					t.Fatalf("invalid exit evidence: %+v", job)
				}
				if job.Error == nil || job.Error.Code != "REMOTE_EXIT_NONZERO" || job.Error.Retryable {
					t.Fatalf("exit %d: expected non-retryable remote failure, got %+v", code, job.Error)
				}
			}
		})
	}
}

func TestAgentlessExecTimeoutRemainsUnknown(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
		if strings.Contains(command, "systemd-run") {
			return 127
		}
		_, _ = io.Copy(io.Discard, ch)
		time.Sleep(100 * time.Millisecond)
		return 0
	})
	j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "timeout", Script: "sleep 60", RunTimeoutMS: 1}, "test")
	if err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, h.core, j.ID)
	if done.State != "unknown" || done.Error == nil || done.Error.Code != "REMOTE_STATE_UNKNOWN" || done.ExecEvidence == nil || done.ExecEvidence.ProcessTreeCleared != nil {
		t.Fatal(done)
	}
}

func TestConcurrentFileCommitSameVersion(t *testing.T) {
	// Hold both workers at their staged-file hash probe so both have
	// accepted the same original before either enters the final check.
	staged := make(chan struct{}, 2)
	release := make(chan struct{})
	h := startSFTPLoopbackWithExec(t, "confirm", 8, func(command string, ch ssh.Channel) uint32 {
		if !strings.Contains(command, "python3") {
			return localAgentlessExec(command, ch)
		}
		raw, err := io.ReadAll(ch)
		if err != nil {
			return 1
		}
		if _, name, ok := strings.Cut(string(raw), "\x00"); ok && strings.Contains(name, ".wingsh-config-") {
			if st, err := os.Stat(name); err == nil && st.Size() > 0 {
				staged <- struct{}{}
				<-release
			}
		}
		return localAgentlessExecInput(command, ch, strings.NewReader(string(raw)))
	})
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "shared")
	if err = os.WriteFile(name, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = h.remote.ReadEditableFile(t.Context(), name); err != nil {
		if runtime.GOOS == "darwin" && asError(err).Code == "CAPABILITY_UNSUPPORTED" {
			t.Skip("APFS extended metadata rejected; Linux verifies concurrent commits")
		}
		t.Fatal(err)
	}
	// The metadata control channel is serialized per connection. Use a
	// second transport to exercise the shared host/path boundary.
	other, err := sshconn.DialWithOptions(t.Context(), h.host, sshconn.AuthOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	other.Platform = h.remote.Platform
	id := protocol.ID("conn")
	_, cancel := context.WithCancel(h.core.ctx)
	h.core.mu.Lock()
	h.core.connectionState.connections[id] = &liveConnection{view: protocol.Connection{ID: id, HostID: h.host.ID, State: "ready", Platform: other.Platform, CreatedAt: time.Now()}, conn: other, cancel: cancel}
	h.core.mu.Unlock()
	var jobs []protocol.Job
	for i, text := range []string{"first", "second"} {
		j, err := h.core.FileCreate(t.Context(), protocol.FileParams{ConnectionID: []string{h.connID, id}[i], Path: name, Text: text, ExpectedSHA256: fileHash([]byte("base")), IdempotencyKey: text}, "test", false)
		if err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, j)
	}
	for _, j := range jobs {
		if _, err := h.core.Approve(j.ID, j.ExecutionDigest, true); err != nil {
			close(release)
			t.Fatal(err)
		}
	}
	for range jobs {
		select {
		case <-staged:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("workers did not stage concurrently")
		}
	}
	close(release)
	var winner string
	for _, j := range jobs {
		done := waitJob(t, h.core, j.ID)
		switch {
		case done.State == "succeeded" && winner == "":
			winner = j.IdempotencyKey
		case done.State == "failed" && done.Error != nil && done.Error.Code == "FILE_CONFLICT" && done.FileEvidence != nil && done.FileEvidence.State == "not_applied":
		default:
			t.Fatalf("unexpected commit result %+v", done)
		}
	}
	if data, err := os.ReadFile(name); err != nil || winner == "" || string(data) != winner {
		t.Fatal("unexpected file content", string(data), winner, err)
	}
}

func TestRejectedBackupAndDesktopGrantRevocation(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	p := protocol.FileParams{ConnectionID: h.connID, Path: filepath.Join(dir, "manual"), Text: "same", IdempotencyKey: "rejected"}
	j, err := h.core.FileCreate(t.Context(), p, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.core.Approve(j.ID, j.ExecutionDigest, false); err != nil {
		t.Fatal(err)
	}
	if _, err = h.core.SetApprovalGrant(h.host.ID, 15); err != nil {
		t.Fatal(err)
	}
	h.core.mu.Lock()
	h.core.jobState.scheduler.scheduling = true
	h.core.mu.Unlock()
	p.IdempotencyKey = "manual"
	manual, err := h.core.FileCreate(t.Context(), p, "desktop", true)
	if err != nil || manual.State != "queued" || manual.ApprovalGrantID != "" || !manual.GrantExpiresAt.IsZero() {
		t.Fatal(manual, err)
	}
	if err = h.core.RevokeApprovalGrant(h.host.ID); err != nil {
		t.Fatal(err)
	}
	h.core.mu.Lock()
	h.core.jobState.scheduler.scheduling = false
	h.core.schedule()
	h.core.mu.Unlock()
	if done := waitJob(t, h.core, manual.ID); done.State != "succeeded" {
		if runtime.GOOS != "darwin" || done.Error == nil || done.Error.Code != "CAPABILITY_UNSUPPORTED" {
			t.Fatal(done)
		}
		// APFS can attach unsupported attributes. Reproduce the independent
		// creation directly after confirming revocation did not cancel the job.
		if err = os.WriteFile(p.Path, []byte(p.Text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	rollback := protocol.FileParams{ConnectionID: h.connID, ID: j.FileApply.ChangeID, IdempotencyKey: "unsafe-rollback"}
	if _, err = h.core.FileRollback(t.Context(), rollback, "desktop", true); err == nil || asError(err).Code != "FILE_CONFLICT" {
		t.Fatal("rejected creation eligible for deletion", err)
	}
	if _, err = h.core.db.ByKey(rollback.IdempotencyKey); !store.IsNotFound(err) {
		t.Fatal("rollback job admitted", err)
	}
	if data, err := os.ReadFile(p.Path); err != nil || string(data) != p.Text {
		t.Fatal(string(data), err)
	}
}
