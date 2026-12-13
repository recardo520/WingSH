package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	cipher, err := credential.Cipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(t.TempDir(), cipher)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestExecutionAuditDoesNotRetainEnvironment(t *testing.T) {
	s := testStore(t)
	j := protocol.Job{ID: "job_env", HostID: "host_one", IdempotencyKey: "env-key", SubmissionDigest: "same", ExecutionDigest: "execution", State: "pending_approval", CreatedAt: time.Now().UTC()}
	record := ExecutionRecord{Script: `printf '%s' "$TOKEN"`, Execution: protocol.Execution{SchemaVersion: 1, Env: []string{"TOKEN=fictional-private-token", "KEY=fictional-PEM\nsecond-line"}, Cwd: "/tmp/private-path", Digest: j.ExecutionDigest}, RestoredAliases: 2, SourceHostIDs: []string{"host_one"}}
	if _, _, err := s.InsertJobExecution(j, record); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		plain, err := s.auditBody(j.ID)
		if err != nil || strings.Contains(plain, "fictional-private-token") || strings.Contains(plain, "fictional-PEM") || !strings.Contains(plain, `"env":null`) {
			t.Fatal("environment retained in decrypted audit envelope", err)
		}
		got, err := s.ExecutionRecord(j.ID)
		if err != nil || len(got.Execution.Env) != 0 || got.Script != record.Script || got.Execution.Cwd != record.Execution.Cwd || got.Execution.Digest != j.ExecutionDigest || got.RestoredAliases != 2 || len(got.SourceHostIDs) != 1 {
			t.Fatal("non-secret audit metadata changed", err)
		}
	}
	check()
	encoded, err := EncodeExecution(record)
	if err != nil {
		t.Fatal(err)
	}
	if len(record.Execution.Env) != 2 {
		t.Fatal("encoding changed the active execution")
	}
	if err := s.SaveJob(j, "preparing", &encoded); err != nil {
		t.Fatal(err)
	}
	check()

}
func TestIdempotencyConcurrent(t *testing.T) {
	s := testStore(t)
	j := protocol.Job{ID: "job_one", HostID: "host_one", IdempotencyKey: "key", SubmissionDigest: "same", State: "pending_approval", CreatedAt: time.Now().UTC()}
	var wg sync.WaitGroup
	var mu sync.Mutex
	created := 0
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, reused, err := s.InsertJobExecution(j, ExecutionRecord{})
			if err != nil {
				t.Error(err)
				return
			}
			if got.ID != j.ID {
				t.Errorf("different job: %s", got.ID)
			}
			if !reused {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if created != 1 {
		t.Fatalf("created %d jobs", created)
	}
	j.SubmissionDigest = "different"
	if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err == nil {
		t.Fatal("different content accepted under same key")
	}
}

func TestAuditEncryptionTamperingAndRecovery(t *testing.T) {
	s := testStore(t)
	j := protocol.Job{ID: "job_secret", HostID: "host_one", IdempotencyKey: "key", SubmissionDigest: "same", ExecutionDigest: "execution", State: "preparing", CreatedAt: time.Now().UTC()}
	if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	script := "printf 'sensitive audit text'\n"
	encoded, err := EncodeExecution(ExecutionRecord{Script: script})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveJob(j, "preparing", &encoded); err != nil {
		t.Fatal(err)
	}
	got, err := s.Script(j.ID)
	if err != nil || got != script {
		t.Fatalf("decrypt %q %v", got, err)
	}
	var sealed []byte
	if err = s.db.QueryRow("SELECT script_cipher FROM jobs WHERE id=?", j.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("sensitive audit text")) {
		t.Fatal("plaintext persisted")
	}
	sealed[len(sealed)-1] ^= 1
	if _, err = s.db.Exec("UPDATE jobs SET script_cipher=? WHERE id=?", sealed, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Script(j.ID); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	if err = s.Recover(); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.Job(j.ID)
	if err != nil || recovered.State != "unknown" {
		t.Fatalf("recovery %+v %v", recovered, err)
	}
	var file string
	if err = s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&file); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{file, file + "-wal"} {
		data, e := os.ReadFile(filepath.Clean(name))
		if e == nil && bytes.Contains(data, []byte(script)) {
			t.Fatal("plaintext present in database")
		}
	}
}
func TestCursorPagination(t *testing.T) {
	s := testStore(t)
	for i := range 5 {
		j := protocol.Job{ID: protocol.ID("job"), HostID: "h", IdempotencyKey: protocol.ID("key"), SubmissionDigest: "x", State: "queued", CreatedAt: time.Now().UTC().Add(time.Duration(i) * time.Second)}
		if _, _, e := s.InsertJobExecution(j, ExecutionRecord{}); e != nil {
			t.Fatal(e)
		}
	}
	p := protocol.ListParams{Limit: 2}
	seen := map[string]bool{}
	for {
		page, e := s.Jobs(p, []string{"h"})
		if e != nil {
			t.Fatal(e)
		}
		for _, j := range page.Items {
			if seen[j.ID] {
				t.Fatal("duplicate pagination")
			}
			seen[j.ID] = true
		}
		if page.NextPageToken == "" {
			break
		}
		p.PageToken = page.NextPageToken
	}
	if len(seen) != 5 {
		t.Fatalf("got %d jobs", len(seen))
	}
}

func TestPaginationOrdersFractionalSecondsChronologically(t *testing.T) {
	s := testStore(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, nanos := range []time.Duration{0, 100000000, 100000001, 200000000} {
		j := protocol.Job{ID: fmt.Sprintf("job_%d", i), HostID: "h", IdempotencyKey: fmt.Sprintf("key_%d", i), SubmissionDigest: "x", State: "queued", CreatedAt: base.Add(nanos)}
		if _, _, e := s.InsertJobExecution(j, ExecutionRecord{}); e != nil {
			t.Fatal(e)
		}
	}
	p := protocol.ListParams{Limit: 2}
	got := []string{}
	for {
		page, e := s.Jobs(p, []string{"h"})
		if e != nil {
			t.Fatal(e)
		}
		for _, j := range page.Items {
			got = append(got, j.ID)
		}
		if page.NextPageToken == "" {
			break
		}
		p.PageToken = page.NextPageToken
	}
	if strings.Join(got, ",") != "job_3,job_2,job_1,job_0" {
		t.Fatalf("chronological ordering: %v", got)
	}
}

func TestActivityAuditRetainsCallerAndDeliveredRange(t *testing.T) {
	s := testStore(t)
	want := protocol.Activity{RequestID: "r", Caller: "codex", Method: "jobs.output", ResourceID: "job", After: 12, DeliveredThrough: 20}
	if err := s.Activity(want); err != nil {
		t.Fatal(err)
	}
	var b []byte
	if err := s.db.QueryRow("SELECT body FROM activity").Scan(&b); err != nil {
		t.Fatal(err)
	}
	var got protocol.Activity
	if err := json.Unmarshal(b, &got); err != nil || got != want {
		t.Fatalf("audit %+v %v", got, err)
	}
	if _, err := s.db.Exec("UPDATE activity SET created_at=?", time.Now().Add(-31*24*time.Hour).UTC().Format(timestampFormat)); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM activity").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired activity retained: %d %v", count, err)
	}
}

func TestRecoveryRequiresUndispatchedEvidence(t *testing.T) {
	s := testStore(t)
	cases := []struct {
		id, state, event, want string
		started                bool
		file                   *protocol.FileApply
		exec                   *protocol.ExecEvidence
	}{
		{"approval", "pending_approval", "", "expired", false, nil, nil},
		{"approved", "queued", "queued", "expired", false, nil, nil},
		{"legacy", "preparing", "preparing", "unknown", false, nil, nil},
		{"plain", "preparing", ExecUndispatched, "expired", false, nil, nil},
		{"supervised", "preparing", ExecUndispatched, "expired", false, nil, &protocol.ExecEvidence{Supervisor: "systemd", Unit: "test"}},
		{"file", "preparing", "preparing", "unknown", false, &protocol.FileApply{ChangeID: "change"}, nil},
		{"upload", "preparing", ExecUndispatched, "unknown", false, &protocol.FileApply{UploadID: "upload"}, nil},
		{"conflict", "preparing", ExecUndispatched, "unknown", true, nil, nil},
		{"authorized", "running", "start_authorized", "unknown", false, nil, nil},
		{"started", "running", "started", "unknown", true, nil, nil},
		{"cancel", "cancelling", "cancel_requested", "unknown", true, nil, nil},
		{"done", "succeeded", "finished", "succeeded", true, nil, nil},
	}
	if _, err := s.InitUpload(UploadRecord{View: protocol.UploadView{ID: "upload", HostID: "h", SHA256: strings.Repeat("a", 64)}, Params: protocol.FileParams{IdempotencyKey: "upload"}, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		j := protocol.Job{ID: tc.id, IdempotencyKey: tc.id, HostID: "h", State: tc.state, Mode: "exec", CreatedAt: time.Now(), Started: tc.started, FileApply: tc.file, ExecEvidence: tc.exec}
		if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
		if tc.event != "" {
			if err := s.SaveJob(j, tc.event, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	for range 2 {
		if err := s.Recover(); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range cases {
		j, err := s.ByKey(tc.id)
		if err != nil || j.State != tc.want || j.ID != tc.id {
			t.Errorf("%s: got %s (%v), want %s", tc.id, j.State, err, tc.want)
		}
		var count int
		wantAudits := 1
		if tc.state == tc.want {
			wantAudits = 0
		}
		if err := s.db.QueryRow("SELECT count(*) FROM audit WHERE job_id=? AND event='app_restart'", tc.id).Scan(&count); err != nil || count != wantAudits {
			t.Errorf("restart audit %s: %d %v", tc.id, count, err)
		}
		j.State = "running"
		if err := s.SaveJob(j, "late_start", nil); err == nil {
			t.Fatal("reopened terminal job", tc.id)
		}
	}
}

func TestUploadReceiptCommitsWithAdmission(t *testing.T) {
	s := testStore(t)
	r, err := s.InitUpload(UploadRecord{View: protocol.UploadView{ID: "upload", HostID: "h", SHA256: strings.Repeat("a", 64)}, Params: protocol.FileParams{IdempotencyKey: "key"}, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "uploaded", HostID: r.View.HostID, IdempotencyKey: r.Params.IdempotencyKey, State: "pending_approval", CreatedAt: time.Now(), FileApply: &protocol.FileApply{UploadID: r.View.ID}}
	if _, err = s.db.Exec(`CREATE TRIGGER reject_receipt BEFORE UPDATE ON file_uploads BEGIN SELECT RAISE(ABORT,'receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.InsertJobExecution(j, ExecutionRecord{}); err == nil {
		t.Fatal("admitted job without receipt")
	}
	if _, err = s.ByKey(j.IdempotencyKey); !IsNotFound(err) {
		t.Fatal("partial admission", err)
	}
	if _, err = s.db.Exec(`DROP TRIGGER reject_receipt`); err != nil {
		t.Fatal(err)
	}
	if _, reused, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil || reused {
		t.Fatal("failed fresh admission", err)
	}
	if got, err := s.Upload(r.View.ID); err != nil || got.CommittedJobID != j.ID {
		t.Fatal("missing receipt", got, err)
	}
}
