package core

import (
	"context"
	"errors"

	"wingsh/internal/sshconn"
)

func (c *Core) run(t *task, remote *sshconn.Connection) {
	defer c.workers.Done()
	defer func() { c.mu.Lock(); t.busy = false; c.retire(t); c.schedule(); c.mu.Unlock() }()
	if err := c.activateSecretUse(t); err != nil {
		c.finishExec(t, err, "start_failed", false)
		return
	}
	if t.execution.FileApply != nil {
		c.runSFTPFile(t, remote)
		return
	}
	if t.execution.CredentialUse != nil {
		c.runCredentialUse(t)
		return
	}
	if t.execution.PrivilegedFile != nil {
		c.runPrivilegedFile(t, remote)
		return
	}
	c.runExec(t, remote)
}

func (t *task) authorizedWorkspace(id string) bool {
	return t.workspaceAuthorization != nil && t.workspaceAuthorization.WorkspaceID == id && id != ""
}

// The host gate must stay held until the checked operation is dispatched.
func (c *Core) checkTaskWorkspace(t *task) error {
	return c.checkWorkspaceAuthorization(t.workspaceAuthorization, t.job.HostID)
}

func (c *Core) authorizeAction(t *task, dispatch func() error) (bool, error) {
	return c.authorizeCommit(t, nil, dispatch)
}

// authorizeCommit is the host-local commit boundary. All potentially blocking
// storage/network operations happen outside the registry lock. Once dispatch
// begins, only remote evidence can establish whether the action ran.
func (c *Core) authorizeCommit(t *task, change *secretChange, dispatch func() error) (bool, error) {
	unlock := c.lockHostPath(t.job.HostID)
	defer unlock()
	if err := c.checkTaskWorkspace(t); err != nil {
		return false, err
	}
	if t.execution.SudoSecret != "" {
		if err := c.checkSudoTask(t); err != nil {
			return false, err
		}
	}
	if t.execution.CredentialUse != nil {
		if err := c.checkSecretTask(t, t.execution.CredentialUse.Key); err != nil {
			return false, err
		}
	}
	if f := t.execution.FileApply; f != nil {
		if f.ProjectSecret {
			if change == nil || change.Spec.ChangeID != f.ChangeID || !t.authorizedWorkspace(change.Workspace) {
				return false, secretDenied()
			}
			trust, err := c.secretTrust(change.Workspace, t.job.HostID)
			if err != nil || trust != change.Trust {
				return false, secretDenied()
			}
			c.secrets.mu.Lock()
			err = change.check(c.secrets.catalog, t.job.HostID, false)
			c.secrets.mu.Unlock()
			if err != nil || c.secrets.locked() {
				return false, secretDenied()
			}
		} else if c.secrets.protected(t.job.HostID, f.Path) {
			return false, secretDenied()
		}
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
