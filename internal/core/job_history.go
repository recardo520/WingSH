package core

import (
	"errors"
	"strings"

	"wingsh/internal/protocol"
)

func (c *Core) DesktopJobs(p protocol.ListParams) (protocol.Page[protocol.Job], error) {
	ids, err := c.db.JobHostIDs()
	if err != nil {
		return protocol.Page[protocol.Job]{}, err
	}
	scope, err := c.workspaceHostSet(p.WorkspaceID)
	if err != nil {
		return protocol.Page[protocol.Job]{}, err
	}
	if scope != nil {
		filtered := []string{}
		for _, id := range ids {
			if scope[id] {
				filtered = append(filtered, id)
			}
		}
		ids = filtered
	}
	page, err := c.db.Jobs(p, ids)
	if err != nil {
		return page, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, j := range page.Items {
		if t := c.jobState.tasks[j.ID]; t != nil {
			live := c.taskView(t)
			live.Archived = j.Archived
			page.Items[i] = live
		}
	}
	return page, nil
}

func (c *Core) ChangeHistory(id string, archived, purge bool) error {
	j, err := c.db.Job(id)
	if err != nil {
		return err
	}
	keyGate := c.submissionGate(j.IdempotencyKey)
	keyGate.Lock()
	defer keyGate.Unlock()
	unlock := c.lockHostPath(j.HostID)
	defer unlock()
	c.mu.Lock()
	t := c.jobState.tasks[id]
	if c.closed || c.jobState.pendingTaskAudits[id] != "" || t != nil && (t.busy || t.finalizing || t.job.Unresolved()) {
		c.mu.Unlock()
		return protocol.Fail("RESOURCE_BUSY", "任务仍在运行或提交审计")
	}
	c.mu.Unlock()
	if t != nil {
		t.persistMu.Lock()
		defer t.persistMu.Unlock()
	}
	err = c.db.ChangeHistory(id, archived, purge)
	if err != nil {
		// The main transaction can commit the tombstone before physical log
		// cleanup fails. Forget the task as soon as that tombstone is durable.
		current, readErr := c.db.Job(id)
		if !purge || !current.Purged {
			return errors.Join(err, readErr)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if t != nil {
		if purge {
			c.forget(t)
		} else {
			t.job.Archived = archived
		}
	}
	c.signalDomains(SnapshotDomains{Jobs: true})
	return err
}

// ResolveUnresolvedJob is a desktop-only audited escape hatch for unknown jobs
// whose remote execution outcome must be acknowledged manually.
func (c *Core) ResolveUnresolvedJob(id, note string) (protocol.Job, error) {
	note = strings.TrimSpace(note)
	if len(note) > 200 {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "结项说明最多 200 字节")
	}
	for _, r := range note {
		if r < 0x20 || r == 0x7f {
			return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "结项说明不能包含控制字符")
		}
	}
	if note == "" {
		note = "已人工核实远端状态"
	}
	j, err := c.db.Job(id)
	if err != nil {
		return protocol.Job{}, err
	}
	unlock := c.lockHostPath(j.HostID)
	defer unlock()
	c.mu.Lock()
	t := c.jobState.tasks[id]
	if c.closed || c.jobState.pendingTaskAudits[id] != "" || t != nil && (t.busy || t.finalizing || !t.job.Terminal()) {
		c.mu.Unlock()
		return protocol.Job{}, protocol.Fail("RESOURCE_BUSY", "任务仍在运行或提交审计")
	}
	c.mu.Unlock()
	if t != nil {
		t.persistMu.Lock()
		defer t.persistMu.Unlock()
	}
	resolved, err := c.db.ResolveUnresolvedJob(id, note)
	if err != nil {
		return protocol.Job{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if t != nil {
		t.job.ResolvedManually = resolved.ResolvedManually
		t.job.ResolutionNote = resolved.ResolutionNote
		t.job.ResolvedAt = resolved.ResolvedAt

		t.job.UpdatedAt = resolved.UpdatedAt
	}
	c.signalDomains(SnapshotDomains{Jobs: true})
	return resolved, nil
}
