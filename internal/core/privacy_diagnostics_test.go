package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

func TestDiagnosticResponseAggregatesHostContexts(t *testing.T) {
	c := securityCore(t)
	first, err := c.SaveHost(HostInput{ID: "alpha", Name: "alpha", Address: "alpha.example.com", User: "alice", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.SaveHost(HostInput{ID: "beta", Name: "beta", Address: "beta.example.com", User: "bob", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	// Many irrelevant hosts must neither widen the scope nor cause more scans.
	for i := 0; i < 30; i++ {
		if _, err := c.SaveHost(HostInput{Name: fmt.Sprint(i), Address: fmt.Sprintf("other%d.example.com", i), User: "other", Policy: "confirm"}); err != nil {
			t.Fatal(err)
		}
	}
	config := store.DefaultPrivacy()
	config.Mode, config.Network, config.HideHostMeta = "rules", true, true
	config.Scope, config.HostIDs = "selected", []string{first.ID, second.ID}
	config.AllowTerms = []redact.AllowTerm{
		{Category: "network", Value: "alpha.example.com", HostID: first.ID},
		{Category: "network", Value: "allowed.internal"},
	}
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	text := "alpha.example.com beta.example.com bob other0.example.com allowed.internal PASSWORD=diagnostic-secret"
	response := protocol.Response{Error: &protocol.Error{Code: "FIXTURE", Message: text, Details: map[string]any{"diagnostic": text, "host_id": second.ID, "code": "KEEP"}}}
	c.redactResponse(context.Background(), &response, protocol.Request{})
	data, _ := json.Marshal(response)
	for _, secret := range []string{first.Address, second.Address, "bob", "diagnostic-secret"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("diagnostic context leaked %q", secret)
		}
	}
	for _, public := range []string{"other0.example.com", "allowed.internal", "KEEP", "FIXTURE"} {
		if !strings.Contains(string(data), public) {
			t.Fatalf("unrelated diagnostic changed: %s", public)
		}
	}
	// Hidden metadata keeps its own host provenance after aggregation.
	c.privacyState.privacyMu.RLock()
	e, _ := c.diagnosticPrivacy()
	c.privacyState.privacyMu.RUnlock()
	safe := e.Text("bob")
	if got, _, err := c.privacyState.privacyMapper.Restore(safe, second.ID, 1024); err != nil || got != "bob" {
		t.Fatal("metadata lost source host", got, err)
	}
	if _, _, err := c.privacyState.privacyMapper.Restore(safe, first.ID, 1024); err == nil {
		t.Fatal("metadata alias gained cross-host restore")
	}
	// Canonical target matching must not assign a differently cased beta
	// hostname to alpha simply because alpha owns the combined report.
	safeAddress := e.Text("BETA.EXAMPLE.COM")
	if got, _, err := c.privacyState.privacyMapper.Restore(safeAddress, second.ID, 1024); err != nil || got != "BETA.EXAMPLE.COM" {
		t.Fatal("canonical target lost source host", got, err)
	}
	if _, _, err := c.privacyState.privacyMapper.Restore(safeAddress, first.ID, 1024); err == nil {
		t.Fatal("canonical target alias gained cross-host restore")
	}
	// Status projection keeps capability/version fields and applies the same union.
	status := protocol.Response{OK: true, Data: map[string]any{"storage_error": text, "sleep_error": text, "prune_error": text, "version": "KEEP", "ready": true}}
	c.redactResponse(context.Background(), &status, protocol.Request{})
	data, _ = json.Marshal(status)
	if strings.Contains(string(data), second.Address) || !strings.Contains(string(data), "KEEP") {
		t.Fatal("status projection", string(data))
	}
	emptyStatus := protocol.Response{OK: true, Data: map[string]any{"storage_error": "", "sleep_error": "", "prune_error": "", "ready": true}}
	c.redactResponse(context.Background(), &emptyStatus, protocol.Request{})
	if emptyStatus.Redacted {
		t.Fatal("empty status diagnostics were marked as redacted")
	}
}

func TestDiagnosticExceptionsRequireEveryProtectedHost(t *testing.T) {
	config := redact.DefaultConfig()
	config.Mode = "rules"
	config.AllowTerms = []redact.AllowTerm{{Value: "shared.internal", Category: "network", HostID: "a"}, {Value: "SHARED.INTERNAL.", Category: "network", HostID: "b"}}
	e := redact.New(config, nil).WithHostContexts([]redact.HostContext{{HostID: "a"}, {HostID: "b"}})
	if got := e.Text("shared.internal"); got != "shared.internal" {
		t.Fatal("equivalent exceptions lost", got)
	}
	config.AllowTerms = config.AllowTerms[:1]
	e = redact.New(config, nil).WithHostContexts([]redact.HostContext{{HostID: "a"}, {HostID: "b"}})
	if got := e.Text("shared.internal"); got == "shared.internal" {
		t.Fatal("one host exception bypassed another host")
	}
}

func BenchmarkDiagnosticResponse(b *testing.B) {
	for _, count := range []int{1, 100} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			config := store.DefaultPrivacy()
			config.Mode = "rules"
			config.Network = true
			config.HideHostMeta = true
			c := &Core{ctx: context.Background(), hostState: hostRuntime{hosts: map[string]protocol.Host{}}, privacyState: privacyRuntime{privacy: config, privacyMapper: redact.NewMapper()}}
			for i := range count {
				id := fmt.Sprint(i)
				c.hostState.hosts[id] = protocol.Host{ID: id, Address: fmt.Sprintf("host%d.example.com", i), User: fmt.Sprintf("user%d", i), SSHSettings: protocol.SSHSettings{PrivateKeyPath: fmt.Sprintf("/keys/host%d", i)}}
			}
			message := strings.Repeat("2026-12-04 status:200 server healthy\n", 500) + "PASSWORD=benchmark-secret"
			// Warm the shared detector before measuring per-response work.
			warm := protocol.Response{Error: protocol.Fail("FIXTURE", message)}
			c.redactResponse(context.Background(), &warm, protocol.Request{})
			b.SetBytes(int64(len(message)))
			b.ReportAllocs()
			for b.Loop() {
				r := protocol.Response{Error: protocol.Fail("FIXTURE", message)}
				c.redactResponse(context.Background(), &r, protocol.Request{})
			}
		})
	}
}
