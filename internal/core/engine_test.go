package core

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

type stalledStartWriter struct {
	started, release chan struct{}
	once             sync.Once
}

func (w *stalledStartWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.started) })
	<-w.release
	return len(p), nil
}

func TestBlockedStartDispatchDoesNotBlockRegistryOrCancel(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "start", TaskID: "task", HostID: h.ID, State: "preparing", IdempotencyKey: "start", CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	ts := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = ts
	c.mu.Unlock()
	w := &stalledStartWriter{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		sent, e := c.authorizeAction(ts, func() error { _, err := w.Write([]byte("start")); return err })
		if !sent && e == nil {
			e = fmt.Errorf("dispatch was not attempted")
		}
		done <- e
	}()
	defer func() {
		close(w.release)
		if e := <-done; e != nil {
			t.Error(e)
		}
	}()
	select {
	case <-w.started:
	case <-time.After(time.Second):
		t.Fatal("start dispatch never reached writer")
	}
	query := make(chan error, 1)
	go func() {
		_, e := c.Job(context.Background(), protocol.ListParams{ID: j.ID}, false, true)
		if e == nil {
			_, e = c.Cancel(j.ID, true)
		}
		if e == nil {
			_, e = c.SaveHost(HostInput{Name: "other", Address: "elsewhere", User: "tester", Policy: "confirm"})
		}
		query <- e
	}()
	select {
	case e := <-query:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("one host's stalled dispatch blocked another host or cancellation")
	}
}

func TestOpenWaitsForHostConfigurationGate(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	gate := c.hostGate(h.ID)
	gate.Lock()
	done := make(chan error, 1)
	started := make(chan struct{})
	go func() { close(started); _, e := c.Open(h.ID, true); done <- e }()
	<-started
	select {
	case e := <-done:
		gate.Unlock()
		t.Fatalf("connection bypassed configuration commit gate: %v", e)
	case <-time.After(20 * time.Millisecond):
	}
	gate.Unlock()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("connection did not resume after commit")
	}
}

func TestSlowWriterDoesNotBlockQueriesOrCancellation(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(db, nil, nil)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); db.Close() })
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "cancel", HostID: h.ID, State: "running", IdempotencyKey: "cancel", CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	ts := &task{job: j, cancel: make(chan struct{}, 1)}
	c.jobState.tasks[j.ID] = ts
	c.mu.Unlock()
	blocker, err := sql.Open("sqlite", filepath.Join(dir, "wingsh.db"))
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
	gate := c.hostGate("blocked")
	saved := make(chan error, 1)
	go func() {
		_, e := c.SaveHost(HostInput{ID: "blocked", Name: "blocked", Address: "elsewhere", User: "tester", Policy: "confirm"})
		saved <- e
	}()
	defer func() {
		tx.Rollback()
		if err := <-saved; err != nil {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(time.Second)
	for gate.TryLock() {
		gate.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("writer never entered host gate")
		}
		time.Sleep(time.Millisecond)
	}
	finished := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, e := c.Job(ctx, protocol.ListParams{ID: j.ID}, false, true)
		if e == nil {
			_, e = c.Cancel(j.ID, true)
		}
		if e == nil {
			_, e = c.Snapshot()
		}
		finished <- e
	}()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("persistence stalled unrelated query/cancel")
	}
	select {
	case <-ts.cancel:
	default:
		t.Fatal("cancellation did not reach control loop")
	}
}

func TestGlobalOutputAgeFollowsAppendOrder(t *testing.T) {
	c := &Core{}
	older := &task{job: protocol.Job{CreatedAt: time.Now().Add(-time.Hour)}}
	newer := &task{job: protocol.Job{CreatedAt: time.Now()}}
	c.appendOutput(newer, "stdout", []byte("old output"))
	c.appendOutput(older, "stdout", []byte("fresh output"))
	if len(c.outputState.outputHeap) != 2 || c.outputState.outputHeap[0] != newer {
		t.Fatal("output eviction follows job creation rather than event age")
	}
	c.outputState.bufferMu.Lock()
	newer.outputMu.Lock()
	c.outputState.dropOldestLocked(newer)
	newer.outputMu.Unlock()
	c.outputState.bufferMu.Unlock()
	if len(c.outputState.outputHeap) != 1 || c.outputState.outputHeap[0] != older {
		t.Fatal("heap did not advance after eviction")
	}
}

func TestRingCursorAfterWrapAndTrimming(t *testing.T) {
	ts := &task{job: protocol.Job{ID: "j", HostID: "h"}}
	c := &Core{hostState: hostRuntime{hosts: map[string]protocol.Host{"h": {Policy: "auto"}}}, jobState: jobRuntime{tasks: map[string]*task{"j": ts}}}
	for i := 0; i < 100; i++ {
		c.appendOutput(ts, "stdout", []byte(fmt.Sprint(i)))
	}
	c.outputState.bufferMu.Lock()
	ts.outputMu.Lock()
	for i := 0; i < 80; i++ {
		c.outputState.dropOldestLocked(ts)
	}
	ts.outputMu.Unlock()
	c.outputState.bufferMu.Unlock()
	for i := 100; i < 200; i++ {
		c.appendOutput(ts, "stdout", []byte(fmt.Sprint(i)))
	}
	p, err := c.Output(protocol.ListParams{ID: "j", After: 189}, false)
	if err != nil || len(p.Events) != 11 || p.Events[0].Text != "189" || p.NextAfter != 200 {
		t.Fatalf("ring cursor %+v: %v", p, err)
	}
	if _, err = c.Output(protocol.ListParams{ID: "j", After: 79}, false); err == nil {
		t.Fatal("trimmed cursor accepted")
	}
}

func TestRecentCacheAndDeadlineHeapAreBounded(t *testing.T) {
	c := securityCore(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := 0; i < 10000; i++ {
		id := fmt.Sprint(i)
		ts := &task{job: protocol.Job{ID: id, State: "succeeded"}}
		c.jobState.tasks[id] = ts
		c.track(ts)
	}
	if len(c.jobState.tasks) != 256 || len(c.jobState.active) != 0 || len(c.jobState.deadlines) != 256 {
		t.Fatalf("unbounded cache tasks=%d active=%d deadlines=%d", len(c.jobState.tasks), len(c.jobState.active), len(c.jobState.deadlines))
	}
	c.expire(time.Now().Add(11 * time.Minute))
	if len(c.jobState.tasks) != 0 || len(c.jobState.deadlines) != 0 || len(c.jobState.recent) != 0 {
		t.Fatal("expired history retained")
	}
}

func TestWithdrawnQueueDoesNotRetainHistoryWhenSlotsAreFull(t *testing.T) {
	c := securityCore(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := 0; i < 10000; i++ {
		id := fmt.Sprint(i)
		ts := &task{job: protocol.Job{ID: id, State: "queued"}, host: protocol.Host{Address: "same", User: "tester"}}
		c.jobState.tasks[id] = ts
		c.track(ts)
		ts.job.State = "cancelled"
		c.retire(ts)
	}
	if len(c.jobState.scheduler.ready) != 0 || len(c.jobState.scheduler.hosts) != 0 || len(c.jobState.tasks) != 256 {
		t.Fatalf("withdrawn tasks retained: queues=%d hosts=%d cache=%d", len(c.jobState.scheduler.ready), len(c.jobState.scheduler.hosts), len(c.jobState.tasks))
	}
}

func TestOutputExpiryKeepsJobAndIdempotencyEvidence(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "retention", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "retained", HostID: h.ID, IdempotencyKey: "retained", State: "succeeded", CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	ts := &task{job: j}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = ts
	c.track(ts)
	c.mu.Unlock()
	c.appendOutput(ts, "stdout", []byte("complete"))
	if _, err = c.Output(protocol.ListParams{ID: j.ID}, false); err != nil {
		t.Fatal(err)
	}
	state, err := c.Job(context.Background(), protocol.ListParams{ID: j.ID}, false, true)
	if err != nil || state.DeliveredThrough != 1 {
		t.Fatalf("live delivery cursor: %+v %v", state, err)
	}
	c.mu.Lock()
	c.expire(time.Now().Add(11 * time.Minute))
	c.mu.Unlock()
	page, err := c.Output(protocol.ListParams{ID: j.ID}, false)
	if err != nil || page.Log == nil || page.Log.State != "unretained" {
		t.Fatalf("unarchived output must have an explicit archive status: %+v %v", page, err)
	}
	state, err = c.Job(context.Background(), protocol.ListParams{ID: j.ID}, false, true)
	if err != nil || state.State != "succeeded" {
		t.Fatalf("expiry removed task evidence: %+v %v", state, err)
	}
	prior, err := c.db.ByKey(j.IdempotencyKey)
	if err != nil || prior.ID != j.ID {
		t.Fatalf("expiry removed idempotency record: %+v %v", prior, err)
	}
}

func TestFinalStateIsPublishedOnlyAfterDurableCommit(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "commit", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "finish", TaskID: "task", HostID: h.ID, IdempotencyKey: "finish", State: "running", ExecutionDigest: "digest", ExecEvidence: &protocol.ExecEvidence{Supervisor: "ssh"}, RemoteUser: "tester", CreatedAt: time.Now()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	ts := &task{job: j, host: h, busy: true, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = ts
	c.track(ts)
	c.mu.Unlock()
	ts.persistMu.Lock()
	var once sync.Once
	release := func() { once.Do(ts.persistMu.Unlock) }
	done := make(chan bool, 1)
	go func() { done <- c.finishExec(ts, nil, "natural", true) }()
	defer func() {
		release()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("finalization did not finish")
		}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		c.mu.Lock()
		pending := ts.finalizing
		c.mu.Unlock()
		if pending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("finalization did not reach storage")
		}
		time.Sleep(time.Millisecond)
	}
	state, err := c.Job(context.Background(), protocol.ListParams{ID: j.ID}, false, true)
	if err != nil || state.State != "running" {
		t.Fatalf("uncommitted result was published: %+v %v", state, err)
	}
	if state.ExecEvidence == nil || state.ExecEvidence.CommandExitCode != nil {
		t.Fatal("uncommitted exit evidence was published", state.ExecEvidence)
	}
	if _, err = c.Cancel(j.ID, true); err != nil {
		t.Fatal(err)
	}
	release()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	state, err = c.Job(ctx, protocol.ListParams{ID: j.ID}, true, true)
	if err != nil || state.State != "succeeded" || state.WaitTimedOut {
		t.Fatalf("durable final result overwritten: %+v %v", state, err)
	}
	if state.ExecEvidence == nil || state.ExecEvidence.CommandExitCode == nil || *state.ExecEvidence.CommandExitCode != 0 {
		t.Fatal("committed exit evidence missing", state.ExecEvidence)
	}
}

func BenchmarkOutputCursorAtTail(b *testing.B) {
	ts := &task{job: protocol.Job{ID: "j", HostID: "h"}}
	c := &Core{hostState: hostRuntime{hosts: map[string]protocol.Host{"h": {Policy: "auto"}}}, jobState: jobRuntime{tasks: map[string]*task{"j": ts}}}
	for i := 0; i < 30000; i++ {
		c.appendOutput(ts, "stdout", []byte("x"))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Output(protocol.ListParams{ID: "j", After: 30000}, false); err != nil {
			b.Fatal(err)
		}
	}
}

func TestIdempotentStartReturnsLiveTaskView(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	p := protocol.StartParams{ConnectionID: "conn", IdempotencyKey: "idem-live", Mode: "exec", Script: "echo hi", Interpreter: "/bin/sh", RunTimeoutMS: 600000}
	digest, err := submission(h.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "job_live", HostID: h.ID, ConnectionID: "conn", IdempotencyKey: p.IdempotencyKey, SubmissionDigest: digest, State: "running", CreatedAt: time.Now().UTC()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	ts := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = ts
	c.track(ts)
	c.mu.Unlock()
	c.appendOutput(ts, "stdout", []byte("hi\n"))
	if _, err = c.Output(protocol.ListParams{ID: j.ID}, false); err != nil {
		t.Fatal(err)
	}
	got, err := c.Start(p, "codex")
	if err != nil || !got.Reused || got.DeliveredThrough != 1 {
		t.Fatalf("live idempotent view: %+v %v", got, err)
	}
	conflict := p
	conflict.Script = "echo different"
	if _, err = c.Start(conflict, "codex"); err == nil || asError(err).Code != "IDEMPOTENCY_CONFLICT" {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestUnstartedCancelPersistsAndRetiresSynchronously(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "job_cancel_sync", HostID: h.ID, IdempotencyKey: "cancel-sync", SubmissionDigest: "d", State: "pending_approval", ApprovalExpiresAt: time.Now().Add(10 * time.Minute), CreatedAt: time.Now().UTC()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	ts := &task{job: j, host: h, script: "echo x", cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = ts
	c.track(ts)
	c.mu.Unlock()
	got, err := c.Cancel(j.ID, false)
	if err != nil || got.State != "cancelled" || got.TerminationReason != "user" {
		t.Fatalf("cancel result: %+v %v", got, err)
	}
	saved, err := c.db.Job(j.ID)
	if err != nil || saved.State != "cancelled" {
		t.Fatalf("cancel not persisted synchronously: %+v %v", saved, err)
	}
	c.mu.Lock()
	_, stillActive := c.jobState.active[j.ID]
	approvalDeadline := ts.approvalDeadline
	c.mu.Unlock()
	if stillActive || approvalDeadline != nil {
		t.Fatalf("cancelled task not retired: active=%v deadline=%v", stillActive, approvalDeadline)
	}
}

func TestScheduleRetriesDroppedRescheduleDuringSleepHook(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	calls := 0
	var sleepMu sync.Mutex
	c, err := New(db, nil, func(hold bool) error {
		sleepMu.Lock()
		calls++
		n := calls
		sleepMu.Unlock()
		if hold && n == 1 {
			close(entered)
			<-release
		}
		return nil
	})
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); db.Close() })
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	j1 := protocol.Job{ID: "running", HostID: h.ID, IdempotencyKey: "k1", State: "running", CreatedAt: time.Now().UTC()}
	j2 := protocol.Job{ID: "queued", HostID: h.ID, IdempotencyKey: "k2", State: "queued", ConnectionID: "missing", CreatedAt: time.Now().UTC()}
	for _, j := range []protocol.Job{j1, j2} {
		if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
	}
	t1 := &task{job: j1, host: h, busy: true}
	t2 := &task{job: j2, host: h}
	c.mu.Lock()
	c.jobState.tasks[j1.ID] = t1
	c.track(t1)
	go func() {
		<-entered
		c.mu.Lock()
		c.jobState.tasks[j2.ID] = t2
		c.track(t2)
		c.schedule()
		c.mu.Unlock()
		close(release)
	}()
	c.schedule()
	state := t2.job.State
	c.mu.Unlock()
	if state != "failed" {
		t.Fatalf("queued task was not scheduled on reschedule pass: state=%s", state)
	}
}

func TestAcceptTrustAndApproveInvalidatePendingOnKeyChange(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	h.TrustedKey = "old-key"
	h.Fingerprint = "SHA256:old"
	if err = c.db.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.hostState.hosts[h.ID] = h
	c.mu.Unlock()
	j := protocol.Job{ID: "pending", HostID: h.ID, IdempotencyKey: "k", ExecutionDigest: "dig", State: "pending_approval", ApprovalExpiresAt: time.Now().Add(10 * time.Minute), CreatedAt: time.Now().UTC()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	ts := &task{job: j, host: h}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = ts
	c.track(ts)
	h.TrustedKey = "new-key"
	c.hostState.hosts[h.ID] = h
	c.mu.Unlock()
	got, err := c.Approve(j.ID, "dig", true)
	if err == nil || asError(err).Code != "APPROVAL_EXPIRED" || got.State != "expired" || got.TerminationReason != "host_key_changed" {
		t.Fatalf("key change approval: %+v %v", got, err)
	}
}

func TestCheckSleepSurfacesPrematureExitWithoutPollutingPruneError(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	failHealth := false
	var mu sync.Mutex
	c, err := New(db, nil, func(hold bool) error {
		mu.Lock()
		defer mu.Unlock()
		if hold && failHealth {
			return fmt.Errorf("helper exited")
		}
		return nil
	})
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); db.Close() })
	c.mu.Lock()
	c.updateSleep(true)
	c.pruneError = "prune err"
	mu.Lock()
	failHealth = true
	mu.Unlock()
	c.checkSleep()
	held, sleepErr, pruneErr := c.sleepState.sleepHeld, c.sleepState.sleepError, c.pruneError
	c.mu.Unlock()
	if held || sleepErr == "" || pruneErr != "prune err" {
		t.Fatalf("sleep/prune state: held=%v sleepErr=%q pruneErr=%q", held, sleepErr, pruneErr)
	}
}

func TestPreparingCancelClearsInternalContextError(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	jCancel := protocol.Job{ID: "job_prep_cancel", HostID: h.ID, IdempotencyKey: "prep-cancel", State: "cancelling", CreatedAt: time.Now().UTC()}
	if _, _, err = c.db.InsertJobExecution(jCancel, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	tsCancel := &task{job: jCancel, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[jCancel.ID] = tsCancel
	c.track(tsCancel)
	c.mu.Unlock()
	c.finishExec(tsCancel, context.Canceled, "user", false)
	savedCancel, err := c.db.Job(jCancel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if savedCancel.State != "cancelled" || savedCancel.TerminationReason != "user" || savedCancel.Error != nil {
		t.Fatalf("preparing cancel should have nil error: %+v", savedCancel)
	}

	jFail := protocol.Job{ID: "job_prep_fail", HostID: h.ID, IdempotencyKey: "prep-fail", State: "preparing", CreatedAt: time.Now().UTC()}
	if _, _, err = c.db.InsertJobExecution(jFail, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	tsFail := &task{job: jFail, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[jFail.ID] = tsFail
	c.track(tsFail)
	c.mu.Unlock()
	c.finishExec(tsFail, fmt.Errorf("sftp upload failed"), "start_failed", false)
	savedFail, err := c.db.Job(jFail.ID)
	if err != nil {
		t.Fatal(err)
	}
	if savedFail.State != "failed" || savedFail.TerminationReason != "start_failed" || savedFail.Error == nil {
		t.Fatalf("preparing failure should retain error: %+v", savedFail)
	}
}

func TestSchedulerSharesEndpointSlotsAndRotatesFairly(t *testing.T) {
	s := newJobRuntime()
	add := func(id, addr string, busy bool) *task {
		state := "queued"
		if busy {
			state = "cancelling"
		}
		task := &task{job: protocol.Job{ID: id, HostID: id, State: state}, host: protocol.Host{Address: addr, Port: 22, User: "user"}, busy: busy}
		s.trackLocked(task)
		return task
	}
	busy := add("busy", "A", true)
	a1 := add("a1", "a", false)
	a2 := add("a2", "a", false)
	b1 := add("b1", "b", false)
	b2 := add("b2", "b", false)
	c1 := add("c1", "c", false)
	s.scheduler.enqueueLocked(b1)
	slots := s.slotsLocked()
	for _, want := range []*task{a1, b1, c1, b2, nil} {
		if got := s.scheduler.nextLocked(&slots); got != want {
			t.Fatalf("unexpected slot: got %p, want %p", got, want)
		}
	}
	if slots.total != 5 || !a2.queued {
		t.Fatal("cancellation released its slot before worker exit")
	}
	delete(s.active, busy.job.ID)
	slots = s.slotsLocked()
	if s.scheduler.nextLocked(&slots) != a2 {
		t.Fatal("blocked endpoint was not retained")
	}
	for i := range 9 {
		add(fmt.Sprint(i), fmt.Sprint(i), false)
	}
	slots = s.slotsLocked()
	for range 8 {
		if s.scheduler.nextLocked(&slots) == nil {
			t.Fatal("unused global slot")
		}
	}
	if s.scheduler.nextLocked(&slots) != nil || len(s.scheduler.hosts) != 1 {
		t.Fatal("global limit exceeded or waiting host lost")
	}
}
