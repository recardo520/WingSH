package core

import (
	"context"
	"errors"

	"wingsh/internal/sshconn"
)

func (c *Core) run(t *task, remote *sshconn.Connection) {
	defer c.workers.Done()
	defer func() { c.mu.Lock(); t.busy = false; c.retire(t); c.schedule(); c.mu.Unlock() }()
	if t.execution.FileApply != nil {
		c.runSFTPFile(t, remote)
		return
	}
	c.runExec(t, remote)
}

// authorizeAction is the host-local commit boundary. All potentially blocking
// storage/network operations happen outside the registry lock. Once dispatch
// begins, only remote evidence can establish whether the action ran.
func (c *Core) authorizeAction(t *task, dispatch func() error) (bool, error) {
	unlock := c.lockHostPath(t.job.HostID)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(t.workspaceAuthorization, t.job.HostID); err != nil {
		return false, err
	}
	if t.execution.FileApply != nil && t.execution.FileApply.UploadID != "" {
		upload, err := c.db.Upload(t.execution.FileApply.UploadID)
		if err != nil {
			return false, err
		}
		if err := c.checkUploadAccess(upload, t.execution.DesktopFile); err != nil {
			return false, err
		}
	}
	c.mu.Lock()
	if t.job.State != "preparing" || t.authorizing || t.finalizing || c.closed || !c.allowed(t.job.HostID) && !desktopFileTask(t) || c.storageError != "" || !c.trustMatches(t) || !c.grantAllows(t) {
		c.mu.Unlock()
		return false, errors.New("启动前权限、指纹或任务状态已失效")
	}
	next := cloneJobEvidence(t.job)
	next.State = "running"
	t.authorizing = true
	err := c.persistJob(t, &next, "start_authorized", nil)
	t.authorizing = false
	if err == nil && (t.job.State != "running" || t.finalizing || c.closed || c.storageError != "" || !c.grantAllows(t)) {
		err = context.Canceled
	}
	c.mu.Unlock()
	if err != nil {
		return false, err
	}
	return true, dispatch()
}
