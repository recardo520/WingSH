package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func TestFileExecutionFrozenAndMissingEvidenceUnknown(t *testing.T) {
	c := securityCore(t)
	spec := protocol.FileApply{ChangeID: "frozen", Path: "/tmp/config", BeforeSHA256: strings.Repeat("a", 64), AfterSHA256: strings.Repeat("b", 64), Size: 1, Mode: 0600}
	if err := c.db.SaveFileRecord(store.FileRecord{Spec: spec, Key: "file-key"}); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*protocol.StartParams){
		func(p *protocol.StartParams) { p.Script = "touch /tmp/not-allowed" },
		func(p *protocol.StartParams) { p.Env = map[string]string{"PATH": "/tmp"} },
		func(p *protocol.StartParams) { p.Mode = "invalid" },
		func(p *protocol.StartParams) { p.FileApply.Path = "/tmp/different" },
		func(p *protocol.StartParams) { p.Inspection = &protocol.InspectSpec{Kind: "disk"} },
	} {
		copy := spec
		p := protocol.StartParams{FileApply: &copy, IdempotencyKey: "file-key"}
		mutate(&p)
		if err := c.normalizeFileStart(&p); err == nil {
			t.Fatal("mixed file execution admitted", p)
		}
	}
	for _, mode := range []string{"", "exec"} {
		copy := spec
		p := protocol.StartParams{FileApply: &copy, IdempotencyKey: "file-key", Mode: mode}
		canonical, err := protocol.FileScript(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.normalizeFileStart(&p); err != nil || p.Script != canonical || p.Mode != mode {
			t.Fatal("frozen file normalization changed the mode or payload", p, err)
		}
	}
}

func TestFileBackupCleanupPreservesHistoricalDetails(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	spec := protocol.FileApply{ChangeID: "history-backup", Path: "/tmp/config", Size: 6, Mode: 0600}
	j := protocol.Job{ID: "historical-file", HostID: h.ID, State: "succeeded", IdempotencyKey: "historical-file-key", ExecutionDigest: "digest", FileApply: &spec}
	if err := c.db.SaveFileRecord(store.FileRecord{Spec: spec, HostID: h.ID, Key: j.IdempotencyKey, Before: []byte("before"), Candidate: []byte("after"), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{Execution: protocol.Execution{SchemaVersion: 1, FileApply: &spec}}); err != nil {
		t.Fatal(err)
	}
	detail, err := c.Details(j.ID)
	if err != nil || detail.FileBefore != "before" || detail.FileAfter != "after" || detail.FileBackupMissing {
		t.Fatal("retained backup unavailable", detail, err)
	}
	if err := c.DeleteFileBackup(spec.ChangeID); err != nil {
		t.Fatal(err)
	}
	detail, err = c.Details(j.ID)
	if err != nil || !detail.FileBackupMissing || detail.Job.State != "succeeded" || detail.Execution.FileApply == nil || detail.FileBefore != "" || detail.FileAfter != "" {
		t.Fatal("backup deletion broke history or exposed stale contents", detail, err)
	}
}

func TestFileBackupCleanupKeepsUnresolvedHostRecords(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	r := store.FileRecord{Spec: protocol.FileApply{ChangeID: "protected-backup"}, HostID: h.ID, Key: "protected-key"}
	if err := c.db.SaveFileRecord(r); err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "unresolved-file", HostID: h.ID, State: "queued", IdempotencyKey: "unresolved-key"}
	if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteFileBackup(r.Spec.ChangeID); err == nil || asError(err).Code != "RESOURCE_BUSY" {
		t.Fatal("unresolved host backup deleted", err)
	}
	if _, err := c.db.FileRecord(r.Spec.ChangeID); err != nil {
		t.Fatal("protected backup missing", err)
	}
	j.State = "succeeded"
	if err := c.db.SaveJob(j, "completed", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteFileBackup(r.Spec.ChangeID); err != nil {
		t.Fatal("resolved backup cannot be cleaned", err)
	}
}

func TestFileReadFinalPermissionAndPrivacyRevalidation(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	state := c.snapshotPrivacy(h.ID)
	c.mu.Lock()
	v := c.hostState.hosts[h.ID]
	v.Policy = "deny"
	c.hostState.hosts[h.ID] = v
	c.mu.Unlock()
	if _, e := c.fileReadResult(protocol.FilePage{Text: "private"}, state, h.ID, protocol.FileParams{}, false); asError(e).Code != "PERMISSION_DENIED" {
		t.Fatal(e)
	}
	c.mu.Lock()
	v.Policy = "confirm"
	c.hostState.hosts[h.ID] = v
	c.mu.Unlock()
	config := store.DefaultPrivacy()
	config.Mode = "rules"
	if _, e := c.SaveAppPrivacy(config); e != nil {
		t.Fatal(e)
	}
	if _, e := c.fileReadResult(protocol.FilePage{Text: "private"}, state, h.ID, protocol.FileParams{}, false); asError(e).Code != "REDACTION_CONFIG_CHANGED" {
		t.Fatal(e)
	}
}

func TestFileStartFailureRemovesOnlyOrphanedBackup(t *testing.T) {
	c := securityCore(t)
	r := store.FileRecord{HostID: "missing", Key: "orphan-key", Spec: protocol.FileApply{ChangeID: "orphan", Path: "/tmp/config", Mode: 0600, Size: 1, AfterSHA256: strings.Repeat("a", 64)}}
	if e := c.db.SaveFileRecord(r); e != nil {
		t.Fatal(e)
	}
	if _, e := c.startFileRecord(context.Background(), r, "missing", "", "fixture", false); e == nil {
		t.Fatal("missing connection accepted")
	}
	if _, e := c.db.FileRecord(r.Spec.ChangeID); !store.IsNotFound(e) {
		t.Fatal("orphan remains", e)
	}
	h := managedHost(t, c)
	existing := protocol.Job{ID: "existing-script", HostID: h.ID, IdempotencyKey: r.Key, State: "succeeded"}
	if _, _, e := c.db.InsertJobExecution(existing, store.ExecutionRecord{}); e != nil {
		t.Fatal(e)
	}
	if e := c.db.SaveFileRecord(r); e != nil {
		t.Fatal(e)
	}
	if _, e := c.startFileRecord(context.Background(), r, "missing", "", "fixture", false); e == nil {
		t.Fatal("conflicting submission accepted")
	}
	if _, e := c.db.FileRecord(r.Spec.ChangeID); !store.IsNotFound(e) {
		t.Fatal("conflicting orphan remains", e)
	}
}

func TestFileApplyFollowsHostPolicyAndGrant(t *testing.T) {
	saveRecord := func(t *testing.T, c *Core, hostID, connID, key, path string) store.FileRecord {
		t.Helper()
		content := []byte("value=1\n")
		rec := store.FileRecord{
			HostID:       hostID,
			ConnectionID: connID,
			Key:          key,
			Before:       []byte("value=0\n"),
			Candidate:    content,
			CreatedAt:    time.Now().UTC(),
			Spec: protocol.FileApply{
				ChangeID:     protocol.ID("change"),
				Path:         path,
				BeforeSHA256: fileHash([]byte("value=0\n")),
				AfterSHA256:  fileHash(content),
				Size:         int64(len(content)),
				Mode:         0600,
			},
		}
		if err := c.db.SaveFileRecord(rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}

	t.Run("auto host queues file changes immediately", func(t *testing.T) {
		h := startSFTPLoopbackWithExec(t, "auto", 2, nil)
		rec := saveRecord(t, h.core, h.host.ID, h.connID, "auto-file", "/tmp/auto-config")
		j, err := h.core.startFileRecord(context.Background(), rec, h.connID, "", "codex", false)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == "pending_approval" || !j.ApprovalExpiresAt.IsZero() {
			t.Fatalf("expected auto host file change to bypass approval, got state=%s expires=%v", j.State, j.ApprovalExpiresAt)
		}
	})

	t.Run("confirm host requires approval unless general temporary grant is active", func(t *testing.T) {
		h := startSFTPLoopbackWithExec(t, "confirm", 2, nil)
		// Without any grant -> pending_approval.
		rec1 := saveRecord(t, h.core, h.host.ID, h.connID, "confirm-no-grant", "/tmp/confirm-1")
		j1, err := h.core.startFileRecord(context.Background(), rec1, h.connID, "", "codex", false)
		if err != nil {
			t.Fatal(err)
		}
		if j1.State != "pending_approval" {
			t.Fatalf("expected pending_approval without grant, got %s", j1.State)
		}

		// With inspection-only grant -> still pending_approval.
		if _, err := h.core.SetInspectionGrant(h.host.ID, []string{"disk"}, 15); err != nil {
			t.Fatal(err)
		}
		rec2 := saveRecord(t, h.core, h.host.ID, h.connID, "confirm-inspect-grant", "/tmp/confirm-2")
		j2, err := h.core.startFileRecord(context.Background(), rec2, h.connID, "", "codex", false)
		if err != nil {
			t.Fatal(err)
		}
		if j2.State != "pending_approval" {
			t.Fatalf("inspection-only grant must not auto-approve file changes, got %s", j2.State)
		}

		// With general temporary approval grant -> queued with grant ID.
		grant, err := h.core.SetApprovalGrant(h.host.ID, 15)
		if err != nil {
			t.Fatal(err)
		}
		rec3 := saveRecord(t, h.core, h.host.ID, h.connID, "confirm-general-grant", "/tmp/confirm-3")
		j3, err := h.core.startFileRecord(context.Background(), rec3, h.connID, "", "codex", false)
		if err != nil {
			t.Fatal(err)
		}
		if j3.State == "pending_approval" || j3.ApprovalGrantID != grant.ID || !j3.ApprovalExpiresAt.IsZero() {
			t.Fatalf("expected general grant to bypass approval for file change, got state=%s grant=%s", j3.State, j3.ApprovalGrantID)
		}
		h.core.mu.Lock()
		allowed := h.core.grantAllows(&task{job: j3, execution: protocol.Execution{FileApply: j3.FileApply}})
		h.core.mu.Unlock()
		if !allowed {
			t.Fatal("grantAllows rejected granted file change task")
		}
	})

	t.Run("deny host rejects AI file changes", func(t *testing.T) {
		h := startSFTPLoopbackWithExec(t, "confirm", 2, nil)
		h.core.mu.Lock()
		host := h.core.hostState.hosts[h.host.ID]
		host.Policy = "deny"
		h.core.hostState.hosts[h.host.ID] = host
		h.core.mu.Unlock()
		rec := saveRecord(t, h.core, h.host.ID, h.connID, "deny-file", "/tmp/deny-config")
		if _, err := h.core.startFileRecord(context.Background(), rec, h.connID, "", "codex", false); asError(err).Code != "PERMISSION_DENIED" {
			t.Fatalf("expected PERMISSION_DENIED on deny host, got %v", err)
		}
	})
}
