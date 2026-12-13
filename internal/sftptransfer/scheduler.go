package sftptransfer

import (
	"context"
	"errors"
	"time"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func sftpMaxConcurrentForBudget(budget int) int {
	if budget <= 0 {
		budget = 6
	}
	if budget <= 3 {
		return 1
	}
	return 2
}

// ScheduleLocked starts queued transfers up to the per-connection budget cap.
// Must be called with Core.mu held; returns events to Emit after unlocking.
func (c *Manager) ScheduleLocked() []protocol.SFTPTransferEvent {
	var events []protocol.SFTPTransferEvent
	if c.deps.ClosedLocked() {
		return events
	}
	c.initSFTPLocked()
	for _, id := range c.transferOrder {
		tr := c.transfers[id]
		if tr == nil || tr.view.State != "queued" {
			continue
		}
		_, remote, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID)
		if err != nil {
			now := time.Now().UTC()
			tr.view.State = "failed"
			tr.view.Error = protocol.AsError(err)
			tr.view.SpeedBPS = 0
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
			continue
		}
		limit := sftpMaxConcurrentForBudget(remote.ChannelBudget())
		if c.runningByConn[tr.view.ConnectionID] >= limit {
			continue
		}
		runCtx, runCancel := context.WithCancel(c.ctx)
		c.runningByConn[tr.view.ConnectionID]++
		tr.cancel = runCancel
		tr.view.State = "running"
		tr.view.Error = nil
		tr.view.Conflict = nil
		tr.view.SpeedBPS = 0
		events = append(events, c.bumpTransferLocked(tr))
		policy := tr.policy
		c.workers.Add(1)
		go c.runSFTPTransfer(tr, remote, policy, runCtx, runCancel)
	}
	return events
}

func (c *Manager) runSFTPTransfer(tr *sftpTransfer, remote *sshconn.Connection, policy string, runCtx context.Context, runCancel context.CancelFunc) {
	defer c.workers.Done()
	defer runCancel()

	var err error
	var finalRemotePath, finalLocalPath, finalName string
	var finalBytes int64
	if tr.view.Scope == "directory" {
		if tr.view.Direction == "upload" {
			finalBytes, err = c.executeSFTPUploadDir(runCtx, tr, remote, policy)
		} else {
			finalBytes, err = c.executeSFTPDownloadDir(runCtx, tr, remote, policy)
		}
	} else if tr.view.Direction == "upload" {
		finalRemotePath, finalName, finalBytes, err = c.executeSFTPUpload(runCtx, tr, remote, policy)
	} else {
		finalLocalPath, finalName, finalBytes, err = c.executeSFTPDownload(runCtx, tr, remote, policy)
	}

	var events []protocol.SFTPTransferEvent
	c.mu.Lock()
	if c.runningByConn[tr.view.ConnectionID] > 0 {
		c.runningByConn[tr.view.ConnectionID]--
	}
	tr.cancel = nil
	tr.committing = false
	tr.view.SpeedBPS = 0
	now := time.Now().UTC()

	var conflictSig *sftpConflictSignal
	wasCanceling := tr.view.State == "canceling"
	switch {
	case err == nil:
		if finalRemotePath != "" {
			tr.view.RemotePath = finalRemotePath
		}
		if finalLocalPath != "" {
			tr.view.LocalPath = finalLocalPath
		}
		if finalName != "" {
			tr.view.FileName = finalName
		}
		tr.view.CurrentFile = ""
		tr.view.TransferredBytes = finalBytes
		tr.view.TotalBytes = finalBytes
		tr.view.State = "completed"
		tr.view.Error = nil
		tr.view.Conflict = nil
		tr.view.EndedAt = &now
	case errors.Is(err, errSFTPSkipped):
		tr.view.CurrentFile = ""
		tr.view.State = "skipped"
		tr.view.Error = nil
		tr.view.Conflict = nil
		tr.view.EndedAt = &now
	case errors.As(err, &conflictSig):
		if wasCanceling || c.deps.ClosedLocked() || runCtx.Err() != nil {
			tr.view.CurrentFile = ""
			tr.view.State = "canceled"
			tr.view.Conflict = nil
			tr.view.EndedAt = &now
		} else {
			cp := conflictSig.conflict
			tr.view.State = "awaiting_conflict"
			tr.view.Conflict = &cp
			tr.view.Error = nil
			tr.view.EndedAt = nil
		}
	case wasCanceling || c.deps.ClosedLocked():
		tr.view.CurrentFile = ""
		tr.view.State = "canceled"
		tr.view.Conflict = nil
		tr.view.Error = nil
		tr.view.EndedAt = &now
	case tr.abortErr != nil:
		tr.view.CurrentFile = ""
		tr.view.State = "failed"
		tr.view.Conflict = nil
		cp := *tr.abortErr
		tr.view.Error = &cp
		tr.view.EndedAt = &now
	case errors.Is(err, context.Canceled):
		tr.view.CurrentFile = ""
		tr.view.State = "canceled"
		tr.view.Conflict = nil
		tr.view.Error = nil
		tr.view.EndedAt = &now
	default:
		tr.view.CurrentFile = ""
		tr.view.State = "failed"
		tr.view.Conflict = nil
		tr.view.Error = protocol.AsError(err)
		tr.view.EndedAt = &now
	}
	events = append(events, c.bumpTransferLocked(tr))
	events = append(events, c.ScheduleLocked()...)
	sink := c.sink
	c.mu.Unlock()

	c.emitSFTPEvents(sink, events)
}

// beginSFTPCommit establishes a linearizable commit critical point coordinated
// with CancelTransfer under Core.mu. If cancellation, connection abort, or
// shutdown won first, commit is refused and the destination remains untouched.
func (c *Manager) beginSFTPCommit(tr *sftpTransfer, ctx context.Context) error {
	c.mu.Lock()
	if c.deps.ClosedLocked() || tr.view.State == "canceling" || tr.abortErr != nil || ctx.Err() != nil {
		c.mu.Unlock()
		return context.Canceled
	}
	if tr.view.Direction == "upload" {
		if _, _, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID); err != nil {
			c.mu.Unlock()
			return err
		}
	}
	tr.committing = true
	afterEnter := c.options.Load().AfterCommitEnter
	c.mu.Unlock()
	if afterEnter != nil {
		afterEnter(c.hookView(tr))
	}
	return nil
}

func (c *Manager) updateSFTPProgress(tr *sftpTransfer, transferred, total, speed int64) {
	c.mu.Lock()
	if tr.view.State != "running" {
		c.mu.Unlock()
		return
	}
	tr.view.TransferredBytes = transferred
	if total >= 0 {
		tr.view.TotalBytes = total
	}
	tr.view.SpeedBPS = speed
	evt := c.bumpTransferLocked(tr)
	sink := c.sink
	c.mu.Unlock()
	c.emitSFTPEvents(sink, []protocol.SFTPTransferEvent{evt})
}
