package core

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

func TestChangingTargetClearsLocalCredentialsAtomically(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	in := HostInput{ID: h.ID, Name: h.Name, Address: "new-target.invalid", User: h.User, Policy: h.Policy}
	if err := c.StoreAuthenticationSecret(h.ID, "old-secret", true); err != nil {
		t.Fatal(err)
	}
	missingWorkspaces := []string{"workspace-does-not-exist"}
	in.WorkspaceIDs = &missingWorkspaces
	if _, err := c.SaveHost(in); err == nil {
		t.Fatal("target changed despite invalid workspace")
	}
	stored, err := c.db.Host(h.ID)
	if err != nil || stored.Address != h.Address || c.hostState.hosts[h.ID].Address != h.Address {
		t.Fatal("failed target change published", err)
	}
	secret, err := c.db.HostSecret(h.ID)
	if err != nil || secret != "old-secret" || c.hostState.passwords[h.ID] != secret || !c.hostState.secretSaved[h.ID] || stored.CredentialStatus != "saved" {
		t.Fatal("failed host save lost credentials", err)
	}
	in.WorkspaceIDs = nil
	got, err := c.SaveHost(in)
	if err != nil || got.Address != in.Address || c.hostState.passwords[h.ID] != "" || c.hostState.secretSaved[h.ID] {
		t.Fatal("target change did not clear old credentials", got, err)
	}
	if _, err := c.db.HostSecret(h.ID); !errors.Is(err, store.ErrCredentialNotFound) {
		t.Fatal("successful target edit kept old secret", err)
	}
}

func TestPrivacyScopeIsAppliedToSharedEngine(t *testing.T) {
	c := securityCore(t)
	a, b := managedHost(t, c), managedHost(t, c)
	enablePrivacy(t, c, a, false)
	for _, id := range []string{a.ID, b.ID} {
		state := c.snapshotPrivacy(id)
		enabled := id == a.ID
		if state.config.Enabled() != enabled || state.engine.Config.Enabled() != enabled {
			t.Fatal("scope overwritten by shared engine", id)
		}
		got := state.engine.Host(protocol.Host{Name: "fixture-private-term"}).Name
		if (got != "fixture-private-term") != enabled {
			t.Fatal("unselected host unexpectedly redacted", id, got)
		}
	}
}

func TestInspectionRestoresUnitBeforeFreezingExecution(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	p := store.DefaultPrivacy()
	p.Mode = "rules"
	p.CustomTerms = []string{"private-api.service"}
	if _, err := c.SaveAppPrivacy(p); err != nil {
		t.Fatal(err)
	}
	unit := c.snapshotPrivacy(h.ID).engine.Text("private-api.service")
	request := protocol.StartParams{ConnectionID: restoreConnection(t, c, h), IdempotencyKey: "inspect-alias", Inspection: &protocol.InspectSpec{Kind: "service", Unit: unit}}
	job, err := c.Start(request, "fixture")
	if err != nil {
		t.Fatal("unit alias rejected", err)
	}
	details, err := c.Details(job.ID)
	expected, _ := sshconn.InspectionScript("linux/amd64", protocol.InspectSpec{Kind: "service", Unit: "private-api.service"})
	if err != nil || details.Script != expected || details.Execution.Inspection == nil || details.Execution.Inspection.Unit != "private-api.service" || details.RestoredAliases != 1 {
		t.Fatal("inspection execution disagrees with script", details, err)
	}
	stored, err := c.db.Job(job.ID)
	body, marshalErr := json.Marshal(stored)
	if err != nil || marshalErr != nil || strings.Contains(string(body), "private-api.service") {
		t.Fatal("restored inspection unit leaked into unencrypted job metadata", err, marshalErr)
	}
	again, err := c.Start(request, "fixture")
	if err != nil || !again.Reused || again.ID != job.ID {
		t.Fatal("inspection idempotency changed", again, err)
	}
}

func TestResolveUnresolvedJobUnblocksHistoryAndHostDeletion(t *testing.T) {
	c := securityCore(t)
	c.hostState.deleteSecret = func(string) error { return nil }
	h := managedHost(t, c)
	now := time.Now().UTC()
	j := protocol.Job{
		ID:               protocol.ID("job"),
		HostID:           h.ID,
		IdempotencyKey:   "unknown-resolve-key",
		SubmissionDigest: "sha256:sub",
		ExecutionDigest:  "sha256:exec",
		Mode:             "exec",
		State:            "unknown",
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	// Before manual resolution, both history purge and host deletion must be rejected.
	if err := c.ChangeHistory(j.ID, true, false); err == nil {
		t.Fatal("archived unresolved unknown job")
	}
	if err := c.DeleteHost(h.ID); err == nil {
		t.Fatal("deleted host with unresolved unknown job")
	}
	resolved, err := c.ResolveUnresolvedJob(j.ID, "测试主机已销毁，人工确认结项")
	if err != nil {
		t.Fatal(err)
	}
	if resolved.State != "unknown" || !resolved.ResolvedManually || resolved.ResolvedAt == nil || resolved.ResolutionNote != "测试主机已销毁，人工确认结项" {
		t.Fatalf("unexpected resolved job: %+v", resolved)
	}
	// Archiving and host deletion now succeed while preserving truthful unknown state.
	if err := c.ChangeHistory(j.ID, true, false); err != nil {
		t.Fatalf("archive after manual resolve failed: %v", err)
	}
	if err := c.DeleteHost(h.ID); err != nil {
		t.Fatalf("delete host after manual resolve failed: %v", err)
	}
}
