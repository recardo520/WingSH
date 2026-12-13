package core

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestCloseWaitsForSameShutdown(t *testing.T) {
	c := securityCore(t)
	c.workers.Add(1)
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- c.Close() }()
	<-c.ctx.Done()
	go func() { second <- c.Close() }()
	select {
	case err := <-second:
		c.workers.Done()
		<-first
		t.Fatalf("second Close returned before worker finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	c.workers.Done()
	if err := errors.Join(<-first, <-second); err != nil {
		t.Fatal(err)
	}
}

func TestApprovalWriteFailurePreservesAdmission(t *testing.T) {
	for _, approve := range []bool{false, true} {
		c := securityCore(t)
		h := managedHost(t, c)
		conn := restoreConnection(t, c, h)
		j, err := c.Start(protocol.StartParams{ConnectionID: conn, IdempotencyKey: "approval", Script: "true", Env: map[string]string{"X": "value"}}, "test")
		if err != nil {
			t.Fatal(err)
		}
		db := statsSQL(t, c)
		target := "UPDATE ON jobs"
		if approve {
			target = "INSERT ON audit"
		}
		if _, err = db.Exec(`CREATE TRIGGER fail_audit BEFORE ` + target + ` BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`); err != nil {
			t.Fatal(err)
		}
		live, err := c.Approve(j.ID, j.ExecutionDigest, approve)
		if err == nil {
			t.Fatal("accepted failed write")
		}
		disk, err := c.db.Job(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := c.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		task := c.jobState.tasks[j.ID]
		intact := !task.queued && !task.retired && task.script == "true" && len(task.execution.Env) > 0
		c.mu.Unlock()
		if live.State != "pending_approval" || disk.State != live.State || len(snap.PendingApprovals) != 1 || !intact {
			t.Errorf("approve=%v live=%s disk=%s pending=%d intact=%v", approve, live.State, disk.State, len(snap.PendingApprovals), intact)
		}
		if _, err = db.Exec(`DROP TRIGGER fail_audit`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestActivityFailureKeepsAcceptedJob(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	conn := restoreConnection(t, c, h)
	if _, err := statsSQL(t, c).Exec(`CREATE TRIGGER fail_activity BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'activity unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	p := protocol.StartParams{ConnectionID: conn, IdempotencyKey: "accepted", Script: "true"}
	response := rpcPrivacy(c, "jobs.start", p)
	j, err := c.db.ByKey(p.IdempotencyKey)
	if err != nil {
		t.Fatal(err)
	}
	if !response.OK {
		t.Fatalf("lost accepted job %s: %+v", j.ID, response.Error)
	}
	if got := response.Data.(protocol.Job); got.ID != j.ID || got.IdempotencyKey != p.IdempotencyKey || got.State != "pending_approval" || got.AuditWarning == nil || got.AuditWarning.Code != "STORAGE_UNAVAILABLE" || got.Error != nil {
		t.Fatalf("receipt: %+v", got)
	}
	if j.AuditWarning != nil {
		t.Fatal("response warning leaked into durable job")
	}
	retry := rpcPrivacy(c, "jobs.start", p)
	if !retry.OK || !retry.Data.(protocol.Job).Reused || retry.Data.(protocol.Job).ID != j.ID {
		t.Fatalf("same key not recovered: %+v", retry)
	}
	lookup := rpcPrivacy(c, "jobs.list", protocol.ListParams{IdempotencyKey: p.IdempotencyKey})
	if !lookup.OK || len(lookup.Data.(protocol.Page[protocol.Job]).Items) != 1 || lookup.Data.(protocol.Page[protocol.Job]).Items[0].ID != j.ID {
		t.Fatalf("lookup failed: %+v", lookup)
	}
	p.Script = "false"
	if r := rpcPrivacy(c, "jobs.start", p); r.OK || r.Error.Code != "IDEMPOTENCY_CONFLICT" || r.Data != nil {
		t.Fatalf("lost conflict: %+v", r)
	}
	p.IdempotencyKey = "new"
	if r := rpcPrivacy(c, "jobs.start", p); r.OK || r.Error.Code != "STORAGE_UNAVAILABLE" || r.Data != nil {
		t.Fatalf("accepted new task: %+v", r)
	}
	if _, err = c.Approve(j.ID, j.ExecutionDigest, true); err == nil {
		t.Fatal("allowed dispatch during audit outage")
	}

}

func TestShutdownReportsFlushFailure(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	w := recordedTask(t, c, h, []string{"TOKEN=preserve-stats\n"})
	if _, err := statsSQL(t, c).Exec(`CREATE TRIGGER fail_flush BEFORE INSERT ON privacy_stats_daily BEGIN SELECT RAISE(ABORT,'flush failure'); END`); err != nil {
		t.Fatal(err)
	}
	if r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID}); !r.OK {
		t.Fatal(r.Error)
	}
	if err := c.Close(); err == nil || c.Close() != err {
		t.Fatalf("expected shared flush failure: %v", err)
	}
}

func waitForRegistry(t *testing.T, c *Core, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		c.mu.Lock()
		ok := ready()
		c.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("registry did not reach expected phase")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCancelledApprovalCannotEnterQueue(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	j, err := c.Start(protocol.StartParams{ConnectionID: restoreConnection(t, c, h), IdempotencyKey: "approve-race", Script: "true"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	worker := c.jobState.tasks[j.ID]
	c.mu.Unlock()
	worker.persistMu.Lock()
	release := sync.OnceFunc(worker.persistMu.Unlock)
	defer release()
	approved := make(chan error, 1)
	go func() { _, err := c.Approve(j.ID, j.ExecutionDigest, true); approved <- err }()
	waitForRegistry(t, c, func() bool { return worker.finalizing })
	cancelled := make(chan error, 1)
	go func() { _, err := c.Cancel(j.ID, true); cancelled <- err }()
	waitForRegistry(t, c, func() bool { return worker.cancelPending })
	if snap, err := c.Snapshot(); err != nil || len(snap.PendingApprovals) != 1 {
		t.Fatal("premature approval publication", err)
	}
	release()
	if err = errors.Join(<-approved, <-cancelled); err != nil {
		t.Fatal(err)
	}
	disk, err := c.db.Job(j.ID)
	if err != nil || disk.State != "cancelled" || disk.Started {
		t.Fatal("unexpected durable result", disk, err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if worker.busy || worker.queued || !worker.retired || worker.job.State != disk.State || worker.script != "" {
		t.Fatal("cancelled task entered scheduler or retained resources")
	}
}

// Register before opening the store so its pooled SQLite connections all
// see the same blocking function. No timing assumptions or production hooks.
func pauseSQLite(t *testing.T) (string, <-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	pause := sync.OnceFunc(func() { close(entered); <-release })
	name := protocol.ID("pause")
	if err := sqlite.RegisterScalarFunction(name, 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) { pause(); return int64(1), nil }); err != nil {
		t.Fatal(err)
	}
	return name, entered, resume
}

func TestAdmissionPinsConnectionUntilMandatoryAuditRollsBack(t *testing.T) {
	pause, entered, resume := pauseSQLite(t)
	c := securityCore(t)
	defer resume()
	h := managedHost(t, c)
	conn := restoreConnection(t, c, h)
	db := statsSQL(t, c)
	if _, err := db.Exec(fmt.Sprintf(`CREATE TRIGGER reject_submission BEFORE INSERT ON audit WHEN NEW.event='submitted' BEGIN SELECT %s(); SELECT RAISE(ABORT,'mandatory audit'); END`, pause)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.Start(protocol.StartParams{ConnectionID: conn, IdempotencyKey: "blocked", Script: "true"}, "test")
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("admission did not enter SQLite")
	}
	if _, err := c.CloseConnection(conn, true); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatal("connection closed under admission", err)
	}
	resume()
	if err := <-done; err == nil || asError(err).Code != "STORAGE_UNAVAILABLE" {
		t.Fatal("unexpected mandatory audit result", err)
	}
	if _, err := c.db.ByKey("blocked"); !store.IsNotFound(err) || c.ActiveCount() != 0 {
		t.Fatal("partial job or reservation survived rollback", err)
	}
}

func TestLateCompletionAndOutputDoNotReopenJob(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	j := protocol.Job{ID: "late", HostID: h.ID, State: "running", IdempotencyKey: "late", CreatedAt: time.Now()}
	if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	worker := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = worker
	c.track(worker)
	c.mu.Unlock()
	result, err := c.Cancel(j.ID, true)
	if err != nil || !result.CancelDelivered || result.State != "cancelling" || result.Terminal() {
		t.Fatal("cancel intent is not proof of stop", result, err)
	}
	c.appendOutput(worker, "stdout", []byte("before"))
	if !c.finishExec(worker, nil, "natural", true) {
		t.Fatal("failed completion")
	}
	c.appendOutput(worker, "stdout", []byte("late"))
	if c.finishExec(worker, context.Canceled, "user", true) {
		t.Fatal("late completion accepted")
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	saved, err := c.db.Job(j.ID)
	if err != nil || saved.State != "succeeded" || !saved.CancelDelivered || len(c.jobState.recent) != 1 || worker.seq != 1 {
		t.Fatal("late event changed terminal state", saved, err)
	}
}

func TestArchivedReadDoesNotHoldRegistryOrPrivacyDuringStorage(t *testing.T) {
	pause, entered, resume := pauseSQLite(t)
	c := securityCore(t)
	defer resume()
	h := managedHost(t, c)
	id := recordedTerminal(t, c, h, false, true)
	p := protocol.TerminalParams{ID: id, Format: "screen"}
	ctx := context.Background()
	result, err := c.readArchivedTerminal(ctx, p, false)
	if err != nil {
		t.Fatal(err)
	}
	state := c.snapshotPrivacy(h.ID)
	// Pause the final SQLite SELECT, not the earlier history replay.
	db := statsSQL(t, c)
	if _, err = db.Exec(fmt.Sprintf(`ALTER TABLE terminal_sessions RENAME TO saved_sessions;
 CREATE VIEW terminal_sessions AS SELECT id,body,access_revoked FROM saved_sessions WHERE %s()`, pause)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		valid, err := c.confirmTerminalRead(ctx, p, result, state, true)
		if valid {
			err = errors.New("stale privacy projection accepted")
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("archive check never hit SQLite")
	}
	if !c.privacyState.privacyMu.TryLock() {
		t.Fatal("privacy locked by SQLite")
	}
	c.privacyState.privacyEpoch++
	c.privacyState.privacyMu.Unlock()
	if !c.mu.TryLock() {
		t.Fatal("registry locked by SQLite")
	}
	c.mu.Unlock()
	resume()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}

func TestCancellationAuditFailureDoesNotReplaceExitEvidence(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	j := protocol.Job{ID: "cancel-audit", HostID: h.ID, State: "running", IdempotencyKey: "cancel-audit", CreatedAt: time.Now()}
	if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	if _, err := statsSQL(t, c).Exec(`CREATE TRIGGER fail_cancel BEFORE INSERT ON audit WHEN NEW.event='cancel_requested' BEGIN SELECT RAISE(ABORT,'cancel audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	worker := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = worker
	c.track(worker)
	c.mu.Unlock()
	if result, err := c.Cancel(j.ID, true); err != nil || !result.CancelDelivered {
		t.Fatal(result, err)
	}
	waitForRegistry(t, c, func() bool { return worker.cancelAuditFailed })
	if !c.finishExec(worker, nil, "natural", true) {
		t.Fatal("finish failed")
	}
	result, err := c.Job(context.Background(), protocol.ListParams{ID: j.ID}, false, true)
	if err != nil || result.State != "succeeded" || result.RemoteExitCode == nil || *result.RemoteExitCode != 0 || result.Error != nil || result.AuditWarning == nil {
		t.Fatal("audit masked exit status", result, err)
	}
	if err = c.Close(); err == nil {
		t.Fatal("shutdown lost audit error")
	}
}
