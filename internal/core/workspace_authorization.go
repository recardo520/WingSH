package core

import (
	"context"
	"slices"
	"sort"
	"sync"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

type workspaceAuthorizationKey struct{}

func workspaceAuthorization(ctx context.Context) *store.WorkspaceSession {
	auth, _ := ctx.Value(workspaceAuthorizationKey{}).(*store.WorkspaceSession)
	return auth
}

func cloneWorkspaceAuthorization(auth *store.WorkspaceSession) *store.WorkspaceSession {
	if auth == nil {
		return nil
	}
	copy := *auth
	return &copy
}

func sameWorkspaceAuthorization(a, b *store.WorkspaceSession) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Only RPC constructs this context, from the persisted session rather than
// request parameters. A task keeps the original grant across queueing/approval.
func (c *Core) authorizeWorkspaceRequest(ctx context.Context, req protocol.Request, workspace string) (context.Context, error) {
	auth, err := c.db.WorkspaceSession(sessionKey(req.SessionToken))
	if err != nil {
		return ctx, err
	}
	if auth.TokenHash == "" || auth.Revoked || auth.SessionID != req.SessionID || auth.Caller != req.Caller || auth.WorkspaceID != workspace {
		return ctx, protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "项目授权已撤销或变化，请重新授权")
	}
	return context.WithValue(ctx, workspaceAuthorizationKey{}, &auth), nil
}

// Caller holds the target host gate through dispatch. All session revocations,
// regrants and membership changes acquire that same gate before persisting.
func (c *Core) checkWorkspaceAuthorization(auth *store.WorkspaceSession, host string) error {
	if auth == nil {
		return nil // Trusted desktop and internal operations have no AI grant.
	}
	if err := c.checkWorkspaceGrant(auth); err != nil {
		return err
	}
	w, err := c.db.Workspace(auth.WorkspaceID)
	if err != nil {
		return err
	}
	if !slices.Contains(w.HostIDs, host) {
		return protocol.Fail("WORKSPACE_ACCESS_DENIED", "操作目标已移出获授权项目")
	}
	return nil
}

func (c *Core) checkWorkspaceGrant(auth *store.WorkspaceSession) error {
	if auth == nil {
		return nil
	}
	current, err := c.db.WorkspaceSession(auth.TokenHash)
	if err != nil {
		return err
	}
	if current.Revoked || current != *auth || current.Generation < 1 {
		return protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "操作所属的项目授权已撤销或变化，请重新授权")
	}
	return nil
}

// Acquire a whole membership edit in the same total order as lockHostPath.
// Never hold Core.mu while waiting. The workspace change gate stabilizes the
// membership snapshot; host dispatch itself never waits on that change gate.
func (c *Core) lockWorkspaceHostGates(ids []string) func() {
	ids = slices.Clone(ids)
	sort.Strings(ids)
	ids = slices.Compact(ids)
	gates := make([]*sync.Mutex, 0, len(ids))
	for _, id := range ids {
		if id != "" {
			gates = append(gates, c.hostGate(id))
		}
	}
	for _, gate := range gates {
		gate.Lock()
	}
	return func() {
		for i := len(gates) - 1; i >= 0; i-- {
			gates[i].Unlock()
		}
	}
}
