package core

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

var lifecycleAlias = regexp.MustCompile(`sx-(?:ip4p|ip4u|ip6p|ip6u|host|sec|meta|email|phone|id|card|person|addr|date|acct|url|term)-[a-z2-7]{12}`)

func TestOutputCachesRebuildRetiredAliases(t *testing.T) {
	for _, location := range []string{"live", "history"} {
		for _, reason := range []string{"ttl", "lru"} {
			t.Run(location+"/"+reason, func(t *testing.T) {
				c := securityCore(t)
				h := managedHost(t, c)
				enablePrivacy(t, c, h, false)
				c.privacyState.privacyMapper.Limit = 3
				texts := []string{"header\n", "TOKEN=fixture-cache-4729\n"}
				var worker *task
				if location == "history" {
					worker = recordedTask(t, c, h, texts)
				} else {
					worker = privateTask(t, c, h)
					for _, text := range texts {
						c.appendOutput(worker, "stdout", []byte(text))
					}
				}
				read := func() protocol.OutputPage {
					t.Helper()
					r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: worker.job.ID, After: 1})
					if !r.OK {
						t.Fatalf("read failed: %+v", r.Error)
					}
					page := r.Data.(protocol.OutputPage)
					if page.NextAfter != 2 || len(page.Events) != 1 || strings.Contains(outputText(page), "fixture-cache") {
						t.Fatalf("invalid page/cursor: %+v", page)
					}
					return page
				}
				first := read()
				tokens := lifecycleAlias.FindAllString(outputText(first), -1)
				if len(tokens) != 1 {
					t.Fatalf("expected alias: %+v", first)
				}
				if reason == "ttl" {
					c.privacyState.privacyMapper.SetIdleTTL(time.Nanosecond)
					c.privacyState.privacyMapper.SetIdleTTL(0)
				} else {
					for _, ip := range []string{"10.9.9.1", "10.9.9.2", "10.9.9.3", "10.9.9.4"} {
						c.privacyState.privacyMapper.Alias("IP", ip)
					}
				}
				if _, _, err := c.privacyState.privacyMapper.Restore(tokens[0], h.ID, 4096); err == nil {
					t.Fatal("test did not retire cached alias")
				}
				second := read()
				fresh := lifecycleAlias.FindAllString(outputText(second), -1)
				if len(fresh) != 1 || fresh[0] == tokens[0] {
					t.Fatalf("stale cache returned: %+v", second)
				}
				if restored, _, err := c.privacyState.privacyMapper.Restore(fresh[0], h.ID, 4096); err != nil || restored != "fixture-cache-4729" {
					t.Fatal("regenerated alias not usable", err)
				}
				third := read()
				if outputText(third) != outputText(second) {
					t.Fatal("cache hit changed live aliases")
				}
			})
		}
	}
}

func TestRPCSharesAliasLeaseAcrossMetadataItems(t *testing.T) {
	c := securityCore(t)
	for i, ip := range []string{"10.90.1.1", "10.90.1.2", "10.90.1.3"} {
		if _, err := c.SaveHost(HostInput{Name: strings.Repeat("h", i+1), Address: ip, User: "root", Policy: "confirm"}); err != nil {
			t.Fatal(err)
		}
	}
	config := store.DefaultPrivacy()
	config.Mode, config.Network, config.HideHostMeta = "rules", true, false
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	c.privacyState.privacyMapper.Limit = 1
	r := rpcPrivacy(c, "hosts.list", protocol.ListParams{})
	if !r.OK {
		t.Fatal(r.Error)
	}
	hosts := r.Data.(protocol.Page[protocol.Host])
	aliases, masked := 0, 0
	for _, h := range hosts.Items {
		switch {
		case h.Address == redact.AliasCapacity:
			masked++
		case redact.HasAlias(h.Address):
			aliases++
			if _, _, err := c.privacyState.privacyMapper.Restore(h.Address, h.ID, 4096); err != nil {
				t.Fatal("later metadata invalidated earlier alias", err)
			}
		default:
			t.Fatalf("address not protected: %q", h.Address)
		}
	}
	if aliases != 1 || masked != 2 {
		t.Fatalf("unexpected bounded metadata: aliases=%d masked=%d", aliases, masked)
	}
	c.privacyState.privacyMapper.SetIdleTTL(time.Nanosecond)
	if active, _, _, _ := c.privacyState.privacyMapper.Stats(); active != 0 {
		t.Fatal("RPC alias lease leaked")
	}
}

type aliasLifecycleInput struct{ write func([]byte) (int, error) }

func (w *aliasLifecycleInput) Write(p []byte) (int, error) { return w.write(p) }
func (w *aliasLifecycleInput) Close() error                { return nil }

func TestTerminalRestoreKeepsEvidenceBeforeWriteAndAfterExpiration(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "terminal", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, h, false)
	engine := c.snapshotPrivacy(h.ID).engine
	const secret = "fixture-write-4729"
	token := strings.TrimPrefix(engine.Text("TOKEN="+secret), "TOKEN=")
	term := &liveTerminal{view: protocol.TerminalView{ID: "alias-lifecycle", HostID: h.ID, InputOwner: "ai", InputLease: "lease", State: "ready"}, cancel: func() {}}
	term.stdin = &aliasLifecycleInput{write: func(data []byte) (int, error) {
		if string(data) != "echo "+secret+"\n" {
			t.Fatalf("wrong restored input: %q", data)
		}
		c.privacyState.privacyMapper.SetIdleTTL(time.Nanosecond)
		if _, _, err := c.privacyState.privacyMapper.Restore(token, h.ID, 4096); err != nil {
			t.Fatal("input lease released before write", err)
		}
		if strings.Contains(engine.Text("echo: "+secret), secret) {
			t.Fatal("echo protection not installed before remote write")
		}
		return len(data), nil
	}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{term.view.ID: term}
	c.mu.Unlock()
	if _, err := c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte("echo " + token + "\n")}, false); err != nil {
		t.Fatal(err)
	}
	c.privacyState.privacyMapper.PruneExpired()
	c.privacyState.privacyMapper.SetIdleTTL(0)
	if _, _, err := c.privacyState.privacyMapper.Restore(token, h.ID, 4096); err == nil {
		t.Fatal("input lease leaked after write")
	}
	if strings.Contains(engine.Text("late echo: "+secret), secret) {
		t.Fatal("late echo escaped after TTL")
	}
}
