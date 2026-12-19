package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
	"wingsh/internal/credential"
	"wingsh/internal/protocol"
)

func TestFileBackupStorageQuotaAndCompleteList(t *testing.T) {
	s := testStore(t)
	for i := 0; i < 140; i++ {
		r := FileRecord{Spec: protocol.FileApply{ChangeID: fmt.Sprint("backup-", i)}, HostID: "host", Key: fmt.Sprint("key-", i), Before: []byte("before"), Candidate: []byte("after"), CreatedAt: time.Now()}
		if err := s.SaveFileRecord(r); err != nil {
			t.Fatal("small backups still limited by count", i, err)
		}
	}
	rows, err := s.FileBackups(FileBackupQuery{Limit: 200})
	if err != nil || len(rows.Items) != 140 {
		t.Fatal("backup list truncated", len(rows.Items), err)
	}
	var stored int64
	for _, row := range rows.Items {
		if row.StoredBytes <= 0 {
			t.Fatal("stored size missing", row)
		}
		stored += row.StoredBytes
	}
	usage, err := s.FileBackupUsage()
	if err != nil || usage.Count != 140 || usage.UsedBytes != stored || usage.MaxBytes != 2<<30 {
		t.Fatal("incorrect global quota usage", usage, stored, err)
	}
	if err := s.DeleteFileBackup(rows.Items[0].Spec.ChangeID); err != nil {
		t.Fatal(err)
	}
	usage, err = s.FileBackupUsage()
	if err != nil || usage.Count != 139 || usage.UsedBytes != stored-rows.Items[0].StoredBytes {
		t.Fatal("deletion did not release storage", usage, err)
	}
	for _, test := range []struct {
		used, required int64
		allowed        bool
	}{
		{256 << 20, 1, true},
		{(2 << 30) - 1, 1, true},
		{2 << 30, 1, false},
		{(2 << 30) - 1, 2, false},
		{0, (2 << 30) + 1, false},
	} {
		err := checkFileBackupCapacity(test.used, test.required)
		if (err == nil) != test.allowed {
			t.Fatal("incorrect quota boundary", test, err)
		}
		if err != nil {
			failure, ok := err.(*protocol.Error)
			if !ok || failure.Code != "QUOTA_EXCEEDED" || failure.Details["used_bytes"] != test.used || failure.Details["required_bytes"] != test.required {
				t.Fatal("quota error lost capacity details", err)
			}
		}
	}
}

func TestEncryptedFileBackupsAndResumableUploads(t *testing.T) {
	a, e := credential.Cipher(bytes.Repeat([]byte{8}, 32))
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	db, e := Open(dir, a)
	if e != nil {
		t.Fatal(e)
	}
	content := bytes.Repeat([]byte("fictional-upload-secret"), 40000)
	sum := sha256.Sum256(content)
	u, e := db.InitUpload(UploadRecord{View: protocol.UploadView{ID: "u", HostID: "h", TotalSize: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}, Params: protocol.FileParams{IdempotencyKey: "upload-key", Path: "/tmp/file"}, ExpiresAt: time.Now().Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	for offset := int64(0); offset < int64(len(content)); {
		end := min(offset+protocol.UploadChunkBytes, int64(len(content)))
		u, e = db.AppendUpload("u", offset, content[offset:end])
		if e != nil {
			t.Fatal(e)
		}
		repeated, e := db.AppendUpload("u", offset, content[offset:end])
		if e != nil || repeated.View.Received != u.View.Received {
			t.Fatal("replay", e)
		}
		offset = end
	}
	if _, e = db.AppendUpload("u", 0, []byte("different")); e == nil {
		t.Fatal("conflicting chunk accepted")
	}
	reader, e := db.OpenUpload(context.Background(), u.View.ID)
	if e != nil {
		t.Fatal(e)
	}
	got, e := io.ReadAll(reader)
	if e != nil || !bytes.Equal(content, got) {
		t.Fatal(e)
	}
	r := FileRecord{Spec: protocol.FileApply{ChangeID: "change"}, HostID: "deleted-host", Key: "file-key", Before: content, Candidate: content}
	if e = db.SaveFileRecord(r); e != nil {
		t.Fatal(e)
	}
	db.Close()
	db, e = Open(dir, a)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	for _, host := range []string{"", "deleted-host"} {
		backups, err := db.FileBackups(FileBackupQuery{HostID: host})
		if err != nil || len(backups.Items) != 1 || backups.Items[0].HostID != "deleted-host" {
			t.Fatal("orphaned host backup cannot be managed", backups, err)
		}
	}
	if backups, err := db.FileBackups(FileBackupQuery{HostID: "other-host"}); err != nil || len(backups.Items) != 0 {
		t.Fatal("host backup filter", backups, err)
	}
	restored, e := db.FileRecord("change")
	if e != nil || !bytes.Equal(content, restored.Before) {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(filepath.Join(dir, "wingsh.db"))
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(raw, []byte("fictional-upload-secret")) {
		t.Fatal("plaintext backup")
	}
	if e = db.DeleteUpload("u"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Upload("u"); e == nil {
		t.Fatal("upload retained")
	}
	if _, e = db.FileRecord("change"); e != nil {
		t.Fatal("backup tied to upload", e)
	}
}

func TestUploadCompletionReleasesQuotaAndPreservesReceipt(t *testing.T) {
	s := testStore(t)
	for i := 0; i < 12; i++ {
		content := []byte("dummy payload")
		sum := sha256.Sum256(content)
		in := UploadRecord{View: protocol.UploadView{ID: fmt.Sprint("upload", i), HostID: "h", TotalSize: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}, Params: protocol.FileParams{Path: "/tmp/file", IdempotencyKey: fmt.Sprint("key", i)}, ExpiresAt: time.Now().Add(time.Hour)}
		u, e := s.InitUpload(in)
		if e != nil {
			t.Fatal(i, e)
		}
		if i == 0 {
			other := in
			other.View.HostID = "other"
			if _, e = s.InitUpload(other); e == nil {
				t.Fatal("cross host idempotency accepted")
			}
		}
		u, e = s.AppendUpload(u.View.ID, 0, content)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.CompleteUpload(u, "job"); e != nil {
			t.Fatal(e)
		}
		if e = s.ReleaseUpload(u.View.ID); e != nil {
			t.Fatal(e)
		}
		receipt, e := s.InitUpload(in)
		if e != nil || receipt.CommittedJobID != "job" {
			t.Fatal(receipt, e)
		}
		if _, e = os.Stat(s.uploadDir(u.View.ID)); !os.IsNotExist(e) {
			t.Fatal("upload spool retained", e)
		}
	}
	if _, e := s.db.Exec("UPDATE file_uploads SET expires_at=?", time.Now().Add(-time.Second).UTC().Format(timestampFormat)); e != nil {
		t.Fatal(e)
	}
	if e := s.Prune(); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Upload("upload0"); !IsNotFound(e) {
		t.Fatal("expired upload retained", e)
	}
}

func TestSSHImportDigestIgnoresLocalRuntimeSettings(t *testing.T) {
	h := protocol.Host{Address: "example.test", Port: 22, User: "test", SSHSettings: protocol.SSHSettings{AuthMethod: "agent", AgentSocket: "/test/socket"}}
	before := SSHConnectionDigest(h)
	h.AgentFingerprint = "SHA256:chosen"
	h.ChannelBudget = 7
	if SSHConnectionDigest(h) != before {
		t.Fatal("local settings conflict with import")
	}
	h.AgentSocket = "/other/socket"
	if SSHConnectionDigest(h) == before {
		t.Fatal("connection update not detected")
	}
}

func TestBackupPaginationSearchAndListingNeverDecryptsPayload(t *testing.T) {
	s := testStore(t)
	h := protocol.Host{ID: "h", Name: "fixture server"}
	if err := s.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWorkspace(protocol.Workspace{ID: "w", Name: "fixture project", HostIDs: []string{h.ID}}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 55; i++ {
		r := FileRecord{Spec: protocol.FileApply{ChangeID: fmt.Sprintf("change-%03d", i), Path: fmt.Sprintf("/private/fixture-%03d.conf", i)}, HostID: h.ID, Key: fmt.Sprint("key-", i), CreatedAt: at.Add(time.Duration(i) * time.Hour), Before: bytes.Repeat([]byte("fixture-secret"), 1000)}
		if err := s.SaveFileRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	// A damaged payload must not affect list metadata. Only opening that backup
	// for diff/rollback should require decrypting the full payload.
	if _, err := s.db.Exec("UPDATE file_changes SET body_cipher=? WHERE id='change-054'", []byte("damaged payload")); err != nil {
		t.Fatal(err)
	}
	first, err := s.FileBackups(FileBackupQuery{WorkspaceID: "w", Limit: 50})
	if err != nil || first.Total != 55 || len(first.Items) != 50 || first.Items[0].Spec.ChangeID != "change-054" {
		t.Fatal("first page", first.Total, len(first.Items), err)
	}
	second, err := s.FileBackups(FileBackupQuery{WorkspaceID: "w", Limit: 50, Offset: 50})
	if err != nil || second.Total != 55 || len(second.Items) != 5 || second.Items[0].Spec.ChangeID != "change-004" {
		t.Fatal("second page", second.Total, len(second.Items), err)
	}
	if _, err = s.FileRecord("change-054"); err == nil {
		t.Fatal("corrupt file payload accepted")
	}
	for _, q := range []FileBackupQuery{{Search: "fixture-054"}, {Search: "fixture project"}, {Search: "fixture server"}} {
		page, err := s.FileBackups(q)
		ids, e := s.FileBackupIDs(q)
		if err != nil || e != nil || len(ids) != page.Total || len(ids) == 0 {
			t.Fatal("search/bulk filter mismatch", q, len(ids), page.Total, err, e)
		}
	}
	end := at.Add(2 * time.Hour)
	filtered, err := s.FileBackups(FileBackupQuery{From: &at, Before: &end})
	if err != nil || filtered.Total != 2 {
		t.Fatal("date boundaries", filtered.Total, err)
	}
	empty, err := s.FileBackups(FileBackupQuery{WorkspaceID: "unassigned"})
	if err != nil || empty.Total != 0 {
		t.Fatal("project isolation", empty.Total, err)
	}
	var summary []byte
	if err = s.read.QueryRow("SELECT summary_cipher FROM file_changes WHERE id='change-001'").Scan(&summary); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(summary, []byte("/private/fixture")) {
		t.Fatal("path indexed in plaintext")
	}
}

func TestFileResultMigrationAndHistoryPurge(t *testing.T) {
	s := testStore(t)
	for _, id := range []string{"applied", "missing", "mismatch", "purged", "unknown", "rejected", "expired", "cancelled", "failed", "pending_approval"} {
		spec := protocol.FileApply{ChangeID: id, Path: "/config", AfterSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("candidate"))), Mode: 0600}
		r := FileRecord{Spec: spec, Key: id, HostID: "host", CreatedAt: time.Now()}
		if err := s.SaveFileRecord(r); err != nil {
			t.Fatal(err)
		}
		j := protocol.Job{ID: id, IdempotencyKey: id, HostID: r.HostID, FileApply: &spec, State: "pending_approval", CreatedAt: r.CreatedAt}
		if _, _, err := s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
		j.State = id
		switch id {
		case "applied", "mismatch", "purged", "missing":
			j.State = "succeeded"
			if id != "missing" {
				j.FileEvidence = &protocol.FileEvidence{State: "applied", ChangeID: id, AfterSHA256: spec.AfterSHA256}
			}
			if id == "mismatch" {
				j.FileEvidence.ChangeID = "other"
			}
		}
		if err := s.SaveJob(j, "finished", nil); err != nil {
			t.Fatal(err)
		}
		if err := s.CheckFileRollback(spec); (err == nil) != (id == "applied" || id == "purged") {
			t.Fatal(id, err)
		}
		if id == "purged" {
			if err := s.ChangeHistory(id, false, true); err != nil {
				t.Fatal(err)
			}
			if err := s.CheckFileRollback(spec); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Recreate v6. Only a matching surviving job can supply old evidence.
	if _, err := s.db.Exec("DROP TABLE file_change_results; DROP INDEX file_uploads_staged_expiry; DROP INDEX file_uploads_orphan_expiry; UPDATE app_schema SET version=6"); err != nil {
		t.Fatal(err)
	}
	if err := initializeSchema(s.db, s.cipher); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeHistory("applied", false, true); err != nil {
		t.Fatal(err)
	}
	page, err := s.FileBackups(FileBackupQuery{})
	if err != nil || page.Total != 10 {
		t.Fatal(page, err)
	}
	for _, item := range page.Items {
		if err := s.CheckFileRollback(item.Spec); (err == nil) != (item.Spec.ChangeID == "applied") {
			t.Fatal(item.Spec.ChangeID, err)
		}
	}
	if err = s.DeleteFileBackup("applied"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.read.QueryRow("SELECT COUNT(*) FROM file_change_results WHERE change_id='applied'").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
