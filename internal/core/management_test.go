package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"wingsh/internal/store"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func TestSaveHostRevokesPermissionsDespiteGrantAuditFailure(t *testing.T) {
	for _, change := range []string{"deny", "target"} {
		t.Run(change, func(t *testing.T) {
			c := securityCore(t)
			h := managedHost(t, c)
			if _, err := c.SetApprovalGrant(h.ID, 15); err != nil {
				t.Fatal(err)
			}
			if err := c.SetPassword(h.ID, "fixture-password"); err != nil {
				t.Fatal(err)
			}
			workers := []*task{}
			if change == "deny" {
				for _, state := range []string{"pending_approval", "running"} {
					j := protocol.Job{ID: state, HostID: h.ID, IdempotencyKey: state, State: state, CreatedAt: time.Now()}
					if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
						t.Fatal(err)
					}
					worker := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
					workers = append(workers, worker)
					c.mu.Lock()
					c.jobState.tasks[j.ID] = worker
					c.mu.Unlock()
				}
				c.mu.Lock()
				c.terminalState.terminals = map[string]*liveTerminal{"term": {view: protocol.TerminalView{ID: "term", HostID: h.ID, State: "ready", InputOwner: "ai", InputLease: "fixture-lease", ReadAllowed: true}, cancel: func() {}}}
				c.mu.Unlock()
			}
			db, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err = db.Exec(`CREATE TRIGGER fail_grant_audit BEFORE INSERT ON activity WHEN json_extract(NEW.body,'$.method')='approval_grant.configuration_changed' BEGIN SELECT RAISE(ABORT,'grant audit fixture'); END`); err != nil {
				t.Fatal(err)
			}
			in := HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: h.Policy}
			if change == "deny" {
				in.Policy = "deny"
			} else {
				in.Address = "new-target"
			}
			if _, err = c.SaveHost(in); err == nil || !strings.Contains(err.Error(), "grant audit fixture") {
				t.Fatal("audit failure hidden", err)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if _, ok := c.hostState.approvalGrants[h.ID]; ok {
				t.Fatal("grant retained")
			}
			if change == "target" {
				if _, ok := c.hostState.passwords[h.ID]; ok {
					t.Fatal("old target password retained")
				}
			} else {
				v := c.terminalState.terminals["term"].view
				if v.InputOwner != "human" || v.InputLease != "" || v.ReadAllowed {
					t.Fatal("terminal access not revoked", v)
				}
				if workers[0].job.State != "cancelled" || workers[1].job.State != "cancelling" {
					t.Fatal("task cancellation skipped")
				}
				select {
				case <-workers[1].cancel:
				default:
					t.Fatal("active cancellation not signalled")
				}
			}
		})
	}
}

func TestPurgedJobChecksHostAndWorkspaceBeforeDisclosure(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	inside, err := c.SaveWorkspace(WorkspaceInput{Name: "inside", HostIDs: []string{h.ID}})
	if err != nil {
		t.Fatal(err)
	}
	outside, err := c.SaveWorkspace(WorkspaceInput{Name: "outside", HostIDs: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "private-purged", HostID: h.ID, IdempotencyKey: "private-purged", State: "succeeded", CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	if err = c.ChangeHistory(j.ID, false, true); err != nil {
		t.Fatal(err)
	}
	for _, policy := range []string{"deny", "confirm"} {
		if _, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: policy}); err != nil {
			t.Fatal(err)
		}
		for _, workspace := range []string{"", inside.ID, outside.ID} {
			want := "JOB_PURGED"
			if policy == "deny" {
				want = "PERMISSION_DENIED"
			} else if workspace == outside.ID {
				want = "NOT_FOUND"
			}
			for _, method := range []string{"jobs.status", "jobs.wait", "jobs.cancel", "jobs.output"} {
				params, err := json.Marshal(protocol.ListParams{ID: j.ID, WorkspaceID: workspace})
				if err != nil {
					t.Fatal(err)
				}
				response := projectRPC(c, protocol.Request{ProtocolVersion: protocol.Version, RequestID: protocol.ID("req"), Caller: "codex", Method: method, Params: params})
				if response.OK || response.Error == nil || response.Error.Code != want || response.Data != nil {
					t.Fatalf("%s policy=%s workspace=%s: %+v", method, policy, workspace, response)
				}
			}
		}
		_, err = c.Job(context.Background(), protocol.ListParams{ID: j.ID}, false, true)
		if err == nil || asError(err).Code != "JOB_PURGED" {
			t.Fatal("GUI lost purge evidence", err)
		}
	}
}

func TestAcceptTrustImmediatelyRevokesTargetAndDependentGrants(t *testing.T) {
	c := securityCore(t)
	jump := managedHost(t, c)
	child, err := c.SaveHost(HostInput{Name: "dependent", Address: "localhost", User: "tester", Policy: "confirm", SSH: &protocol.SSHSettings{JumpHostID: jump.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{jump.ID, child.ID} {
		if _, err = c.SetApprovalGrant(id, 15); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	c.connectionState.connections["trust"] = &liveConnection{view: protocol.Connection{ID: "trust", HostID: child.ID, State: "awaiting_user_action"}, trust: &sshconn.TrustError{HostID: jump.ID, Key: "fixture-new-key", Fingerprint: "SHA256:fixture"}, cancel: func() {}}
	c.mu.Unlock()
	if _, err = c.AcceptTrust("trust", "SHA256:fixture"); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	remaining := len(c.hostState.approvalGrants)
	c.mu.Unlock()
	if remaining != 0 {
		t.Fatal("trust change retained grants")
	}
	db, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow(`SELECT COUNT(*) FROM activity WHERE json_extract(body,'$.method')='approval_grant.host_key_changed'`).Scan(&count); err != nil || count != 2 {
		t.Fatal("incorrect revocation audit", count, err)
	}
}

func managedHost(t *testing.T, c *Core) protocol.Host {
	t.Helper()
	h, err := c.SaveHost(HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	c.hostState.deleteSecret = func(string) error { return nil }
	return h
}

func TestDeleteHostProtectsLiveAndUnresolvedResources(t *testing.T) {
	for _, resource := range []string{"connection", "connecting", "awaiting_user_action", "terminal", "jump", "running", "unknown"} {
		t.Run(resource, func(t *testing.T) {
			c := securityCore(t)
			h := managedHost(t, c)
			switch resource {
			case "connection", "connecting", "awaiting_user_action":
				state := resource
				if resource == "connection" {
					state = "ready"
				}
				c.mu.Lock()
				c.connectionState.connections["conn"] = &liveConnection{view: protocol.Connection{ID: "conn", HostID: h.ID, State: state}, cancel: func() {}}
				c.mu.Unlock()
			case "terminal":
				c.mu.Lock()
				c.terminalState.terminals = map[string]*liveTerminal{"term": {view: protocol.TerminalView{ID: "term", HostID: h.ID, State: "ready"}, cancel: func() {}}}
				c.mu.Unlock()
			case "jump":
				if _, err := c.SaveHost(HostInput{Name: "dependent", Address: "other", User: "tester", SSH: &protocol.SSHSettings{JumpHostID: h.ID}}); err != nil {
					t.Fatal(err)
				}
			default:
				j := protocol.Job{ID: "job", HostID: h.ID, IdempotencyKey: "key", State: resource, CreatedAt: time.Now()}
				if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.DeleteHost(h.ID); err == nil || asError(err).Code != "RESOURCE_BUSY" {
				t.Fatalf("deleted busy host: %v", err)
			}
			if _, err := c.db.Host(h.ID); err != nil {
				t.Fatal("removed protected host", err)
			}
		})
	}
}

func TestDeleteHostCredentialFailuresAndVisibleHistory(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	w, err := c.SaveWorkspace(WorkspaceInput{Name: "project", HostIDs: []string{h.ID}})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "retained", HostID: h.ID, IdempotencyKey: "retained-key", State: "succeeded", CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	c.hostState.deleteSecret = func(string) error { return errors.New("credential store unavailable") }
	if err = c.DeleteHost(h.ID); err == nil {
		t.Fatal("credential failure hidden")
	}
	if _, err = c.db.Host(h.ID); err != nil {
		t.Fatal("configuration deleted before credentials", err)
	}
	c.hostState.deleteSecret = func(string) error { return nil }
	blocker, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	if _, err = blocker.Exec("CREATE TRIGGER block_host_delete BEFORE DELETE ON hosts BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	if err = c.SetPassword(h.ID, "in-memory-secret"); err != nil {
		t.Fatal(err)
	}
	if err = c.DeleteHost(h.ID); err == nil {
		t.Fatal("database deletion failure hidden")
	}
	c.mu.Lock()
	_, retained := c.hostState.passwords[h.ID]
	c.mu.Unlock()
	if retained {
		t.Fatal("credentials survived completed credential cleanup")
	}
	if _, err = c.db.Host(h.ID); err != nil {
		t.Fatal("failed deletion removed configuration", err)
	}
	if _, err = blocker.Exec("DROP TRIGGER block_host_delete"); err != nil {
		t.Fatal(err)
	}
	if err = c.DeleteHost(h.ID); err != nil {
		t.Fatal(err)
	}
	snapshot, err := c.Snapshot()
	if err != nil || len(snapshot.Hosts) != 0 || len(snapshot.Jobs) != 1 || len(snapshot.DeletedHosts) != 1 {
		t.Fatalf("deleted history disappeared: %+v %v", snapshot, err)
	}
	got, err := c.db.Workspace(w.ID)
	if err != nil || len(got.HostIDs) != 0 {
		t.Fatal("membership not cascaded", got, err)
	}
	if _, err = c.SaveHost(HostInput{ID: h.ID, Name: "stale edit", Address: "localhost", User: "tester"}); err == nil {
		t.Fatal("stale edit resurrected host")
	}
}

func TestGrantExpiryDuringAuthorizationCommitPreventsDispatch(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	g, err := c.SetApprovalGrant(h.ID, 15)
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "grant-boundary", HostID: h.ID, State: "preparing", Mode: "exec", IdempotencyKey: "grant-boundary", ApprovalGrantID: g.ID, CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	worker := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = worker
	c.mu.Unlock()
	db, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE hosts SET body=body"); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	g.ExpiresAt = time.Now().Add(100 * time.Millisecond)
	c.hostState.approvalGrants[h.ID] = g
	c.mu.Unlock()
	dispatched := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		_, e := c.authorizeAction(worker, func() error { dispatched <- struct{}{}; return nil })
		done <- e
	}()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		committing := worker.authorizing && worker.job.State == "preparing"
		c.mu.Unlock()
		if committing {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("authorization never reached durable commit")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(time.Until(g.ExpiresAt) + 10*time.Millisecond)
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err == nil {
		t.Fatal("expired grant authorized dispatch")
	}
	select {
	case <-dispatched:
		t.Fatal("start frame sent after expiry")
	default:
	}
}

func TestApprovalGrantsNeverRestoreAfterRestart(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	if _, err := c.SetApprovalGrant(h.ID, 30); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(c.db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	restarted.mu.Lock()
	count, policy := len(restarted.hostState.approvalGrants), restarted.hostState.hosts[h.ID].Policy
	restarted.mu.Unlock()
	if count != 0 || policy != "confirm" {
		t.Fatal("restart restored temporary authorization or changed policy")
	}
}

func TestDeletionGateBlocksOpenCredentialsAndJumpEdits(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	entered, release := make(chan struct{}), make(chan struct{})
	c.hostState.deleteSecret = func(string) error { close(entered); <-release; return nil }
	done := make(chan error, 1)
	go func() { done <- c.DeleteHost(h.ID) }()
	<-entered
	var wg sync.WaitGroup
	results := make(chan error, 3)
	for _, fn := range []func() error{
		func() error { _, err := c.Open(h.ID, true); return err },
		func() error { return c.StoreAuthenticationSecret(h.ID, "secret", false) },
		func() error {
			_, err := c.SaveHost(HostInput{Name: "dependent", Address: "other", User: "tester", SSH: &protocol.SSHSettings{JumpHostID: h.ID}})
			return err
		},
	} {
		wg.Add(1)
		go func() { defer wg.Done(); results <- fn() }()
	}
	select {
	case err := <-results:
		close(release)
		t.Fatalf("creation bypassed deletion gate: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err == nil {
			t.Fatal("created resource after deletion")
		}
	}
}

func TestTerminalForgetAndConnectionOccupancy(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{
		"live":   {view: protocol.TerminalView{ID: "live", HostID: h.ID, ConnectionID: "conn", State: "ready"}, cancel: func() {}},
		"closed": {view: protocol.TerminalView{ID: "closed", HostID: h.ID, State: "closed"}},
	}
	c.connectionState.connections["conn"] = &liveConnection{view: protocol.Connection{ID: "conn", HostID: h.ID}, cancel: func() {}}
	c.mu.Unlock()
	if err := c.TerminalForget("live"); err == nil {
		t.Fatal("forgot active terminal")
	}
	if err := c.TerminalForget("closed"); err != nil {
		t.Fatal(err)
	}
	rows := c.ConnectionSummaries(h.ID)
	if len(rows) != 1 || rows[0].Terminals != 1 {
		t.Fatal(rows)
	}
}

func TestUnknownJobBlocksDeletionWithoutKeepingConnectionBusy(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.mu.Lock()
	c.jobState.tasks["unknown"] = &task{job: protocol.Job{ID: "unknown", HostID: h.ID, ConnectionID: "conn", State: "unknown"}}
	c.connectionState.connections["conn"] = &liveConnection{view: protocol.Connection{ID: "conn", HostID: h.ID, State: "ready"}, cancel: func() {}}
	c.mu.Unlock()
	if got := c.ActiveCount(); got != 0 {
		t.Fatalf("finished unknown job counted as active: %d", got)
	}
	rows := c.ConnectionSummaries(h.ID)
	if len(rows) != 1 || rows[0].Jobs != 0 {
		t.Fatalf("unknown job keeps connection busy: %+v", rows)
	}
	if _, err := c.CloseConnection("conn", true); err != nil {
		t.Fatal("cannot close finished job's connection", err)
	}
	if err := c.DeleteHost(h.ID); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatal("unacknowledged outcome must still protect the host", err)
	}
	c.mu.Lock()
	c.jobState.tasks["unknown"].job.ResolvedManually = true
	c.mu.Unlock()
	if err := c.DeleteHost(h.ID); err != nil {
		t.Fatal("acknowledged outcome should allow host deletion", err)
	}
}

func TestPurgedJobCannotBeReplayedAndManagementIsGUIOnly(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	p := protocol.StartParams{IdempotencyKey: "purge-key", Script: "echo hello"}
	if err := normalize(&p); err != nil {
		t.Fatal(err)
	}
	digest, err := submission(h.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "job_purge", HostID: h.ID, IdempotencyKey: p.IdempotencyKey, SubmissionDigest: digest, State: "succeeded", CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	if err = c.ChangeHistory(j.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Start(p, "codex"); err == nil || asError(err).Code != "JOB_PURGED" {
		t.Fatal("purged task replayed", err)
	}
	if err = projectRPC(c, protocol.Request{Method: "jobs.list", Params: []byte(`{"idempotency_key":"purge-key"}`)}).Error; err == nil || asError(err).Code != "JOB_PURGED" {
		t.Fatal("key lookup lost purge evidence", err)
	}
	p.Script = "different"
	if _, err = c.Start(p, "codex"); err == nil || asError(err).Code != "IDEMPOTENCY_CONFLICT" {
		t.Fatal("conflict lost", err)
	}
	for _, method := range []string{"hosts.delete", "jobs.purge", "jobs.archive", "approval_grants.create", "terminals.forget"} {
		if _, err = c.dispatch(context.Background(), protocol.Request{Method: method, Params: []byte(`{}`)}); err == nil {
			t.Fatal("AI management exposed", method)
		}
	}
}

func TestGrantExpiryRevocationDoesNotChangePolicyOrTerminalRights(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	g, err := c.SetApprovalGrant(h.ID, 15)
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	target := &task{job: protocol.Job{HostID: h.ID, Mode: "exec", ApprovalGrantID: g.ID}}
	if !c.grantAllows(target) {
		t.Fatal("valid grant denied")
	}
	c.connectionState.connections["conn"] = &liveConnection{view: protocol.Connection{ID: "conn", HostID: h.ID, State: "ready"}, conn: &sshconn.Connection{}, cancel: func() {}}
	t.Cleanup(func() { c.mu.Lock(); delete(c.connectionState.connections, "conn"); c.mu.Unlock() })
	policy := c.hostState.hosts[h.ID].Policy
	c.mu.Unlock()
	if policy != "confirm" {
		t.Fatal("grant changed policy")
	}
	terminal, err := c.TerminalOpen(protocol.TerminalParams{ConnectionID: "conn"}, false)
	if err != nil || terminal.State != "pending_approval" || terminal.AIAuthorized {
		t.Fatal("temporary job grant bypassed terminal review", terminal, err)
	}
	for _, state := range []string{"queued", "preparing", "running"} {
		j := protocol.Job{ID: state, HostID: h.ID, IdempotencyKey: state, State: state, Mode: "exec", ApprovalGrantID: g.ID, CreatedAt: time.Now()}
		if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		ts := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
		c.jobState.tasks[j.ID] = ts
		c.track(ts)
		c.mu.Unlock()
	}
	c.mu.Lock()
	expired := c.hostState.approvalGrants[h.ID]
	expired.ExpiresAt = time.Now().Add(-time.Second)
	c.hostState.approvalGrants[h.ID] = expired
	c.mu.Unlock()
	c.expireApprovalGrants()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.hostState.approvalGrants) != 0 || c.hostState.hosts[h.ID].Policy != "confirm" {
		t.Fatal("expiry altered policy or retained grant")
	}
	if c.jobState.tasks["queued"].job.State != "cancelled" || c.jobState.tasks["preparing"].job.State != "cancelling" || c.jobState.tasks["running"].job.State != "running" {
		t.Fatal("wrong expiry semantics")
	}
}
