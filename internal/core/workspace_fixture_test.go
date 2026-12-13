package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// Privacy/execution regression fixtures start with a desktop-authorized project.
// Authorization boundary tests use Core.RPC directly without this setup.
func projectRPC(c *Core, req protocol.Request) protocol.Response {
	if req.ProtocolVersion == "" {
		req.ProtocolVersion = protocol.Version
	}
	if req.RequestID == "" {
		req.RequestID = protocol.ID("test")
	}
	if req.Caller == "" {
		req.Caller = "unspecified"
	}
	var p protocol.ListParams
	_ = json.Unmarshal(req.Params, &p)
	workspace := p.WorkspaceID
	if workspace == "" {
		workspace = "rpc-fixture"
		c.mu.Lock()
		hosts := []string{}
		for id := range c.hostState.hosts {
			hosts = append(hosts, id)
		}
		c.mu.Unlock()
		if err := c.db.SaveWorkspace(protocol.Workspace{ID: workspace, Name: workspace, HostIDs: hosts}); err != nil {
			return protocol.Response{Error: asError(err)}
		}
	} else if _, err := c.db.Workspace(workspace); err != nil {
		return protocol.Response{Error: asError(err)}
	}
	sum := sha256.Sum256([]byte(req.Caller + ":" + workspace))
	req.SessionToken = hex.EncodeToString(sum[:])
	req.SessionID = "fixture-" + req.SessionToken[:16]
	grant, err := c.db.WorkspaceSession(sessionKey(req.SessionToken))
	if err != nil {
		return protocol.Response{Error: asError(err)}
	}
	if grant.TokenHash == "" || grant.Revoked {
		if err := c.db.SaveWorkspaceSession(store.WorkspaceSession{TokenHash: sessionKey(req.SessionToken), SessionID: req.SessionID, Caller: req.Caller, WorkspaceID: workspace}); err != nil {
			return protocol.Response{Error: asError(err)}
		}
	}
	return c.RPC(context.Background(), req)
}

// Isolated CLI integration fixtures simulate the desktop decision through the
// real authorization method. They never touch the user's desktop or database.
type projectCLIFixture struct {
	core      *Core
	workspace string
}

func authorizedProjectCLI(t *testing.T, c *Core, host string) projectCLIFixture {
	t.Helper()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: protocol.ID("cli-project"), HostIDs: []string{host}})
	if err != nil {
		t.Fatal(err)
	}
	return projectCLIFixture{core: c, workspace: w.ID}
}
func (f projectCLIFixture) RPC(ctx context.Context, req protocol.Request) protocol.Response {
	r := f.core.RPC(ctx, req)
	if req.Method == "workspaces.resolve" && r.OK {
		if result, ok := r.Data.(protocol.WorkspaceAccessResult); ok && result.State == "pending" {
			for _, p := range f.core.pendingWorkspaceRequests() {
				if p.SessionID == req.SessionID && p.Caller == req.Caller {
					if err := f.core.RespondWorkspaceAccess(p.ID, f.workspace, true); err != nil {
						return protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, Error: asError(err)}
					}
					break
				}
			}
		}
	}
	return r
}
