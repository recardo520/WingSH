package store

import (
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestArchivePurgeAndPermanentIdempotency(t *testing.T) {
	s := testStore(t)
	j := protocol.Job{ID: "job_a", HostID: "host_a", IdempotencyKey: "never-replay", SubmissionDigest: "digest", ExecutionDigest: "execution", State: "succeeded", CreatedAt: time.Now().UTC()}
	if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	script := "printf retained"
	encoded, err := EncodeExecution(ExecutionRecord{Script: script})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveJob(j, "finished", &encoded); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeHistory(j.ID, true, false); err != nil {
		t.Fatal(err)
	}
	got, err := s.Job(j.ID)
	if err != nil || !got.Archived {
		t.Fatalf("archive not readable: %+v %v", got, err)
	}
	// Background persistence must never unarchive a row.
	if err = s.SaveJob(j, "late_event", nil); err != nil {
		t.Fatal(err)
	}
	active, err := s.Jobs(protocol.ListParams{Archive: "active"}, []string{j.HostID})
	if err != nil || len(active.Items) != 0 {
		t.Fatalf("archive leaked into active: %+v %v", active, err)
	}
	archived, err := s.Jobs(protocol.ListParams{Archive: "archived"}, []string{j.HostID})
	if err != nil || len(archived.Items) != 1 || !archived.Items[0].Archived {
		t.Fatalf("archive missing: %+v %v", archived, err)
	}
	if err = s.ChangeHistory(j.ID, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("CREATE TRIGGER block_purge BEFORE DELETE ON jobs BEGIN SELECT RAISE(ABORT,'fixture'); END"); err != nil {
		t.Fatal(err)
	}
	if err = s.ChangeHistory(j.ID, false, true); err == nil {
		t.Fatal("purge ignored storage failure")
	}
	var count int
	if err = s.read.QueryRow("SELECT COUNT(*) FROM job_tombstones").Scan(&count); err != nil || count != 0 {
		t.Fatal("failed purge retained tombstone", err)
	}
	if _, err = s.db.Exec("DROP TRIGGER block_purge"); err != nil {
		t.Fatal(err)
	}
	if err = s.ChangeHistory(j.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if purged, err := s.Job(j.ID); err == nil || !purged.Purged || purged.ID != j.ID || purged.HostID != j.HostID {
		t.Fatal("purged lookup lost ownership", purged, err)
	}
	tombstone, err := s.ByKey(j.IdempotencyKey)
	if err != nil || !tombstone.Purged || tombstone.SubmissionDigest != j.SubmissionDigest {
		t.Fatalf("missing tombstone: %+v %v", tombstone, err)
	}
	if _, _, err = s.InsertJobExecution(j, ExecutionRecord{}); err == nil {
		t.Fatal("same key executed after purge")
	}
	j.SubmissionDigest = "different"
	if _, _, err = s.InsertJobExecution(j, ExecutionRecord{}); err == nil {
		t.Fatal("conflicting key executed after purge")
	}
	if err = s.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ByKey(j.IdempotencyKey); err != nil {
		t.Fatal("retention removed permanent tombstone", err)
	}
}

func TestHistoryRejectsUnresolvedAndFiltersBeforePagination(t *testing.T) {
	s := testStore(t)
	for _, state := range []string{"running", "queued", "unknown"} {
		j := protocol.Job{ID: state, HostID: "other", IdempotencyKey: state, State: state, CreatedAt: time.Now()}
		if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
		for _, purge := range []bool{false, true} {
			if err := s.ChangeHistory(j.ID, true, purge); err == nil {
				t.Fatalf("changed unresolved %s", state)
			}
		}
	}
	for _, id := range []string{"old1", "old2", "old3"} {
		j := protocol.Job{ID: id, HostID: "target", IdempotencyKey: id, State: "succeeded", CreatedAt: time.Now().Add(-time.Hour)}
		if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	p := protocol.ListParams{HostID: "target", Archive: "active", Limit: 1}
	for {
		page, err := s.Jobs(p, []string{"target", "other"})
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range page.Items {
			if seen[j.ID] || j.HostID != "target" {
				t.Fatal("incorrect page", j)
			}
			seen[j.ID] = true
		}
		if page.NextPageToken == "" {
			break
		}
		p.PageToken = page.NextPageToken
	}
	if len(seen) != 3 {
		t.Fatal("history truncated", seen)
	}
}
