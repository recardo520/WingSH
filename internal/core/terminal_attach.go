package core

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"sort"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

type terminalAttachRequest struct {
	open          *liveTerminal
	identity      string
	authorization *store.WorkspaceSession
	view          protocol.TerminalAttachRequestItem
	token         string
	tokenKey      string
	workspace     string
	hostPolicy    string
	aiAccess      string
	writeEpoch    uint64
	lastPoll      time.Time
	failure       *protocol.Error
}

func terminalAttachEnded(state string) bool {
	switch state {
	case "approved", "approved_read", "rejected", "cancelled", "expired":
		return true
	}
	return false
}

func isHumanControlMode(v protocol.TerminalView) bool {
	return (v.ControlMode == "" || v.ControlMode == "human") && v.InputOwner == "human"
}

func (c *Core) expireTerminalRequestsLocked(now time.Time) {
	for id, r := range c.terminalState.terminalAttachRequests {
		if r.view.State == "pending" && approvalPollExpired(now, r.view.ExpiresAt, r.lastPoll) {
			r.view.State = "expired"
			r.failure = protocol.Fail("TERMINAL_ATTACH_EXPIRED", "终端接管请求已过期；未授予控制权")
			c.signalDomains(SnapshotDomains{Terminals: true})
		}
		if terminalAttachEnded(r.view.State) && now.Sub(r.view.ExpiresAt) > 5*time.Minute {
			delete(c.terminalState.terminalAttachRequests, id)
		}
	}
}

func (c *Core) pendingTerminalRequestsLocked() []protocol.TerminalAttachRequestItem {
	c.expireTerminalRequestsLocked(time.Now())
	items := []protocol.TerminalAttachRequestItem{}
	for _, r := range c.terminalState.terminalAttachRequests {
		if r.view.State == "pending" {
			items = append(items, r.view)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].RequestID < items[j].RequestID
		}
		return items[i].CreatedAt.Before(items[j].CreatedAt)
	})
	return items
}

func (c *Core) invalidateTerminalRequestsLocked(hostID, terminalID, message string) {
	changed := false
	for _, r := range c.terminalState.terminalAttachRequests {
		if r.view.State != "pending" {
			continue
		}
		if (hostID != "" && r.view.HostID == hostID) || (terminalID != "" && r.view.TerminalID == terminalID) || (hostID == "" && terminalID == "") {
			r.view.State = "cancelled"
			r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", message)
			changed = true
		}
	}
	if changed {
		c.signalDomains(SnapshotDomains{Terminals: true})
	}
}

func (c *Core) terminalAttachResultLocked(r *terminalAttachRequest, requesterTokenKey string, includeToken bool) protocol.TerminalAttachResult {
	reqCopy := r.view
	res := protocol.TerminalAttachResult{Request: &reqCopy, Error: r.failure}
	if includeToken && r.view.State == "pending" {
		res.ResumeToken = r.token
	}
	if r.view.State == "approved" {
		t := c.terminalState.terminals[r.view.TerminalID]
		if t == nil || t.view.State != "ready" || !c.allowed(t.view.HostID) || t.view.AIAccess == "locked" || t.boundToken != r.tokenKey {
			res.Error = protocol.Fail("TERMINAL_ATTACH_REVOKED", "原接管已结束、被收回或控制权已变化，请检查当前终端状态")
			return res
		}
		res.GrantedMode = "control"
		v := c.terminalView(t, false)
		if includeToken && requesterTokenKey != "" && t.boundToken == requesterTokenKey && t.view.InputOwner == "ai" {
			v.InputLease = t.view.InputLease
		} else {
			v.InputLease = ""
		}
		res.Terminal = &v
	} else if r.view.State == "approved_read" {
		res.GrantedMode = "read_only"
		if t := c.terminalState.terminals[r.view.TerminalID]; t != nil {
			v := c.terminalView(t, false)
			v.InputLease = ""
			res.Terminal = &v
		}
	}
	return res
}

func (c *Core) resolveTerminalForAttachLocked(p protocol.TerminalAttachParams, scope map[string]bool) (*liveTerminal, error) {
	if p.ID != "" {
		t := c.terminalState.terminals[p.ID]
		if t == nil {
			return nil, protocol.Fail("NOT_FOUND", "终端不存在或已移除")
		}
		if !c.allowed(t.view.HostID) || (scope != nil && !scope[t.view.HostID]) {
			return nil, protocol.Fail("PERMISSION_DENIED", "此终端不在允许访问的主机或工作区范围内")
		}
		if p.HostID != "" && t.view.HostID != p.HostID {
			return nil, protocol.Fail("INVALID_ARGUMENT", "指定的终端 ID 与主机不匹配")
		}
		if p.Number > 0 && t.view.Number != p.Number {
			return nil, protocol.Fail("INVALID_ARGUMENT", "指定的终端 ID 与终端编号不匹配")
		}
		return t, nil
	}
	if p.HostID == "" || p.Number <= 0 {
		return nil, protocol.Fail("INVALID_ARGUMENT", "请提供 --id 或主机与终端编号（如 Hx 5）")
	}
	if !c.allowed(p.HostID) || (scope != nil && !scope[p.HostID]) {
		return nil, protocol.Fail("PERMISSION_DENIED", "目标主机不存在、禁止 AI 访问或不在当前工作区范围内")
	}
	var closedMatch *liveTerminal
	for _, t := range c.terminalState.terminals {
		if t.view.HostID == p.HostID && t.view.Number == p.Number {
			if t.view.State == "closed" {
				closedMatch = t
				continue
			}
			return t, nil
		}
	}
	if closedMatch != nil {
		return nil, protocol.Fail("CONNECTION_UNAVAILABLE", fmt.Sprintf("终端 #%d 已结束，不能再接管", p.Number))
	}
	return nil, protocol.Fail("NOT_FOUND", fmt.Sprintf("未找到该主机的终端 #%d", p.Number))
}

// TerminalAttach handles AI-initiated attachment to an existing terminal:
//   - auto hosts (unlocked) or single-terminal open on confirm hosts attach immediately;
//   - confirm hosts (default) create a bounded, cancellable confirmation request;
//   - locked/deny hosts reject immediately;
//   - active control by another AI or human_assisting rejects with RESOURCE_BUSY;
//   - retrying by the same active AI reuses existing control without resetting epoch/lease.
func (c *Core) TerminalAttach(ctx context.Context, p protocol.TerminalAttachParams) (protocol.TerminalAttachResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.TerminalAttachResult{}, err
	}
	if len(p.SessionToken) < 32 || len(p.SessionToken) > 128 || p.SessionID == "" || len(p.SessionID) > 64 {
		return protocol.TerminalAttachResult{}, protocol.Fail("INVALID_ARGUMENT", "接管终端需要有效的 CLI 会话身份")
	}
	if p.Caller == "" {
		p.Caller = "unspecified"
	}
	mode := p.Mode
	if mode == "" {
		mode = "control"
	}
	if mode != "control" && mode != "read_only" {
		return protocol.TerminalAttachResult{}, protocol.Fail("INVALID_ARGUMENT", "接管模式必须为 control 或 read_only")
	}
	if p.TimeoutMS == 0 {
		p.TimeoutMS = 120000
	}
	if p.TimeoutMS < 1 || p.TimeoutMS > 120000 || len(p.RequestID) > 128 || len(p.ResumeToken) > 128 || len(p.ID) > 128 || len(p.HostID) > 128 || len(p.WorkspaceID) > 128 {
		return protocol.TerminalAttachResult{}, protocol.Fail("INVALID_ARGUMENT", "终端接管参数无效，最长等待 120 秒")
	}
	scope, err := c.workspaceHostSet(p.WorkspaceID)
	if err != nil {
		return protocol.TerminalAttachResult{}, err
	}
	tokenKey := sessionKey(p.SessionToken)
	now := time.Now().UTC()

	// Polling an existing pending attach request.
	if p.RequestID != "" {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.expireTerminalRequestsLocked(now)
		r := c.terminalState.terminalAttachRequests[p.RequestID]
		if r == nil || subtle.ConstantTimeCompare([]byte(r.token), []byte(p.ResumeToken)) != 1 || r.tokenKey != tokenKey || r.view.Caller != p.Caller || r.view.SessionID != p.SessionID || r.workspace != p.WorkspaceID || r.view.RequestedMode != mode || (p.ID != "" && r.view.TerminalID != p.ID) || (p.HostID != "" && r.view.HostID != p.HostID) || (p.Number > 0 && r.view.TerminalNumber != p.Number) {
			return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_ATTACH_EXPIRED", "终端接管请求或恢复凭据无效")
		}
		r.lastPoll = now
		if r.view.State == "pending" {
			t := c.terminalState.terminals[r.view.TerminalID]
			switch {
			case c.closed:
				r.view.State = "cancelled"
				r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "应用正在退出，原接管请求已取消")
				c.signalDomains(SnapshotDomains{Terminals: true})
			case t == nil || t.view.State != "ready":
				r.view.State = "cancelled"
				r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "等待期间终端已关闭，接管请求已取消")
				c.signalDomains(SnapshotDomains{Terminals: true})
			case !c.allowed(r.view.HostID) || (scope != nil && !scope[r.view.HostID]):
				r.view.State = "cancelled"
				r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "等待期间主机权限或工作区范围已变化")
				c.signalDomains(SnapshotDomains{Terminals: true})
			case t.view.AIAccess == "locked":
				r.view.State = "cancelled"
				r.failure = protocol.Fail("TERMINAL_LOCKED", "终端已被人工锁定，接管请求已取消")
				c.signalDomains(SnapshotDomains{Terminals: true})
			case !isHumanControlMode(t.view) || t.view.WriteEpoch != r.writeEpoch:
				r.view.State = "cancelled"
				r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "等待期间终端控制权已变化，请重新检查状态")
				c.signalDomains(SnapshotDomains{Terminals: true})
			}
		}
		return c.terminalAttachResultLocked(r, tokenKey, true), nil
	}

	// Resolve target terminal under registry lock, then acquire canonical host/terminal locks.
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	target, err := c.resolveTerminalForAttachLocked(p, scope)
	if err != nil {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, err
	}
	hostID := target.view.HostID
	termID := target.view.ID
	c.mu.Unlock()

	unlock := c.lockHostPath(hostID)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(workspaceAuthorization(ctx), hostID); err != nil {
		return protocol.TerminalAttachResult{}, err
	}
	target.persistMu.Lock()
	defer target.persistMu.Unlock()
	target.outputMu.Lock()
	defer target.outputMu.Unlock()

	c.mu.Lock()
	if c.closed || c.terminalState.terminals[termID] != target {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("NOT_FOUND", "终端不存在或应用正在退出")
	}
	if !c.allowed(hostID) || (scope != nil && !scope[hostID]) {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问或不在当前工作区范围内")
	}
	if target.view.State != "ready" {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("CONNECTION_UNAVAILABLE", "终端尚未就绪或已结束")
	}
	now = time.Now().UTC()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, err
	}
	c.expireTerminalRequestsLocked(now)
	if target.view.AIAccess == "locked" {
		num := target.view.Number
		c.mu.Unlock()
		if num > 0 {
			return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_LOCKED", fmt.Sprintf("终端 #%d 已人工锁定，禁止 AI 接管；如需使用请在桌面解除锁定", num))
		}
		return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_LOCKED", "此终端已人工锁定，禁止 AI 接管；如需使用请在桌面解除锁定")
	}

	// Human assist pause: never allow attach to override or hijack human assistance.
	if target.view.ControlMode == "human_assisting" {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("RESOURCE_BUSY", "此终端正在人工协助中，请等待用户在桌面点击「让 AI 继续」后通过 term screen 继续")
	}

	// Already controlled by AI: same AI idempotently reuses without mutating epoch/lease;
	// any different AI session or caller is strictly rejected.
	if target.view.ControlMode == "ai_active" || target.view.InputOwner == "ai" {
		sameSession := target.boundToken != "" && target.boundToken == tokenKey && (target.boundCaller == "" || target.boundCaller == p.Caller)
		if !sameSession {
			c.mu.Unlock()
			return protocol.TerminalAttachResult{}, protocol.Fail("RESOURCE_BUSY", "此终端正由其他 AI 会话控制中，不可抢占；请为不同 Agent 使用独立 --session")
		}
		if mode == "read_only" {
			if !target.view.ReadAllowed || target.view.AIReadPaused {
				c.mu.Unlock()
				return protocol.TerminalAttachResult{}, protocol.Fail("PERMISSION_DENIED", "此终端当前未开启 AI 读屏权限")
			}
			v := c.terminalView(target, false)
			v.InputLease = ""
			c.mu.Unlock()
			return protocol.TerminalAttachResult{Terminal: &v, GrantedMode: "read_only", Reused: true}, nil
		}
		v := c.terminalView(target, false)
		v.InputLease = target.view.InputLease
		c.mu.Unlock()
		return protocol.TerminalAttachResult{Terminal: &v, GrantedMode: "control", Reused: true}, nil
	}

	// Read-only attach on an already readable human terminal reuses read-only immediately without elevating control.
	if mode == "read_only" && c.terminalReadable(target, false, p.SessionToken, p.Caller) {
		v := c.terminalView(target, false)
		v.InputLease = ""
		c.mu.Unlock()
		return protocol.TerminalAttachResult{Terminal: &v, GrantedMode: "read_only", Reused: true}, nil
	}

	host := c.hostState.hosts[hostID]
	directAllowed := host.Policy == "auto" || target.view.AIAccess == "open"
	if directAllowed {
		nextView := target.view
		nextToken := target.boundToken
		nextCaller := target.boundCaller
		auditMethod := "terminals.attach.read_only"
		if mode == "read_only" {
			nextView.ReadAllowed = true
			nextView.AIReadPaused = false
		} else {
			auditMethod = "terminals.attach.control"
			nextView.AIAuthorized = true
			nextView.ControlMode = "ai_active"
			nextView.InputOwner = "ai"
			nextView.ReadAllowed = true
			nextView.AIReadPaused = false
			nextView.InputLease = protocol.ID("lease")
			nextView.BoundSession = p.SessionID
			nextView.BoundCaller = p.Caller
			nextView.WriteEpoch++
			nextToken = tokenKey
			nextCaller = p.Caller
		}
		oldHistory := target.history
		nextHistory := target.history
		nextHistory.Terminal = nextView
		c.mu.Unlock()

		auditErr := c.db.Activity(protocol.Activity{Caller: p.Caller, Method: auditMethod, HostID: hostID, ResourceID: termID})
		var persistErr error
		if auditErr == nil && target.archive != nil {
			persistErr = c.db.SaveTerminalAccess(nextHistory)
		} else if auditErr == nil && target.history.Terminal.ID != "" {
			persistErr = c.db.SaveTerminalAccess(nextHistory)
		}
		c.mu.Lock()
		if auditErr != nil || persistErr != nil {
			c.mu.Unlock()
			return protocol.TerminalAttachResult{}, errors.Join(auditErr, persistErr)
		}
		if ctx.Err() != nil || c.closed || target.view.State != "ready" {
			c.mu.Unlock()
			var rollbackErr error
			if target.history.Terminal.ID != "" {
				rollbackErr = c.db.SaveTerminalAccess(oldHistory)
			}
			return protocol.TerminalAttachResult{}, errors.Join(protocol.Fail("TERMINAL_ATTACH_CANCELLED", "接管在提交期间已取消，未授予控制权"), rollbackErr)
		}
		target.view = nextView
		target.history = nextHistory
		target.boundToken = nextToken
		target.boundCaller = nextCaller
		if mode == "control" {
			target.workspaceAuthorization = workspaceAuthorization(ctx)
			target.inputTail = ""
			target.observedEpoch = 0
			target.shield.Store(false)
			c.invalidateTerminalRequestsLocked("", termID, "终端已被直接接管")
		}
		v := c.terminalView(target, false)
		if mode == "control" {
			v.InputLease = target.view.InputLease
		} else {
			v.InputLease = ""
		}
		c.signalDomains(SnapshotDomains{Terminals: true})
		c.mu.Unlock()
		return protocol.TerminalAttachResult{Terminal: &v, GrantedMode: mode}, nil
	}

	// Confirm host with default per-terminal access: create a single pending confirmation request.
	if c.terminalState.terminalAttachRequests == nil {
		c.terminalState.terminalAttachRequests = map[string]*terminalAttachRequest{}
	}
	for _, existing := range c.terminalState.terminalAttachRequests {
		if existing.view.State == "pending" && existing.view.TerminalID == termID {
			if existing.tokenKey == tokenKey && existing.view.Caller == p.Caller && existing.view.SessionID == p.SessionID && existing.workspace == p.WorkspaceID && existing.view.RequestedMode == mode {
				existing.lastPoll = time.Now().UTC()
				res := c.terminalAttachResultLocked(existing, tokenKey, true)
				res.Reused = true
				c.mu.Unlock()
				return res, nil
			}
			c.mu.Unlock()
			return protocol.TerminalAttachResult{}, protocol.Fail("RESOURCE_BUSY", "该终端已有等待桌面确认的接管请求，请先在桌面处理或取消后再试")
		}
	}
	for len(c.terminalState.terminalAttachRequests) >= 128 {
		var oldest *terminalAttachRequest
		for _, prior := range c.terminalState.terminalAttachRequests {
			if terminalAttachEnded(prior.view.State) && (oldest == nil || prior.view.CreatedAt.Before(oldest.view.CreatedAt)) {
				oldest = prior
			}
		}
		if oldest == nil {
			break
		}
		delete(c.terminalState.terminalAttachRequests, oldest.view.RequestID)
	}
	if len(c.terminalState.terminalAttachRequests) >= 128 {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("QUOTA_EXCEEDED", "终端接管请求已达上限，请等待旧请求过期")
	}

	reqItem := protocol.TerminalAttachRequestItem{
		RequestID:      protocol.ID("treq"),
		TerminalID:     termID,
		TerminalNumber: target.view.Number,
		HostID:         hostID,
		Caller:         p.Caller,
		SessionID:      p.SessionID,
		RequestedMode:  mode,
		State:          "pending",
		CreatedAt:      now,
		ExpiresAt:      now.Add(time.Duration(p.TimeoutMS) * time.Millisecond),
	}
	r := &terminalAttachRequest{
		authorization: workspaceAuthorization(ctx),
		view:          reqItem,
		token:         protocol.ID("tresume"),
		tokenKey:      tokenKey,
		workspace:     p.WorkspaceID,
		hostPolicy:    host.Policy,
		aiAccess:      target.view.AIAccess,
		writeEpoch:    target.view.WriteEpoch,
		lastPoll:      now,
	}
	c.terminalState.terminalAttachRequests[reqItem.RequestID] = r
	res := c.terminalAttachResultLocked(r, tokenKey, true)
	c.signalDomains(SnapshotDomains{Terminals: true})
	c.mu.Unlock()

	if c.notify != nil {
		actionLabel := "接管"
		if mode == "read_only" {
			actionLabel = "只读"
		}
		caller := p.Caller
		if caller == "unspecified" {
			caller = "未知调用方"
		}
		c.notify("AI 请求"+actionLabel+"终端", fmt.Sprintf("请在 WingSH 桌面确认是否允许 %s %s「%s」终端 #%d。", caller, actionLabel, host.Name, target.view.Number))
	}
	return res, nil
}

func (c *Core) CancelTerminalAttachResult(p protocol.TerminalAttachParams) (protocol.TerminalAttachResult, error) {
	if p.RequestID == "" || p.ResumeToken == "" || len(p.SessionToken) < 32 {
		return protocol.TerminalAttachResult{}, protocol.Fail("INVALID_ARGUMENT", "取消终端接管请求缺少凭据")
	}
	if p.Caller == "" {
		p.Caller = "unspecified"
	}
	tokenKey := sessionKey(p.SessionToken)
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.terminalState.terminalAttachRequests[p.RequestID]
	if r == nil || subtle.ConstantTimeCompare([]byte(r.token), []byte(p.ResumeToken)) != 1 || r.tokenKey != tokenKey || r.view.Caller != p.Caller {
		return protocol.TerminalAttachResult{}, protocol.Fail("NOT_FOUND", "终端接管请求不存在")
	}
	if r.view.State == "pending" {
		r.view.State = "cancelled"
		r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "终端接管请求已取消，未授予控制权")
		c.signalDomains(SnapshotDomains{Terminals: true})
	}
	return c.terminalAttachResultLocked(r, tokenKey, true), nil
}

// RespondTerminalRequest is desktop-only. A cancelled or expired request can
// never be resurrected into a grant, and a read_only decision never grants input.
func (c *Core) RespondTerminalRequest(id, decision string) (protocol.TerminalAttachResult, error) {
	if decision != "allow" && decision != "read_only" && decision != "reject" {
		return protocol.TerminalAttachResult{}, protocol.Fail("INVALID_ARGUMENT", "终端接管决定无效")
	}
	c.mu.Lock()
	r := c.terminalState.terminalAttachRequests[id]
	if r == nil {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("NOT_FOUND", "终端接管请求不存在")
	}
	hostID := r.view.HostID
	termID := r.view.TerminalID
	t := c.terminalState.terminals[termID]
	c.mu.Unlock()
	if r.open != nil {
		return c.respondTerminalOpen(r, decision)
	}

	if t == nil {
		c.mu.Lock()
		if r.view.State == "pending" {
			r.view.State = "cancelled"
			r.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "终端已关闭，接管请求已取消")
			c.signalDomains(SnapshotDomains{Terminals: true})
		}
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_ATTACH_EXPIRED", "终端已关闭或原请求已结束")
	}

	unlock := c.lockHostPath(hostID)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(r.authorization, hostID); err != nil {
		return protocol.TerminalAttachResult{}, err
	}
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	t.outputMu.Lock()
	defer t.outputMu.Unlock()

	c.mu.Lock()
	now := time.Now().UTC()
	c.expireTerminalRequestsLocked(now)
	if c.closed || r.view.State != "pending" || c.terminalState.terminals[termID] != t || t.view.State != "ready" || !c.allowed(hostID) || t.view.AIAccess == "locked" || !isHumanControlMode(t.view) || t.view.WriteEpoch != r.writeEpoch {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_ATTACH_EXPIRED", "原接管请求已取消、过期或终端状态已变化，未授予权限")
	}
	if r.view.RequestedMode == "read_only" && decision == "allow" {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("INVALID_ARGUMENT", "此请求仅申请只读屏幕，不能顺带授予输入控制权")
	}
	c.mu.Unlock()

	if err := c.db.Activity(protocol.Activity{Method: "terminals.attach.respond." + decision, HostID: hostID, ResourceID: termID}); err != nil {
		return protocol.TerminalAttachResult{}, err
	}

	c.mu.Lock()
	c.expireTerminalRequestsLocked(time.Now().UTC())
	if c.closed || r.view.State != "pending" || c.terminalState.terminals[termID] != t || t.view.State != "ready" || !c.allowed(hostID) || t.view.AIAccess == "locked" || !isHumanControlMode(t.view) || t.view.WriteEpoch != r.writeEpoch {
		c.mu.Unlock()
		return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_ATTACH_EXPIRED", "原接管请求已取消、过期或终端状态已变化，未授予权限")
	}
	if decision == "reject" {
		r.view.State = "rejected"
		r.failure = protocol.Fail("PERMISSION_DENIED", "用户拒绝本次终端接管请求")
		res := c.terminalAttachResultLocked(r, "", false)
		c.signalDomains(SnapshotDomains{Terminals: true})
		c.mu.Unlock()
		return res, nil
	}

	oldHistory := t.history
	nextView := t.view
	if decision == "read_only" {
		// Strictly read-only: never touch control_mode, input_owner, ai_authorized, lease, or bound session.
		nextView.ReadAllowed = true
		nextView.AIReadPaused = false
	} else {
		nextView.AIAuthorized = true
		nextView.ControlMode = "ai_active"
		nextView.InputOwner = "ai"
		nextView.ReadAllowed = true
		nextView.AIReadPaused = false
		nextView.InputLease = protocol.ID("lease")
		nextView.BoundSession = r.view.SessionID
		nextView.BoundCaller = r.view.Caller
		nextView.WriteEpoch++
	}
	nextHistory := t.history
	nextHistory.Terminal = nextView
	hasPersistedRow := t.history.Terminal.ID != ""
	c.mu.Unlock()

	if hasPersistedRow {
		if err := c.db.SaveTerminalAccess(nextHistory); err != nil {
			return protocol.TerminalAttachResult{}, err
		}
	}

	c.mu.Lock()
	c.expireTerminalRequestsLocked(time.Now().UTC())
	// A cancelled/expired request must never be activated by a delayed approval.
	if c.closed || r.view.State != "pending" || c.terminalState.terminals[termID] != t || t.view.State != "ready" || !c.allowed(hostID) || t.view.AIAccess == "locked" || !isHumanControlMode(t.view) || t.view.WriteEpoch != r.writeEpoch {
		c.mu.Unlock()
		if hasPersistedRow {
			if err := c.db.SaveTerminalAccess(oldHistory); err != nil {
				return protocol.TerminalAttachResult{}, errors.Join(protocol.Fail("STORAGE_UNAVAILABLE", "接管已取消，但恢复历史权限失败"), err)
			}
		}
		return protocol.TerminalAttachResult{}, protocol.Fail("TERMINAL_ATTACH_EXPIRED", "原接管请求在保存期间已取消或过期，未授予权限")
	}

	t.view = nextView
	t.history = nextHistory
	if decision == "allow" {
		t.workspaceAuthorization = r.authorization
		t.boundToken = r.tokenKey
		t.boundCaller = r.view.Caller
		t.inputTail = ""
		t.observedEpoch = 0
		t.shield.Store(false)
		r.view.State = "approved"
	} else {
		r.view.State = "approved_read"
	}
	res := c.terminalAttachResultLocked(r, "", false)
	c.signalDomains(SnapshotDomains{Terminals: true})
	c.mu.Unlock()
	return res, nil
}

func (c *Core) appendPendingTerminalsLocked(items []protocol.PendingItem, workspace string, allowed map[string]bool, now time.Time) []protocol.PendingItem {
	for _, t := range c.terminalState.terminals {
		if !allowed[t.view.HostID] || !c.terminalDiscoverable(t, false) || t.workspaceAuthorization != nil && t.workspaceAuthorization.WorkspaceID != workspace {
			continue
		}
		items = append(items, protocol.PendingItem{Kind: "terminal", ID: t.view.ID, HostID: t.view.HostID, State: t.view.State})
	}
	for _, r := range c.terminalState.terminalAttachRequests {
		if r.workspace == workspace && allowed[r.view.HostID] && r.view.State == "pending" && !approvalPollExpired(now, r.view.ExpiresAt, r.lastPoll) {
			items = append(items, protocol.PendingItem{Kind: "terminal_request", ID: r.view.RequestID, HostID: r.view.HostID, State: "pending"})
		}
	}
	return items
}
