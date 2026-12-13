package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

func authorizedTerminal(t *testing.T) (*Core, *liveTerminal, protocol.Host, protocol.Workspace, string, *store.WorkspaceSession, protocol.TerminalParams) {
	t.Helper()
	c := securityCore(t)
	terminal, host := attachTestTerminal(t, c, "auto", false)
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "authorization", HostIDs: []string{host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 64)
	grantAccess(t, c, token, w.ID, t.TempDir())
	attached := accessRPC(c, token, "terminals.attach", protocol.TerminalAttachParams{ID: terminal.view.ID, Mode: "control"})
	if !attached.OK {
		t.Fatal(attached.Error)
	}
	v := attached.Data.(protocol.TerminalAttachResult).Terminal
	read := accessRPC(c, token, "terminals.read", protocol.TerminalParams{ID: v.ID, Format: "screen"})
	if !read.OK {
		t.Fatal(read.Error)
	}
	ctx, err := c.authorizeWorkspaceRequest(context.Background(), protocol.Request{Caller: "codex", SessionID: "project-test", SessionToken: token}, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := protocol.TerminalParams{ID: v.ID, SessionToken: token, SessionID: "project-test", Caller: "codex", WriteEpoch: v.WriteEpoch, InputLease: v.InputLease, Data: []byte("echo authorized\n")}
	return c, terminal, host, w, token, workspaceAuthorization(ctx), p
}

func TestWorkspaceRevocationFencesAdmittedTerminalInput(t *testing.T) {
	c, terminal, _, workspace, token, auth, input := authorizedTerminal(t)
	terminal.inputTail = "pending-alias"
	if err := c.RevokeWorkspaceAccess(workspace.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.terminalInput(input, false, auth); asError(err).Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
		t.Fatal("stale admitted input was accepted", err)
	}
	if terminal.stdin.(*privacyInput).Len() != 0 || terminal.inputTail != "" || terminal.view.InputLease != "" {
		t.Fatal("revocation retained bytes or an input lease")
	}
	grantAccess(t, c, token, workspace.ID, t.TempDir())
	current, err := c.db.WorkspaceSession(auth.TokenHash)
	if err != nil || current.Generation <= auth.Generation {
		t.Fatal("reauthorization did not advance the grant", current, err)
	}
	if _, err := c.terminalInput(input, false, auth); asError(err).Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
		t.Fatal("regrant revived an earlier request", err)
	}
	r := accessRPC(c, token, "terminals.write", input)
	if r.OK || terminal.stdin.(*privacyInput).Len() != 0 {
		t.Fatal("regrant revived the old terminal lease", r)
	}
}

func TestWorkspaceRevocationWaitsForDispatchedTerminalInput(t *testing.T) {
	c, terminal, _, workspace, _, auth, input := authorizedTerminal(t)
	w := &blockedTerminalInput{started: make(chan struct{}), release: make(chan struct{})}
	terminal.stdin = w
	writeDone := make(chan error, 1)
	go func() { _, err := c.terminalInput(input, false, auth); writeDone <- err }()
	select {
	case <-w.started:
	case <-time.After(time.Second):
		close(w.release)
		t.Fatal("input never reached dispatch")
	}
	revoked := make(chan error, 1)
	go func() { revoked <- c.RevokeWorkspaceAccess(workspace.ID) }()
	select {
	case err := <-revoked:
		close(w.release)
		<-writeDone
		t.Fatal("revocation returned while dispatch was still active", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(w.release)
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-revoked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("revocation did not finish after dispatch")
	}
}

func TestWorkspaceMembershipRemovalDoesNotReviveTerminalLease(t *testing.T) {
	for _, editHost := range []bool{false, true} {
		t.Run(map[bool]string{false: "workspace", true: "host"}[editHost], func(t *testing.T) {
			c, terminal, host, workspace, token, auth, input := authorizedTerminal(t)
			if editHost {
				empty := []string{}
				if _, err := c.SaveHost(HostInput{ID: host.ID, Name: host.Name, Address: host.Address, User: host.User, Policy: host.Policy, WorkspaceIDs: &empty}); err != nil {
					t.Fatal(err)
				}
			} else if _, err := c.SaveWorkspace(WorkspaceInput{ID: workspace.ID, Name: workspace.Name}); err != nil {
				t.Fatal(err)
			}
			if _, err := c.terminalInput(input, false, auth); asError(err).Code != "WORKSPACE_ACCESS_DENIED" {
				t.Fatal("removed host accepted an old operation", err)
			}
			if _, err := c.SaveWorkspace(WorkspaceInput{ID: workspace.ID, Name: workspace.Name, HostIDs: []string{host.ID}}); err != nil {
				t.Fatal(err)
			}
			if result := accessRPC(c, token, "terminals.write", input); result.OK || terminal.stdin.(*privacyInput).Len() != 0 {
				t.Fatal("restoring membership revived the old input lease", result)
			}
		})
	}
}

func TestWorkspaceRevocationCancelsQueuedAndRunningJobs(t *testing.T) {
	for _, state := range []string{"queued", "pending_approval", "preparing", "running"} {
		t.Run(state, func(t *testing.T) {
			c, _, host, workspace, _, auth, _ := authorizedTerminal(t)
			job := protocol.Job{ID: "authorized-job", HostID: host.ID, State: state, IdempotencyKey: "authorized-job", CreatedAt: time.Now()}
			if _, _, err := c.db.InsertJobExecution(job, store.ExecutionRecord{}); err != nil {
				t.Fatal(err)
			}
			worker := &task{job: job, host: host, workspaceAuthorization: auth, cancel: make(chan struct{}, 1)}
			c.mu.Lock()
			c.jobState.tasks[job.ID] = worker
			c.mu.Unlock()
			if err := c.RevokeWorkspaceAccess(workspace.ID); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			got := worker.job.State
			c.mu.Unlock()
			want := "cancelled"
			if state == "preparing" || state == "running" {
				want = "cancelling"
				select {
				case <-worker.cancel:
				default:
					t.Fatal("running job did not receive cancellation")
				}
			}
			if got != want {
				t.Fatalf("state %s, want %s", got, want)
			}
			if sent, err := c.authorizeAction(worker, func() error { t.Error("revoked job dispatched"); return nil }); sent || err == nil {
				t.Fatal("revoked job passed commit admission", sent, err)
			}
		})
	}
}

func TestWorkspaceRegrantCannotReviveUpload(t *testing.T) {
	c, _, host, workspace, token, auth, _ := authorizedTerminal(t)
	upload := store.UploadRecord{SessionHash: auth.TokenHash, GrantGeneration: auth.Generation, View: protocol.UploadView{HostID: host.ID}, Params: protocol.FileParams{WorkspaceID: workspace.ID}}
	if err := c.checkUploadAccess(upload, false); err != nil {
		t.Fatal(err)
	}
	if err := c.RevokeWorkspaceAccess(workspace.ID); err != nil {
		t.Fatal(err)
	}
	grantAccess(t, c, token, workspace.ID, t.TempDir())
	if err := c.checkUploadAccess(upload, false); asError(err).Code != "WORKSPACE_ACCESS_DENIED" {
		t.Fatal("old upload accepted the replacement grant", err)
	}
}

func TestWorkspaceMembershipRestoreCannotRestartCancelledJob(t *testing.T) {
	c, _, host, workspace, _, auth, _ := authorizedTerminal(t)
	job := protocol.Job{ID: "removed-job", HostID: host.ID, State: "queued", IdempotencyKey: "removed-job", CreatedAt: time.Now()}
	if _, _, err := c.db.InsertJobExecution(job, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	worker := &task{job: job, host: host, workspaceAuthorization: auth, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[job.ID] = worker
	c.mu.Unlock()
	if _, err := c.SaveWorkspace(WorkspaceInput{ID: workspace.ID, Name: workspace.Name}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveWorkspace(WorkspaceInput{ID: workspace.ID, Name: workspace.Name, HostIDs: []string{host.ID}}); err != nil {
		t.Fatal(err)
	}
	if sent, err := c.authorizeAction(worker, func() error { t.Error("cancelled job dispatched after membership was restored"); return nil }); sent || err == nil {
		t.Fatal("membership restoration restarted the cancelled job", sent, err)
	}
}

func TestWorkspaceRevocationIsBoundedByTerminalDispatchTimeout(t *testing.T) {
	c, terminal, _, workspace, _, auth, input := authorizedTerminal(t)
	w := &blockedTerminalInput{started: make(chan struct{}), release: make(chan struct{})}
	terminal.stdin = w
	defer close(w.release)
	writeDone := make(chan error, 1)
	go func() { _, err := c.terminalInput(input, false, auth); writeDone <- err }()
	select {
	case <-w.started:
	case <-time.After(time.Second):
		t.Fatal("input never reached dispatch")
	}
	revoked := make(chan error, 1)
	go func() { revoked <- c.RevokeWorkspaceAccess(workspace.ID) }()
	select {
	case err := <-revoked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("blocked network write kept revocation waiting")
	}
	if err := <-writeDone; asError(err).Code != "REMOTE_STATE_UNKNOWN" {
		t.Fatal("unconfirmed input was reported as safely cancelled", err)
	}
}

func TestWorkspaceRegrantCannotApproveOldTerminalRequest(t *testing.T) {
	c := securityCore(t)
	terminal, host := attachTestTerminal(t, c, "confirm", false)
	workspace, err := c.SaveWorkspace(WorkspaceInput{Name: "pending-authorization", HostIDs: []string{host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("p", 64)
	grantAccess(t, c, token, workspace.ID, t.TempDir())
	response := accessRPC(c, token, "terminals.attach", protocol.TerminalAttachParams{ID: terminal.view.ID, Mode: "control"})
	if !response.OK {
		t.Fatal(response.Error)
	}
	pending := response.Data.(protocol.TerminalAttachResult).Request
	if pending == nil || pending.State != "pending" {
		t.Fatal("terminal request was not awaiting approval", response)
	}
	if err := c.RevokeWorkspaceAccess(workspace.ID); err != nil {
		t.Fatal(err)
	}
	grantAccess(t, c, token, workspace.ID, t.TempDir())
	if _, err := c.RespondTerminalRequest(pending.RequestID, "allow"); err == nil {
		t.Fatal("regrant activated an old terminal approval")
	}
	if terminal.view.AIAuthorized || terminal.view.InputOwner != "human" || terminal.view.InputLease != "" {
		t.Fatal("cancelled approval changed terminal ownership")
	}
}

func TestWorkspaceRevocationCancelsAndFencesConnectionRequests(t *testing.T) {
	c := securityCore(t)
	noAuto := false
	host, err := c.SaveHost(HostInput{Name: "confirm-connect", Address: "localhost", User: "tester", Policy: "confirm", AllowAIAutoConnect: &noAuto})
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	workspace, err := c.SaveWorkspace(WorkspaceInput{Name: "connect-authorization", LocalPath: t.TempDir(), HostIDs: []string{host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("c", 64)
	grantAccess(t, c, token, workspace.ID, directory)
	request := protocol.Request{Caller: "codex", SessionID: "project-test", SessionToken: token}
	ctx, err := c.authorizeWorkspaceRequest(context.Background(), request, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	auth := workspaceAuthorization(ctx)
	params := protocol.ConnectParams{Host: host.ID, WorkspaceID: workspace.ID, Method: "jobs.start", IdempotencyKey: "revoked-connect"}
	created, err := c.ensureConnection(ctx, params, request.Caller, auth)
	if err != nil || created.Request.State != "pending" {
		t.Fatal("authorized request was not created", created, err)
	}
	if err = c.RevokeWorkspaceAccess(workspace.ID); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	stored := c.connectionState.connectRequests[created.Request.RequestID]
	state, failure := stored.view.State, stored.failure
	c.mu.Unlock()
	if state != "cancelled" || failure == nil {
		t.Fatal("revocation left the connection request approvable", state, failure)
	}
	if _, err = c.RespondConnectRequest(created.Request.RequestID, "connect_once"); err == nil {
		t.Fatal("revoked connection request was approved")
	}
	grantAccess(t, c, token, workspace.ID, directory)
	params.IdempotencyKey = "stale-connect"
	if _, err = c.ensureConnection(ctx, params, request.Caller, auth); err == nil || asError(err).Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
		t.Fatal("old authorization created a request after regrant", err)
	}
}

func TestWorkspaceRegrantCannotPublishOldRPCOutput(t *testing.T) {
	c := securityCore(t)
	host := managedHost(t, c)
	workspace, err := c.SaveWorkspace(WorkspaceInput{Name: "inflight-read", HostIDs: []string{host.ID}})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("r", 64)
	grantAccess(t, c, token, workspace.ID, t.TempDir())
	c.privacyState.privacyModel.Close()
	model := &stalledPrivacyModel{entered: make(chan struct{}), release: make(chan struct{})}
	c.privacyState.privacyModel = model
	defer close(model.release)
	enablePrivacy(t, c, host, true)
	worker := privateTask(t, c, host)
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "old-authorized-output\n"})
	result := make(chan protocol.Response, 1)
	go func() { result <- accessRPC(c, token, "jobs.output", map[string]any{"id": worker.job.ID}) }()
	select {
	case <-model.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("output query did not reach privacy projection")
	}
	if err = c.RevokeWorkspaceAccess(workspace.ID); err != nil {
		t.Fatal(err)
	}
	grantAccess(t, c, token, workspace.ID, t.TempDir())
	model.release <- struct{}{}
	select {
	case response := <-result:
		if response.OK || response.Data != nil || response.Error == nil || response.Error.Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
			t.Fatal("regrant published an old RPC result", response)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("old output query did not finish")
	}
}

func TestWorkspaceRevocationSerializesShieldedTerminalOutput(t *testing.T) {
	c, terminal, _, workspace, _, _, _ := authorizedTerminal(t)
	aiModel, err := vtmodel.New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(aiModel.Close)
	terminal.aiModel = aiModel
	terminal.shield.Store(true)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for range 500 {
			_, _ = (terminalOutput{terminal: terminal}).Write([]byte("human-assisted output\r\n"))
		}
	}()
	if err = c.RevokeWorkspaceAccess(workspace.ID); err != nil {
		t.Fatal(err)
	}
	<-writerDone
	terminal.outputMu.Lock()
	shielded := terminal.shield.Load()
	terminal.outputMu.Unlock()
	if !shielded {
		t.Fatal("revocation disabled the terminal output shield")
	}
}

func TestHandoffRequiresPublishedScreen(t *testing.T) {
	c, term, _, _, token, _, p := authorizedTerminal(t)
	if _, err := c.TerminalHumanTakeover(p.ID, false); err != nil {
		t.Fatal(err)
	}
	v, err := c.TerminalResumeAI(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.WriteEpoch = v.WriteEpoch
	// A raw history lookup, even when permitted, is not a screen observation.
	raw := accessRPC(c, token, "terminals.read", protocol.TerminalParams{ID: p.ID, Format: "raw"})
	if !raw.OK {
		t.Fatal(raw.Error)
	}
	blocked := func() {
		t.Helper()
		r := accessRPC(c, token, "terminals.write", p)
		if r.OK || r.Error == nil || r.Error.Code != "TERMINAL_STATE_CHANGED" || term.stdin.(*privacyInput).Len() != 0 {
			t.Fatal("undelivered screen unlocked terminal input")
		}
	}
	blocked()
	db := statsSQL(t, c)
	if _, err = db.Exec(`CREATE TRIGGER reject_screen BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	r := accessRPC(c, token, "terminals.read", protocol.TerminalParams{ID: p.ID})
	if r.OK || r.Data != nil || r.Error == nil || r.Error.Code != "STORAGE_UNAVAILABLE" {
		t.Fatal("unaudited screen delivered", r.Error)
	}
	if _, err = db.Exec(`DROP TRIGGER reject_screen`); err != nil {
		t.Fatal(err)
	}
	blocked()
	if r = accessRPC(c, token, "terminals.read", protocol.TerminalParams{ID: p.ID}); !r.OK {
		t.Fatal(r.Error)
	}
	if r = accessRPC(c, token, "terminals.write", p); !r.OK || term.stdin.(*privacyInput).String() != string(p.Data) {
		t.Fatal("fresh read did not restore exactly one input", r.Error)
	}
}

func TestStaleGrantCannotOpenOrCloseAfterRegrant(t *testing.T) {
	c, term, host, w, token, auth, p := authorizedTerminal(t)
	if err := c.RevokeWorkspaceAccess(w.ID); err != nil {
		t.Fatal(err)
	}
	grantAccess(t, c, token, w.ID, t.TempDir())
	if _, err := c.openAuthorized(host.ID, false, auth); err == nil || asError(err).Code != "WORKSPACE_AUTHORIZATION_REQUIRED" {
		t.Fatal("stale connection admission", err)
	}
	if _, err := c.terminalCloseFor(p, false, auth); err == nil || asError(err).Code != "WORKSPACE_AUTHORIZATION_REQUIRED" || term.view.State != "ready" {
		t.Fatal("stale terminal close", err)
	}
}
