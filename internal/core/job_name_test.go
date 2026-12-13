package core

import (
	"wingsh/internal/store"

	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestJobNamePreservesSubmissionDigestAndIdempotency(t *testing.T) {
	p := protocol.StartParams{ConnectionID: "conn", IdempotencyKey: "named-task", Script: "echo hi"}
	if err := normalize(&p); err != nil {
		t.Fatal(err)
	}
	want, err := submission("host", p)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "  查看系统信息  "
	if err = normalize(&p); err != nil || p.Name != "查看系统信息" {
		t.Fatalf("normalization: %+v %v", p, err)
	}
	digest, err := submission("host", p)
	if err != nil || digest != want {
		t.Fatalf("display name changed submission digest: %s %s %v", digest, want, err)
	}
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	digest, err = submission(h.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	j := protocol.Job{ID: "job_named", Name: p.Name, HostID: h.ID, IdempotencyKey: p.IdempotencyKey, SubmissionDigest: digest, State: "succeeded", CreatedAt: time.Now().UTC()}
	if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	p.Name = "重试时的新名称"
	got, err := c.Start(p, "codex")
	if err != nil || !got.Reused || got.ID != j.ID || got.Name != j.Name {
		t.Fatalf("renamed or resubmitted existing task: %+v %v", got, err)
	}
	snapshot, err := c.Snapshot()
	if err != nil || len(snapshot.Jobs) != 1 || snapshot.Jobs[0].Name != j.Name {
		t.Fatalf("stored name not available in snapshot: %+v %v", snapshot.Jobs, err)
	}
	p.Name = "bad\nname"
	if _, err = c.Start(p, "codex"); err == nil || asError(err).Code != "INVALID_ARGUMENT" {
		t.Fatalf("invalid RPC name accepted: %v", err)
	}
}
