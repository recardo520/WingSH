package core

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

func TestPulseWaitsForCancelledSampleAndReleasesAdmission(t *testing.T) {
	c := securityCore(t)
	host := managedHost(t, c)
	previousCtx, stopPrevious := context.WithCancel(t.Context())
	stopPrevious()
	previous := &pulseSample{ctx: previousCtx, done: make(chan struct{})}
	remote := &sshconn.Connection{Host: host, Platform: "unsupported-fixture"}
	c.mu.Lock()
	c.connectionState.connections["pulse-fixture"] = &liveConnection{view: protocol.Connection{ID: "pulse-fixture", HostID: host.ID, State: "ready"}, conn: remote}
	c.hostState.pulseHosts = map[string]*pulseSample{host.ID: previous}
	c.mu.Unlock()
	t.Cleanup(func() { c.mu.Lock(); delete(c.connectionState.connections, "pulse-fixture"); c.mu.Unlock() })
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Pulse(ctx, protocol.PulseParams{ConnectionID: "pulse-fixture"}, true); done <- err }()
	select {
	case err := <-done:
		t.Fatal("new query did not wait for cancelled sample teardown", err)
	case <-time.After(20 * time.Millisecond):
	}
	c.mu.Lock()
	delete(c.hostState.pulseHosts, host.ID)
	close(previous.done)
	c.mu.Unlock()
	if err := <-done; err != nil {
		t.Fatal("new query failed after cancelled sample teardown", err)
	}
	c.mu.Lock()
	remaining := len(c.hostState.pulseHosts)
	c.mu.Unlock()
	if remaining != 0 {
		t.Fatal("completed query leaked host admission")
	}
	if _, err := c.Pulse(previousCtx, protocol.PulseParams{ConnectionID: "pulse-fixture"}, true); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled query continued sampling", err)
	}
}

func TestInspectionCannotCarryShellAndGrantCannotAuthorizeScripts(t *testing.T) {
	for _, p := range []protocol.StartParams{
		{Inspection: &protocol.InspectSpec{Kind: "disk"}, Script: "rm -rf /"},
		{Inspection: &protocol.InspectSpec{Kind: "disk"}, Env: map[string]string{"PATH": "/tmp"}},
		{Inspection: &protocol.InspectSpec{Kind: "disk"}, Mode: "invalid"},
	} {
		if err := normalizeInspectionStart(&p); err == nil {
			t.Fatal("unsafe inspection", p)
		}
	}
	for _, mode := range []string{"", "exec"} {
		spec := protocol.InspectSpec{Kind: "disk"}
		p := protocol.StartParams{Inspection: &spec, Mode: mode}
		canonical, err := protocol.InspectScript(spec)
		if err != nil {
			t.Fatal(err)
		}
		if err := normalizeInspectionStart(&p); err != nil || p.Script != canonical || p.Mode != mode {
			t.Fatal("inspection normalization changed the mode or template", p, err)
		}
	}
	c := securityCore(t)
	h := managedHost(t, c)
	grant, err := c.SetInspectionGrant(h.ID, []string{"disk"}, 15)
	if err != nil {
		t.Fatal(err)
	}
	if inspectionGrantAllows(grant, nil) || inspectionGrantAllows(grant, &protocol.InspectSpec{Kind: "logs"}) {
		t.Fatal("inspection grant widened")
	}
	if !inspectionGrantAllows(grant, &protocol.InspectSpec{Kind: "disk"}) {
		t.Fatal("allowed capability denied")
	}
	task := &task{job: protocol.Job{HostID: h.ID, InspectionAuto: true}, execution: protocol.Execution{Inspection: &protocol.InspectSpec{Kind: "disk"}}}
	c.mu.Lock()
	current := c.hostState.hosts[h.ID]
	current.InspectAllow = []string{"disk"}
	c.hostState.hosts[h.ID] = current
	if !c.grantAllows(task) {
		t.Fatal("allow missing")
	}
	current.InspectAllow = nil
	c.hostState.hosts[h.ID] = current
	if c.grantAllows(task) {
		t.Fatal("revocation bypass")
	}
	c.mu.Unlock()
}

func TestPulseRevalidatesPermissionsAndPrivacyBeforeReturn(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.mu.Lock()
	v := c.hostState.hosts[h.ID]
	v.InspectAllow = []string{"pulse"}
	c.hostState.hosts[h.ID] = v
	c.mu.Unlock()
	state := c.snapshotPrivacy(h.ID)
	page := protocol.Pulse{HostID: h.ID, State: "skipped", Message: "private error"}
	if _, err := c.pulseResult(page, state, protocol.PulseParams{}, false); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	v.InspectAllow = nil
	c.hostState.hosts[h.ID] = v
	c.mu.Unlock()
	if _, err := c.pulseResult(page, state, protocol.PulseParams{}, false); asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("revoked skipped sample escaped", err)
	}
	c.mu.Lock()
	v.InspectAllow = []string{"pulse"}
	c.hostState.hosts[h.ID] = v
	c.mu.Unlock()
	config := store.DefaultPrivacy()
	config.Mode = "rules"
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	if _, err := c.pulseResult(page, state, protocol.PulseParams{}, false); asError(err).Code != "REDACTION_CONFIG_CHANGED" {
		t.Fatal("stale plaintext sample escaped", err)
	}
	if _, err := c.pulseResult(page, state, protocol.PulseParams{}, true); err != nil {
		t.Fatal("GUI sample denied", err)
	}
}

func TestInspectionAutoPermissionFollowsHostPolicy(t *testing.T) {
	for _, policy := range []string{"auto", "confirm", "deny", ""} {
		for _, production := range []bool{false, true} {
			for _, allow := range [][]string{nil, {"disk"}, protocol.InspectKinds} {
				host := protocol.Host{Policy: policy, Production: production, InspectAllow: allow}
				for _, kind := range protocol.InspectKinds {
					want := policy == "auto" || policy == "confirm" && slices.Contains(allow, kind)
					if got := inspectAutoAllowed(host, kind); got != want {
						t.Fatalf("policy=%q production=%v allow=%v kind=%s: got %v, want %v", policy, production, allow, kind, got, want)
					}
				}
			}
		}
	}
}

func TestInspectionAdmissionFollowsHostPolicy(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "auto", 2, func(command string, ch ssh.Channel) uint32 {
		if strings.Contains(command, "systemd-run") {
			return 127
		}
		_, _ = io.Copy(io.Discard, ch)
		_, _ = io.WriteString(ch, "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/test 1000 100 900 10% /\n")
		return 0
	})
	empty := []string{}
	setPolicy := func(policy string, allow []string) {
		t.Helper()
		_, err := h.core.SaveHost(HostInput{
			ID: h.host.ID, Name: h.host.Name, Address: h.host.Address,
			Port: h.host.Port, User: h.host.User, Policy: policy, InspectAllow: &allow,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	start := func(key string, spec protocol.InspectSpec) (protocol.Job, error) {
		return h.core.Start(protocol.StartParams{
			ConnectionID: h.connID, IdempotencyKey: key, Inspection: &spec,
		}, "codex")
	}
	pulseAllowed := func() bool {
		h.core.mu.Lock()
		defer h.core.mu.Unlock()
		return h.core.inspectAllowed(h.host.ID, "pulse", false)
	}

	// An existing auto host needs no whitelist repair or configuration resave.
	setPolicy("auto", empty)
	for _, spec := range []protocol.InspectSpec{{Kind: "disk"}, {Kind: "logs", Unit: "sshd"}} {
		job, err := start("auto-"+spec.Kind, spec)
		if err != nil || job.State == "pending_approval" || !job.InspectionAuto || !job.ApprovalExpiresAt.IsZero() {
			t.Fatalf("auto inspection required approval: %+v %v", job, err)
		}
		if done := waitJob(t, h.core, job.ID); done.State != "succeeded" {
			t.Fatalf("auto inspection did not execute: %+v", done)
		}
	}
	if !pulseAllowed() {
		t.Fatal("auto policy blocked pulse without a whitelist")
	}

	setPolicy("confirm", []string{"disk"})
	job, err := start("confirm-disk", protocol.InspectSpec{Kind: "disk"})
	if err != nil || job.State == "pending_approval" || !job.InspectionAuto {
		t.Fatalf("selected confirm inspection required approval: %+v %v", job, err)
	}
	if done := waitJob(t, h.core, job.ID); done.State != "succeeded" {
		t.Fatalf("selected confirm inspection did not execute: %+v", done)
	}
	job, err = start("confirm-logs", protocol.InspectSpec{Kind: "logs", Unit: "sshd"})
	if err != nil || job.State != "pending_approval" {
		t.Fatalf("unselected confirm inspection bypassed approval: %+v %v", job, err)
	}
	if pulseAllowed() {
		t.Fatal("confirm policy allowed unselected pulse")
	}

	// Execution revalidates both removed capabilities and a revoked host policy.
	inspection := &task{
		job:       protocol.Job{HostID: h.host.ID, InspectionAuto: true},
		execution: protocol.Execution{Inspection: &protocol.InspectSpec{Kind: "disk"}},
	}
	for _, policy := range []string{"confirm", "deny"} {
		setPolicy(policy, empty)
		h.core.mu.Lock()
		allowed := h.core.grantAllows(inspection)
		h.core.mu.Unlock()
		if allowed || pulseAllowed() {
			t.Fatalf("%s policy did not revoke inspection permission", policy)
		}
	}
	if _, err := start("denied-disk", protocol.InspectSpec{Kind: "disk"}); asError(err).Code != "PERMISSION_DENIED" {
		t.Fatalf("deny policy accepted inspection: %v", err)
	}
}
