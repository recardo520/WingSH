package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
	"wingsh/internal/workspacepath"
)

func accessRPC(c *Core, token, method string, params any) protocol.Response {
	ctx := context.Background()
	if p, ok := params.(protocol.WorkspaceAccessParams); ok {
		// Unit fixtures simulate the trusted transport's directory lookup.
		// Socket/pipe peer verification is covered separately by IPC tests.
		ctx = workspacepath.WithDirectoryVerifier(ctx, func() (string, error) { return p.Directory, nil })
	}
	return accessRPCContext(ctx, c, token, method, params)
}

func accessRPCContext(ctx context.Context, c *Core, token, method string, params any) protocol.Response {
	raw, _ := json.Marshal(params)
	session := "project-test"
	if token == "" {
		session = ""
	}
	return c.RPC(ctx, protocol.Request{ProtocolVersion: protocol.Version, RequestID: protocol.ID("test"), Caller: "codex", SessionID: session, SessionToken: token, Method: method, Params: raw})
}

func grantAccess(t *testing.T, c *Core, token, workspace, dir string) {
	t.Helper()
	r := accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: dir})
	if !r.OK {
		t.Fatal(r.Error)
	}
	if r.Data.(protocol.WorkspaceAccessResult).State != "pending" {
		t.Fatal(r.Data)
	}
	pending := c.pendingWorkspaceRequests()
	for _, p := range pending {
		if p.SessionID == "project-test" {
			if err := c.RespondWorkspaceAccess(p.ID, workspace, true); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("desktop authorization request missing")
}

func TestWorkspaceLegacyCallerRequiresDesktopConfirmation(t *testing.T) {
	c := securityCore(t)
	dir := t.TempDir()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "legacy", LocalPath: dir})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("b", 64)
	legacy := store.WorkspaceSession{TokenHash: sessionKey(token), SessionID: "project-test", Caller: "unspecified", WorkspaceID: w.ID}
	if err := c.db.SaveWorkspaceSession(legacy); err != nil {
		t.Fatal(err)
	}
	params := protocol.WorkspaceAccessParams{Directory: dir}
	r := accessRPC(c, token, "workspaces.resolve", params)
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).State != "pending" {
		t.Fatal("matching directory must not transfer a legacy grant", r)
	}
	if r = accessRPC(c, token, "hosts.list", protocol.ListParams{}); r.OK {
		t.Fatal("new caller used legacy grant")
	}
	pending := c.pendingWorkspaceRequests()
	if len(pending) != 1 || pending[0].Caller != "codex" {
		t.Fatal("missing named desktop request", pending)
	}
	if err := c.RespondWorkspaceAccess(pending[0].ID, w.ID, true); err != nil {
		t.Fatal(err)
	}
	if r = accessRPC(c, token, "workspaces.resolve", params); !r.OK || r.Data.(protocol.WorkspaceAccessResult).State != "approved" {
		t.Fatal("desktop confirmation did not grant access", r)
	}
}

func TestWorkspaceDirectoryVerificationRejectsForgedFirstResolution(t *testing.T) {
	c := securityCore(t)
	actual, foreign := t.TempDir(), t.TempDir()
	var workspaces []protocol.Workspace
	for i, dir := range []string{actual, foreign} {
		w, err := c.SaveWorkspace(WorkspaceInput{Name: fmt.Sprint("project-", i), LocalPath: dir})
		if err != nil {
			t.Fatal(err)
		}
		workspaces = append(workspaces, w)
	}
	for i, tc := range []struct {
		name        string
		verify      func() (string, error)
		claim, code string
	}{
		{"missing peer context", nil, actual, "WORKSPACE_DIRECTORY_UNVERIFIED"},
		{"forged first directory", func() (string, error) { return actual, nil }, foreign, "WORKSPACE_DIRECTORY_MISMATCH"},
		{"process query failed", func() (string, error) { return "", os.ErrPermission }, actual, "WORKSPACE_DIRECTORY_UNVERIFIED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			token := fmt.Sprintf("%064d", i+100)
			ctx := context.Background()
			if tc.verify != nil {
				ctx = workspacepath.WithDirectoryVerifier(ctx, tc.verify)
			}
			r := accessRPCContext(ctx, c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: tc.claim})
			if r.OK || r.Error == nil || r.Error.Code != tc.code || r.Data != nil {
				t.Fatal("unverified directory accepted", r)
			}
			if grant, err := c.db.WorkspaceSession(sessionKey(token)); err != nil || grant.TokenHash != "" {
				t.Fatal("rejected first request persisted a grant", grant, err)
			}
			if len(c.pendingWorkspaceRequests()) != 0 {
				t.Fatal("unverified directory created a desktop request")
			}
			// Failure does not poison the session. A subsequent genuine request
			// automatically enters the actual project without a desktop decision.
			r = accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: actual})
			if !r.OK || r.Data.(protocol.WorkspaceAccessResult).Workspace.ID != workspaces[0].ID {
				t.Fatal("genuine directory did not auto-bind", r)
			}
		})
	}
}

func TestWorkspaceIPCDirectoryVerificationBeforeGrant(t *testing.T) {
	c := securityCore(t)
	actual, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	foreign := t.TempDir()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "actual", LocalPath: actual})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.SaveWorkspace(WorkspaceInput{Name: "foreign", LocalPath: foreign}); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "sd-peer-core-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	server, err := ipc.Start(dir, c)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	token := strings.Repeat("l", 64)
	call := func(directory string) protocol.Response {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		raw, _ := json.Marshal(protocol.WorkspaceAccessParams{Directory: directory})
		return ipc.Call(ctx, dir, protocol.Request{ProtocolVersion: protocol.Version, RequestID: protocol.ID("test"), Caller: "codex", SessionID: "project-test", SessionToken: token, Method: "workspaces.resolve", Params: raw})
	}
	r := call(foreign)
	if r.OK || r.Error == nil || r.Error.Code != "WORKSPACE_DIRECTORY_MISMATCH" {
		t.Fatal("real IPC accepted a forged first project", r)
	}
	if grant, err := c.db.WorkspaceSession(sessionKey(token)); err != nil || grant.TokenHash != "" {
		t.Fatal("forged IPC request persisted authority", grant, err)
	}
	r = call(actual)
	if !r.OK {
		t.Fatal("real IPC failed to auto-bind actual directory", r.Error)
	}
	grant, err := c.db.WorkspaceSession(sessionKey(token))
	if err != nil || grant.WorkspaceID != w.ID || len(c.pendingWorkspaceRequests()) != 0 {
		t.Fatal("real IPC did not persist a verified automatic binding", grant, err)
	}
}

func TestWorkspaceSessionUnmatchedDirectoryRequiresDesktopGrant(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "Test", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "Test project", LocalPath: dir, HostIDs: []string{h.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 64)
	for _, method := range []string{"hosts.list", "workspaces.list", "connections.list", "jobs.list", "terminals.list", "file.read"} {
		r := accessRPC(c, token, method, struct{}{})
		if r.OK || r.Error.Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
			t.Fatal(method, r)
		}
	}
	status := accessRPC(c, "", "status", nil)
	if !status.OK {
		t.Fatal(status.Error)
	}
	health := status.Data.(map[string]any)
	if health["directory_checked"] != false || len(c.pendingWorkspaceRequests()) != 0 || health["project_authorized"] != false || health["workspace_id"] != nil || health["connection_count"] != nil {
		t.Fatal("unbound status disclosed project", health)
	}
	r := accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: t.TempDir()})
	if !r.OK {
		t.Fatal(r.Error)
	}
	pending := c.pendingWorkspaceRequests()
	if len(pending) != 1 || pending[0].SuggestedWorkspaceID != "" {
		t.Fatal(pending)
	}
	if r.Data.(protocol.WorkspaceAccessResult).Workspace != nil {
		t.Fatal("unmatched directory granted authority")
	}
	otherDir := t.TempDir()
	r = accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: otherDir})
	if !r.OK {
		t.Fatal(r.Error)
	}
	if p := c.pendingWorkspaceRequests(); len(p) != 1 || p[0].ID != pending[0].ID || p[0].Directory != pending[0].Directory {
		t.Fatal("retry replaced pending target", p)
	}
	if err = c.RespondWorkspaceAccess(pending[0].ID, w.ID, true); err != nil {
		t.Fatal(err)
	}
	r = accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: otherDir})
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).Workspace.ID != w.ID {
		t.Fatal("cwd changed grant", r)
	}
	for _, method := range []string{"RespondWorkspaceAccess", "RevokeWorkspaceAccess", "workspaces.access.approve", "workspaces.save", "hosts.save"} {
		if r = accessRPC(c, token, method, nil); r.OK || r.Error.Code != "CAPABILITY_UNSUPPORTED" {
			t.Fatal("AI administration exposed", method, r)
		}
	}
	if r = accessRPC(c, strings.Repeat("b", 64), "hosts.list", nil); r.OK || r.Error.Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
		t.Fatal("new token inherited authority", r)
	}
	for _, change := range []string{"caller", "session"} {
		req := protocol.Request{ProtocolVersion: protocol.Version, RequestID: "identity", Caller: "codex", SessionID: "project-test", SessionToken: token, Method: "hosts.list"}
		if change == "caller" {
			req.Caller = "claude"
		} else {
			req.SessionID = "other"
		}
		if r = c.RPC(context.Background(), req); r.OK || r.Error.Code != "PERMISSION_DENIED" {
			t.Fatal(change, r)
		}
	}
	if err = c.RevokeWorkspaceAccess(w.ID); err != nil {
		t.Fatal(err)
	}
	if r = accessRPC(c, token, "hosts.list", nil); r.OK || r.Error.Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
		t.Fatal("revocation failed", r)
	}
	if err = c.DeleteWorkspace(w.ID); err != nil {
		t.Fatal(err)
	}
	if r = accessRPC(c, token, "hosts.list", nil); r.OK {
		t.Fatal("deleted project expanded to all", r)
	}
}

func TestWorkspaceSessionAutoBindsConfiguredDirectory(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "Test", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	denied, err := c.SaveHost(HostInput{Name: "Denied", Address: "localhost", User: "tester", Policy: "deny"})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	child := filepath.Join(root, "nested")
	deep := filepath.Join(child, "src")
	if err = os.MkdirAll(deep, 0700); err != nil {
		t.Fatal(err)
	}
	parent, err := c.SaveWorkspace(WorkspaceInput{Name: "parent", LocalPath: root})
	if err != nil {
		t.Fatal(err)
	}
	nested, err := c.SaveWorkspace(WorkspaceInput{Name: "nested", LocalPath: child, HostIDs: []string{h.ID, denied.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct{ directory, workspace string }{{root, parent.ID}, {child, nested.ID}, {deep, nested.ID}} {
		token := fmt.Sprintf("%064d", i+1)
		health := accessRPC(c, token, "status", nil)
		if !health.OK || health.Data.(map[string]any)["directory_checked"] != false || len(c.pendingWorkspaceRequests()) != 0 {
			t.Fatal("status should not resolve a session", health.Error)
		}
		r := accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: tc.directory})
		if !r.OK {
			t.Fatal(r.Error)
		}
		result := r.Data.(protocol.WorkspaceAccessResult)
		if result.State != "approved" || result.Workspace == nil || result.Workspace.ID != tc.workspace {
			t.Fatal("wrong directory binding", result)
		}
		if tc.workspace == nested.ID && (len(result.Workspace.HostIDs) != 1 || result.Workspace.HostIDs[0] != h.ID) {
			t.Fatal("directory binding bypassed host policy", result)
		}
		r = accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: t.TempDir()})
		if !r.OK || r.Data.(protocol.WorkspaceAccessResult).Workspace.ID != tc.workspace {
			t.Fatal("directory change rebound session", r)
		}
		grant, err := c.db.WorkspaceSession(sessionKey(token))
		if err != nil || grant.WorkspaceID != tc.workspace || grant.Revoked {
			t.Fatal("auto binding not persisted", grant, err)
		}
		foreign := parent.ID
		if tc.workspace == parent.ID {
			foreign = nested.ID
		}
		r = accessRPC(c, token, "hosts.list", protocol.ListParams{WorkspaceID: foreign})
		if r.OK || r.Error.Code != "WORKSPACE_ACCESS_DENIED" {
			t.Fatal("auto-bound session escaped its project", r)
		}
	}
	if pending := c.pendingWorkspaceRequests(); len(pending) != 0 {
		t.Fatal("bound directories generated authorization requests", pending)
	}
}

func TestWorkspaceSessionDirectoryBoundaryAndSymlinks(t *testing.T) {
	c := securityCore(t)
	base := t.TempDir()
	root := filepath.Join(base, "project")
	sibling := filepath.Join(base, "project-other")
	for _, path := range []string{root, sibling} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "bound", LocalPath: root})
	if err != nil {
		t.Fatal(err)
	}
	r := accessRPC(c, strings.Repeat("f", 64), "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: sibling})
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).State != "pending" {
		t.Fatal("path prefix matched a sibling directory", r)
	}
	link := filepath.Join(base, "linked-project")
	if err = os.Symlink(root, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	r = accessRPC(c, strings.Repeat("g", 64), "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: link})
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).Workspace == nil || r.Data.(protocol.WorkspaceAccessResult).Workspace.ID != w.ID {
		t.Fatal("canonical directory did not match", r)
	}
	escape := filepath.Join(root, "outside")
	if err = os.Symlink(sibling, escape); err != nil {
		t.Fatal(err)
	}
	r = accessRPC(c, strings.Repeat("h", 64), "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: escape})
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).State != "pending" {
		t.Fatal("symlink outside binding gained project access", r)
	}
}

func TestWorkspaceSessionRevokedAutoBindingRequiresDesktopDecision(t *testing.T) {
	c := securityCore(t)
	dir := t.TempDir()
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "bound", LocalPath: dir})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("i", 64)
	r := accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: dir})
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).State != "approved" {
		t.Fatal(r)
	}
	if err = c.RevokeWorkspaceAccess(w.ID); err != nil {
		t.Fatal(err)
	}
	r = accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: dir})
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).State != "pending" {
		t.Fatal("revoked session silently auto-authorized", r)
	}
	pending := c.pendingWorkspaceRequests()
	if len(pending) != 1 || pending[0].SuggestedWorkspaceID != w.ID {
		t.Fatal(pending)
	}
	if err = c.RespondWorkspaceAccess(pending[0].ID, w.ID, false); err != nil {
		t.Fatal(err)
	}
	r = accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: dir})
	if r.OK || r.Error.Code != "PERMISSION_DENIED" {
		t.Fatal("desktop rejection bypassed by directory binding", r)
	}
}

func TestWorkspaceSessionConcurrentDirectoryResolutionKeepsFirstProject(t *testing.T) {
	c := securityCore(t)
	dirs := []string{t.TempDir(), t.TempDir()}
	for i, dir := range dirs {
		if _, err := c.SaveWorkspace(WorkspaceInput{Name: fmt.Sprint(i), LocalPath: dir}); err != nil {
			t.Fatal(err)
		}
	}
	token := strings.Repeat("j", 64)
	start := make(chan struct{})
	results := make(chan protocol.Response, 2)
	var wg sync.WaitGroup
	for _, dir := range dirs {
		wg.Go(func() {
			<-start
			results <- accessRPC(c, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: dir})
		})
	}
	close(start)
	wg.Wait()
	close(results)
	workspace := ""
	for r := range results {
		if !r.OK {
			t.Fatal(r.Error)
		}
		v := r.Data.(protocol.WorkspaceAccessResult)
		if v.State != "approved" || v.Workspace == nil {
			t.Fatal(v)
		}
		if workspace != "" && workspace != v.Workspace.ID {
			t.Fatal("concurrent resolutions bound two projects")
		}
		workspace = v.Workspace.ID
	}
}

func TestWorkspaceRPCMissingConnectionsAreNotAuthorizationFailures(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "recovery", HostIDs: []string{h.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("m", 64)
	grantAccess(t, c, token, w.ID, t.TempDir())
	for method, params := range map[string]any{
		"connections.status":         map[string]any{"id": "removed"},
		"connections.wait":           map[string]any{"id": "removed"},
		"connections.close":          map[string]any{"id": "removed"},
		"connections.cancel_request": map[string]any{"request_id": "removed"},
		"terminals.cancel_attach":    map[string]any{"request_id": "removed"},
		"jobs.start":                 map[string]any{"connection_id": "removed", "script": "true"},
		"terminals.open":             map[string]any{"connection_id": "removed"},
		"file.read":                  map[string]any{"connection_id": "removed", "path": "/tmp/config"},
		"file.upload.init":           map[string]any{"connection_id": "removed"},
	} {
		t.Run(method, func(t *testing.T) {
			r := accessRPC(c, token, method, params)
			if r.OK || r.Data != nil || r.Error == nil || r.Error.Code != "NOT_FOUND" {
				t.Fatal("missing resource misreported", r)
			}
		})
	}
	if r := accessRPC(c, token, "hosts.list", nil); !r.OK {
		t.Fatal("stale connection invalidated project grant", r.Error)
	}
	if len(c.pendingWorkspaceRequests()) != 0 {
		t.Fatal("stale connection requested project authorization")
	}
}

func TestWorkspaceRPCRejectsForeignResourceIDs(t *testing.T) {
	c := securityCore(t)
	var hosts []protocol.Host
	var workspaces []protocol.Workspace
	for _, name := range []string{"A", "B"} {
		h, err := c.SaveHost(HostInput{Name: name, Address: "localhost", User: "tester", Policy: "auto"})
		if err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, h)
		w, err := c.SaveWorkspace(WorkspaceInput{Name: name, HostIDs: []string{h.ID}})
		if err != nil {
			t.Fatal(err)
		}
		workspaces = append(workspaces, w)
	}
	token := strings.Repeat("c", 64)
	grantAccess(t, c, token, workspaces[0].ID, t.TempDir())
	foreign := hosts[1].ID
	for i, h := range hosts {
		if _, _, err := c.db.InsertJobExecution(protocol.Job{ID: fmt.Sprint("job", i), HostID: h.ID, State: "succeeded", IdempotencyKey: fmt.Sprint(i), CreatedAt: time.Now()}, store.ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
		c.connectionState.connections[fmt.Sprint("conn", i)] = &liveConnection{view: protocol.Connection{ID: fmt.Sprint("conn", i), HostID: h.ID, State: "ready"}, cancel: func() {}}
	}
	t.Cleanup(func() {
		c.mu.Lock()
		delete(c.connectionState.connections, "conn0")
		delete(c.connectionState.connections, "conn1")
		delete(c.terminalState.terminals, "foreign-term")
		c.mu.Unlock()
	})
	c.terminalState.terminals = map[string]*liveTerminal{}
	c.connectionState.connectRequests = map[string]*connectRequest{}
	c.terminalState.terminalAttachRequests = map[string]*terminalAttachRequest{}
	c.terminalState.terminals["foreign-term"] = &liveTerminal{view: protocol.TerminalView{ID: "foreign-term", HostID: foreign, State: "ready", ReadAllowed: true}, cancel: func() {}}
	if err := c.db.SaveTerminalSession(protocol.TerminalSession{Terminal: protocol.TerminalView{ID: "foreign-archive", HostID: foreign, State: "closed"}}); err != nil {
		t.Fatal(err)
	}
	c.connectionState.connectRequests["foreign-connect"] = &connectRequest{view: protocol.ConnectRequestItem{HostID: foreign, State: "pending"}}
	c.terminalState.terminalAttachRequests["foreign-attach"] = &terminalAttachRequest{view: protocol.TerminalAttachRequestItem{HostID: foreign, State: "pending"}}
	if err := c.db.SaveFileRecord(store.FileRecord{Spec: protocol.FileApply{ChangeID: "foreign-change"}, HostID: foreign, Key: "backup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.db.InitUpload(store.UploadRecord{View: protocol.UploadView{ID: "foreign-upload", HostID: foreign, TotalSize: 1, SHA256: fileHash([]byte("x"))}, Params: protocol.FileParams{IdempotencyKey: "upload"}, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	c.reportState.add("foreign-report", &reportExport{workspace: workspaces[1].ID, jobs: []string{"job1"}, expires: time.Now().Add(time.Minute), text: "secret"})
	cases := map[string]any{
		"connections.open": map[string]any{"host": foreign}, "connections.ensure": map[string]any{"host": foreign}, "connections.cancel_request": map[string]any{"request_id": "foreign-connect"},
		"connections.status": map[string]any{"id": "conn1"}, "connections.wait": map[string]any{"id": "conn1"}, "connections.close": map[string]any{"id": "conn1"},
		"jobs.start":     map[string]any{"connection_id": "conn1", "script": "exit 0", "idempotency_key": "forbidden"},
		"terminals.open": map[string]any{"connection_id": "conn1"}, "terminals.attach": map[string]any{"id": "foreign-term"}, "terminals.cancel_attach": map[string]any{"request_id": "foreign-attach"},
		"file.read": map[string]any{"connection_id": "conn1", "path": "/tmp/config"}, "file.change.create": map[string]any{"connection_id": "conn1", "path": "/tmp/config", "text": "change"}, "file.rollback": map[string]any{"id": "foreign-change"},
		"file.upload.init": map[string]any{"connection_id": "conn1"}, "inspect.pulse": map[string]any{"connection_id": "conn1"},
		"reports.read": map[string]any{"id": "foreign-report"}, "reports.close": map[string]any{"id": "foreign-report"},
		"hosts.list": map[string]any{"workspace_id": workspaces[1].ID},
	}
	for _, method := range []string{"jobs.status", "jobs.wait", "jobs.cancel", "jobs.output"} {
		cases[method] = map[string]any{"id": "job1"}
	}
	for _, method := range []string{"terminals.read", "terminals.write", "terminals.close", "terminals.session"} {
		cases[method] = map[string]any{"id": "foreign-term"}
	}
	for _, method := range []string{"file.upload.status", "file.upload.chunk", "file.upload.abort", "file.upload.commit"} {
		cases[method] = map[string]any{"upload_id": "foreign-upload"}
	}
	for method, params := range cases {
		t.Run(method, func(t *testing.T) {
			r := accessRPC(c, token, method, params)
			if r.OK || r.Data != nil || r.Error == nil || (r.Error.Code != "WORKSPACE_ACCESS_DENIED" && r.Error.Code != "NOT_FOUND") {
				t.Fatal("foreign resource not blocked", r)
			}
		})
	}
	for _, method := range []string{"terminals.read", "terminals.attach"} {
		r := accessRPC(c, token, method, map[string]any{"id": "foreign-archive"})
		if r.OK || r.Error.Code != "WORKSPACE_ACCESS_DENIED" {
			t.Fatal("archive escaped scope", r)
		}
	}
	if c.connectionState.connections["conn1"].view.State != "ready" || c.terminalState.terminals["foreign-term"].view.State != "ready" || c.reportState.get("foreign-report") == nil {
		t.Fatal("denied request changed resources")
	}
	if _, err := c.db.Upload("foreign-upload"); err != nil {
		t.Fatal("foreign upload deleted", err)
	}
	for _, method := range []string{"hosts.list", "connections.list", "jobs.list", "workspaces.list"} {
		r := accessRPC(c, token, method, nil)
		if !r.OK {
			t.Fatal(method, r.Error)
		}
		b, _ := json.Marshal(r.Data)
		if strings.Contains(string(b), foreign) || strings.Contains(string(b), workspaces[1].ID) {
			t.Fatal("foreign list item leaked", method, string(b))
		}
	}
	// Recovery by idempotency key must not reveal another project's job,
	// including when no live connection is supplied.
	for _, connection := range []string{"", "conn0"} {
		r := accessRPC(c, token, "jobs.start", protocol.StartParams{ConnectionID: connection, IdempotencyKey: "1", Script: "exit 0"})
		if r.OK || r.Error.Code != "WORKSPACE_ACCESS_DENIED" || r.Data != nil {
			t.Fatal("foreign idempotency recovery escaped scope", r)
		}
	}
	// Preserve Go JSON's last-field-wins interpretation even with mixed casing.
	for _, params := range []string{`{"connection_id":"conn0","CONNECTION_ID":"conn1","script":"exit 0"}`, `{"connection_id":"conn0","connection_id":"conn1","script":"exit 0"}`} {
		r := c.RPC(context.Background(), protocol.Request{ProtocolVersion: protocol.Version, RequestID: "duplicate", Caller: "codex", SessionID: "project-test", SessionToken: token, Method: "jobs.start", Params: []byte(params)})
		if r.OK || r.Error.Code != "WORKSPACE_ACCESS_DENIED" {
			t.Fatal("duplicate resource bypass", r)
		}
	}
	w := workspaces[0]
	w.HostIDs = nil
	if err := c.db.SaveWorkspace(w); err != nil {
		t.Fatal(err)
	}
	if r := accessRPC(c, token, "connections.status", map[string]any{"id": "conn0"}); r.OK {
		t.Fatal("removed member remained accessible")
	}
}

func TestWorkspaceRevocationDiscardsInFlightOutput(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "read project", HostIDs: []string{h.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("d", 64)
	grantAccess(t, c, token, w.ID, t.TempDir())
	c.privacyState.privacyModel.Close()
	model := &stalledPrivacyModel{entered: make(chan struct{}), release: make(chan struct{})}
	c.privacyState.privacyModel = model
	defer close(model.release)
	enablePrivacy(t, c, h, true)
	worker := privateTask(t, c, h)
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "sensitive output\n"})
	result := make(chan protocol.Response, 1)
	go func() { result <- accessRPC(c, token, "jobs.output", map[string]any{"id": worker.job.ID}) }()
	select {
	case <-model.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("model not reached")
	}
	if err = c.RevokeWorkspaceAccess(w.ID); err != nil {
		t.Fatal(err)
	}
	model.release <- struct{}{}
	select {
	case r := <-result:
		if r.OK || r.Data != nil || r.Error.Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
			t.Fatal("revoked read published output", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("read did not finish")
	}
}

func TestWorkspaceAutoExecutionStillRunsWithoutPerCommandApproval(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "auto", 2, localAgentlessExec)
	h.remote.Platform = runtime.GOOS + "/" + runtime.GOARCH
	dir := t.TempDir()
	w, err := h.core.SaveWorkspace(WorkspaceInput{Name: "automation", LocalPath: dir, HostIDs: []string{h.host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("e", 64)
	resolved := accessRPC(h.core, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: dir})
	if !resolved.OK || resolved.Data.(protocol.WorkspaceAccessResult).State != "approved" || resolved.Data.(protocol.WorkspaceAccessResult).Workspace.ID != w.ID {
		t.Fatal("directory binding did not admit auto execution", resolved)
	}
	if pending := h.core.pendingWorkspaceRequests(); len(pending) != 0 {
		t.Fatal("directory binding requested manual authorization", pending)
	}
	r := accessRPC(h.core, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "project-auto", Script: "printf project-auto-ok"})
	if !r.OK {
		t.Fatal(r.Error)
	}
	j := r.Data.(protocol.Job)
	if j.State == "pending_approval" {
		t.Fatal("project grant added per-command approval")
	}
	done := waitJob(t, h.core, j.ID)
	if done.State != "succeeded" {
		t.Fatal(done)
	}
	r = accessRPC(h.core, token, "jobs.output", protocol.ListParams{ID: j.ID})
	if !r.OK || !strings.Contains(outputText(r.Data.(protocol.OutputPage)), "project-auto-ok") {
		t.Fatal("authorized auto execution failed", r)
	}
}

func TestWorkspaceAutoBindingPreservesConfirmDenyAndConnectPolicies(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "confirm", 2, localAgentlessExec)
	directory := t.TempDir()
	no := false
	disconnected, err := h.core.SaveHost(HostInput{Name: "no-auto-connect", Address: "localhost", User: "tester", Policy: "auto", AllowAIAutoConnect: &no})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.core.SaveWorkspace(WorkspaceInput{Name: "policy-test", LocalPath: directory, HostIDs: []string{h.host.ID, disconnected.ID}}); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("m", 64)
	r := accessRPC(h.core, token, "workspaces.resolve", protocol.WorkspaceAccessParams{Directory: directory})
	if !r.OK || r.Data.(protocol.WorkspaceAccessResult).State != "approved" {
		t.Fatal(r)
	}
	r = accessRPC(h.core, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "still-confirm", Script: "exit 0"})
	if !r.OK || r.Data.(protocol.Job).State != "pending_approval" {
		t.Fatal("directory binding bypassed confirm policy", r)
	}
	r = accessRPC(h.core, token, "connections.open", map[string]string{"host": disconnected.ID})
	if r.OK || r.Error.Code != "AUTO_CONNECT_DISABLED" {
		t.Fatal("directory binding enabled auto-connect", r)
	}
	if _, err = h.core.SaveHost(HostInput{ID: h.host.ID, Name: h.host.Name, Address: h.host.Address, Port: h.host.Port, User: h.host.User, Policy: "deny"}); err != nil {
		t.Fatal(err)
	}
	r = accessRPC(h.core, token, "jobs.start", protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "still-denied", Script: "exit 0"})
	if r.OK || r.Error.Code != "PERMISSION_DENIED" {
		t.Fatal("existing directory grant bypassed changed deny policy", r)
	}
}

func TestWorkspaceRequestExpiryPublishesOneScopedChange(t *testing.T) {
	now := time.Now()
	c := &Core{changed: make(chan struct{}), desktopReady: make(chan struct{}, 1)}
	c.workspaceState.requests = map[string]*workspaceAccessRequest{
		"expired": {state: "pending", view: protocol.WorkspaceAccessRequest{ID: "expired", ExpiresAt: now}},
		"denied":  {state: "rejected", view: protocol.WorkspaceAccessRequest{ID: "denied", ExpiresAt: now}},
		"live":    {state: "pending", view: protocol.WorkspaceAccessRequest{ID: "live", ExpiresAt: now.Add(time.Minute)}},
	}
	c.expireWorkspaceRequests(now)
	if change := c.TakeDesktopChanges(); change.Full || change.Domains != (SnapshotDomains{Workspaces: true}) {
		t.Fatal(change)
	}
	if len(c.workspaceState.requests) != 1 || c.workspaceState.requests["live"] == nil {
		t.Fatal("incorrect expiry")
	}
	c.expireWorkspaceRequests(now)
	select {
	case <-c.DesktopReady():
		t.Fatal("unchanged workspace triggered another refresh")
	default:
	}
}
