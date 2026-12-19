package store

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestUploadDiskSpoolCapacityAndAuthentication(t *testing.T) {
	s := testStore(t)
	// Two files reserve more than the old combined 64 MiB quota, without allocating
	// their contents in either memory or SQLite.
	for _, id := range []string{"first", "second"} {
		_, err := s.InitUpload(UploadRecord{View: protocol.UploadView{ID: id, HostID: "h", TotalSize: 40 << 20, SHA256: strings.Repeat("a", 64)}, Params: protocol.FileParams{Path: "/tmp/file", IdempotencyKey: id}, ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal("old combined quota still applied", err)
		}
	}
	payload := []byte("fixture-private-upload")
	r, err := s.InitUpload(UploadRecord{View: protocol.UploadView{ID: "auth", HostID: "h", TotalSize: int64(len(payload)), SHA256: strings.Repeat("b", 64)}, Params: protocol.FileParams{IdempotencyKey: "auth"}, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	r, err = s.AppendUpload(r.View.ID, 0, payload)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(s.uploadDir(r.View.ID), "0")
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, payload) {
		t.Fatal("upload spool contains plaintext")
	}
	var body []byte
	if err = s.read.QueryRow("SELECT body FROM file_uploads WHERE id=?", r.View.ID).Scan(&body); err != nil || bytes.Contains(body, payload) {
		t.Fatal("payload written to database", err)
	}
	raw[len(raw)-1] ^= 1
	if err = os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	reader, err := s.OpenUpload(context.Background(), r.View.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(io.Discard, reader); err == nil {
		t.Fatal("corrupt encrypted chunk accepted")
	}
	if _, err = s.InitUpload(UploadRecord{View: protocol.UploadView{ID: "oversized", TotalSize: 1 << 62, SHA256: strings.Repeat("c", 64)}, Params: protocol.FileParams{IdempotencyKey: "oversized"}, ExpiresAt: time.Now().Add(time.Hour)}); err == nil {
		t.Fatal("insufficient disk space accepted")
	}
}

func TestPruneSkipsReleasedReceipts(t *testing.T) {
	s := testStore(t)
	for _, id := range []string{"released", "purged", "unfinished", "abandoned"} {
		r, err := s.InitUpload(UploadRecord{View: protocol.UploadView{ID: id, HostID: "h", SHA256: strings.Repeat("a", 64)}, Params: protocol.FileParams{IdempotencyKey: id}, ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if id == "abandoned" {
			continue
		}
		j := protocol.Job{ID: id, HostID: r.View.HostID, IdempotencyKey: id, State: "pending_approval", CreatedAt: time.Now(), FileApply: &protocol.FileApply{UploadID: id}}
		if _, _, err = s.InsertJobExecution(j, ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
		if id == "unfinished" {
			continue
		}
		j.State = "succeeded"
		if err = s.SaveJob(j, "finished", nil); err != nil {
			t.Fatal(err)
		}
		if id == "released" {
			if err = s.ReleaseUpload(id); err != nil {
				t.Fatal(err)
			}
		} else if err = s.ChangeHistory(id, false, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE file_uploads SET expires_at='';
		CREATE TRIGGER reject_repeat BEFORE UPDATE ON file_uploads WHEN OLD.total_size=-1
		BEGIN SELECT RAISE(ABORT,'repeated release'); END;`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Prune(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Upload("abandoned"); !IsNotFound(err) {
		t.Fatal("uncommitted upload retained", err)
	}
	for _, id := range []string{"released", "purged", "unfinished"} {
		if r, err := s.Upload(id); err != nil || r.CommittedJobID != id {
			t.Fatal(id, r, err)
		}
		_, err := os.Stat(s.uploadDir(id))
		if id == "unfinished" && err != nil || id != "unfinished" && !os.IsNotExist(err) {
			t.Fatal(id, err)
		}
	}
}
