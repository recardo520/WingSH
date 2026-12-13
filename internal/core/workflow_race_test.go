package core

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"

	"wingsh/internal/protocol"
)

func TestCancelledConnectionDuringPreferenceCommitReportsBothOutcomes(t *testing.T) {
	// Pause the actual SQLite host update, without adding production test hooks.
	entered, release := make(chan struct{}), make(chan struct{})
	var released sync.Once
	defer released.Do(func() { close(release) })
	function := strings.ReplaceAll(protocol.ID("pause_host_save"), "-", "_")
	if err := sqlite.RegisterScalarFunction(function, 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		close(entered)
		<-release
		return int64(1), nil
	}); err != nil {
		t.Fatal(err)
	}
	c := securityCore(t)
	disabled := false
	h, err := c.SaveHost(HostInput{Name: "consent", Address: "localhost", User: "tester", Policy: "confirm", AllowAIAutoConnect: &disabled})
	if err != nil {
		t.Fatal(err)
	}
	p := protocol.ConnectParams{Host: h.ID, Method: "jobs.start", IdempotencyKey: "same-operation"}
	waiter, err := c.EnsureConnection(context.Background(), p, "agent")
	if err != nil {
		t.Fatal(err)
	}
	p.RequestID, p.ResumeToken = waiter.Request.RequestID, waiter.ResumeToken
	observer, err := sql.Open("sqlite", c.db.Directory()+"/wingsh.db")
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	if _, err = observer.Exec(fmt.Sprintf("CREATE TRIGGER pause_host_save BEFORE UPDATE ON hosts BEGIN SELECT %s(); END", function)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		released.Do(func() { close(release) })
		if _, err := observer.Exec("DROP TRIGGER pause_host_save"); err != nil {
			t.Error(err)
		}
	}()
	type outcome struct {
		result protocol.ConnectRequestResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := c.RespondConnectRequest(p.RequestID, "connect_and_enable")
		done <- outcome{result, err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("host preference was not written")
	}
	if err = c.CancelConnectRequest(p, "agent"); err != nil {
		t.Fatal(err)
	}
	released.Do(func() { close(release) })
	select {
	case got := <-done:
		if got.err != nil || got.result.Request.State != "cancelled" || got.result.Error == nil || got.result.Connection != nil {
			t.Fatal("preference commit misreported or cancelled waiter revived", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("preference commit did not complete")
	}
	hosts, err := c.db.Hosts()
	if err != nil || !hosts[0].AllowAIAutoConnect {
		t.Fatal("explicit persistent preference did not commit", hosts, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.hostState.hosts[h.ID].AllowAIAutoConnect || c.validateConnectRequestLocked(p.RequestID, h.ID, nil) == nil || len(c.connectionState.connections) != 0 || len(c.jobState.tasks) != 0 {
		t.Fatal("cancelled CLI operation was reauthorized")
	}
}

func TestTerminalApprovalCancelledDuringPersistenceNeverActivates(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var released, paused sync.Once
	defer released.Do(func() { close(release) })
	function := strings.ReplaceAll(protocol.ID("pause_terminal_save"), "-", "_")
	if err := sqlite.RegisterScalarFunction(function, 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
		paused.Do(func() { close(entered); <-release })
		return int64(1), nil
	}); err != nil {
		t.Fatal(err)
	}
	c := securityCore(t)
	term, h := attachTestTerminal(t, c, "confirm", false)
	p := protocol.TerminalAttachParams{HostID: h.ID, Number: term.view.Number, Caller: "codex", SessionID: "race", SessionToken: strings.Repeat("r", 64)}
	pending, err := c.TerminalAttach(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	observer, err := sql.Open("sqlite", c.db.Directory()+"/wingsh.db")
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	if _, err = observer.Exec(fmt.Sprintf("CREATE TRIGGER pause_terminal_save BEFORE UPDATE ON terminal_sessions BEGIN SELECT %s(); END", function)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		released.Do(func() { close(release) })
		if _, err := observer.Exec("DROP TRIGGER pause_terminal_save"); err != nil {
			t.Error(err)
		}
	}()
	done := make(chan error, 1)
	go func() { _, err := c.RespondTerminalRequest(pending.Request.RequestID, "allow"); done <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("approval did not reach persistence")
	}
	p.RequestID, p.ResumeToken = pending.Request.RequestID, pending.ResumeToken
	if _, err = c.CancelTerminalAttachResult(p); err != nil {
		t.Fatal(err)
	}
	released.Do(func() { close(release) })
	select {
	case err = <-done:
		if err == nil || asError(err).Code != "TERMINAL_ATTACH_EXPIRED" {
			t.Fatal("cancelled grant activated", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled approval stalled")
	}
	saved, err := c.db.TerminalSession(context.Background(), term.view.ID)
	if err != nil || saved.Terminal.AIAuthorized || saved.Terminal.InputOwner != "human" {
		t.Fatal("cancel left a persisted grant", saved, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if term.boundToken != "" || term.view.AIAuthorized || term.view.InputOwner != "human" {
		t.Fatal("cancel activated in-memory authority")
	}
}
