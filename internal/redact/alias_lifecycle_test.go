package redact

import (
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestRetiredAliasesKeepCommittedEchoProtection(t *testing.T) {
	for _, reason := range []string{"ttl", "lru"} {
		t.Run(reason, func(t *testing.T) {
			now := time.Now()
			m := &Mapper{Limit: 2, now: func() time.Time { return now }}
			const secret = "fixture-echo-4729"
			alias := m.alias("SECRET", secret, "source", false)
			use := m.BeginUse()
			if !use.Pin(alias) {
				t.Fatal("cannot pin live input")
			}
			if got, _, err := m.Restore(alias, "source", 4096); err != nil || got != secret {
				t.Fatal("restore", err)
			}
			m.Alias("IP", "10.1.1.1")
			m.Alias("IP", "10.1.1.2")
			if got, _, err := m.Restore(alias, "source", 4096); err != nil || got != secret {
				t.Fatal("in-flight input evicted", err)
			}
			m.CommitRestores([]string{alias})
			use.Close()
			use.Close()
			if reason == "ttl" {
				m.SetIdleTTL(time.Hour)
				now = now.Add(2 * time.Hour)
				m.PruneExpired()
			} else {
				m.Alias("IP", "10.1.1.3")
				m.Alias("IP", "10.1.1.4")
			}
			if _, _, err := m.Restore(alias, "source", 4096); err == nil {
				t.Fatal("old alias remained executable")
			}
			e := New(ruleConfig(), m)
			e.HostID = "other"
			safe := e.Text("echo: " + secret)
			if strings.Contains(safe, secret) || !HasAlias(safe) {
				t.Fatalf("echo evidence lost: %q", safe)
			}
			if _, _, err := m.Restore(safe, "other", 4096); err == nil {
				t.Fatal("echo granted cross-host restoration")
			}
			if got, _, err := m.Restore(safe, "source", 4096); err != nil || got != "echo: "+secret {
				t.Fatal("source permission lost", err)
			}
			entries, limit, used, budget := m.Stats()
			if entries > limit || len(m.values) > limit || used > budget {
				t.Fatal("unbounded guard retention")
			}
		})
	}
}

func TestResponseAliasesRemainValidAtCapacity(t *testing.T) {
	for _, channel := range []string{"text", "file", "screen", "stream"} {
		t.Run(channel, func(t *testing.T) {
			m := &Mapper{Limit: 2}
			e := New(ruleConfig(), m)
			const input = "TOKEN=fixture-first-4729\nTOKEN=fixture-second-4729\nTOKEN=fixture-third-4729\n"
			var safe string
			var err error
			switch channel {
			case "text":
				safe = e.Text(input)
			case "file":
				safe, err = e.FilterFile(t.Context(), input)
			case "screen":
				var screen protocol.TerminalScreen
				screen, err = e.FilterScreen(t.Context(), protocol.TerminalScreen{Lines: strings.Split(input, "\n")})
				safe = strings.Join(screen.Lines, "\n")
			case "stream":
				s := NewStream(e)
				err = s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true)
				if err == nil {
					var page protocol.OutputPage
					page, err = s.Page(0, 1)
					for _, event := range page.Events {
						safe += event.Text
					}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			tokens := aliasPattern.FindAllString(safe, -1)
			if len(tokens) != 2 || !strings.Contains(safe, AliasCapacity) || strings.Contains(safe, "fixture-") {
				t.Fatalf("unexpected bounded response: %q", safe)
			}
			for _, token := range tokens {
				if _, _, err := m.Restore(token, "", 4096); err != nil {
					t.Fatal("response contains unusable alias", err)
				}
			}
			if m.Alias("IP", "10.9.9.9") == AliasCapacity {
				t.Fatal("response scope leaked pins")
			}
		})
	}
}

func TestProtectedEvidenceBudgetFailsClosed(t *testing.T) {
	m := &Mapper{Limit: 2}
	e := New(ruleConfig(), m)
	for _, value := range []string{"fixture-retained-4729", "fixture-retained-8291"} {
		_, report := e.TextWithReport("TOKEN=" + value)
		m.CommitDetections(report)
	}
	if safe := e.Text("TOKEN=fixture-extra-9912"); !strings.Contains(safe, AliasCapacity) || strings.Contains(safe, "fixture-extra") {
		t.Fatalf("capacity must be explicit: %q", safe)
	}
	for _, value := range []string{"fixture-retained-4729", "fixture-retained-8291"} {
		if strings.Contains(e.Text("echo: "+value), value) {
			t.Fatal("capacity evicted protection evidence")
		}
	}
	entries, limit, used, budget := m.Stats()
	if entries > limit || len(m.values) > limit || used > budget {
		t.Fatal("guard retention exceeded budget")
	}
}

func TestAliasUseProtectsUntilCloseAndCacheHitsRefreshTTL(t *testing.T) {
	now := time.Now()
	m := &Mapper{Limit: 1, IdleTTL: time.Hour, now: func() time.Time { return now }}
	token := m.Alias("IP", "10.1.1.1")
	now = now.Add(50 * time.Minute)
	use := m.BeginUse()
	if !use.Pin(token) {
		t.Fatal("cache hit rejected")
	}
	use.Close()
	now = now.Add(50 * time.Minute)
	if m.PruneExpired() != 0 {
		t.Fatal("cache hit failed to refresh TTL")
	}
	use = m.BeginUse()
	if !use.Pin(token) {
		t.Fatal("cannot pin input")
	}
	now = now.Add(2 * time.Hour)
	if m.PruneExpired() != 0 || m.Alias("IP", "10.1.1.2") != AliasCapacity {
		t.Fatal("pinned response was retired")
	}
	use.Close()
	if m.PruneExpired() != 1 {
		t.Fatal("lease was not released")
	}
}

func TestAliasLeaseSurvivesConcurrentEviction(t *testing.T) {
	m := &Mapper{Limit: 2}
	token := m.Alias("SECRET", "fixture-concurrent-4729")
	use := m.BeginUse()
	defer use.Close()
	if !use.Pin(token) {
		t.Fatal("pin failed")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			m.Alias("IP", "10.1.1.1")
			m.Alias("IP", "10.1.1.2")
			m.SetIdleTTL(time.Nanosecond)
			m.PruneExpired()
		}
	}()
	for range 100 {
		if got, _, err := m.Restore(token, "", 4096); err != nil || got != "fixture-concurrent-4729" {
			t.Error("pinned alias was evicted", err)
			break
		}
	}
	<-done
}
