package core

import (
	"slices"
	"time"

	"wingsh/internal/protocol"
)

// A grant covers new jobs on a confirm host. Host policy and terminal leases
// remain independent.
type ApprovalGrant struct {
	Capabilities []string `json:"capabilities,omitempty"`
	hostKey      string
	jumpKey      string
	ID           string    `json:"id"`
	HostID       string    `json:"host_id"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func (c *Core) SetApprovalGrant(host string, minutes int) (ApprovalGrant, error) {
	return c.setApprovalGrant(host, minutes, nil)
}

func (c *Core) SetInspectionGrant(host string, capabilities []string, minutes int) (ApprovalGrant, error) {
	kinds, err := normalizeInspectAllow(capabilities)
	if err != nil {
		return ApprovalGrant{}, err
	}
	if len(kinds) == 0 {
		return ApprovalGrant{}, protocol.Fail("INVALID_ARGUMENT", "须明确选择巡检能力")
	}
	return c.setApprovalGrant(host, minutes, kinds)
}

func (c *Core) setApprovalGrant(host string, minutes int, capabilities []string) (ApprovalGrant, error) {
	if minutes != 15 && minutes != 30 {
		return ApprovalGrant{}, protocol.Fail("INVALID_ARGUMENT", "临时免确认时长仅支持 15 或 30 分钟")
	}
	unlock := c.lockHostPath(host)
	defer unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.hostState.hosts[host]
	if !ok {
		return ApprovalGrant{}, protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if c.closed || c.storageError != "" {
		return ApprovalGrant{}, protocol.Fail("STORAGE_UNAVAILABLE", "核心未就绪或审计存储不可用")
	}
	if h.Policy != "confirm" {
		return ApprovalGrant{}, protocol.Fail("INVALID_ARGUMENT", "只有逐条审批主机可授予临时免确认")
	}
	if err := c.revokeApprovalGrantLocked(host, "replaced"); err != nil {
		return ApprovalGrant{}, err
	}
	grant := ApprovalGrant{Capabilities: slices.Clone(capabilities), ID: protocol.ID("grant"), HostID: host, ExpiresAt: time.Now().UTC().Add(time.Duration(minutes) * time.Minute), hostKey: h.TrustedKey, jumpKey: c.hostState.hosts[h.JumpHostID].TrustedKey}
	c.mu.Unlock()
	err := c.db.Activity(protocol.Activity{Method: "approval_grant.created", HostID: host, ResourceID: grant.ID})
	c.mu.Lock()
	if err != nil {
		c.storageError = err.Error()
		c.signalDomains(SnapshotDomains{Hosts: true})
		return ApprovalGrant{}, err
	}
	if c.closed {
		return ApprovalGrant{}, protocol.Fail("STORAGE_UNAVAILABLE", "应用正在退出，临时授权未生效")
	}
	if c.hostState.approvalGrants == nil {
		c.hostState.approvalGrants = map[string]ApprovalGrant{}
	}
	c.hostState.approvalGrants[host] = grant
	c.signalDomains(SnapshotDomains{Hosts: true})
	return grant, nil
}

func (c *Core) RevokeApprovalGrant(host string) error {
	unlock := c.lockHostPath(host)
	defer unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.revokeApprovalGrantLocked(host, "revoked")
}

// Called with the host (or shared jump trust) gate and registry lock. Revoke before any disk I/O;
// already-dispatched jobs continue under their original supervision limits.
func (c *Core) revokeApprovalGrantLocked(host, reason string) error {
	grant, ok := c.hostState.approvalGrants[host]
	if !ok {
		return nil
	}
	delete(c.hostState.approvalGrants, host)
	c.signalDomains(SnapshotDomains{Hosts: true})
	var firstErr error
	for _, t := range c.jobState.tasks {
		if t.job.ApprovalGrantID != grant.ID || t.job.Terminal() || t.finalizing || t.job.State == "running" || t.job.State == "cancelling" {
			continue
		}
		if t.job.State == "queued" {
			if err := c.transitionUnstarted(t, "cancelled", "approval_grant_"+reason, nil, "approval_grant_"+reason); err != nil {
				firstErr = err
			}
		} else {
			c.requestCancel(t)
			if err := c.queueTaskAudit(t, "approval_grant_"+reason); err != nil {
				firstErr = err
			}
		}
	}
	c.mu.Unlock()
	err := c.db.Activity(protocol.Activity{Method: "approval_grant." + reason, HostID: host, ResourceID: grant.ID})
	c.mu.Lock()
	if err != nil {
		c.storageError = err.Error()
		c.signalDomains(SnapshotDomains{Hosts: true})
		return err
	}
	return firstErr
}

func (c *Core) grantAllows(t *task) bool {
	if t.job.InspectionAuto && (t.execution.Inspection == nil || !inspectAutoAllowed(c.hostState.hosts[t.job.HostID], t.execution.Inspection.Kind)) {
		return false
	}
	if t.job.ApprovalGrantID == "" {
		return true
	}
	g, ok := c.hostState.approvalGrants[t.job.HostID]
	return ok && g.ID == t.job.ApprovalGrantID && c.grantHostValid(t.job.HostID, g) && inspectionGrantAllows(g, t.execution.Inspection)
}

func (c *Core) grantHostValid(host string, g ApprovalGrant) bool {
	h, ok := c.hostState.hosts[host]
	return ok && h.Policy == "confirm" && h.TrustedKey == g.hostKey && c.hostState.hosts[h.JumpHostID].TrustedKey == g.jumpKey && time.Now().Before(g.ExpiresAt)
}

func (c *Core) expireApprovalGrants() {
	c.mu.Lock()
	expired := []ApprovalGrant{}
	for _, g := range c.hostState.approvalGrants {
		if !c.grantHostValid(g.HostID, g) {
			expired = append(expired, g)
		}
	}
	c.mu.Unlock()
	for _, g := range expired {
		unlock := c.lockHostPath(g.HostID)
		c.mu.Lock()
		if current, ok := c.hostState.approvalGrants[g.HostID]; ok && current.ID == g.ID {
			if err := c.revokeApprovalGrantLocked(g.HostID, "expired"); err != nil {
				c.storageError = err.Error()
				c.signalDomains(SnapshotDomains{Hosts: true})
			}
		}
		c.mu.Unlock()
		unlock()
	}
}
