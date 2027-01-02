package core

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wingsh/internal/protocol"
)

func TestAgentlessSystemdDisconnectNeverReexecutes(t *testing.T) {
	var starts atomic.Int32
	h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
		_, _ = io.Copy(io.Discard, ch)
		switch {
		case strings.Contains(command, "wingsh-probe-"):
			return 0
		case strings.HasPrefix(command, "/usr/bin/systemd-run"):
			starts.Add(1)
			_ = ch.Close() // The server accepted execution but its result is lost.
		case strings.Contains(command, " show "):
			_, _ = io.WriteString(ch, "LoadState=loaded\nActiveState=active\nControlGroup=/system.slice/wingsh-test.service\n")
		}
		return 0
	})
	j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "lost-systemd-result", Script: "printf once"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	done := waitJob(t, h.core, j.ID)
	if done.State != "unknown" || starts.Load() != 1 || done.ExecEvidence == nil || done.ExecEvidence.Supervisor != "systemd" {
		t.Fatalf("state=%s starts=%d evidence=%+v", done.State, starts.Load(), done.ExecEvidence)
	}
	for _, command := range h.execLog() {
		if strings.HasPrefix(command, "exec /bin/sh -c") {
			t.Fatal("ambiguous systemd request was retried with plain exec", command)
		}
	}
}

func TestAgentlessSystemdTerminalEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, active, result, mainCode, mainStatus, state, reason string
		wrapper                                                   uint32
		wantCode                                                  *int
		gc, evidenceFailure, cleanupFailure, starting             bool
	}{
		{name: "remote-timeout", active: "failed", result: "timeout", mainCode: "2", mainStatus: "15", wrapper: 1, state: "cancelled", reason: "timeout"},
		{name: "inactive-before-start", active: "failed", result: "timeout", mainCode: "2", mainStatus: "15", wrapper: 1, state: "cancelled", reason: "timeout", starting: true},
		{name: "exit-seven", active: "failed", result: "exit-code", mainCode: "1", mainStatus: "7", wrapper: 1, state: "failed", reason: "natural", wantCode: new(7)},
		{name: "success", active: "inactive", result: "success", mainCode: "1", mainStatus: "0", state: "succeeded", reason: "natural", wantCode: new(0)},
		{name: "success-collected", gc: true, state: "succeeded", reason: "natural"},
		{name: "cleanup-errors", active: "failed", result: "exit-code", mainCode: "1", mainStatus: "7", wrapper: 1, state: "failed", reason: "natural", wantCode: new(7), evidenceFailure: true, cleanupFailure: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var resets, shows atomic.Int32
			h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
				_, _ = io.Copy(io.Discard, ch)
				switch {
				case strings.Contains(command, "wingsh-probe-"):
					return 0
				case strings.HasPrefix(command, "/usr/bin/systemd-run"):
					return tc.wrapper
				case strings.Contains(command, " show "):
					if tc.starting && shows.Add(1) == 1 {
						_, _ = io.WriteString(ch, "LoadState=loaded\nActiveState=inactive\nResult=success\nExecMainCode=0\nControlGroup=/system.slice/wingsh-test.service\n")
					} else if tc.gc {
						_, _ = io.WriteString(ch, "LoadState=not-found\nActiveState=inactive\n")
					} else {
						_, _ = io.WriteString(ch, "LoadState=loaded\nActiveState="+tc.active+"\nControlGroup=/system.slice/wingsh-test.service\nResult="+tc.result+"\nExecMainCode="+tc.mainCode+"\nExecMainStatus="+tc.mainStatus+"\n")
					}
				case strings.Contains(command, "reset-failed"):
					resets.Add(1)
					if tc.cleanupFailure {
						return 1
					}
				case strings.HasPrefix(command, "test -r /sys/fs/cgroup"):
					if tc.evidenceFailure {
						return 1
					}
					_, _ = io.WriteString(ch, "empty")
				}
				return 0
			})
			j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "systemd-terminal", Script: "printf fixture", RunTimeoutMS: 20000}, "test")
			if err != nil {
				t.Fatal(err)
			}
			waitJob(t, h.core, j.ID)
			// Finish saves the terminal state before unit release. Wait for run's
			// defer to finish so cleanup diagnostics are included in assertions.
			deadline := time.Now().Add(5 * time.Second)
			var done protocol.Job
			for {
				h.core.mu.Lock()
				done, err = h.core.job(j.ID)
				busy := h.core.jobState.tasks[j.ID] != nil && h.core.jobState.tasks[j.ID].busy
				h.core.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				if !busy {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("systemd cleanup did not finish")
				}
				time.Sleep(5 * time.Millisecond)
			}
			e := done.ExecEvidence
			if done.State != tc.state || done.TerminationReason != tc.reason || e == nil || e.UnitResult != tc.result {
				t.Fatalf("job=%+v evidence=%+v", done, e)
			}
			if tc.wantCode == nil {
				if done.RemoteExitCode != nil || e.CommandExitCode != nil {
					t.Fatal("wrapper code used as command code", done, e)
				}
			} else if done.RemoteExitCode == nil || e.CommandExitCode == nil || *done.RemoteExitCode != *tc.wantCode || *e.CommandExitCode != *tc.wantCode {
				t.Fatal("incorrect command exit evidence", done, e)
			}
			if tc.result == "timeout" && (e.StopRequested || e.ProcessTreeCleared == nil || !*e.ProcessTreeCleared) {
				t.Fatal("remote timeout evidence lost", e)
			}
			if tc.active != "failed" && resets.Load() != 0 {
				t.Fatal("reset-failed called for successful/collected unit")
			}
			if tc.cleanupFailure && (!strings.Contains(e.Message, "清理证据不足") || !strings.Contains(e.Message, "unit 清理未确认")) {
				t.Fatal("cleanup message overwrote evidence error", e.Message)
			}
			if !tc.cleanupFailure && e.Message != "" {
				t.Fatal("spurious cleanup warning", e.Message)
			}
			persisted, err := h.core.db.Job(j.ID)
			if err != nil || persisted.ExecEvidence == nil || persisted.ExecEvidence.Message != e.Message {
				t.Fatal("evidence not persisted", persisted, err)
			}
		})
	}
}

func TestAgentlessApprovalRejectsMutatedPayload(t *testing.T) {
	for _, field := range []string{"cwd", "env", "interpreter", "args", "script"} {
		t.Run(field, func(t *testing.T) {
			h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
			j, err := h.core.Start(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "freeze", Script: "printf approved"}, "test")
			if err != nil {
				t.Fatal(err)
			}
			h.core.mu.Lock()
			task := h.core.jobState.tasks[j.ID]
			switch field {
			case "cwd":
				task.execution.Cwd = "/"
			case "env":
				task.execution.Env = append(task.execution.Env, "ALTERED=yes")
			case "interpreter":
				task.execution.Interpreter = "/bin/bash"
			case "args":
				task.execution.InterpreterArgs = []string{"-c"}
			case "script":
				task.script = "printf altered"
			}
			h.core.mu.Unlock()
			if _, err := h.core.Approve(j.ID, j.ExecutionDigest, true); err != nil {
				t.Fatal(err)
			}
			if done := waitJob(t, h.core, j.ID); done.State != "failed" || done.Started {
				t.Fatal(done)
			}
			for _, command := range h.execLog() {
				if !strings.Contains(command, "SSH DESK_LOCALE") {
					t.Fatal("altered payload reached SSH", command)
				}
			}
		})
	}
}

// Lose exactly the status reply for a real, already executed SFTP mutation.
// Packet IDs distinguish the commit from writes and temporary-file cleanup.
type lostCommitReply struct {
	ssh.Channel
	mu           sync.Mutex
	readBuffer   []byte
	id           uint32
	target       string
	armed, fired *atomic.Bool
}

func (c *lostCommitReply) Read(p []byte) (int, error) {
	n, err := c.Channel.Read(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readBuffer = append(c.readBuffer, p[:n]...)
	for len(c.readBuffer) >= 4 {
		size := int(binary.BigEndian.Uint32(c.readBuffer[:4])) + 4
		if size > len(c.readBuffer) {
			break
		}
		packet := c.readBuffer[:size]
		if len(packet) >= 13 && c.armed.Load() {
			kind := ""
			if packet[4] == 13 {
				kind = "remove"
			}
			if packet[4] == 200 {
				n := int(binary.BigEndian.Uint32(packet[9:13]))
				if n <= len(packet)-13 {
					kind = string(packet[13 : 13+n])
				}
			}
			if kind == c.target {
				c.id = binary.BigEndian.Uint32(packet[5:9])
			}
		}
		c.readBuffer = c.readBuffer[size:]
	}
	return n, err
}

func (c *lostCommitReply) Write(p []byte) (int, error) {
	c.mu.Lock()
	drop := len(p) >= 9 && p[4] == 101 && c.id != 0 && binary.BigEndian.Uint32(p[5:9]) == c.id && c.armed.CompareAndSwap(true, false)
	c.mu.Unlock()
	if drop {
		c.fired.Store(true)
		_ = c.Channel.Close()
		return 0, io.ErrClosedPipe
	}
	return c.Channel.Write(p)
}

func TestAgentlessFileLostCommitReplyIsUnknown(t *testing.T) {
	for _, operation := range []string{"hardlink@openssh.com", "posix-rename@openssh.com", "remove"} {
		t.Run(operation, func(t *testing.T) {
			var armed, fired atomic.Bool
			h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec, func(ch ssh.Channel) ssh.Channel {
				return &lostCommitReply{Channel: ch, target: operation, armed: &armed, fired: &fired}
			})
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
					t.Skip("extended metadata is rejected; lifecycle runs on Linux")
				}
				t.Fatal(err)
			}
			if operation == "hardlink@openssh.com" {
				if err = os.Remove(name); err != nil {
					t.Fatal(err)
				}
			}
			candidate := []byte("after")
			spec := protocol.FileApply{ChangeID: "lost-commit", Path: name, AfterSHA256: fileHash(candidate), Size: int64(len(candidate)), Mode: 0600}
			if operation != "hardlink@openssh.com" {
				before, metadata, e := h.remote.ReadEditableFile(context.Background(), name)
				if e != nil {
					t.Fatal(e)
				}
				spec.BeforeSHA256, spec.Metadata = before.SHA256, metadata
			}
			if operation == "remove" {
				spec.Delete, spec.Size, spec.AfterSHA256, candidate = true, 0, "", nil
			}
			armed.Store(true)
			evidence, err := h.remote.ApplyFileSFTP(context.Background(), spec, candidate, func(dispatch func() error) error { return dispatch() })
			if !fired.Load() || evidence.State != "unknown" || err == nil || asError(err).Code != "REMOTE_STATE_UNKNOWN" {
				t.Fatalf("fired=%v evidence=%+v err=%v", fired.Load(), evidence, err)
			}
			data, readErr := os.ReadFile(name)
			if operation == "remove" {
				if !errors.Is(readErr, os.ErrNotExist) {
					t.Fatal(readErr)
				}
			} else if readErr != nil || string(data) != "after" {
				t.Fatal(string(data), readErr)
			}
		})
	}
}

func TestAgentlessFileConfirmedCommitSurvivesCancellation(t *testing.T) {
	for _, operation := range []string{"create", "replace", "delete"} {
		t.Run(operation, func(t *testing.T) {
			h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
			dir, err := filepath.EvalSymlinks(h.remoteHome)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, "config")
			if err := os.WriteFile(name, []byte("before"), 0600); err != nil {
				t.Fatal(err)
			}
			before, metadata, err := h.remote.ReadEditableFile(context.Background(), name)
			if err != nil {
				if runtime.GOOS == "darwin" && asError(err).Code == "CAPABILITY_UNSUPPORTED" {
					t.Skip("native extended metadata rejected; commit lifecycle runs on Linux")
				}
				t.Fatal(err)
			}
			candidate := []byte("after")
			spec := protocol.FileApply{ChangeID: "confirmed-commit", Path: name, BeforeSHA256: before.SHA256, Metadata: metadata, AfterSHA256: fileHash(candidate), Size: int64(len(candidate)), Mode: 0600}
			if operation == "create" {
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
				spec.BeforeSHA256, spec.Metadata = "", nil
			}
			if operation == "delete" {
				spec.Delete, spec.Size, spec.AfterSHA256, candidate = true, 0, "", nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var confirmed bool
			evidence, err := h.remote.ApplyFileSFTP(ctx, spec, candidate, func(dispatch func() error) error {
				err := dispatch()
				confirmed = err == nil
				cancel() // Exactly after receiving SSH_FX_OK, before closing SFTP.
				return err
			})
			if !confirmed || evidence.State != "applied" || err != nil || evidence.AfterSHA256 != spec.AfterSHA256 {
				t.Fatalf("confirmed=%v evidence=%+v err=%v", confirmed, evidence, err)
			}
			data, err := os.ReadFile(name)
			if operation == "delete" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			} else if err != nil || string(data) != "after" {
				t.Fatal(string(data), err)
			}
		})
	}
}

func TestAgentlessLinuxFileMetadata(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux ACL/xattr tools fixture")
	}
	h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"acl", "xattr", "special-mode"} {
		t.Run(kind, func(t *testing.T) {
			name := filepath.Join(dir, kind)
			if err := os.WriteFile(name, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			var cmd *exec.Cmd
			var inspect []string
			switch kind {
			case "acl":
				cmd = exec.Command("setfacl", "-m", "u:12345:r", name)
				inspect = []string{"getfacl", "-cn", name}
			case "xattr":
				cmd = exec.Command("setfattr", "-n", "user.fixture", "-v", "preserve-me", name)
				inspect = []string{"getfattr", "--only-values", "-n", "user.fixture", name}
			case "special-mode":
				if err := os.Chmod(name, 0600|os.ModeSetuid); err != nil {
					t.Fatal(err)
				}
			}
			if cmd != nil {
				if errors.Is(cmd.Err, exec.ErrNotFound) {
					t.Skip("requires " + cmd.Args[0])
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					if strings.Contains(string(out), "Operation not supported") {
						t.Skip("fixture filesystem does not support this metadata")
					}
					t.Fatal(string(out), err)
				}
			}
			// Inspect the actual filesystem independently of WingSH's metadata digest.
			readAttributes := func() string {
				t.Helper()
				out, err := exec.Command(inspect[0], inspect[1:]...).Output()
				if err != nil || len(out) == 0 {
					t.Fatalf("could not read %s: %v", kind, err)
				}
				return string(out)
			}
			original, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			var before string
			if kind != "special-mode" {
				before = readAttributes()
			}
			job, err := h.core.FileCreate(context.Background(), protocol.FileParams{ConnectionID: h.connID, Path: name, Text: "changed", IdempotencyKey: kind}, "test", false)
			if data, err := os.ReadFile(name); err != nil || string(data) != "original" {
				t.Fatal("file changed before approval", err)
			}
			if kind == "special-mode" {
				if err == nil || asError(err).Code != "CAPABILITY_UNSUPPORTED" {
					t.Fatal("special mode was not rejected", err)
				}
				return
			}
			if err != nil || job.State != "pending_approval" || readAttributes() != before {
				t.Fatalf("unexpected state before approval: %s %v", job.State, err)
			}
			if done := approveFile(t, h.core, job); done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
				t.Fatal("file write failed", done.State, done.Error)
			}
			if data, err := os.ReadFile(name); err != nil || string(data) != "changed" {
				t.Fatal("approved change missing", err)
			}
			info, err := os.Stat(name)
			if err != nil || info.Mode() != original.Mode() || readAttributes() != before {
				t.Fatalf("mode or %s changed during file replacement: %v", kind, err)
			}
		})
	}
}
