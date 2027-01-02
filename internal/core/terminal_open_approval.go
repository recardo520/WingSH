package core

import (
	"context"
	"errors"
	"time"

	"wingsh/internal/protocol"
)

// A pending terminal reserves its ID and private session binding, but opens no
// remote shell until the desktop decision has been persisted in the audit log.
func (c *Core) respondTerminalOpen(r *terminalAttachRequest, decision string) (protocol.TerminalAttachResult, error) {
	if decision == "read_only" {
		return protocol.TerminalAttachResult{}, protocol.Fail("INVALID_ARGUMENT", "新建终端需要明确批准会话与输入控制")
	}
	unlock := c.lockHostPath(r.view.HostID)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(r.authorization, r.view.HostID); err != nil {
		return protocol.TerminalAttachResult{}, err
	}
	t := r.open
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	t.outputMu.Lock()
	defer t.outputMu.Unlock()
	c.mu.Lock()
	valid := func() bool {
		c.expireTerminalRequestsLocked(time.Now())
		host := c.hostState.hosts[r.view.HostID]
		identity, err := executionDigest(host, protocol.Execution{}, r.view.ConnectionID)
		lc := c.connectionState.connections[r.view.ConnectionID]
		ok := err == nil && !c.closed && r.view.State == "pending" && c.terminalState.terminals[t.view.ID] == t && t.view.State == "pending_approval" && identity == r.identity && host.Policy == "confirm" && r.hostPolicy == "confirm" && t.view.AIAccess != "locked" && lc != nil && lc.conn != nil && lc.view.State == "ready" && lc.view.HostID == r.view.HostID
		if !ok && r.view.State == "pending" {
			r.view.State = "cancelled"
			r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "终端创建目标或授权已变化，原申请已取消")
			c.signalDomains(SnapshotDomains{Terminals: true})
		}
		return ok
	}
	if !valid() {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_ATTACH_EXPIRED", "终端创建申请已结束或目标已变化")
	}
	oldHistory := t.history
	nextHistory := oldHistory
	if decision == "allow" {
		nextHistory.Terminal.State = "opening"
		nextHistory.Terminal.AIAuthorized = true
	}
	c.mu.Unlock()
	if err := c.db.Activity(protocol.Activity{Method: "terminals.open.respond." + decision, HostID: r.view.HostID, ResourceID: t.view.ID, Caller: "desktop"}); err != nil {
		return protocol.TerminalAttachResult{}, err
	}
	if decision == "allow" {
		if err := c.db.SaveTerminalAccess(nextHistory); err != nil {
			return protocol.TerminalAttachResult{}, err
		}
	}
	c.mu.Lock()
	if !valid() {
		c.mu.Unlock()
		if decision == "allow" {
			if err := c.db.SaveTerminalAccess(oldHistory); err != nil {
				return protocol.TerminalAttachResult{}, errors.Join(protocol.Fail("STORAGE_UNAVAILABLE", "终端申请已失效，恢复历史权限失败"), err)
			}
		}
		return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_ATTACH_EXPIRED", "终端申请在保存期间已失效，未授予权限")
	}
	defer c.mu.Unlock()
	if decision == "reject" {
		r.view.State, r.failure = "rejected", protocol.Fail("PERMISSION_DENIED", "用户拒绝本次终端创建申请")
	} else {
		r.view.State, t.view.State, t.view.AIAuthorized = "approved", "opening", true
		t.history = nextHistory
	}
	c.signalDomains(SnapshotDomains{Terminals: true})
	v, req := c.terminalView(t, true), r.view
	v.InputLease = ""
	return protocol.TerminalAttachResult{Request: &req, Terminal: &v, Error: r.failure}, nil
}

func (c *Core) waitTerminalOpen(ctx context.Context, t *liveTerminal) error {
	if t.openRequest == nil {
		return nil
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		c.mu.Lock()
		c.expireTerminalRequestsLocked(time.Now())
		r := t.openRequest
		state, failure := r.view.State, r.failure
		c.mu.Unlock()
		if state == "approved" {
			return nil
		}
		if state != "pending" {
			if failure != nil {
				return failure
			}
			return protocol.Fail("TERMINAL_ATTACH_CANCELLED", "终端创建申请已结束")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
