package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

func TestConnectRequestConsentCancellationAndInvalidation(t *testing.T) {
	for _, decision := range []string{"connect_once", "connect_and_enable", "reject"} {
		t.Run(decision, func(t *testing.T) {
			c := securityCore(t)
			disabled := false
			h, err := c.SaveHost(HostInput{Name: "host", Address: "localhost", User: "tester", Policy: "confirm", AllowAIAutoConnect: &disabled})
			if err != nil {
				t.Fatal(err)
			}
			if h.AllowAIAutoConnect {
				t.Fatal("explicitly disabled automatic connection was overridden")
			}
			if _, err = c.Open(h.ID, false); err == nil || asError(err).Code != "AUTO_CONNECT_DISABLED" {
				t.Fatal("AI bypassed consent", err)
			}
			p := protocol.ConnectParams{Host: h.ID, Method: "jobs.start", IdempotencyKey: "key"}
			a, err := c.EnsureConnection(context.Background(), p, "agent")
			if err != nil || a.Request.State != "pending" || a.Connection != nil {
				t.Fatal(a, err)
			}
			b, err := c.EnsureConnection(context.Background(), p, "agent2")
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := c.Snapshot()
			if err != nil || len(snapshot.PendingConnectRequests) != 2 {
				t.Fatal(snapshot.PendingConnectRequests, err)
			}
			bytes, _ := json.Marshal(snapshot)
			if strings.Contains(string(bytes), a.ResumeToken) || strings.Contains(string(bytes), b.ResumeToken) {
				t.Fatal("snapshot leaked resume credential")
			}
			p.RequestID = a.Request.RequestID
			p.ResumeToken = "wrong"
			if _, err = c.EnsureConnection(context.Background(), p, "agent"); err == nil {
				t.Fatal("accepted another waiter's credentials")
			}
			p.ResumeToken = a.ResumeToken
			if _, err = c.RespondConnectRequest(a.Request.RequestID, decision); err != nil {
				t.Fatal(err)
			}
			a, err = c.EnsureConnection(context.Background(), p, "agent")
			if err != nil {
				t.Fatal(err)
			}
			if decision == "reject" {
				if a.Error == nil || a.Connection != nil {
					t.Fatal(a)
				}
				return
			}
			if a.Connection == nil || a.Connection.State != "awaiting_user_action" || a.Connection.Error.Details["reason"] != "missing" {
				t.Fatal(a)
			}
			if c.AppPrivacy().Mode != "off" {
				t.Fatal("connection altered privacy")
			}
			c.mu.Lock()
			enabled := c.hostState.hosts[h.ID].AllowAIAutoConnect
			c.mu.Unlock()
			if enabled != (decision == "connect_and_enable") {
				t.Fatal("once consent persisted", enabled)
			}
			if err = c.CancelConnectRequest(p, "agent"); err != nil {
				t.Fatal(err)
			}
			if _, err = c.RespondConnectRequest(b.Request.RequestID, "connect_once"); err != nil {
				t.Fatal(err)
			}
			p2 := protocol.ConnectParams{Host: h.ID, RequestID: b.Request.RequestID, ResumeToken: b.ResumeToken, Method: "jobs.start", IdempotencyKey: "key"}
			b, err = c.EnsureConnection(context.Background(), p2, "agent2")
			if err != nil || b.Connection == nil || b.Connection.ID != a.Connection.ID {
				t.Fatal("cancellation broke shared preparation", b, err)
			}
			if _, err = c.RespondConnectRequest(a.Request.RequestID, "connect_once"); err == nil {
				t.Fatal("cancelled request resurrected")
			}
			_, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "deny"})
			if err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			err = c.validateConnectRequestLocked(b.Request.RequestID, h.ID, nil)
			c.mu.Unlock()
			if err == nil {
				t.Fatal("stale authorization survived deny")
			}
		})
	}
}

func TestConnectRequestsExpireAndProductionChangesDoNotAuthorize(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	p := protocol.ConnectParams{Host: h.ID, Method: "terminals.open"}
	r, err := c.EnsureConnection(context.Background(), p, "agent")
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.connectionState.connectRequests[r.Request.RequestID].lastPoll = time.Now().Add(-time.Minute)
	c.mu.Unlock()
	if _, err = c.RespondConnectRequest(r.Request.RequestID, "connect_once"); err == nil {
		t.Fatal("abandoned CLI was resumed")
	}
}

func TestFinishedConnectRequestsReleaseWaiterQuota(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	for range 130 {
		p := protocol.ConnectParams{Host: h.ID, Method: "jobs.start"}
		r, err := c.EnsureConnection(context.Background(), p, "agent")
		if err != nil {
			t.Fatal("ended requests exhausted active quota", err)
		}
		p.RequestID, p.ResumeToken = r.Request.RequestID, r.ResumeToken
		if err = c.CancelConnectRequest(p, "agent"); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.connectionState.connectRequests) > 128 {
		t.Fatal("waiter history grew without a bound")
	}
}

func TestSavedCredentialsLoadBothHopsAndClassifyFailures(t *testing.T) {
	for _, failure := range []string{"", "missing", "credential_store_error", "rejected"} {
		t.Run(failure, func(t *testing.T) {
			c := securityCore(t)
			jump, err := c.SaveHost(HostInput{Name: "jump", Address: "localhost", User: "u", Policy: "deny"})
			if err != nil {
				t.Fatal(err)
			}
			target, err := c.SaveHost(HostInput{Name: "target", Address: "target.test", User: "u", Policy: "confirm", SSH: &protocol.SSHSettings{JumpHostID: jump.ID}})
			if err != nil {
				t.Fatal(err)
			}
			secrets := map[string]string{}
			c.hostState.writeSecret = func(id, value string) error { secrets[id] = value; return nil }
			c.hostState.readSecret = func(id string) (string, error) {
				if id == jump.ID {
					switch failure {
					case "missing":
						return "", store.ErrCredentialNotFound
					case "credential_store_error":
						return "", errors.New("access denied")
					}
				}
				return secrets[id], nil
			}
			for _, host := range []protocol.Host{jump, target} {
				if err = c.StoreAuthenticationSecret(host.ID, "saved-"+host.ID, true); err != nil {
					t.Fatal(err)
				}
			}
			c.mu.Lock()
			clear(c.hostState.passwords)
			clear(c.hostState.secretSaved)
			if failure == "rejected" {
				h := c.hostState.hosts[jump.ID]
				h.CredentialStatus = "needs_update"
				c.hostState.hosts[h.ID] = h
			}
			c.mu.Unlock()
			if failure == "" {
				unlock := c.lockHostPath(target.ID)
				got := c.loadConnectionCredentials(target.ID)
				unlock()
				if len(got) != 0 {
					t.Fatal(got)
				}
				c.mu.Lock()
				for _, id := range []string{jump.ID, target.ID} {
					if c.hostState.passwords[id] != secrets[id] || c.credentialViewLocked(c.hostState.hosts[id]).CredentialStatus != "saved" {
						t.Error("saved credentials not restored", id)
					}
				}
				c.mu.Unlock()
			} else {
				r, err := c.Open(target.ID, true)
				if err != nil || r.State != "awaiting_user_action" || r.Error.Details["host_id"] != jump.ID || r.Error.Details["reason"] != failure {
					t.Fatal(r, err)
				}
			}
		})
	}
}

func collaborationTerminal(t *testing.T, c *Core) (*liveTerminal, string) {
	t.Helper()
	h := managedHost(t, c)
	// Explicit terminal consent is independent of a confirm host's job policy.
	_, err := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 64)
	if err = c.registerCLISession(protocol.Request{SessionID: "agent", SessionToken: token, Caller: "test"}); err != nil {
		t.Fatal(err)
	}
	model, err := vtmodel.New(100, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.Close)
	term := &liveTerminal{view: protocol.TerminalView{ID: protocol.ID("term"), HostID: h.ID, State: "ready", InputOwner: "human", CreatedAt: time.Now()}, model: model, stdin: &privacyInput{}, cancel: func() {}}
	term.history = protocol.TerminalSession{Terminal: term.view, Columns: 100, Rows: 10}
	if err = c.db.SaveTerminalSession(term.history); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	if c.terminalState.terminals == nil {
		c.terminalState.terminals = map[string]*liveTerminal{}
	}
	c.terminalState.terminals[term.view.ID] = term
	c.mu.Unlock()
	return term, token
}

func TestTerminalCooperationProtectsScreenHistoryAndQueuedWrites(t *testing.T) {
	c := securityCore(t)
	term, token := collaborationTerminal(t, c)
	v, err := attachControlForTest(c, term.view.ID)
	if err != nil || !v.AIAuthorized || v.ControlMode != "ai_active" {
		t.Fatal(v, err)
	}
	read := protocol.TerminalParams{ID: v.ID, Format: "screen", SessionToken: token}
	if _, err = c.TerminalRead(context.Background(), read, false); err != nil {
		t.Fatal(err)
	}
	old := protocol.TerminalParams{ID: v.ID, InputLease: v.InputLease, WriteEpoch: v.WriteEpoch, SessionToken: token, Data: []byte("echo old\r")}
	if _, err = c.TerminalInput(old, false); err != nil {
		t.Fatal(err)
	}
	v, err = c.TerminalHumanTakeover(v.ID, true)
	if err != nil || !v.AIReadPaused || v.ControlMode != "human_assisting" {
		t.Fatal(v, err)
	}
	if _, err = c.TerminalRead(context.Background(), read, false); err == nil {
		t.Fatal("sensitive screen was readable")
	}
	if _, err = c.TerminalInput(protocol.TerminalParams{ID: v.ID, Data: []byte("password\r")}, true); err != nil {
		t.Fatal(err)
	}
	if _, err = (terminalOutput{term}).Write([]byte("password-echo\r\n")); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	stillAssisting := term.view.ControlMode == "human_assisting"
	c.mu.Unlock()
	if !stillAssisting {
		t.Fatal("enter auto-resumed AI")
	}
	v, err = c.TerminalResumeAI(v.ID)
	if err != nil || v.AIReadPaused {
		t.Fatal(v, err)
	}
	if _, err = c.TerminalInput(old, false); err == nil {
		t.Fatal("old queued write survived handoff")
	}
	current := old
	current.WriteEpoch = v.WriteEpoch
	if _, err = c.TerminalInput(current, false); err == nil {
		t.Fatal("resumed without observing new state")
	}
	snap, err := c.TerminalRead(context.Background(), read, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(snap.Screen.Lines, ""), "password-echo") {
		t.Fatal("assistance leaked through screen")
	}
	if _, err = c.TerminalInput(current, false); err != nil {
		t.Fatal(err)
	}
	raw := read
	raw.Format = "raw"
	if _, err = c.TerminalRead(context.Background(), raw, false); err == nil {
		t.Fatal("raw history bypassed shielding")
	}
	saved, err := c.db.TerminalSession(context.Background(), v.ID)
	if err != nil || !saved.Terminal.AIHistoryProtected || c.archivedTerminalAllowed(saved.Terminal) {
		t.Fatal("protection did not persist", saved, err)
	}
	wrong := current
	wrong.SessionToken = strings.Repeat("b", 64)
	if _, err = c.TerminalInput(wrong, false); err == nil {
		t.Fatal("another agent wrote to bound terminal")
	}
	if _, err = c.TerminalRevokeAI(v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.TerminalResumeAI(v.ID); err == nil {
		t.Fatal("revoked lease restored")
	}
	term.aiModel.Close()
}

func TestTerminalHandoffEpochInvalidatesAlreadyWaitingRequest(t *testing.T) {
	c := securityCore(t)
	term, token := collaborationTerminal(t, c)
	v, err := attachControlForTest(c, term.view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: v.ID, SessionToken: token}, false); err != nil {
		t.Fatal(err)
	}
	gate := c.hostGate(v.HostID)
	gate.Lock()
	start := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(start)
		_, err := c.TerminalInput(protocol.TerminalParams{ID: v.ID, InputLease: v.InputLease, WriteEpoch: v.WriteEpoch, SessionToken: token, Data: []byte("x")}, false)
		done <- err
	}()
	<-start
	// The explicit old epoch is authoritative even if scheduling has not yet
	// reached the gate. Simulate the same authorized transition under that gate.
	c.mu.Lock()
	term.view.WriteEpoch += 2
	term.observedEpoch = term.view.WriteEpoch
	c.mu.Unlock()
	gate.Unlock()
	if err = <-done; err == nil {
		t.Fatal("queued input accepted an old write epoch")
	}
}

func TestTerminalSessionDiscoveryIsPrivateScopedAndUnambiguous(t *testing.T) {
	c := securityCore(t)
	a, token := collaborationTerminal(t, c)
	if _, err := attachControlForTest(c, a.view.ID); err != nil {
		t.Fatal(err)
	}
	p := protocol.TerminalParams{SessionToken: token}
	v, err := c.TerminalSession(p)
	if err != nil || v.ID != a.view.ID {
		t.Fatal(v, err)
	}
	p.SessionToken = strings.Repeat("z", 64)
	if _, err = c.TerminalSession(p); err == nil {
		t.Fatal("discovered another session's terminal")
	}
	p.SessionToken = token
	b, _ := collaborationTerminal(t, c)
	if _, err = attachControlForTest(c, b.view.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.TerminalSession(p); err == nil || asError(err).Code != "SESSION_AMBIGUOUS" {
		t.Fatal("silently selected one of multiple terminals", err)
	}
	workspace, err := c.SaveWorkspace(WorkspaceInput{Name: "terminal-project", HostIDs: []string{a.view.HostID}})
	if err != nil {
		t.Fatal(err)
	}
	p.WorkspaceID = workspace.ID
	v, err = c.TerminalSession(p)
	if err != nil || v.ID != a.view.ID {
		t.Fatal("discovery escaped workspace", v, err)
	}
}

func TestHostPolicyRevokesPersistedTerminalAuthority(t *testing.T) {
	c := securityCore(t)
	term, _ := collaborationTerminal(t, c)
	c.mu.Lock()
	h := c.hostState.hosts[term.view.HostID]
	h.Policy = "auto"
	c.hostState.hosts[h.ID] = h
	c.mu.Unlock()
	if _, err := attachControlForTest(c, term.view.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "confirm"}); err != nil {
		t.Fatal(err)
	}
	saved, err := c.db.TerminalSession(context.Background(), term.view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Terminal.ReadAllowed || saved.Terminal.AIAuthorized || saved.Terminal.BoundSession != "" || saved.Terminal.InputOwner != "human" || c.archivedTerminalAllowed(saved.Terminal) {
		t.Fatal("policy restriction left a historical grant", saved.Terminal)
	}
	if _, err = c.TerminalResumeAI(term.view.ID); err == nil {
		t.Fatal("policy-revoked authorization resumed")
	}
}

func TestPrivacyAliasExceptionsAndPagedHistorySearch(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	state := c.snapshotPrivacy(h.ID)
	text, report, err := state.engine.FilterWithReport(context.Background(), "peer=192.0.2.21 PASSWORD=some-sensitive-password\n")
	if err != nil {
		t.Fatal(err)
	}
	_ = text
	state.engine.Map.RecordCommittedHits(h.ID, report, time.Now())
	var network, secret string
	entries, _ := state.engine.Map.ListEntries(h.ID, "", "", 0, 100)
	for _, entry := range entries {
		if entry.Category == "network" {
			network = entry.Alias
		}
		if entry.Category == "secret" {
			secret = entry.Alias
		}
	}
	pageMappings, err := c.PrivacyMappings(PrivacyMappingQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range pageMappings.Items {
		if len(entry.HostIDs) != 1 || entry.HostIDs[0] != h.ID {
			t.Fatal("mapping omitted observed host IDs", entry)
		}
	}
	if _, err := c.AddPrivacyAllowFromAlias(network, ""); err == nil {
		t.Fatal("global alias exception accepted")
	}
	if network == "" || secret == "" {
		t.Fatal("fixture did not detect values", entries)
	}
	if _, err = c.AddPrivacyAllowFromAlias(secret, h.ID); err == nil {
		t.Fatal("credential exemption accepted")
	}
	saved, err := c.AddPrivacyAllowFromAlias(network, h.ID)
	if err != nil || len(saved.AllowTerms) != 1 || saved.AllowTerms[0].HostID != h.ID {
		t.Fatal(saved, err)
	}
	persisted, err := c.db.AppPrivacy()
	if err != nil || persisted.AllowTerms[0].Value != "192.0.2.21" {
		t.Fatal("exception did not survive encryption", err)
	}
	worker := recordedTask(t, c, h, []string{"first\nneedle-", "boundary\n", "last needle-boundary\n"})
	page, err := c.JobOutputSearch(worker.job.ID, "needle-boundary", 0, 1)
	if err != nil || len(page.Matches) != 1 || !page.Matches[0].CrossChunk || !page.HasMore {
		t.Fatal(page, err)
	}
	next, err := c.JobOutputSearch(worker.job.ID, "needle-boundary", page.NextAfter, 1)
	if err != nil || len(next.Matches) != 1 || next.Matches[0].Seq <= page.Matches[0].Seq {
		t.Fatal(next, err)
	}
	// Search and exception endpoints must remain desktop-only.
	for _, method := range []string{"privacy.allow_alias", "terminals.grant", "connections.test"} {
		response := rpcPrivacy(c, method, map[string]string{"id": h.ID})
		if response.OK {
			t.Fatal("AI accessed desktop management", method)
		}
	}
}

func TestDraftConnectionTrustSuccessAndCancellationAreIsolated(t *testing.T) {
	peer, _, _ := stalledSessionServer(t)
	c := securityCore(t)
	before, err := c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	probe, err := c.TestHostConnection(HostInput{Address: peer.Address, Port: peer.Port, User: peer.User, Password: "test-only"})
	if err != nil {
		t.Fatal(err)
	}
	await := func(states ...string) protocol.TestConnectionResult {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			current, err := c.ConnectionTest(probe.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, state := range states {
				if current.State == state {
					return current
				}
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("draft test did not settle")
		return protocol.TestConnectionResult{}
	}
	trust := await("awaiting_user_action")
	if trust.Stage != "trust" || trust.Fingerprint == "" {
		t.Fatal(trust)
	}
	if _, err = c.ContinueHostConnectionTest(probe.ID, trust.HostID, "", "wrong"); err == nil {
		t.Fatal("accepted unreviewed trust")
	}
	if _, err = c.ContinueHostConnectionTest(probe.ID, trust.HostID, "", trust.Fingerprint); err != nil {
		t.Fatal(err)
	}
	done := await("ready", "failed")
	if !done.OK || done.State != "ready" {
		t.Fatal(done)
	}
	after, err := c.Snapshot()
	if err != nil || len(after.Hosts) != len(before.Hosts) || len(after.Connections) != len(before.Connections) {
		t.Fatal("test polluted connection pool", after.Connections, err)
	}
	c.mu.Lock()
	secretCount := len(c.connectionState.connectionTests[probe.ID].secrets)
	c.mu.Unlock()
	if secretCount != 0 {
		t.Fatal("finished test retained credentials")
	}
	cancelled, err := c.TestHostConnection(HostInput{Address: peer.Address, Port: peer.Port, User: peer.User, Password: "test-only"})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.CancelHostConnectionTest(cancelled.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.ContinueHostConnectionTest(cancelled.ID, cancelled.HostID, "test-only", ""); err == nil {
		t.Fatal("cancelled draft was resumed")
	}
}

func TestTerminalSendWaitsForPostWriteOutput(t *testing.T) {
	c := securityCore(t)
	term, token := collaborationTerminal(t, c)
	v, err := attachControlForTest(c, term.view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: v.ID, SessionToken: token}, false); err != nil {
		t.Fatal(err)
	}
	result, err := c.TerminalInput(protocol.TerminalParams{ID: v.ID, SessionToken: token, InputLease: v.InputLease, WriteEpoch: v.WriteEpoch, Data: []byte("slow\r")}, false)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan protocol.TerminalRead, 1)
	errs := make(chan error, 1)
	go func() {
		snap, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: v.ID, SessionToken: token, Format: "screen", After: result.BeforeSeq, RequireNew: true, Wait: true, IdleMS: 30, TimeoutMS: 1000}, false)
		if err != nil {
			errs <- err
			return
		}
		done <- snap
	}()
	select {
	case <-done:
		t.Fatal("returned stale screen after idle window")
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(80 * time.Millisecond):
	}
	if _, err = (terminalOutput{term}).Write([]byte("new-response\r\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case snap := <-done:
		if snap.WaitTimedOut || !strings.Contains(strings.Join(snap.Screen.Lines, ""), "new-response") {
			t.Fatal(snap)
		}
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("new output did not wake reader")
	}
}

func TestTerminalHandoffDoesNotBlockVTReplyDrain(t *testing.T) {
	c := securityCore(t)
	term, _ := collaborationTerminal(t, c)
	if _, err := attachControlForTest(c, term.view.ID); err != nil {
		t.Fatal(err)
	}
	repliesDone := make(chan struct{})
	go func() {
		defer close(repliesDone)
		for {
			select {
			case <-term.model.Replies:
				term.gate.Lock()
				term.gate.Unlock()
			case <-c.ctx.Done():
				return
			}
		}
	}()
	appended := make(chan error, 1)
	go func() {
		_, err := (terminalOutput{term}).Write([]byte(strings.Repeat("\x1b[5n", 600)))
		appended <- err
	}()
	transferred := make(chan error, 1)
	go func() { _, err := c.TerminalHumanTakeover(term.view.ID, true); transferred <- err }()
	for _, done := range []<-chan error{appended, transferred} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("handoff deadlocked VT reply drain")
		}
	}
	if term.aiModel != nil {
		term.aiModel.Close()
	}
	c.cancel()
	<-repliesDone
}

func TestSavedCredentialPresenceSurvivesCoreRestart(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "saved", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	c.hostState.writeSecret = func(id, value string) error { secrets[id] = value; return nil }
	if err = c.StoreAuthenticationSecret(h.ID, "persistent-fixture-secret", true); err != nil {
		t.Fatal(err)
	}
	directory := c.db.Directory()
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	if err = c.db.Close(); err != nil {
		t.Fatal(err)
	}
	cipher, err := credential.Cipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(directory, cipher)
	if err != nil {
		t.Fatal(err)
	}
	next, err := New(db, nil, nil)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	defer func() { next.Close(); db.Close() }()
	next.hostState.readSecret = func(id string) (string, error) {
		value, ok := secrets[id]
		if !ok {
			return "", store.ErrCredentialNotFound
		}
		return value, nil
	}
	opened, err := next.Open(h.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if opened.State == "awaiting_user_action" {
		t.Fatal("restart required manual credential load", opened)
	}
	next.mu.Lock()
	loaded := next.hostState.passwords[h.ID]
	view := next.credentialViewLocked(next.hostState.hosts[h.ID])
	next.mu.Unlock()
	if loaded != "persistent-fixture-secret" || view.CredentialStatus != "saved" || view.CredentialKind != "password" {
		t.Fatal("restart lost credential presence", view)
	}
	snapshot, err := next.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(snapshot)
	if strings.Contains(string(encoded), loaded) {
		t.Fatal("snapshot exposed credentials")
	}
}

func TestDraftSavedCredentialsAndCancelledProbeQuota(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "draft-saved", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	c.hostState.writeSecret = func(string, string) error { return nil }
	if err = c.StoreAuthenticationSecret(h.ID, "test-credential", true); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	clear(c.hostState.passwords)
	c.mu.Unlock()
	reads := 0
	c.hostState.readSecret = func(string) (string, error) { reads++; return "test-credential", nil }
	probe, err := c.TestHostConnection(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User})
	if err != nil || reads != 1 || probe.Error != nil && probe.Error.Details["reason"] == "missing" {
		t.Fatal("draft failed to reuse saved credential", probe, reads, err)
	}
	if err = c.CancelHostConnectionTest(probe.ID); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		probe, err = c.TestHostConnection(HostInput{Address: "localhost", User: "tester"})
		if err != nil {
			t.Fatal("cancelled tests exhausted quota", err)
		}
		if err = c.CancelHostConnectionTest(probe.ID); err != nil {
			t.Fatal(err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.connectionState.connections) != 0 || len(c.hostState.passwords) != 0 || len(c.connectionState.connectionTests) > 8 {
		t.Fatal("draft changed production connection or credential state")
	}
}

func TestExistingFileChangesRecoverWithoutTransport(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	p := protocol.FileParams{Path: "/tmp/config", Text: "replacement", IdempotencyKey: "file-resume"}
	submitted := p
	digest, err := protocol.Digest(struct {
		Host       string
		Params     protocol.FileParams
		ContentSHA string
	}{h.ID, submitted, fileHash(nil)})
	if err != nil {
		t.Fatal(err)
	}
	record := store.FileRecord{HostID: h.ID, ConnectionID: "gone", Key: p.IdempotencyKey, Submission: digest, Spec: protocol.FileApply{ChangeID: "existing-change", Path: p.Path}, CreatedAt: time.Now()}
	if err = c.db.SaveFileRecord(record); err != nil {
		t.Fatal(err)
	}
	job := protocol.Job{ID: "existing-file-job", HostID: h.ID, ConnectionID: "gone", IdempotencyKey: p.IdempotencyKey, State: "pending_approval", FileApply: &record.Spec, CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(job, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	recovered, err := c.FileCreate(context.Background(), p, "test", false)
	if err != nil || !recovered.Reused || recovered.ID != job.ID {
		t.Fatal("existing file change required connection", recovered, err)
	}
	p.Text = "different"
	if _, err = c.FileCreate(context.Background(), p, "test", false); err == nil || asError(err).Code != "IDEMPOTENCY_CONFLICT" {
		t.Fatal("changed bytes reused old key", err)
	}
	upload, err := c.db.InitUpload(store.UploadRecord{View: protocol.UploadView{ID: "completed-upload", HostID: h.ID, SHA256: fileHash(nil)}, Params: protocol.FileParams{IdempotencyKey: "upload-resume"}, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.db.CompleteUpload(upload, job.ID); err != nil {
		t.Fatal(err)
	}
	result, err := c.FileUpload(context.Background(), "file.upload.commit", protocol.UploadParams{UploadID: upload.View.ID}, "test", false)
	if err != nil || result.(protocol.Job).ID != job.ID {
		t.Fatal("committed upload required transport", result, err)
	}
	c.mu.Lock()
	blocked := c.hostState.hosts[h.ID]
	blocked.Policy = "deny"
	c.hostState.hosts[h.ID] = blocked
	c.mu.Unlock()
	if _, err = c.FileUpload(context.Background(), "file.upload.commit", protocol.UploadParams{UploadID: upload.View.ID}, "test", false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("commit receipt bypassed host policy", err)
	}
}

func TestOpenDoesNotResumeAfterCredentialReadReturnsDuringShutdown(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "blocked-credential-read", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.StoreAuthenticationSecret(h.ID, "saved", true); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	clear(c.hostState.passwords)
	clear(c.hostState.secretSaved)
	c.mu.Unlock()
	entered, release := make(chan struct{}), make(chan struct{})
	c.hostState.readSecret = func(string) (string, error) { close(entered); <-release; return "saved", nil }
	done := make(chan error, 1)
	go func() { _, err := c.Open(h.ID, true); done <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("credential read did not start")
	}
	if err = c.Close(); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	select {
	case err = <-done:
		if err == nil || asError(err).Code != "RESOURCE_BUSY" {
			t.Fatal("open survived shutdown", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("open stuck after credential read returned")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.connectionState.connections) != 0 || len(c.hostState.passwords) != 0 || len(c.hostState.secretSaved) != 0 {
		t.Fatal("credential read revived state after exit")
	}
}

func TestRejectedSecretsOnlyInvalidateTheirSavedSource(t *testing.T) {
	for _, tc := range []struct {
		name, status, cached, rejected string
		saved                          bool
		want                           string
	}{
		{"temporary", "none", "bad", "bad", false, "none"},
		{"saved", "saved", "bad", "bad", true, "needs_update"},
		{"temporary-overrides-saved", "saved", "bad", "bad", false, "saved"},
		{"stale-rejection", "saved", "new", "old", true, "saved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := securityCore(t)
			h, err := c.SaveHost(HostInput{Name: "auth", Address: "localhost", User: "tester", Policy: "confirm"})
			if err != nil {
				t.Fatal(err)
			}
			if err = c.saveCredentialStatus(h.ID, tc.status); err != nil {
				t.Fatal(err)
			}
			if err = c.setPassword(h.ID, tc.cached, tc.saved); err != nil {
				t.Fatal(err)
			}
			unlock := c.lockHostPath(h.ID)
			c.mu.Lock()
			c.rejectAuthenticationSecretLocked(h.ID, tc.rejected)
			got := c.hostState.hosts[h.ID].CredentialStatus
			_, cached := c.hostState.passwords[h.ID]
			_, saved := c.hostState.secretSaved[h.ID]
			c.mu.Unlock()
			unlock()
			if got != tc.want {
				t.Fatalf("status=%s want=%s", got, tc.want)
			}
			if cached != (tc.cached != tc.rejected) || saved != cached {
				t.Fatal("rejected secret source not cleared atomically", cached, saved)
			}
			hosts, err := c.db.Hosts()
			if err != nil {
				t.Fatal(err)
			}
			if hosts[0].CredentialStatus != tc.want {
				t.Fatal("persisted credential status poisoned", hosts)
			}
		})
	}
}

func TestCancelledDraftKeepsCredentialStateCleared(t *testing.T) {
	for _, failure := range []bool{false, true} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			c := securityCore(t)
			jump, err := c.SaveHost(HostInput{Name: "jump", Address: "localhost", User: "tester", Policy: "confirm"})
			if err != nil {
				t.Fatal(err)
			}
			h, err := c.SaveHost(HostInput{Name: "target", Address: "target.test", User: "tester", Policy: "confirm", SSH: &protocol.SSHSettings{JumpHostID: jump.ID}})
			if err != nil {
				t.Fatal(err)
			}
			for _, host := range []protocol.Host{h, jump} {
				if err = c.StoreAuthenticationSecret(host.ID, "saved", true); err != nil {
					t.Fatal(err)
				}
			}
			c.mu.Lock()
			clear(c.hostState.passwords)
			clear(c.hostState.secretSaved)
			c.mu.Unlock()
			entered, release := make(chan struct{}), make(chan struct{})
			reads := 0
			c.hostState.readSecret = func(id string) (string, error) {
				reads++
				if id != h.ID {
					return "jump", nil
				}
				close(entered)
				<-release
				if failure {
					return "", errors.New("credential read denied")
				}
				return "target", nil
			}
			type outcome struct {
				result protocol.TestConnectionResult
				err    error
			}
			done := make(chan outcome, 1)
			settings := h.SSHSettings
			settings.AuthMethod = "password" // Explicit password auth is equivalent to the default empty method.
			go func() {
				v, err := c.TestHostConnection(HostInput{ID: h.ID, Address: h.Address, Port: h.Port, User: h.User, SSH: &settings})
				done <- outcome{v, err}
			}()
			select {
			case <-entered:
			case result := <-done:
				t.Fatal("equivalent authentication settings skipped credential read", result)
			case <-time.After(3 * time.Second):
				t.Fatal("credential read not reached")
			}
			c.mu.Lock()
			id := ""
			for key := range c.connectionState.connectionTests {
				id = key
			}
			c.mu.Unlock()
			if err = c.CancelHostConnectionTest(id); err != nil {
				close(release)
				t.Fatal(err)
			}
			close(release)
			select {
			case got := <-done:
				if got.err != nil || got.result.State != "closed" {
					t.Fatal("cancelled test revived", got)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("cancelled test did not return")
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if reads != 1 || len(c.connectionState.connectionTests[id].secrets) != 0 || c.connectionState.connectionTests[id].running {
				t.Fatal("cancelled test continued credential work", reads)
			}
		})
	}
}

func TestAutoPolicyDefaultsAIAutoConnectWithoutForcing(t *testing.T) {
	c := securityCore(t)
	// Creating an auto host without specifying AllowAIAutoConnect defaults it to true.
	autoHost, err := c.SaveHost(HostInput{Name: "auto-host", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if !autoHost.AllowAIAutoConnect {
		t.Fatal("expected new auto host to default AllowAIAutoConnect to true")
	}
	conn, err := c.Open(autoHost.ID, false)
	if err != nil || conn.State != "awaiting_user_action" {
		t.Fatalf("expected default auto host Open to reach auth prompt, got %+v %v", conn, err)
	}
	ensured, err := c.EnsureConnection(context.Background(), protocol.ConnectParams{Host: autoHost.ID, Method: "jobs.start", IdempotencyKey: "auto-ensure"}, "codex")
	if err != nil || ensured.Request.State != "approved_auto" || ensured.Connection == nil {
		t.Fatalf("expected approved_auto with connection, got %+v %v", ensured, err)
	}

	// Switching a confirm host (AllowAIAutoConnect=false) to auto defaults AllowAIAutoConnect to true.
	disabled := false
	confirmHost, err := c.SaveHost(HostInput{Name: "confirm-host", Address: "localhost", User: "tester", Policy: "confirm", AllowAIAutoConnect: &disabled})
	if err != nil {
		t.Fatal(err)
	}
	promoted, err := c.SaveHost(HostInput{ID: confirmHost.ID, Name: confirmHost.Name, Address: confirmHost.Address, User: confirmHost.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if !promoted.AllowAIAutoConnect {
		t.Fatal("expected switching confirm -> auto to default AllowAIAutoConnect to true")
	}

	// Explicitly turning AllowAIAutoConnect off on an auto host is respected (not forced on).
	optOut, err := c.SaveHost(HostInput{ID: promoted.ID, Name: promoted.Name, Address: promoted.Address, User: promoted.User, Policy: "auto", AllowAIAutoConnect: &disabled})
	if err != nil {
		t.Fatal(err)
	}
	if optOut.AllowAIAutoConnect {
		t.Fatal("explicit false on auto host was overridden")
	}
	// Subsequent metadata edits on an already-auto host preserve the explicit opt-out.
	renamed, err := c.SaveHost(HostInput{ID: optOut.ID, Name: "renamed-auto", Address: optOut.Address, User: optOut.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if renamed.AllowAIAutoConnect {
		t.Fatal("renaming an opt-out auto host re-enabled AllowAIAutoConnect")
	}
	if _, err := c.Open(renamed.ID, false); asError(err).Code != "AUTO_CONNECT_DISABLED" {
		t.Fatalf("expected opt-out auto host to reject AI Open, got %v", err)
	}
	pending, err := c.EnsureConnection(context.Background(), protocol.ConnectParams{Host: renamed.ID, Method: "jobs.start"}, "codex")
	if err != nil || pending.Request.State != "pending" || pending.Connection != nil {
		t.Fatalf("expected pending connect request on opt-out auto host, got %+v %v", pending, err)
	}
}

func TestNewHostDefaultsAIAutoConnectAcrossPolicies(t *testing.T) {
	for _, policy := range []string{"auto", "confirm", "deny"} {
		for _, production := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/production=%t", policy, production), func(t *testing.T) {
				c := securityCore(t)
				in := HostInput{Name: "host", Address: "localhost", User: "tester", Policy: policy, Production: production}
				h, err := c.SaveHost(in)
				if err != nil {
					t.Fatal(err)
				}
				if !h.AllowAIAutoConnect || h.Policy != policy {
					t.Fatal("default auto-connect changed the execution policy", h)
				}
				result, err := c.EnsureConnection(context.Background(), protocol.ConnectParams{Host: h.ID}, "agent")
				if policy == "deny" {
					if err == nil || asError(err).Code != "PERMISSION_DENIED" {
						t.Fatal("default auto-connect bypassed deny", result, err)
					}
				} else if err != nil || result.Request.State != "approved_auto" || result.Connection == nil {
					t.Fatal("default auto-connect waited for connection approval", result, err)
				}
				disabled := false
				in.Name = "explicit-opt-out"
				in.AllowAIAutoConnect = &disabled
				optOut, err := c.SaveHost(in)
				if err != nil || optOut.AllowAIAutoConnect {
					t.Fatal("explicit opt-out on creation was overridden", optOut, err)
				}
				in.ID = optOut.ID
				in.Name = "renamed"
				in.AllowAIAutoConnect = nil
				saved, err := c.SaveHost(in)
				if err != nil || saved.AllowAIAutoConnect {
					t.Fatal("editing a host re-enabled auto-connect", saved, err)
				}
			})
		}
	}
}

func attachControlForTest(c *Core, id string) (protocol.TerminalView, error) {
	c.mu.Lock()
	var session *cliSession
	for _, s := range c.terminalState.cliSessions {
		session = s
		break
	}
	c.mu.Unlock()
	if session == nil {
		return protocol.TerminalView{}, protocol.Fail("SESSION_REQUIRED", "test session missing")
	}
	res, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{ID: id, Mode: "control", Caller: session.Caller, SessionID: session.ID, SessionToken: strings.Repeat("a", 64)})
	if err != nil {
		return protocol.TerminalView{}, err
	}
	if res.Request != nil {
		res, err = c.RespondTerminalRequest(res.Request.RequestID, "allow")
	}
	if err != nil {
		return protocol.TerminalView{}, err
	}
	if res.Terminal == nil {
		return protocol.TerminalView{}, protocol.Fail("INVALID_ARGUMENT", "test attachment missing")
	}
	return c.TerminalSession(protocol.TerminalParams{ID: id, SessionToken: strings.Repeat("a", 64), Caller: session.Caller})
}
