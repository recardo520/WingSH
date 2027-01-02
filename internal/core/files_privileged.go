package core

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"wingsh/internal/filepatch"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

func (c *Core) startPrivilegedFile(ctx context.Context, p protocol.FileParams, caller string) (protocol.Job, error) {
	_, host, err := c.fileConnection(p, false, workspaceAuthorization(ctx))
	if err != nil {
		return protocol.Job{}, err
	}
	if err := c.fileScope(host, p.WorkspaceID); err != nil {
		return protocol.Job{}, err
	}
	if p.Action == "rollback" {
		r, err := c.db.FileRecord(p.ID)
		if err != nil {
			return protocol.Job{}, err
		}
		if r.HostID != host || r.Spec.ProjectSecret || r.Spec.UploadID != "" {
			return protocol.Job{}, secretDenied()
		}
		if err := c.db.CheckFileRollback(r.Spec); err != nil {
			return protocol.Job{}, err
		}
		p.Path, p.ExpectedSHA256 = r.Spec.Path, r.Spec.AfterSHA256
	}
	p.Path, err = c.restoreFile(p.Path, host, 2048, false)
	if err != nil {
		return protocol.Job{}, err
	}
	if p.Patch != "" {
		p.Patch, err = c.restoreFile(p.Patch, host, protocol.MaxTextFileBytes, false)
	} else if p.Text != "" {
		p.Text, err = c.restoreFile(p.Text, host, protocol.MaxTextFileBytes, false)
	}
	if err != nil {
		return protocol.Job{}, err
	}
	if err := p.ValidatePrivilege(); err != nil {
		return protocol.Job{}, err
	}
	if c.secrets.protected(host, p.Path) || c.secrets.filter(host).Mask(p.Text+p.Patch) != p.Text+p.Patch {
		return protocol.Job{}, secretDenied()
	}
	connection, connectRequest, workspace, key := p.ConnectionID, p.ConnectRequestID, p.WorkspaceID, p.IdempotencyKey
	p.ConnectionID, p.ConnectRequestID, p.WorkspaceID, p.IdempotencyKey = "", "", "", ""
	return c.startAuthorized(protocol.StartParams{PrivilegedFile: &p, SudoSecret: p.SudoSecret, SudoEnvironment: p.SudoEnvironment, Mode: "sudo_file", WorkspaceID: workspace, ConnectionID: connection, ConnectRequestID: connectRequest, IdempotencyKey: key, RunTimeoutMS: 120000}, caller, workspaceAuthorization(ctx))
}

type privilegedFileTransport struct {
	session *ssh.Session
	in      io.WriteCloser
	out     io.Reader
	done    <-chan error
	close   func()
}

func (c *Core) authorizePrivilegedFile(t *task, dispatch func() error) error {
	unlock := c.lockHostPath(t.job.HostID)
	defer unlock()
	if err := c.checkTaskWorkspace(t); err != nil {
		return err
	}
	if err := c.checkSudoTask(t); err != nil {
		return err
	}
	c.mu.Lock()
	valid := !c.closed && t.job.State == "running" && !t.finalizing && c.allowed(t.job.HostID) && c.trustMatches(t) && c.grantAllows(t)
	c.mu.Unlock()
	if !valid {
		return secretDenied()
	}
	return dispatch()
}

func (c *Core) fileSudoTransport(ctx context.Context, t *task, remote *sshconn.Connection, input []byte, stream bool) (*privilegedFileTransport, error) {
	session, release, err := remote.Session(ctx)
	if err != nil {
		return nil, err
	}
	var once sync.Once
	stop := context.AfterFunc(ctx, func() { session.Close() })
	closeTransport := func() { once.Do(func() { stop(); session.Close(); release() }) }
	in, err := session.StdinPipe()
	if err != nil {
		closeTransport()
		return nil, err
	}
	out, err := session.StdoutPipe()
	if err != nil {
		closeTransport()
		return nil, err
	}
	prompt, marker := protocol.ID("file-auth"), protocol.ID("file-ready")
	user := t.execution.PrivilegedFile.RunAs
	var command string
	var payload []byte
	if stream {
		command, payload, err = sshconn.SudoFileChannel(user, prompt, marker)
	} else {
		command, payload, err = sshconn.SudoCommand(protocol.SudoExecution{User: user, Script: sshconn.FileMetadataScript(), Interpreter: "/usr/bin/python3", Stdin: input}, prompt, marker)
	}
	if err != nil {
		closeTransport()
		return nil, err
	}
	ready := make(chan error, 1)
	session.Stderr = &sudoTransport{stdin: in, stderr: io.Discard, prompt: []byte(prompt), ready: []byte(marker), keepOpen: stream,
		authenticate: func(dst io.Writer) error { return c.sendSudoPassword(t, dst) },
		deliver: func(dst io.Writer) error {
			err := c.authorizePrivilegedFile(t, func() error {
				n, err := dst.Write(payload)
				if err == nil && n != len(payload) {
					err = io.ErrShortWrite
				}
				return err
			})
			ready <- err
			return err
		}}
	if err := c.authorizePrivilegedFile(t, func() error { return session.Start(command) }); err != nil {
		closeTransport()
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	select {
	case err := <-ready:
		if err != nil {
			closeTransport()
			return nil, err
		}
	case <-done:
		closeTransport()
		return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "sudo authentication or the remote Python/SFTP helper is unavailable")
	case <-ctx.Done():
		closeTransport()
		return nil, ctx.Err()
	}
	return &privilegedFileTransport{session: session, in: in, out: out, done: done, close: closeTransport}, nil
}

func (c *Core) privilegedFileAccess(t *task, remote *sshconn.Connection) sshconn.FileAccess {
	return sshconn.FileAccess{
		Open: func(ctx context.Context) (*sftp.Client, func(), error) {
			transport, err := c.fileSudoTransport(ctx, t, remote, nil, true)
			if err != nil {
				return nil, nil, err
			}
			client, err := sftp.NewClientPipe(transport.out, transport.in)
			if err != nil {
				transport.close()
				return nil, nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "Could not start privileged SFTP")
			}
			return client, func() { transport.close(); client.Close() }, nil
		},
		Probe: func(ctx context.Context, input []byte, limit int) ([]byte, error) {
			transport, err := c.fileSudoTransport(ctx, t, remote, input, false)
			if err != nil {
				return nil, err
			}
			defer transport.close()
			data, err := io.ReadAll(io.LimitReader(transport.out, int64(limit)+1))
			if err != nil || len(data) > limit {
				return nil, protocol.Fail("PROTOCOL_MISMATCH", "File metadata output is incomplete or oversized")
			}
			select {
			case err = <-transport.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if err != nil {
				return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "Cannot preserve this file's links, ownership, ACL, attributes or flags with the selected sudo identity")
			}
			return data, nil
		},
	}
}

func (c *Core) runPrivilegedFile(t *task, remote *sshconn.Connection) {
	p := t.execution.PrivilegedFile
	if p == nil || p.PrivilegedDisplay() != t.script || p.ValidatePrivilege() != nil || t.execution.ExecProtocol != "sudo_file_v1" {
		c.finishExec(t, secretDenied(), "start_failed", false)
		return
	}
	if _, err := c.authorizeAction(t, func() error { return nil }); err != nil {
		c.finishExec(t, err, "start_failed", false)
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, time.Duration(t.execution.RunTimeoutMS)*time.Millisecond)
	defer cancel()
	ctx = sshconn.WithFileAccess(ctx, c.privilegedFileAccess(t, remote))
	go func() {
		select {
		case <-t.cancel:
			cancel()
		case <-ctx.Done():
		}
	}()
	var evidence *protocol.FileEvidence
	var err error
	if p.Action == "get" {
		copy := *p
		copy.ConnectionID, copy.WorkspaceID = t.job.ConnectionID, t.secretUse.Workspace
		var page protocol.FilePage
		page, err = c.FileRead(context.WithValue(ctx, workspaceAuthorizationKey{}, t.workspaceAuthorization), copy, false)
		if err == nil {
			raw, encodeErr := json.Marshal(page)
			err = encodeErr
			if err == nil {
				c.appendOutput(t, "stdout", append(raw, '\n'))
			}
		}
	} else {
		evidence, err = c.applyPrivilegedFile(ctx, t, remote, *p)
	}
	c.mu.Lock()
	t.job.FileEvidence = evidence
	t.job.Started = p.Action == "get" && err == nil || evidence != nil && evidence.State != "not_applied"
	c.mu.Unlock()
	if evidence != nil {
		raw, _ := json.Marshal(evidence)
		c.appendOutput(t, "stdout", append(raw, '\n'))
	}
	reason := "natural"
	unknown := evidence != nil && evidence.State == "unknown"
	if err != nil && !unknown {
		reason = "start_failed"
	}
	c.finishExec(t, err, reason, unknown)
}

func (c *Core) applyPrivilegedFile(ctx context.Context, t *task, remote *sshconn.Connection, p protocol.FileParams) (*protocol.FileEvidence, error) {
	evidence := &protocol.FileEvidence{State: "not_applied"}
	if c.secrets.protected(t.job.HostID, p.Path) {
		return evidence, secretDenied()
	}
	before, metadata, err := remote.ReadEditableFile(ctx, p.Path)
	if err != nil {
		return evidence, err
	}
	defer clear(before.Data)
	if c.secrets.filter(t.job.HostID).Mask(string(before.Data)) != string(before.Data) {
		return evidence, secretDenied()
	}
	if before.Exists && p.ExpectedSHA256 == "" || before.SHA256 != p.ExpectedSHA256 {
		return evidence, protocol.Fail("FILE_CONFLICT", "Existing privileged files require their current --if-sha256 guard")
	}
	if len(before.Data) > protocol.MaxTextFileBytes || !utf8.Valid(before.Data) {
		return evidence, protocol.Fail("INVALID_ARGUMENT", "Expected a UTF-8 text file up to 256 KiB")
	}
	text := p.Text
	deleteFile := false
	if p.Action == "rollback" {
		original, err := c.db.FileRecord(p.ID)
		if err != nil {
			return evidence, err
		}
		if original.HostID != t.job.HostID || original.Spec.ProjectSecret || original.Spec.Path != p.Path || original.Spec.AfterSHA256 != p.ExpectedSHA256 {
			return evidence, secretDenied()
		}
		if err := c.db.CheckFileRollback(original.Spec); err != nil {
			return evidence, err
		}
		deleteFile, text = original.Spec.BeforeSHA256 == "", string(original.Before)
	} else if p.Action == "patch" {
		text, err = filepatch.Apply(string(before.Data), p.Patch)
		if err != nil {
			return evidence, protocol.Fail("FILE_CONFLICT", "Patch does not apply to the guarded file")
		}
	}
	if len(text) > protocol.MaxTextFileBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return evidence, protocol.Fail("INVALID_ARGUMENT", "Expected UTF-8 candidate text up to 256 KiB")
	}
	if c.secrets.filter(t.job.HostID).Mask(text) != text {
		return evidence, secretDenied()
	}
	mode := p.Mode
	if before.Exists {
		if mode != 0 && mode != before.Mode {
			return evidence, protocol.Fail("INVALID_ARGUMENT", "Existing file permissions must be preserved")
		}
		mode = before.Mode
	} else if mode == 0 {
		mode = 0600
	}
	spec := protocol.FileApply{ChangeID: protocol.ID("change"), Path: p.Path, BeforeSHA256: before.SHA256, AfterSHA256: fileHash([]byte(text)), Size: int64(len(text)), Mode: mode, Metadata: metadata, Delete: deleteFile}
	if deleteFile {
		spec.AfterSHA256, spec.Size = "", 0
	}
	if _, err := protocol.FileScript(spec); err != nil {
		return evidence, err
	}
	digest, _ := protocol.Digest(p)
	record := store.FileRecord{HostID: t.job.HostID, ConnectionID: t.job.ConnectionID, Key: t.job.IdempotencyKey, Submission: digest, Before: before.Data, Candidate: []byte(text), Spec: spec, CreatedAt: time.Now().UTC()}
	// Backup deletion uses the same gate and must observe the active job's
	// reference before it can remove the newly persisted record.
	unlockBackup := c.lockFileAdmission()
	if err := c.db.SaveFileRecord(record); err != nil {
		unlockBackup()
		return evidence, err
	}
	c.mu.Lock()
	t.job.FileApply = &spec
	err = c.save(t, "file_backup_ready", nil)
	c.mu.Unlock()
	unlockBackup()
	if err != nil {
		return evidence, err
	}
	evidence, err = remote.ApplyFileSFTP(ctx, spec, record.Candidate, func(commit func() error) error { return c.authorizePrivilegedFile(t, commit) })
	if err == nil && evidence.State == "applied" && !spec.Delete {
		current, attrs, check := remote.ReadEditableFile(ctx, spec.Path)
		clear(current.Data)
		if check != nil || !current.Exists || current.SHA256 != spec.AfterSHA256 || attrs == nil || metadata != nil && *attrs != *metadata || current.Mode != spec.Mode {
			evidence.State = "unknown"
			err = protocol.Fail("REMOTE_STATE_UNKNOWN", "Privileged file readback did not match the approved change")
		}
	}
	return evidence, err
}
