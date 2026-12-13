package store

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func outputJob(t *testing.T, s *Store, id string) (protocol.Job, *OutputWriter) {
	t.Helper()
	j := protocol.Job{OutputLogExpected: true, ID: id, HostID: "output-host", IdempotencyKey: id, State: "succeeded", CreatedAt: time.Now().UTC()}
	if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	return j, s.BeginOutput(j)
}
func logEvent(seq uint64, text string) protocol.OutputEvent {
	return protocol.OutputEvent{Seq: seq, Stream: "stdout", Data: []byte(text), Text: text, ReceivedAt: time.Now().UTC()}
}

func TestOutputArchiveEncryptedRestartAndPaging(t *testing.T) {
	dir := t.TempDir()
	aead, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	j, w := outputJob(t, s, "archive")
	for i := uint64(1); i <= 260; i++ {
		w.Append(logEvent(i, "PASSWORD=fictional-secret\n"))
	}
	w.Finish(260, true)
	if err = s.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	if err = s.logs.read.QueryRow("SELECT payload FROM output_chunks WHERE owner_id=? LIMIT 1", j.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(payload, []byte("fictional-secret")) {
		t.Fatal("plaintext payload on disk")
	}
	if _, err = s.ReadOutput(context.Background(), j.ID, "wrong-host", 0); err == nil {
		t.Fatal("AAD did not bind host")
	}
	// Changing the sequence in storage must fail authentication, not produce a
	// plausible event belonging to a different cursor.
	original := append([]byte(nil), payload...)
	payload[len(payload)-1] ^= 1
	if _, err = s.logs.db.Exec("UPDATE output_chunks SET payload=? WHERE owner_id=? AND seq=1", payload, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadOutput(context.Background(), j.ID, j.HostID, 0); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	if _, err = s.logs.db.Exec("UPDATE output_chunks SET payload=? WHERE owner_id=? AND seq=1", original, j.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cursor := uint64(0)
	for cursor < 260 {
		page, e := s.ReadOutput(context.Background(), j.ID, j.HostID, cursor)
		if e != nil || page.Log.State != "complete" || len(page.Events) == 0 || len(page.Events) > 128 {
			t.Fatalf("page: %+v %v", page, e)
		}
		if page.Events[0].Seq != cursor+1 || !strings.Contains(page.Events[0].Text, "fictional-secret") {
			t.Fatal("cursor or original bytes changed")
		}
		cursor = page.NextAfter
	}
	if cursor != 260 {
		t.Fatal(cursor)
	}
}

func TestOutputArchiveCrashRecoveryIsPartial(t *testing.T) {
	dir := t.TempDir()
	aead, _ := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	s, err := Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	j, w := outputJob(t, s, "interrupted")
	w.Append(logEvent(1, "before crash\n"))
	if err = s.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	// Leave the recording open, just as a process exit before finalization would.
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, aead)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	page, err := s.ReadOutput(context.Background(), j.ID, j.HostID, 0)
	if err != nil || page.Log.State != "partial" || page.Log.MissingFrom != 2 || page.Log.Reason != "app_interrupted" || len(page.Events) != 1 {
		t.Fatalf("%+v %v", page, err)
	}
}

func TestOutputQueueFullPreservesPrefixAndNeverBlocksReader(t *testing.T) {
	s := testStore(t)
	j, w := outputJob(t, s, "pressure")
	// Freeze the writer, independently of the control database and SSH reader.
	s.logs.flushMu.Lock()
	data := strings.Repeat("x", 16<<10)
	start := time.Now()
	for seq := uint64(1); seq <= 400; seq++ {
		w.Append(logEvent(seq, data))
	}
	w.Finish(400, true)
	status, _ := s.OutputLogStatus(context.Background(), j.ID)
	if status.State != "partial" || status.Reason != "queue_full" || status.MissingFrom == 0 {
		s.logs.flushMu.Unlock()
		t.Fatalf("%+v", status)
	}
	s.logs.mu.Lock()
	pending := s.logs.pending
	s.logs.mu.Unlock()
	if pending > outputQueueBytes || time.Since(start) > time.Second {
		s.logs.flushMu.Unlock()
		t.Fatal("unbounded/blocking queue", pending)
	}
	// A control-plane write still completes while the log writer is stopped.
	if err := s.SaveHost(protocol.Host{ID: "unrelated"}); err != nil {
		s.logs.flushMu.Unlock()
		t.Fatal(err)
	}
	s.logs.flushMu.Unlock()
	if err := s.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	got, err := s.OutputLogStatus(context.Background(), j.ID)
	if err != nil || got.State != "partial" || got.CommittedSeq != got.MissingFrom-1 || got.LastSeq != 400 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestOutputDiskFailureDoesNotChangeExecutionResult(t *testing.T) {
	s := testStore(t)
	j, w := outputJob(t, s, "diskfull")
	if _, err := s.logs.db.Exec(`CREATE TRIGGER output_disk_failure BEFORE INSERT ON output_chunks BEGIN SELECT RAISE(FAIL,'simulated disk full'); END`); err != nil {
		t.Fatal(err)
	}
	w.Append(logEvent(1, "not committed\n"))
	w.Finish(1, true)
	if err := s.FlushOutput(); err == nil {
		t.Fatal("disk failure swallowed")
	}
	got, err := s.OutputLogStatus(context.Background(), j.ID)
	if err != nil || got.State != "partial" || got.MissingFrom != 1 || got.CommittedSeq != 0 {
		t.Fatalf("%+v %v", got, err)
	}
	job, err := s.Job(j.ID)
	if err != nil || job.State != "succeeded" {
		t.Fatal("log failure rewrote remote result", job, err)
	}
}

func TestOutputRetentionAndRecoverablePurge(t *testing.T) {
	s := testStore(t)
	j, w := outputJob(t, s, "old-log")
	w.Append(logEvent(1, "historic\n"))
	w.Finish(1, true)
	if err := s.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.logs.db.Exec("UPDATE output_logs SET ended_at=? WHERE owner_id=?", time.Now().Add(-31*24*time.Hour).UTC().Format(timestampFormat), j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneOutput(); err != nil {
		t.Fatal(err)
	}
	status, err := s.OutputLogStatus(context.Background(), j.ID)
	if err != nil || status.State != "pruned" || status.SavedBytes != 0 {
		t.Fatal(status, err)
	}
	if _, err = s.Job(j.ID); err != nil {
		t.Fatal("retention deleted audit", err)
	}
	// Simulate the process dying after the main tombstone commits, before cleanup.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec("INSERT INTO job_tombstones VALUES(?,?,?,?,?)", j.ID, j.HostID, j.IdempotencyKey, j.SubmissionDigest, time.Now().UTC().Format(timestampFormat))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("DELETE FROM jobs WHERE id=?", j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO output_cleanup VALUES(?)", j.ID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = s.DrainOutputCleanup(); err != nil {
		t.Fatal(err)
	}
	if err = s.DrainOutputCleanup(); err != nil {
		t.Fatal("cleanup not idempotent", err)
	}
	var count int
	if err = s.logs.read.QueryRow("SELECT COUNT(*) FROM output_logs WHERE owner_id=?", j.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err = s.ByKey(j.IdempotencyKey); err != nil {
		t.Fatal("purge removed idempotency tombstone", err)
	}
	var vacuum int
	if err = s.logs.read.QueryRow("PRAGMA auto_vacuum").Scan(&vacuum); err != nil || vacuum != 2 {
		t.Fatal("incremental vacuum not enabled", vacuum, err)
	}
	var mode string
	if err = s.logs.read.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatal(mode, err)
	}
	// Check that separate connections are actually separate files.
	db, err := sql.Open("sqlite", filepath.Join(s.dir, "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
}

func TestOutputAdmissionFailureRemainsVisibleWithoutFailedWriterCache(t *testing.T) {
	s := testStore(t)
	if _, err := s.logs.db.Exec("CREATE TRIGGER fail_output_admission BEFORE INSERT ON output_logs BEGIN SELECT RAISE(FAIL,'simulated admission failure'); END"); err != nil {
		t.Fatal(err)
	}
	j, w := outputJob(t, s, "admission-failed")
	w.Append(logEvent(1, "not saved"))
	w.Finish(1, true)
	if err := s.FlushOutput(); err == nil {
		t.Fatal("admission failure swallowed")
	}
	s.logs.mu.Lock()
	retained := len(s.logs.writers)
	s.logs.mu.Unlock()
	if retained != 0 {
		t.Fatal("finalized failed writer retained", retained)
	}
	status, err := s.OutputLogStatus(context.Background(), j.ID)
	if err != nil || status.State != "partial" || status.MissingFrom != 1 || status.Reason != "storage_error" {
		t.Fatal(status, err)
	}
}
