package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"wingsh/internal/protocol"
	vtmodel "wingsh/internal/terminal"
)

type cliSession struct {
	ID, Caller, token string
	LastSeen          time.Time
}

func sessionKey(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func (c *Core) registerCLISession(req protocol.Request) error {
	if req.SessionToken == "" && req.SessionID == "" {
		return nil
	}
	if len(req.SessionToken) < 32 || len(req.SessionToken) > 128 || req.SessionID == "" || len(req.SessionID) > 64 {
		return protocol.Fail("INVALID_ARGUMENT", "CLI 会话凭据无效")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.terminalState.cliSessions == nil {
		c.terminalState.cliSessions = map[string]*cliSession{}
	}
	key := sessionKey(req.SessionToken)
	if existing := c.terminalState.cliSessions[key]; existing != nil {
		if existing.ID != req.SessionID {
			return protocol.Fail("PERMISSION_DENIED", "CLI 会话绑定不匹配")
		}
		if existing.Caller != req.Caller {
			return protocol.Fail("PERMISSION_DENIED", "CLI 会话凭据与调用方不匹配，请为不同 AI 设置独立 --session 或 WINGSH_SESSION")
		}
		existing.LastSeen = time.Now()
		return nil
	}
	for k, s := range c.terminalState.cliSessions {
		if time.Since(s.LastSeen) > 24*time.Hour {
			delete(c.terminalState.cliSessions, k)
		}
	}
	if len(c.terminalState.cliSessions) >= 256 {
		return protocol.Fail("QUOTA_EXCEEDED", "CLI 会话过多")
	}
	c.terminalState.cliSessions[key] = &cliSession{ID: req.SessionID, Caller: req.Caller, token: key, LastSeen: time.Now()}
	return nil
}

func (c *Core) TerminalSession(p protocol.TerminalParams) (protocol.TerminalView, error) {
	scope, err := c.workspaceHostSet(p.WorkspaceID)
	if err != nil {
		return protocol.TerminalView{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.terminalState.terminals[p.ID]
	if p.ID == "" && p.SessionToken != "" {
		for _, candidate := range c.terminalState.terminals {
			if candidate.boundToken != sessionKey(p.SessionToken) || (candidate.boundCaller != "" && p.Caller != "" && candidate.boundCaller != p.Caller) || !candidate.view.AIAuthorized || candidate.view.AIAccess == "locked" || candidate.view.State != "ready" || !c.allowed(candidate.view.HostID) || scope != nil && !scope[candidate.view.HostID] {
				continue
			}
			if t != nil {
				return protocol.TerminalView{}, protocol.Fail("SESSION_AMBIGUOUS", "当前 AI 会话有多个获授权终端，请先 term ls 并用 --id 选择")
			}
			t = candidate
		}
	}
	if t == nil {
		return protocol.TerminalView{}, protocol.Fail("NOT_FOUND", "终端不存在")
	}
	if !c.allowed(t.view.HostID) || t.view.AIAccess == "locked" || scope != nil && !scope[t.view.HostID] || t.boundToken == "" || t.boundToken != sessionKey(p.SessionToken) || (t.boundCaller != "" && p.Caller != "" && t.boundCaller != p.Caller) {
		return protocol.TerminalView{}, protocol.Fail("PERMISSION_DENIED", "终端未授权给此 CLI 会话")
	}
	v := c.terminalView(t, false)
	if r := t.openRequest; r != nil && r.view.State == "pending" {
		r.lastPoll = time.Now()
	}
	if v.InputOwner == "ai" {
		v.InputLease = t.view.InputLease
	} else {
		v.InputLease = ""
	}
	return v, nil
}

func (c *Core) TerminalRevokeAI(id string) (protocol.TerminalView, error) {
	return c.changeTerminalControl(id, "revoke", false)
}
func (c *Core) TerminalHumanTakeover(id string, shield bool) (protocol.TerminalView, error) {
	return c.changeTerminalControl(id, "takeover", shield)
}
func (c *Core) TerminalResumeAI(id string) (protocol.TerminalView, error) {
	return c.changeTerminalControl(id, "resume", false)
}

// TerminalSetAIAccess sets per-terminal AI attachment access ("default" | "open" | "locked").
// Desktop-only; locking immediately revokes active AI control and cancels pending attach requests.
func (c *Core) TerminalSetAIAccess(id, access string) (protocol.TerminalView, error) {
	switch access {
	case "default", "open", "locked":
		return c.changeTerminalControl(id, "access:"+access, false)
	default:
		return protocol.TerminalView{}, protocol.Fail("INVALID_ARGUMENT", "终端 AI 访问策略必须为 default、open 或 locked")
	}
}

func (c *Core) changeTerminalControl(id, action string, flag bool) (protocol.TerminalView, error) {
	c.mu.Lock()
	t := c.terminalState.terminals[id]
	c.mu.Unlock()
	if t == nil {
		return protocol.TerminalView{}, protocol.Fail("NOT_FOUND", "终端不存在")
	}
	unlock := c.lockHostPath(t.view.HostID)
	defer unlock()
	// Host gates already exclude all human/AI input. Never hold the reply
	// gate across model/output locks: a full VT reply queue needs it to drain.
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	// Serialize the sensitive boundary with both stdout/stderr and projection reads.
	t.outputMu.Lock()
	defer t.outputMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.view.State == "closed" || t.view.State == "closing" {
		return t.view, protocol.Fail("CONNECTION_UNAVAILABLE", "终端已经结束")
	}
	allowOnDeny := action == "revoke" || action == "access:locked" || action == "access:default"
	if !allowOnDeny && !c.allowed(t.view.HostID) {
		return t.view, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
	}
	v := t.view
	token := t.boundToken
	caller := t.boundCaller
	bumpEpoch := false
	invalidateRequests := false
	switch action {
	case "takeover":
		if !v.AIAuthorized || token == "" || v.ControlMode != "ai_active" && !(v.ControlMode == "human_assisting" && t.protectionFailed) {
			return v, protocol.Fail("INVALID_ARGUMENT", "此终端当前没有可暂停的 AI 控制权")
		}
		v.ControlMode = "human_assisting"
		v.InputOwner = "human"
		v.AIReadPaused = flag
		if flag {
			v.AIHistoryProtected = true
		}
		bumpEpoch = true
		invalidateRequests = true
	case "resume":
		if !v.AIAuthorized || token == "" || v.ControlMode != "human_assisting" || v.AIAccess == "locked" {
			return v, protocol.Fail("INVALID_ARGUMENT", "原 AI 授权已撤销或终端已锁定，不能恢复")
		}
		v.ControlMode = "ai_active"
		v.InputOwner = "ai"
		v.AIReadPaused = false
		bumpEpoch = true
	case "revoke", "access:locked":
		v.ControlMode = "human"
		v.InputOwner = "human"
		v.AIAuthorized = false
		v.AIReadPaused = false
		v.ReadAllowed = false
		v.AIAccess = "locked"
		v.InputLease = ""
		v.BoundSession = ""
		v.BoundCaller = ""
		token = ""
		caller = ""
		// Keep all output isolated after revocation until a fresh control grant.
		t.shield.Store(true)
		bumpEpoch = true
		invalidateRequests = true
	case "access:default":
		v.AIAccess = "default"
	case "access:open":
		if v.ControlMode == "human_assisting" {
			return v, protocol.Fail("INVALID_ARGUMENT", "人工协助期间请先交回 AI 或收回控制权")
		}
		v.AIAccess = "open"
	default:
		return v, protocol.Fail("INVALID_ARGUMENT", "终端交接动作无效")
	}
	// Takeover, resume and revoke/lock advance the input epoch; default/open preserve it.
	if bumpEpoch {
		v.WriteEpoch++
	}
	history := t.history
	history.Terminal = v
	var replacement *vtmodel.Model
	if v.AIHistoryProtected && (t.aiModel == nil || action == "resume") {
		screen := t.model.Snapshot()
		var err error
		replacement, err = vtmodel.NewReplay(screen.Columns, screen.Rows)
		if err != nil {
			return t.view, err
		}
		if err = replacement.Append([]byte("[人工协助内容已隐藏；请查看后续输出，不要重发协助前的命令]\r\n")); err != nil {
			replacement.Close()
			return t.view, err
		}
	}
	grant := action == "resume" || action == "access:open" || action == "access:default"
	hasPersistedRow := t.history.Terminal.ID != ""
	c.mu.Unlock()
	auditErr := c.db.Activity(protocol.Activity{Method: "terminals." + action, HostID: v.HostID, ResourceID: id})
	var persistErr error
	if (auditErr == nil || !grant) && hasPersistedRow {
		persistErr = c.db.SaveTerminalAccess(history)
	}
	c.mu.Lock()
	if grant && (auditErr != nil || persistErr != nil) {
		if replacement != nil {
			replacement.Close()
		}
		return t.view, errors.Join(auditErr, persistErr)
	}
	// A failed audit cannot leave AI in control after an explicit revoke/lock. If the
	// historical read fence cannot persist, block further human bytes as well.
	if replacement != nil {
		if t.aiModel != nil {
			t.aiModel.Close()
		}
		t.aiModel = replacement
	}
	t.view = v
	t.history = history
	t.boundToken = token
	t.boundCaller = caller
	if bumpEpoch {
		t.inputTail = ""
		t.observedEpoch = 0
	}
	t.shield.Store(v.AIReadPaused)
	t.protectionFailed = persistErr != nil
	if invalidateRequests {
		c.invalidateTerminalRequestsLocked("", id, "终端控制权已由人工变更，原接管请求已取消")
	}
	c.signalDomains(SnapshotDomains{Terminals: true})
	return c.terminalView(t, true), errors.Join(auditErr, persistErr)
}

// Caller holds the host gate and Core.mu. Persistence releases Core.mu before waiting
// for persistMu, then returns with Core.mu held so policy publication stays coordinated.
func (c *Core) revokeTerminalsForHostPolicyLocked(old, h protocol.Host) error {
	if h.Policy == "deny" || old.Policy == "auto" && h.Policy != "auto" {
		c.invalidateTerminalRequestsLocked(h.ID, "", "等待期间主机策略已变更")
	}
	return c.revokeTerminalGrantsLocked(func(t *liveTerminal) bool {
		return t.view.HostID == h.ID && (h.Policy == "deny" || old.Policy == "auto" && h.Policy != "auto")
	})
}

func (c *Core) revokeWorkspaceTerminalsLocked(workspace string, hosts map[string]bool) error {
	for _, request := range c.terminalState.terminalAttachRequests {
		if request.workspace == workspace && request.view.State == "pending" && (hosts == nil || hosts[request.view.HostID]) {
			request.view.State = "cancelled"
			request.failure = protocol.Fail("TERMINAL_ATTACH_CANCELLED", "项目授权已撤销，接管请求已取消")
		}
	}
	return c.revokeTerminalGrantsLocked(func(t *liveTerminal) bool {
		return t.workspaceAuthorization != nil && t.workspaceAuthorization.WorkspaceID == workspace && (hosts == nil || hosts[t.view.HostID])
	})
}

// Caller holds every affected host gate and Core.mu. This is the sole mutation
// path for invalidating live grants after host-policy or workspace revocation.
func (c *Core) revokeTerminalGrantsLocked(affected func(*liveTerminal) bool) error {
	var updateErr error
	revokedTerminals := []*liveTerminal{}
	shieldBarriers := []*liveTerminal{}
	for _, terminal := range c.terminalState.terminals {
		if affected(terminal) {
			terminal.view.InputOwner, terminal.view.InputLease, terminal.view.ReadAllowed = "human", "", false
			terminal.view.AIAuthorized = false
			terminal.view.AIReadPaused = false
			terminal.shield.Store(true)
			shieldBarriers = append(shieldBarriers, terminal)
			terminal.view.ControlMode = "human"
			if terminal.view.AIAccess == "open" {
				terminal.view.AIAccess = "default"
			}
			terminal.view.WriteEpoch++
			terminal.view.BoundSession = ""
			terminal.view.BoundCaller = ""
			terminal.boundToken = ""
			terminal.boundCaller = ""
			terminal.inputTail = ""
			terminal.observedEpoch = 0
			terminal.workspaceAuthorization = nil
			if terminal.history.Terminal.ID != "" {
				revokedTerminals = append(revokedTerminals, terminal)
			}
		}
	}
	for _, terminal := range shieldBarriers {
		// Drain any output already in flight before revocation completes. Drop
		// Core.mu first because snapshot and attach paths acquire these locks in
		// the opposite order.
		c.mu.Unlock()
		terminal.outputMu.Lock()
		terminal.outputMu.Unlock()
		c.mu.Lock()
	}
	for _, terminal := range revokedTerminals {
		// Serialize with terminal completion, without waiting for its persistence
		// lock under mu. Reopening history must not revive a revoked read grant.
		c.mu.Unlock()
		terminal.persistMu.Lock()
		c.mu.Lock()
		history := terminal.history
		history.Terminal = terminal.view
		c.mu.Unlock()
		err := c.db.SaveTerminalAccess(history)
		c.mu.Lock()
		if err != nil {
			updateErr = errors.Join(updateErr, err)
		} else {
			terminal.history = history
		}
		terminal.persistMu.Unlock()
	}
	return updateErr
}
