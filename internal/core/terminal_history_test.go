package core

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	vtmodel "wingsh/internal/terminal"
)

func recordedTerminal(t *testing.T, c *Core, h protocol.Host, ai, grant bool) string {
	t.Helper()
	owner := "human"
	if ai {
		owner = "ai"
	}
	view := protocol.TerminalView{ID: protocol.ID("term"), HostID: h.ID, State: "ready", InputOwner: owner, CreatedByAI: ai, ReadAllowed: grant || ai, CreatedAt: time.Now().UTC()}
	history := protocol.TerminalSession{Terminal: view, HostName: h.Name, Address: h.Address, Port: h.Port, User: h.User, Columns: 40, Rows: 8}
	if err := c.db.SaveTerminalSession(history); err != nil {
		t.Fatal(err)
	}
	m, err := vtmodel.NewReplay(40, 8)
	if err != nil {
		t.Fatal(err)
	}
	recorder := c.db.BeginTerminal(history)
	m.SetRecorder(recorder.Record)
	terminal := &liveTerminal{view: view, history: history, model: m, archive: recorder, cancel: func() {}, stdin: &privacyInput{}}
	c.mu.Lock()
	if c.terminalState.terminals == nil {
		c.terminalState.terminals = map[string]*liveTerminal{}
	}
	c.terminalState.terminals[view.ID] = terminal
	c.mu.Unlock()
	// Typed input with remote echo disabled must not enter the output archive.
	if !ai {
		if err = c.TerminalWrite(protocol.TerminalParams{ID: view.ID, Data: []byte("never-record-my-keyboard\n")}, true); err != nil {
			t.Fatal(err)
		}
	}
	if err = m.Append([]byte("prompt\r\nPASSWORD=history-private\r\n")); err != nil {
		t.Fatal(err)
	}
	m.Close()
	recorder.Finish(true)
	c.mu.Lock()
	terminal.view.State = "closed"
	terminal.history.Terminal = terminal.view
	now := time.Now().UTC()
	terminal.history.EndedAt = &now
	history = terminal.history
	c.mu.Unlock()
	if err = c.db.SaveTerminalSession(history); err != nil {
		t.Fatal(err)
	}
	if err = c.db.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	if err = c.TerminalForget(view.ID); err != nil {
		t.Fatal(err)
	}
	return view.ID
}
func TestTerminalHistoryAIPrivacyPolicyDeletionAndNoInputPersistence(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	var err error
	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	ai := recordedTerminal(t, c, h, true, false)
	human := recordedTerminal(t, c, h, false, false)
	shared := recordedTerminal(t, c, h, false, true)
	if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human}, false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("human history exposed", err)
	}
	page, err := c.TerminalList(protocol.ListParams{Archive: "all"}, false)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("AI history list: %+v %v", page, err)
	}
	for _, v := range page.Items {
		if v.InputLease != "" || v.State != "closed" {
			t.Fatal("archive revived a lease", v)
		}
	}
	enablePrivacy(t, c, h, false)
	for _, id := range []string{ai, shared} {
		result, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: id}, false)
		if err != nil || !result.Redacted || result.Screen == nil || strings.Contains(strings.Join(result.Screen.Lines, "\n"), "history-private") {
			t.Fatalf("history privacy bypass: %+v %v", result, err)
		}
		if result.Screen.ANSI != "" {
			t.Fatal("raw ANSI leaked under privacy")
		}
	}
	result, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human}, true)
	if err != nil || !strings.Contains(strings.Join(result.Screen.Lines, "\n"), "history-private") || strings.Contains(result.Screen.ANSI, "never-record-my-keyboard") {
		t.Fatal("GUI history or typed input boundary", err)
	}
	if err = c.TerminalWrite(protocol.TerminalParams{ID: ai, Data: []byte("unsafe")}, false); err == nil {
		t.Fatal("history accepted input")
	}
	if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: ai, Format: "raw"}, false); err == nil {
		t.Fatal("raw history bypass")
	}
	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: ai}, false); err == nil {
		t.Fatal("auto policy downgrade ignored")
	}
	if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: shared}, false); err == nil {
		t.Fatal("historical read grant survived auto downgrade")
	}
	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ai, shared} {
		if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: id}, false); err == nil {
			t.Fatal("raising policy resurrected historical grant")
		}
	}
	if err = c.DeleteHost(h.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: shared}, false); err == nil {
		t.Fatal("deleted host history exposed to AI")
	}
	if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: shared}, true); err != nil {
		t.Fatal("deleted host GUI history lost", err)
	}
	if err = c.PurgeTerminalHistory(shared); err != nil {
		t.Fatal(err)
	}
	if _, err = c.TerminalHistoryRead(shared, 0, true); err == nil {
		t.Fatal("purged history readable")
	}
}
func TestTerminalHistoryPurgeRejectsLiveAndListsPages(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	for i := 0; i < 4; i++ {
		recordedTerminal(t, c, h, true, false)
	}
	first, err := c.TerminalHistory(protocol.ListParams{Limit: 2})
	if err != nil || len(first.Items) != 2 || first.NextPageToken == "" {
		t.Fatal(first, err)
	}
	second, err := c.TerminalHistory(protocol.ListParams{Limit: 2, PageToken: first.NextPageToken})
	if err != nil || len(second.Items) != 2 || second.NextPageToken != "" {
		t.Fatal(second, err)
	}
	if first.Items[1].Terminal.ID == second.Items[0].Terminal.ID {
		t.Fatal("repeated page")
	}
	id := first.Items[0].Terminal.ID
	c.mu.Lock()
	c.terminalState.terminals[id] = &liveTerminal{view: protocol.TerminalView{ID: id, State: "ready"}}
	c.mu.Unlock()
	if err = c.PurgeTerminalHistory(id); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatal("deleted live archive", err)
	}
	c.mu.Lock()
	delete(c.terminalState.terminals, id)
	c.mu.Unlock()
}

func TestTerminalHistoryFinalizationDoesNotHoldRegistryOrResurrectPurge(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	view := protocol.TerminalView{ID: protocol.ID("term"), HostID: h.ID, State: "ready", InputOwner: "human", CreatedAt: time.Now().UTC()}
	history := protocol.TerminalSession{Terminal: view, HostName: h.Name, Columns: 40, Rows: 8}
	if err := c.db.SaveTerminalSession(history); err != nil {
		t.Fatal(err)
	}
	m, err := vtmodel.NewReplay(40, 8)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	recorder := c.db.BeginTerminal(history)
	m.SetRecorder(recorder.Record)
	terminal := &liveTerminal{view: view, history: history, model: m, archive: recorder, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{view.ID: terminal}
	c.mu.Unlock()
	blocker, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	tx, err := blocker.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("UPDATE hosts SET body=body"); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	changed := c.Changed()
	done := make(chan struct{})
	go func() { c.finishTerminal(terminal, nil, true); close(done) }()
	defer func() {
		tx.Rollback()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("finalization did not finish after disk unblocked")
		}
	}()
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("terminal state publication waited for disk")
	}
	query := make(chan error, 1)
	go func() {
		_, err := c.Snapshot()
		if err == nil {
			err = c.TerminalForget(view.ID)
		}
		query <- err
	}()
	select {
	case err := <-query:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("terminal persistence held the registry mutex")
	}
	// Removing the tab while its final metadata write is blocked cannot let purge
	// race that pending UPSERT and recreate an already deleted history row.
	if err = c.PurgeTerminalHistory(view.ID); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatal("purge raced final write", err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("final write did not finish")
	}
	if err = c.PurgeTerminalHistory(view.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.db.TerminalSession(context.Background(), view.ID); err == nil {
		t.Fatal("deleted history reappeared")
	}
}
