package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	vtmodel "wingsh/internal/terminal"
)

func attachTestTerminal(t *testing.T, c *Core, policy string, createdByAI bool) (*liveTerminal, protocol.Host) {
	t.Helper()
	h, err := c.SaveHost(HostInput{Name: "h-" + protocol.ID("n")[:8], Address: "192.0.2.50", Port: 22, User: "ops", Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	num := c.terminalState.nextNumber(h.ID)
	c.mu.Unlock()
	m, err := vtmodel.New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	_ = m.Append([]byte("ops@box:~$ ready\r\n"))
	owner := "human"
	ctrl := "human"
	if createdByAI {
		owner = "ai"
		ctrl = "ai_active"
	}
	view := protocol.TerminalView{
		ID:          protocol.ID("term"),
		Number:      num,
		AIAccess:    "default",
		HostID:      h.ID,
		State:       "ready",
		InputOwner:  owner,
		ControlMode: ctrl,
		CreatedByAI: createdByAI,
		ReadAllowed: createdByAI,
		CreatedAt:   time.Now().UTC(),
	}
	history := protocol.TerminalSession{Terminal: view, HostName: h.Name, Address: h.Address, Port: h.Port, User: h.User, Columns: 80, Rows: 24}
	if err := c.db.SaveTerminalSession(history); err != nil {
		t.Fatal(err)
	}
	term := &liveTerminal{view: view, history: history, model: m, stdin: &privacyInput{}, cancel: func() {}}
	c.mu.Lock()
	if c.terminalState.terminals == nil {
		c.terminalState.terminals = map[string]*liveTerminal{}
	}
	c.terminalState.terminals[view.ID] = term
	c.mu.Unlock()
	return term, h
}

func TestTerminalAttachAutoPolicyDirectLockAndRevokeStaysLocked(t *testing.T) {
	c := securityCore(t)
	term, h := attachTestTerminal(t, c, "auto", false)
	tokenA := strings.Repeat("a", 64)
	tokenB := strings.Repeat("b", 64)

	// live human terminal is discoverable in term ls on auto host,
	// readable, but never writable or closable before attach.
	list, err := c.TerminalList(protocol.ListParams{HostID: h.ID}, false)
	if err != nil || len(list.Items) != 1 || list.Items[0].Number != term.view.Number || list.Items[0].AttachPolicy != "auto" || list.Items[0].InputLease != "" || !list.Items[0].ReadAllowed {
		t.Fatalf("unexpected discovery view: %+v %v", list, err)
	}
	if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: term.view.ID, SessionToken: tokenA, Caller: "codex"}, false); err != nil {
		t.Fatal("open human terminal should be readable without input authority", err)
	}
	if _, err := c.TerminalCloseFor(protocol.TerminalParams{ID: term.view.ID, SessionToken: tokenA, Caller: "codex"}, false); err == nil {
		t.Fatal("AI closed human terminal before attach")
	}

	// Auto host unlocked human terminal attaches directly by (host_id, number).
	res, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "codex", SessionID: "codex-1", SessionToken: tokenA,
	})
	if err != nil || res.GrantedMode != "control" || res.Terminal == nil || res.Terminal.InputLease == "" || res.Terminal.ControlMode != "ai_active" || res.Reused {
		t.Fatalf("direct auto attach failed: %+v %v", res, err)
	}

	// same AI retrying attach reuses control without rotating lease or bumping write_epoch.
	retry, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "codex", SessionID: "codex-1", SessionToken: tokenA,
	})
	if err != nil || !retry.Reused || retry.Terminal == nil || retry.Terminal.WriteEpoch != res.Terminal.WriteEpoch || retry.Terminal.InputLease != res.Terminal.InputLease {
		t.Fatalf("idempotent retry mutated control state: first=%+v retry=%+v err=%v", res.Terminal, retry.Terminal, err)
	}

	// another AI cannot attach, read, write, or close the bound terminal.
	if _, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "claude", SessionID: "claude-1", SessionToken: tokenB,
	}); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatalf("second AI stole bound terminal: %v", err)
	}
	if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: term.view.ID, SessionToken: tokenB, Caller: "claude"}, false); err == nil {
		t.Fatal("second AI read bound terminal")
	}
	// Even the attached AI still cannot close a human-created terminal.
	if _, err := c.TerminalCloseFor(protocol.TerminalParams{ID: term.view.ID, SessionToken: tokenA, Caller: "codex"}, false); err == nil {
		t.Fatal("attached AI closed human-created terminal")
	}

	// retrying during human_assisting must never override assistance.
	if _, err := c.TerminalHumanTakeover(term.view.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		ID: term.view.ID, Mode: "control", Caller: "codex", SessionID: "codex-1", SessionToken: tokenA,
	}); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatalf("attach hijacked human_assisting: %v", err)
	}

	// revoking MUST truly lock the terminal so AI cannot immediately re-attach.
	revoked, err := c.TerminalRevokeAI(term.view.ID)
	if err != nil || revoked.AIAccess != "locked" || revoked.AttachPolicy != "locked" {
		t.Fatalf("revoke did not lock terminal: %+v %v", revoked, err)
	}
	if _, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "codex", SessionID: "codex-1", SessionToken: tokenA,
	}); err == nil || asError(err).Code != "TERMINAL_LOCKED" {
		t.Fatalf("locked terminal allowed re-attach: %v", err)
	}
	if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: term.view.ID, SessionToken: tokenA, Caller: "codex"}, false); err == nil {
		t.Fatal("locked terminal allowed read")
	}

	// Explicit desktop unlock restores auto-host direct attach.
	unlocked, err := c.TerminalSetAIAccess(term.view.ID, "default")
	if err != nil || unlocked.AIAccess != "default" || unlocked.AttachPolicy != "auto" {
		t.Fatalf("unlock failed: %+v %v", unlocked, err)
	}
	reattached, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "claude", SessionID: "claude-1", SessionToken: tokenB,
	})
	if err != nil || reattached.GrantedMode != "control" || reattached.Terminal == nil || reattached.Terminal.BoundCaller != "claude" {
		t.Fatalf("attach after unlock failed: %+v %v", reattached, err)
	}
}

func TestTerminalAttachConfirmReadOnlySeparationAndCancelledApprovalNeverTakesEffect(t *testing.T) {
	c := securityCore(t)
	term, h := attachTestTerminal(t, c, "confirm", false)
	tokenA := strings.Repeat("c", 64)
	tokenB := strings.Repeat("d", 64)

	// Confirm host creates a pending attach request visible in Snapshot without ResumeToken.
	pending, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "codex", SessionID: "codex-main", SessionToken: tokenA, TimeoutMS: 60000,
	})
	if err != nil || pending.Request == nil || pending.Request.State != "pending" || pending.ResumeToken == "" || pending.Terminal != nil {
		t.Fatalf("expected pending attach request: %+v %v", pending, err)
	}
	snap, err := c.Snapshot()
	if err != nil || len(snap.PendingTerminalRequests) != 1 || snap.PendingTerminalRequests[0].RequestID != pending.Request.RequestID {
		t.Fatalf("snapshot missing pending terminal request: %+v %v", snap.PendingTerminalRequests, err)
	}
	rawSnap, _ := json.Marshal(snap)
	if strings.Contains(string(rawSnap), pending.ResumeToken) {
		t.Fatal("snapshot leaked attach resume token")
	}

	// Duplicate concurrent attach request on same terminal is rejected cleanly.
	if _, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "claude", SessionID: "claude-1", SessionToken: tokenB,
	}); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatalf("concurrent pending attach allowed: %v", err)
	}

	// cancel then delayed desktop approval MUST NOT grant access.
	if _, err := c.CancelTerminalAttachResult(protocol.TerminalAttachParams{
		RequestID: pending.Request.RequestID, ResumeToken: pending.ResumeToken,
		Caller: "codex", SessionID: "codex-main", SessionToken: tokenA,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RespondTerminalRequest(pending.Request.RequestID, "allow"); err == nil || asError(err).Code != "TERMINAL_ATTACH_EXPIRED" {
		t.Fatalf("delayed approval activated cancelled request: %v", err)
	}
	c.mu.Lock()
	unchanged := term.view.ControlMode == "human" && term.view.InputOwner == "human" && !term.view.ReadAllowed && !term.view.AIAuthorized && term.boundToken == ""
	c.mu.Unlock()
	if !unchanged {
		t.Fatalf("cancelled approval mutated terminal: %+v", term.view)
	}

	// user clicks "read_only" -> grants ONLY screen reading, NEVER input control.
	req2, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "control",
		Caller: "codex", SessionID: "codex-main", SessionToken: tokenA, TimeoutMS: 60000,
	})
	if err != nil || req2.Request == nil {
		t.Fatal(req2, err)
	}
	approvedRead, err := c.RespondTerminalRequest(req2.Request.RequestID, "read_only")
	if err != nil || approvedRead.GrantedMode != "read_only" || approvedRead.Terminal == nil || approvedRead.Terminal.InputOwner != "human" || approvedRead.Terminal.AIAuthorized || approvedRead.Terminal.InputLease != "" || !approvedRead.Terminal.ReadAllowed {
		t.Fatalf("read_only decision granted unexpected privileges: %+v %v", approvedRead, err)
	}
	polled, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		ID: term.view.ID, Mode: "control", RequestID: req2.Request.RequestID, ResumeToken: req2.ResumeToken,
		Caller: "codex", SessionID: "codex-main", SessionToken: tokenA,
	})
	if err != nil || polled.GrantedMode != "read_only" || polled.Terminal == nil || polled.Terminal.InputLease != "" {
		t.Fatalf("polled read_only returned lease: %+v %v", polled, err)
	}
	if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: term.view.ID, SessionToken: tokenA, Caller: "codex"}, false); err != nil {
		t.Fatalf("read_only terminal unreadable: %v", err)
	}
	if _, err := c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, SessionToken: tokenA, Caller: "codex", Data: []byte("ls\r")}, false); err == nil {
		t.Fatal("read_only decision permitted terminal input")
	}

	// Reading a normal human terminal needs no approval or independent setting.
	reqRO, err := c.TerminalAttach(context.Background(), protocol.TerminalAttachParams{
		HostID: h.ID, Number: term.view.Number, Mode: "read_only", Caller: "codex", SessionID: "codex-main", SessionToken: tokenA,
	})
	if err != nil || reqRO.Request != nil || reqRO.GrantedMode != "read_only" || reqRO.Terminal.InputLease != "" {
		t.Fatal("read-only discovery unexpectedly requested approval", reqRO, err)
	}

	// different caller cannot reuse another caller's SessionToken.
	if err := c.registerCLISession(protocol.Request{SessionID: "shared", SessionToken: tokenA, Caller: "codex"}); err != nil {
		t.Fatal(err)
	}
	if err := c.registerCLISession(protocol.Request{SessionID: "shared", SessionToken: tokenA, Caller: "claude"}); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatalf("different caller reused another session token: %v", err)
	}
}

func TestTerminalListHidesDenyHostAndHistoryStillChecksPermission(t *testing.T) {
	c := securityCore(t)
	denyTerm, denyHost := attachTestTerminal(t, c, "deny", false)
	autoTerm, autoHost := attachTestTerminal(t, c, "auto", false)

	page, err := c.TerminalList(protocol.ListParams{}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range page.Items {
		if item.HostID == denyHost.ID || item.ID == denyTerm.view.ID {
			t.Fatalf("deny host terminal leaked in list: %+v", item)
		}
	}
	foundAuto := false
	for _, item := range page.Items {
		if item.ID == autoTerm.view.ID {
			foundAuto = true
		}
	}
	if !foundAuto {
		t.Fatalf("auto host live terminal missing from discovery: %+v", page.Items)
	}
	// Live open human terminals remain readable when listed with history.
	hist, err := c.TerminalList(protocol.ListParams{HostID: autoHost.ID, Archive: "all"}, false)
	if err != nil || len(hist.Items) != 1 {
		t.Fatalf("history list omitted open human terminal: %+v %v", hist, err)
	}
}

func TestTerminalListExcludesClosedButKeepsExplicitHistoryAndDesktopTabs(t *testing.T) {
	c := securityCore(t)
	ready, _ := attachTestTerminal(t, c, "auto", false)
	opening, _ := attachTestTerminal(t, c, "auto", false)
	closed, _ := attachTestTerminal(t, c, "auto", false)
	c.mu.Lock()
	opening.view.State = "opening"
	closed.view.State = "closed"
	closed.view.ReadAllowed = true
	closed.history.Terminal = closed.view
	history := closed.history
	c.mu.Unlock()
	if err := c.db.SaveTerminalSession(history); err != nil {
		t.Fatal(err)
	}

	// Filtering precedes pagination, so closed records cannot occupy live pages.
	p := protocol.ListParams{Limit: 1}
	found := map[string]bool{}
	for {
		page, err := c.TerminalList(p, false)
		if err != nil || len(page.Items) != 1 || page.Items[0].State == "closed" || found[page.Items[0].ID] {
			t.Fatalf("invalid live page: %+v %v", page, err)
		}
		found[page.Items[0].ID] = true
		if page.NextPageToken == "" {
			break
		}
		p.PageToken = page.NextPageToken
	}
	if len(found) != 2 || !found[ready.view.ID] || !found[opening.view.ID] {
		t.Fatal("live discovery omitted an unfinished terminal", found)
	}
	for _, gui := range []bool{false, true} {
		p = protocol.ListParams{}
		if !gui {
			p.Archive = "all"
		}
		page, err := c.TerminalList(p, gui)
		if err != nil || len(page.Items) != 3 {
			t.Fatalf("closed terminal lost from history/desktop: gui=%t %+v %v", gui, page, err)
		}
		foundClosed := false
		for _, item := range page.Items {
			if item.ID == closed.view.ID {
				foundClosed = item.State == "closed" && item.Number == closed.view.Number && item.InputLease == ""
			}
		}
		if !foundClosed {
			t.Fatal("closed terminal history or stable number lost", page.Items)
		}
	}
}

func TestPendingTerminalAttachIsIdempotentAndCancelReportsCommittedGrant(t *testing.T) {
	c := securityCore(t)
	term, h := attachTestTerminal(t, c, "confirm", false)
	p := protocol.TerminalAttachParams{HostID: h.ID, Number: term.view.Number, Caller: "codex", SessionID: "conversation", SessionToken: strings.Repeat("a", 64)}
	first, err := c.TerminalAttach(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	again, err := c.TerminalAttach(context.Background(), p)
	if err != nil || !again.Reused || again.Request.RequestID != first.Request.RequestID || again.ResumeToken != first.ResumeToken || !again.Request.ExpiresAt.Equal(first.Request.ExpiresAt) {
		t.Fatal("pending retry replaced request or extended consent", again, err)
	}
	if _, err = c.RespondTerminalRequest(first.Request.RequestID, "allow"); err != nil {
		t.Fatal(err)
	}
	p.RequestID, p.ResumeToken = first.Request.RequestID, first.ResumeToken
	settled, err := c.CancelTerminalAttachResult(p)
	if err != nil || settled.GrantedMode != "control" || settled.Terminal == nil || settled.Terminal.InputLease == "" || settled.Request.State != "approved" {
		t.Fatal("cancel concealed prior approval", settled, err)
	}
	for _, state := range []string{"closed", "removed"} {
		c.mu.Lock()
		if state == "removed" {
			delete(c.terminalState.terminals, term.view.ID)
		} else {
			term.view.State = state
		}
		c.mu.Unlock()
		settled, err = c.CancelTerminalAttachResult(p)
		c.mu.Lock()
		term.view.State = "ready"
		c.terminalState.terminals[term.view.ID] = term
		c.mu.Unlock()
		if err != nil || settled.Terminal != nil || settled.GrantedMode != "" || settled.Error == nil || settled.Error.Code != "TERMINAL_ATTACH_REVOKED" {
			t.Fatal("cancel returned an ended terminal grant", state, settled, err)
		}
	}
	if _, err = c.TerminalRevokeAI(term.view.ID); err != nil {
		t.Fatal(err)
	}
	settled, err = c.CancelTerminalAttachResult(p)
	if err != nil || settled.Terminal != nil || settled.Error == nil {
		t.Fatal("cancel returned a revoked grant", settled, err)
	}
}

func TestTerminalListsProtectUnboundLease(t *testing.T) {
	c := securityCore(t)
	term, h := attachTestTerminal(t, c, "auto", true)
	c.mu.Lock()
	term.view.InputLease = "unbound-private-lease"
	c.mu.Unlock()
	for _, archive := range []string{"", "all"} {
		page, err := c.TerminalList(protocol.ListParams{HostID: h.ID, Archive: archive}, false)
		if err != nil || len(page.Items) != 1 || page.Items[0].InputLease != "" {
			t.Fatal("listing disclosed an unbound input lease", page, err)
		}
	}
}

func TestRPCCannotCreateUnboundAITerminal(t *testing.T) {
	c := securityCore(t)
	r := c.RPC(context.Background(), protocol.Request{ProtocolVersion: protocol.Version, RequestID: "no-identity", Method: "terminals.open", Params: []byte(`{"connection_id":"irrelevant"}`)})
	if r.OK || r.Error == nil || r.Error.Code != "SESSION_REQUIRED" {
		t.Fatal("RPC allowed creating an unbound AI terminal", r)
	}
}
