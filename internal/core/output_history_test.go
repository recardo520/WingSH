package core

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func recordedTask(t *testing.T, c *Core, h protocol.Host, texts []string) *task {
	t.Helper()
	worker := privateTask(t, c, h)
	worker.outputLog = c.db.BeginOutput(worker.job)
	for _, text := range texts {
		c.appendOutput(worker, "stdout", []byte(text))
	}
	c.mu.Lock()
	worker.job.State = "succeeded"
	if err := c.save(worker, "finished", nil); err != nil {
		c.mu.Unlock()
		t.Fatal(err)
	}
	c.mu.Unlock()
	if err := c.db.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestOutputHistorySurvivesMemoryExpiryAndHonorsCurrentPrivacy(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := recordedTask(t, c, h, []string{"PASSWORD=fixture-", "sensitive\n"})
	c.mu.Lock()
	c.expire(time.Now().Add(11 * time.Minute))
	c.mu.Unlock()
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, true)
	if err != nil || page.Log == nil || page.Log.State != "complete" || len(page.Events) != 2 {
		t.Fatalf("disk history unavailable: %+v %v", page, err)
	}
	enablePrivacy(t, c, h, false)
	page, err = c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || !page.Redacted || strings.Contains(outputText(page), "fixture-sensitive") || !strings.Contains(outputText(page), "sx-") {
		t.Fatalf("historical privacy bypass: %+v %v", page, err)
	}
	if _, err = c.Output(protocol.ListParams{ID: worker.job.ID, Raw: true}, false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("raw bypass", err)
	}
	config := store.DefaultPrivacy()
	config.Mode = "rules"
	config.CustomTerms = []string{"PASSWORD"}
	if _, err = c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	page, err = c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || strings.Contains(outputText(page), "PASSWORD") {
		t.Fatal("cached history ignored changed policy", err)
	}
	// A deleted host's retained history is human-readable only.
	if err = c.DeleteHost(h.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Output(protocol.ListParams{ID: worker.job.ID}, false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("deleted host history was exposed to AI", err)
	}
	if _, err = c.Output(protocol.ListParams{ID: worker.job.ID}, true); err != nil {
		t.Fatal("human lost deleted-host history", err)
	}
}

func TestFinishedJobReadsLiveOutputBeforeArchiveIsFinal(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	worker := privateTask(t, c, h)
	worker.outputLog = c.db.BeginOutput(worker.job)
	c.appendOutput(worker, "stdout", []byte("TOKEN=fictional_pending_archive\nDONE\n"))
	// Hold the lifecycle before retire/Finish, after the final job status is
	// visible. No timing assumption about the background log flush is needed.
	c.mu.Lock()
	worker.job.State = "succeeded"
	c.mu.Unlock()
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || page.NextAfter != 1 || !strings.Contains(outputText(page), "DONE") || strings.Contains(outputText(page), "fictional_pending_archive") {
		t.Fatalf("final job lost live output before archive finalization: %+v %v", page, err)
	}
	worker.outputLog.Finish(1, true)
	if err = c.db.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	disk, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || outputText(disk) != outputText(page) || disk.NextAfter != page.NextAfter {
		t.Fatal("live/archive view diverged", err)
	}
}

func TestOutputHistoryPreparesLargeCursorIncrementallyAndBoundsCache(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	texts := make([]string, 1800)
	for i := range texts {
		texts[i] = strings.Repeat("safe log line ", 70) + "\n"
	}
	worker := recordedTask(t, c, h, texts)
	enablePrivacy(t, c, h, false)
	// Re-reading an already verified page must not pull more history into the
	// cache on every request, eventually exhausting the cache at the same cursor.
	for repeat := 0; repeat < 40; repeat++ {
		page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
		if err != nil || len(page.Events) == 0 {
			t.Fatal("repeated historical page failed", repeat, err)
		}
	}
	after := uint64(1500)
	preparing := false
	var page protocol.OutputPage
	for attempt := 0; attempt < 50; attempt++ {
		var err error
		page, err = c.Output(protocol.ListParams{ID: worker.job.ID, After: after}, false)
		if err != nil {
			t.Fatal(err)
		}
		if page.Preparing {
			preparing = true
			if len(page.Events) != 0 || page.NextAfter != after || page.HasMore {
				t.Fatal("preparation advanced delivery cursor", page)
			}
			continue
		}
		break
	}
	if !preparing || len(page.Events) == 0 || page.Events[0].Seq != after+1 {
		t.Fatalf("incremental rebuild did not converge: %+v", page)
	}
	c.outputState.historyMu.Lock()
	cache := c.outputState.historyRedactions[worker.job.ID]
	c.outputState.historyMu.Unlock()
	cache.gate.Lock()
	size := cache.bytes
	first := cache.stream.First
	cache.gate.Unlock()
	if size > historyCacheBytes || first <= 1 {
		t.Fatal("historical stream retained the entire prefix", size, first)
	}
	// Going backwards rebuilds context instead of returning unverified chunks.
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || len(page.Events) == 0 || page.Events[0].Seq != 1 {
		t.Fatal("backwards read did not safely rebuild", err)
	}
}

func TestOutputHistoryPurgeCannotReadOrResubmit(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := recordedTask(t, c, h, []string{"retained output\n"})
	if err := c.ChangeHistory(worker.job.ID, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false); err == nil || asError(err).Code != "JOB_PURGED" {
		t.Fatal("purged output remained readable", err)
	}
	job, err := c.Job(context.Background(), protocol.ListParams{ID: worker.job.ID}, false, true)
	if err == nil || !job.Purged {
		t.Fatal("purge lost tombstone", job, err)
	}
}

func TestOutputPurgeCleanupFailureForgetsMemoryAndResumes(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := recordedTask(t, c, h, []string{"cleanup fixture\n"})
	logs, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	if _, err = logs.Exec("CREATE TRIGGER fail_output_cleanup BEFORE DELETE ON output_chunks BEGIN SELECT RAISE(FAIL,'simulated cleanup failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err = c.ChangeHistory(worker.job.ID, false, true); err == nil {
		t.Fatal("cleanup failure swallowed")
	}
	c.mu.Lock()
	remaining := c.jobState.tasks[worker.job.ID]
	c.mu.Unlock()
	if remaining != nil {
		t.Fatal("committed purge left task in memory")
	}
	if _, err = c.Output(protocol.ListParams{ID: worker.job.ID}, true); err == nil || asError(err).Code != "JOB_PURGED" {
		t.Fatal("purged output readable", err)
	}
	if _, err = logs.Exec("DROP TRIGGER fail_output_cleanup"); err != nil {
		t.Fatal(err)
	}
	if err = c.db.DrainOutputCleanup(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = logs.QueryRow("SELECT COUNT(*) FROM output_logs WHERE owner_id=?", worker.job.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("cleanup did not resume", count, err)
	}
}

func TestOutputLiveReadSurvivesArchiveFailure(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := privateTask(t, c, h)
	worker.outputLog = c.db.BeginOutput(worker.job)
	logs, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()
	if _, err = logs.Exec("CREATE TRIGGER fail_live_archive BEFORE INSERT ON output_chunks BEGIN SELECT RAISE(FAIL,'simulated archive failure'); END"); err != nil {
		t.Fatal(err)
	}
	c.appendOutput(worker, "stdout", []byte("LIVE-FIRST\n"))
	if err = c.db.FlushOutput(); err == nil {
		t.Fatal("log failure swallowed")
	}
	c.appendOutput(worker, "stdout", []byte("PASSWORD=fixture-sensitive\n"))
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, true)
	if err != nil || len(page.Events) != 2 || page.Log.State != "partial" || page.NextAfter != 2 {
		t.Fatalf("live read blocked by archive failure: %+v %v", page, err)
	}
	enablePrivacy(t, c, h, false)
	page, err = c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || !page.Redacted || !strings.Contains(outputText(page), "LIVE-FIRST") || strings.Contains(outputText(page), "fixture-sensitive") {
		t.Fatalf("live privacy failed: %+v %v", page, err)
	}
	c.mu.Lock()
	worker.job.State = "succeeded"
	err = c.save(worker, "finished", nil)
	c.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.db.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	page, err = c.Output(protocol.ListParams{ID: worker.job.ID}, true)
	if err != nil || page.Log.State != "partial" || page.Log.MissingFrom != 1 || len(page.Events) != 0 {
		t.Fatalf("history hid archive loss: %+v %v", page, err)
	}
}

func TestOutputLiveColdCursorRebuildsPrivacyAcrossMemoryBoundary(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := privateTask(t, c, h)
	worker.outputLog = c.db.BeginOutput(worker.job)
	for i := 0; i < 200; i++ {
		c.appendOutput(worker, "stdout", []byte("PASSWORD=fixture-sensitive\n"))
	}
	if err := c.db.FlushOutput(); err != nil {
		t.Fatal(err)
	}
	c.outputState.bufferMu.Lock()
	worker.outputMu.Lock()
	for i := 0; i < 100; i++ {
		c.outputState.dropOldestLocked(worker)
	}
	worker.outputMu.Unlock()
	c.outputState.bufferMu.Unlock()
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, true)
	if err != nil || len(page.Events) == 0 || page.Events[0].Seq != 1 {
		t.Fatal("cold GUI cursor did not fall back to disk", page, err)
	}
	if page.DeliveredThrough != 0 {
		t.Fatal("GUI history incorrectly marked output AI-read", page.DeliveredThrough)
	}
	enablePrivacy(t, c, h, false)
	cursor := uint64(0)
	for cursor < 200 {
		page, err = c.Output(protocol.ListParams{ID: worker.job.ID, After: cursor}, false)
		if err != nil || len(page.Events) == 0 || page.Events[0].Seq != cursor+1 || !page.Redacted || strings.Contains(outputText(page), "fixture-sensitive") {
			t.Fatalf("cold/hot boundary failed: cursor=%d page=%+v err=%v", cursor, page, err)
		}
		cursor = page.NextAfter
	}
}

func TestPrivateArchiveJumpDoesNotAcknowledgeUnclassifiedOutput(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.privacyState.privacyModel.Close()
	c.privacyState.privacyModel = &countedPrivacyModel{}
	enablePrivacy(t, c, h, true)
	texts := make([]string, 800)
	for i := range texts {
		texts[i] = "ordinary diagnostic line\n"
	}
	w := recordedTask(t, c, h, texts)
	page, err := c.Output(protocol.ListParams{ID: w.job.ID, After: 750}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !page.Preparing || page.NextAfter != 750 || page.DeliveredThrough > page.PreparedThrough || len(page.Events) > 0 {
		t.Fatalf("archive jumped past safety boundary: preparing=%t cursor=%d delivered=%d prepared=%d events=%d", page.Preparing, page.NextAfter, page.DeliveredThrough, page.PreparedThrough, len(page.Events))
	}
}
