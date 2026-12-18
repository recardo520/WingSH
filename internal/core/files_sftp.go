package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"time"
	"wingsh/internal/protocol"

	"wingsh/internal/sshconn"
)

func (c *Core) runSFTPFile(t *task, remote *sshconn.Connection) {
	digest, err := executionDigest(t.host, t.execution, t.script)
	if err != nil || digest != t.job.ExecutionDigest {
		c.finishExec(t, errors.New("文件变更与审批摘要不一致"), "start_failed", false)
		return
	}
	c.mu.Lock()
	err = c.save(t, "preparing", &t.script)
	c.mu.Unlock()
	if err != nil {
		c.finishExec(t, err, "storage_failed", false)
		return
	}
	record, err := c.db.FileRecord(t.execution.FileApply.ChangeID)
	if err != nil {
		c.finishExec(t, err, "start_failed", false)
		return
	}
	if record.HostID != t.job.HostID || !reflect.DeepEqual(record.Spec, *t.execution.FileApply) {
		c.finishExec(t, secretDenied(), "start_failed", false)
		return
	}
	var change secretChange
	if record.Spec.ProjectSecret {
		change, record.Candidate, err = c.openSecretTask(t, record)
		if err != nil {
			c.finishExec(t, err, "start_failed", false)
			return
		}
		defer clear(record.Candidate)
		record.Spec = change.Spec
	}
	var ctx context.Context
	var cancel func()
	var progress func(string, int64, int64) error
	var evidence *protocol.FileEvidence
	if record.Spec.UploadID != "" {
		upload, loadErr := c.db.Upload(record.Spec.UploadID)
		if loadErr != nil {
			c.finishExec(t, loadErr, "start_failed", false)
			return
		}
		watched, pulse, stop := uploadContext(c.ctx, uploadIdleTimeout)
		cancellable, cancelCause := context.WithCancelCause(watched)
		ctx = cancellable
		cancel = func() { cancelCause(context.Canceled); stop() }
		lastEmit := time.Time{}
		var lastBytes int64
		phase := ""
		progress = func(next string, n, total int64) error {
			pulse(next, n, total)
			now := time.Now()
			if next != phase || now.Sub(lastEmit) >= 150*time.Millisecond {
				speed := int64(0)
				if next == phase && !lastEmit.IsZero() {
					speed = int64(float64(n-lastBytes) / now.Sub(lastEmit).Seconds())
				}
				c.mu.Lock()
				t.job.FileEvidence = &protocol.FileEvidence{ChangeID: record.Spec.ChangeID, State: "not_applied", Phase: next, Transferred: n, Total: total, SpeedBPS: speed}
				c.signalTask(t)
				c.signalProgress(t.job.ID, *t.job.FileEvidence)
				c.mu.Unlock()
				phase, lastEmit, lastBytes = next, now, n
			}
			return ctx.Err()
		}
		monitorDone := make(chan struct{})
		go func() {
			defer close(monitorDone)
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-t.cancel:
					cancelCause(context.Canceled)
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					accessErr := c.checkUploadAccess(upload, t.execution.DesktopFile)
					c.mu.Lock()
					valid := c.trustMatches(t) && c.grantAllows(t) && t.job.State != "cancelling"
					c.mu.Unlock()
					if accessErr != nil {
						cancelCause(accessErr)
						return
					}
					if !valid {
						cancelCause(protocol.Fail("PERMISSION_DENIED", "上传期间权限、指纹或任务状态已变化"))
						return
					}
				}
			}
		}()
		defer func() { cancel(); <-monitorDone }()
		if err = c.checkUploadAccess(upload, t.execution.DesktopFile); err != nil {
			c.finishExec(t, err, "start_failed", false)
			return
		}
		var source io.Reader
		source, err = c.db.OpenUpload(ctx, record.Spec.UploadID)
		if err == nil {
			evidence, err = remote.ApplyUploadSFTP(ctx, record.Spec, source, func(dispatch func() error) error {
				_, e := c.authorizeAction(t, dispatch)
				return e
			}, progress)
		} else {
			evidence = &protocol.FileEvidence{ChangeID: record.Spec.ChangeID, State: "not_applied"}
		}
		if evidence.State != "unknown" {
			err = uploadFailure(ctx, err)
		}
		if evidence.State == "unknown" && remote.Alive() && c.ctx.Err() == nil && c.checkUploadAccess(upload, t.execution.DesktopFile) == nil {
			verifyCtx, stopVerify := context.WithTimeout(c.ctx, uploadIdleTimeout)
			current, metadata, verifyErr := remote.UploadSnapshot(verifyCtx, record.Spec.Path, "verifying_commit", nil)
			stopVerify()
			if verifyErr == nil && current.Exists && current.SHA256 == record.Spec.AfterSHA256 && metadata.Mode == record.Spec.Mode {
				evidence.State = "applied"
				evidence.AfterSHA256 = current.SHA256
				evidence.Message = "已重新核对远端文件哈希，上传结果已确认"
				err = nil
			}
		}
		c.mu.Lock()
		if live := t.job.FileEvidence; live != nil {
			evidence.Phase = live.Phase
			evidence.Transferred = live.Transferred
			evidence.Total = live.Total
		}
		c.mu.Unlock()
		if evidence.State == "applied" {
			evidence.Phase = "completed"
			evidence.Transferred = record.Spec.Size
			evidence.Total = record.Spec.Size
		}
	} else {
		bounded, stop := context.WithTimeout(c.ctx, time.Duration(t.execution.RunTimeoutMS)*time.Millisecond)
		ctx, cancel = bounded, stop
		defer cancel()
		go func() {
			select {
			case <-t.cancel:
				cancel()
			case <-ctx.Done():
			}
		}()
		evidence, err = remote.ApplyFileSFTP(ctx, record.Spec, record.Candidate, func(dispatch func() error) error {
			_, e := c.authorizeCommit(t, &change, dispatch)
			return e
		})
		if t.execution.FileApply.ProjectSecret {
			evidence.BeforeSHA256, evidence.AfterSHA256 = "", ""
			if evidence.State == "applied" {
				current, _, check := remote.ReadEditableFile(ctx, record.Spec.Path)
				clear(current.Data)
				if check != nil || !current.Exists || current.SHA256 != record.Spec.AfterSHA256 || current.Mode != record.Spec.Mode {
					evidence.State = "unknown"
					evidence.Message = "写入后校验失败，请人工核验，勿直接重试"
					err = protocol.Fail("REMOTE_STATE_UNKNOWN", evidence.Message)
				}
			}
		}
	}
	c.mu.Lock()
	t.job.FileEvidence = evidence
	t.job.Started = evidence.State != "not_applied"
	c.mu.Unlock()
	raw, encodeErr := json.Marshal(evidence)
	if encodeErr == nil {
		c.appendOutput(t, "stdout", append(raw, '\n'))
	} else {
		err = errors.Join(err, encodeErr)
	}
	reason := "natural"
	if err != nil {
		reason = "start_failed"
	}
	c.finishExec(t, err, reason, evidence.State == "unknown")
}
