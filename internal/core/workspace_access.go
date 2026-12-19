package core

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
	"wingsh/internal/workspacepath"
)

type workspaceRuntime struct {
	gate     sync.Mutex
	requests map[string]*workspaceAccessRequest
}

type workspaceAccessRequest struct {
	view  protocol.WorkspaceAccessRequest
	key   string
	state string
}

func (c *Core) lockWorkspaceChanges() func() {
	c.workspaceState.gate.Lock()
	return c.workspaceState.gate.Unlock
}

// Called with the workspace change gate, before taking any host gate.
func (c *Core) lockWorkspaceHosts(workspaces ...string) (func(), error) {
	var hosts []string
	for _, id := range workspaces {
		if id == "" {
			continue
		}
		w, err := c.db.Workspace(id)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, w.HostIDs...)
	}
	return c.lockWorkspaceHostGates(hosts), nil
}

func (c *Core) workspaceAccessChanged() {
	c.mu.Lock()
	c.signalDomains(SnapshotDomains{Workspaces: true})
	c.mu.Unlock()
}

func (c *Core) workspaceForSession(req protocol.Request) (protocol.Workspace, error) {
	if req.SessionToken == "" || req.SessionID == "" {
		return protocol.Workspace{}, protocol.Fail("SESSION_REQUIRED", "项目访问需要独立的 AI 会话身份，请沿用本次对话的 --session")
	}
	v, err := c.db.WorkspaceSession(sessionKey(req.SessionToken))
	if err != nil {
		return protocol.Workspace{}, err
	}
	if v.TokenHash == "" || v.Revoked {
		return protocol.Workspace{}, protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "请先在 WingSH 桌面授权此 AI 会话访问一个项目")
	}
	// A pre-detection grant must not transfer to a newly named caller.
	// ResolveWorkspaceAccess requires desktop consent for an existing token.
	if req.Method == "workspaces.resolve" && v.SessionID == req.SessionID && v.Caller == "unspecified" && req.Caller != v.Caller {
		return protocol.Workspace{}, protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "调用方标签已变化，请在 WingSH 桌面重新确认项目访问")
	}
	if v.SessionID != req.SessionID || v.Caller != req.Caller {
		return protocol.Workspace{}, protocol.Fail("PERMISSION_DENIED", "项目授权与 AI 会话身份不匹配")
	}
	return c.db.Workspace(v.WorkspaceID)
}

// Project discovery uses a fresh database result, never the caller's host list.
func (c *Core) visibleWorkspace(w protocol.Workspace) *protocol.Workspace {
	c.mu.Lock()
	defer c.mu.Unlock()
	w.HostIDs = slices.DeleteFunc(w.HostIDs, func(id string) bool { return !c.allowed(id) })
	return &w
}

// Background housekeeping must not wait on directory verification or a grant
// transaction. A busy gate will be checked on the next maintenance pass.
func (c *Core) expireWorkspaceRequests(now time.Time) {
	if !c.workspaceState.gate.TryLock() {
		return
	}
	defer c.workspaceState.gate.Unlock()
	c.expireWorkspaceRequestsLocked(now)
}

func (c *Core) expireWorkspaceRequestsLocked(now time.Time) {
	changed := false
	for id, r := range c.workspaceState.requests {
		if !now.Before(r.view.ExpiresAt) {
			delete(c.workspaceState.requests, id)
			changed = changed || r.state == "pending"
		}
	}
	if changed {
		c.workspaceAccessChanged()
	}
}

// OS-verified directory bindings admit new sessions automatically.
// Once bound, a session keeps its project regardless of subsequent directories.
func (c *Core) ResolveWorkspaceAccess(ctx context.Context, req protocol.Request, p protocol.WorkspaceAccessParams) (protocol.WorkspaceAccessResult, error) {
	c.workspaceState.gate.Lock()
	defer c.workspaceState.gate.Unlock()
	// Only the local transport supplies this verifier; request fields cannot
	// supply process identity or override the operating system's directory.
	directory, err := workspacepath.VerifyDirectory(ctx, p.Directory)
	if err != nil {
		if errors.Is(err, workspacepath.ErrDirectoryMismatch) {
			return protocol.WorkspaceAccessResult{}, protocol.Fail("WORKSPACE_DIRECTORY_MISMATCH", "请求目录与本机调用进程的真实目录不一致；未创建或更改项目绑定")
		}
		return protocol.WorkspaceAccessResult{}, protocol.Fail("WORKSPACE_DIRECTORY_UNVERIFIED", "无法核验本机调用进程的真实目录；请使用匹配的本机 WingSH CLI 并检查进程访问权限")
	}
	w, err := c.workspaceForSession(req)
	if err == nil {
		return protocol.WorkspaceAccessResult{State: "approved", Workspace: c.visibleWorkspace(w)}, nil
	}
	if code := asError(err).Code; code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
		return protocol.WorkspaceAccessResult{}, err
	}
	now := time.Now().UTC()
	key := sessionKey(req.SessionToken)
	c.expireWorkspaceRequestsLocked(now)
	for _, r := range c.workspaceState.requests {
		if r.key == key {
			if r.view.SessionID != req.SessionID || r.view.Caller != req.Caller {
				return protocol.WorkspaceAccessResult{}, protocol.Fail("PERMISSION_DENIED", "项目请求与 AI 会话身份不匹配")
			}
			if r.state == "rejected" {
				return protocol.WorkspaceAccessResult{}, protocol.Fail("PERMISSION_DENIED", "用户拒绝了此 AI 会话的项目访问请求")
			}
			return protocol.WorkspaceAccessResult{State: "pending"}, nil
		}
	}
	items, err := c.db.Workspaces()
	if err != nil {
		return protocol.WorkspaceAccessResult{}, err
	}
	var matched *protocol.Workspace
	longest := 0
	for _, item := range items {
		if item.LocalPath != "" && len(item.LocalPath) > longest && workspacepath.Contains(item.LocalPath, directory) {
			matched, longest = &item, len(item.LocalPath)
		}
	}
	previous, err := c.db.WorkspaceSession(key)
	if err != nil {
		return protocol.WorkspaceAccessResult{}, err
	}
	// Explicit revocation requires a desktop decision to bind this session again.
	if matched != nil && previous.TokenHash == "" {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return protocol.WorkspaceAccessResult{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
		}
		if err := c.db.SaveWorkspaceSession(store.WorkspaceSession{TokenHash: key, SessionID: req.SessionID, Caller: req.Caller, WorkspaceID: matched.ID}); err != nil {
			return protocol.WorkspaceAccessResult{}, err
		}
		return protocol.WorkspaceAccessResult{State: "approved", Workspace: c.visibleWorkspace(*matched)}, nil
	}
	if len(c.workspaceState.requests) >= 128 {
		return protocol.WorkspaceAccessResult{}, protocol.Fail("QUOTA_EXCEEDED", "项目访问请求已达上限")
	}
	suggested := ""
	if matched != nil {
		suggested = matched.ID
	}
	view := protocol.WorkspaceAccessRequest{ID: protocol.ID("wreq"), SessionID: req.SessionID, Caller: req.Caller, Directory: directory, SuggestedWorkspaceID: suggested, ExpiresAt: now.Add(2 * time.Minute)}
	if c.workspaceState.requests == nil {
		c.workspaceState.requests = map[string]*workspaceAccessRequest{}
	}
	c.workspaceState.requests[view.ID] = &workspaceAccessRequest{view: view, key: key, state: "pending"}
	c.workspaceAccessChanged()
	return protocol.WorkspaceAccessResult{State: "pending"}, nil
}

func (c *Core) pendingWorkspaceRequests() []protocol.WorkspaceAccessRequest {
	c.workspaceState.gate.Lock()
	defer c.workspaceState.gate.Unlock()
	items := []protocol.WorkspaceAccessRequest{}
	for _, r := range c.workspaceState.requests {
		if r.state == "pending" && time.Now().Before(r.view.ExpiresAt) {
			items = append(items, r.view)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

func (c *Core) RespondWorkspaceAccess(id, workspace string, allow bool) error {
	c.workspaceState.gate.Lock()
	defer c.workspaceState.gate.Unlock()
	r := c.workspaceState.requests[id]
	if r == nil || r.state != "pending" || time.Now().After(r.view.ExpiresAt) {
		return protocol.Fail("NOT_FOUND", "项目访问请求不存在或已过期")
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	if allow {
		if _, err := c.db.Workspace(workspace); err != nil {
			return err
		}
	}
	decision := "reject"
	if allow {
		decision = "approve"
		previous, err := c.db.WorkspaceSession(r.key)
		if err != nil {
			return err
		}
		unlock, err := c.lockWorkspaceHosts(workspace, previous.WorkspaceID)
		if err != nil {
			return err
		}
		defer unlock()
	}
	if err := c.db.Activity(protocol.Activity{Method: "workspaces.access." + decision, ResourceID: id, Caller: r.view.Caller}); err != nil {
		return err
	}
	if allow {
		if err := c.db.SaveWorkspaceSession(store.WorkspaceSession{TokenHash: r.key, SessionID: r.view.SessionID, Caller: r.view.Caller, WorkspaceID: workspace}); err != nil {
			return err
		}
		delete(c.workspaceState.requests, id)
	} else {
		r.state = "rejected"
	}
	c.workspaceAccessChanged()
	return nil
}

func (c *Core) RevokeWorkspaceAccess(workspace string) error {
	c.workspaceState.gate.Lock()
	defer c.workspaceState.gate.Unlock()
	unlock, err := c.lockWorkspaceHosts(workspace)
	if err != nil {
		return err
	}
	defer unlock()
	if err := c.db.Activity(protocol.Activity{Method: "workspaces.access.revoke", ResourceID: workspace}); err != nil {
		return err
	}
	if err := c.db.RevokeWorkspaceSessions(workspace); err != nil {
		return err
	}
	c.mu.Lock()
	revokeErr := c.revokeWorkspaceResourcesLocked(workspace, nil)
	c.mu.Unlock()
	// A GUI decision made before this revocation cannot subsequently regrant.
	for _, r := range c.workspaceState.requests {
		if r.view.SuggestedWorkspaceID == workspace {
			r.state = "rejected"
		}
	}
	c.workspaceAccessChanged()
	return revokeErr
}

// Caller holds the affected host gates and Core.mu. A nil host set revokes
// the entire project; membership edits revoke only removed targets.
func (c *Core) revokeWorkspaceResourcesLocked(workspace string, hosts map[string]bool) error {
	if hosts == nil {
		for _, op := range c.kubeOps {
			if op.ai && op.review.Query.WorkspaceID == workspace {
				op.cancel()
			}
		}
	}
	c.revokeWorkspaceConnectRequestsLocked(workspace, hosts)
	terminalErr := c.revokeWorkspaceTerminalsLocked(workspace, hosts)
	jobErr := c.revokeJobsLocked(func(t *task) bool {
		return t.workspaceAuthorization != nil && t.workspaceAuthorization.WorkspaceID == workspace && (hosts == nil || hosts[t.job.HostID])
	})
	return errors.Join(terminalErr, jobErr)
}
