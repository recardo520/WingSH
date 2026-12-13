package redact

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"wingsh/internal/protocol"
)

func TestCompactAliasTypesAndLifetime(t *testing.T) {
	m := NewMapper()
	for _, sample := range []struct{ kind, value, prefix string }{
		{"SECRET", "fixture-password", "sec"},
		{"HOST", "fixture-login", "meta"},
		{"DOMAIN", "db.internal", "host"},
		{"IP", "10.0.0.1", "ip4p"},
		{"IP", "203.0.113.8", "ip4u"},
		{"IP", "fd00::1", "ip6p"},
		{"IP", "2001:db8::1", "ip6u"},
		{"ADDRESS", "fixture address", "addr"},
		{"CUSTOM", "fixture-project", "term"},
	} {
		token := m.alias(sample.kind, sample.value, "source", true)
		if !strings.HasPrefix(token, AliasPrefix+sample.prefix+"-") || len(token) != len(AliasPrefix)+len(sample.prefix)+1+aliasIDLength || len(token) > MaxAliasBytes || !shellLiteral(token) {
			t.Fatalf("invalid compact %s alias: %q", sample.kind, token)
		}
		if got := m.alias(sample.kind, sample.value, "source", true); got != token {
			t.Fatal("live alias changed", token, got)
		}
		if got, n, err := m.Restore(token, "source", 4096); err != nil || n != 1 || got != sample.value {
			t.Fatal("compact alias did not restore", got, n, err)
		}
		if _, _, err := NewMapper().Restore(token, "source", 4096); asErrorCode(err) != "REDACTION_ALIAS_EXPIRED" {
			t.Fatal("alias was accepted after mapper reset", err)
		}
	}
	for _, text := range []string{"host-prod", "sec-web", "logs-host-prod", "ops-team", "postgres-password", "s-client"} {
		if HasAlias(text) {
			t.Fatalf("ordinary name treated as an alias: %q", text)
		}
		if got, _, err := m.Restore(text, "source", 4096); err != nil || got != text {
			t.Fatal("ordinary name did not pass through", text, got, err)
		}
	}
	retired := "sdxv1-secret-12345678-1234567890abcdef12345678"
	if !HasAlias(retired) {
		t.Fatal("retired alias bypassed input validation")
	}
	if _, _, err := m.Restore(retired, "source", 4096); asErrorCode(err) != "REDACTION_ALIAS_EXPIRED" {
		t.Fatal("retired wire token reached executable input", err)
	}
	if got := New(ruleConfig(), m).Text(retired); got != retired {
		t.Fatal("retired token was partially redacted", got)
	}
}

func asErrorCode(err error) string {
	if err == nil {
		return ""
	}
	return protocol.AsError(err).Code
}

func TestHostMetadataCategoryKeepsItsProtection(t *testing.T) {
	config := ruleConfig()
	config.HideHostMeta = true
	e := New(config, nil).WithHost(protocol.Host{User: "ubuntu"})
	e.HostID = "source"
	out, report := e.TextWithReport("User ubuntu may run the following commands on localhost:")
	if len(report.Hits) != 1 || report.Hits[0].Category != "host" || !strings.Contains(out, AliasPrefix+"meta-") {
		t.Fatal("host identity was classified as a credential", out, report)
	}
	if _, _, err := e.Map.RestoreFor(out, "other-host", 4096, config); err == nil {
		t.Fatal("metadata category change widened source permissions")
	}
	config.HideHostMeta = false
	if _, _, err := e.Map.RestoreFor(out, "source", 4096, config); err == nil {
		t.Fatal("disabled host protection still allowed restoration")
	}
}

func TestAliasANSIBoundaries(t *testing.T) {
	alias := "sx-sec-pk7cuiiujpan"
	for _, tc := range []struct {
		prefix string
		want   bool
	}{
		{"\x1b[31m", true},
		{"password=\x1b[31m", true},
		{"word\x1b[31m", false},
		{"word\x1b[0m\x1b[31m", false},
		{"word\x1b[31m ", true},
	} {
		s := tc.prefix + alias + "\x1b[0m"
		if got := aliasBoundary(s, len(tc.prefix), len(tc.prefix)+len(alias)); got != tc.want {
			t.Errorf("ANSI prefix %q: boundary=%v, want %v", tc.prefix, got, tc.want)
		}
	}
}

func TestAliasRoundTripScopeBoundariesAndIdempotentFilter(t *testing.T) {
	m := &Mapper{}
	a := New(ruleConfig(), m)
	a.HostID = "host-a"
	b := New(ruleConfig(), m)
	b.HostID = "host-b"
	for _, raw := range []string{"10.12.34.56:5432", "PASSWORD=fixture-password", "postgres://user:fixture-password@db.internal/db", "Authorization: Bearer fixture-token", "-----BEGIN PRIVATE KEY-----\nfixture-body\n-----END PRIVATE KEY-----"} {
		masked := a.Text(raw)
		if masked == raw || a.Text(masked) != masked {
			t.Fatalf("non-idempotent projection: %q -> %q -> %q", raw, masked, a.Text(masked))
		}
		restored, count, err := m.Restore(masked, "host-a", 1<<20)
		if err != nil || count == 0 || restored != raw {
			t.Fatalf("round trip: %q => %q => %q (%v)", raw, masked, restored, err)
		}
	}
	alias := a.Text("10.44.55.66")
	if b.Text("10.44.55.66") != alias {
		t.Fatal("cross-host mapping differs")
	}
	if got, _, err := m.Restore(alias, "host-b", 100); err != nil || got != "10.44.55.66" {
		t.Fatal(got, err)
	}
	// A later secret observation tightens provenance without changing the alias.
	if a.Text("PASSWORD=10.44.55.66") != "PASSWORD="+alias {
		t.Fatal("same-value alias changed")
	}
	if _, _, err := m.Restore(alias, "host-b", 100); err == nil {
		t.Fatal("network-first secret bypassed source binding")
	}
	for _, bad := range []string{alias + "-prod", "x" + alias, AliasPrefix + "sec-00000000-000000000000000000000000", AliasCapacity} {
		if _, _, err := m.Restore(bad, "host-a", 100); err == nil {
			t.Fatalf("invalid alias accepted: %q", bad)
		}
	}
	if _, _, err := (&Mapper{}).Restore(alias, "host-a", 100); err == nil {
		t.Fatal("alias survived process restart")
	}
}
func TestRestoreExpansionBudgetAndNoRecursion(t *testing.T) {
	m := &Mapper{}
	alias := m.Alias("SECRET", strings.Repeat("k", 4096))
	if _, _, err := m.Restore(strings.Repeat(alias+" ", 10000), "", 4096); err == nil {
		t.Fatal("unbounded expansion")
	}
	second := m.Alias("SECRET", "literal "+alias)
	got, n, err := m.Restore(second, "", 1000)
	if err != nil || n != 1 || got != "literal "+alias {
		t.Fatal("recursive expansion", n, err)
	}
}

func TestRestoreLiteralAliasPrefix(t *testing.T) {
	m := &Mapper{}
	alias := m.alias("SECRET", "fixture-safe-password", "host-a", true)
	for _, input := range []string{
		AliasPrefix,
		`printf '%s\n' 'sx-'`,
		`text.startswith("sx-")`,
		`pattern = r'sx-(?:sec|host)-'`,
		"sx- sx-\n",
	} {
		if HasAlias(input) || HasPlaceholder(input) {
			t.Fatalf("literal prefix requires alias authorization: %q", input)
		}
		for _, shell := range []bool{false, true} {
			got, err := m.RestoreWithReport(input, "host-a", len(input), ruleConfig(), shell)
			if err != nil || got.Text != input || got.Count != 0 || len(got.Aliases) != 0 {
				t.Fatalf("literal changed: %q => %+v, %v", input, got, err)
			}
		}
	}
	input := "printf 'sx- %s sx-' " + alias
	got, n, err := m.RestoreShellFor(input, "host-a", 4096, ruleConfig())
	if err != nil || n != 1 || got != strings.Replace(input, alias, "fixture-safe-password", 1) {
		t.Fatal("literal prefix interfered with a real alias", got, n, err)
	}
	for _, bad := range []string{AliasPrefix + "sec-", alias + "-suffix", "x" + alias, alias[:len(alias)-1], AliasPrefix + "invalid", AliasCapacity} {
		if !HasAlias(bad) {
			t.Fatalf("damaged alias bypassed authorization: %q", bad)
		}
		if _, _, err := m.Restore("sx- "+bad, "host-a", 4096); err == nil {
			t.Fatalf("damaged alias became executable text: %q", bad)
		}
	}
	if _, _, err := m.Restore("sx- "+alias, "host-b", 4096); err == nil {
		t.Fatal("literal prefix bypassed source binding")
	}
	if _, _, err := m.Restore("sx-", "host-a", len(AliasPrefix)-1); err == nil {
		t.Fatal("literal prefix bypassed expansion budget")
	}
	if head, tail := SplitInput("printf 'sx-'\n"); head != "printf 'sx-'\n" || tail != "" {
		t.Fatal("complete literal command buffered", head, tail)
	}
}

func TestShellRestoreRejectsExecutableValuesButPreservesData(t *testing.T) {
	config := ruleConfig()
	m := &Mapper{}
	for _, value := range []string{
		"$(printf unwanted)", "`printf unwanted`", "a'; printf unwanted; '", `a"; printf unwanted; "`,
		"a;printf unwanted", "a b", "a\tb", "a\nb", "a\rb", "a\x1bb", "a\\b", "a|cat", "a&cat", "a>file", "a<file", "!history", "#comment", "*.log", "[ab]", "~user", "{a,b}", "",
	} {
		alias := m.alias("SECRET", value, "fixture", true)
		for _, script := range []string{"printf '%s' " + alias, "printf '%s' '" + alias + "'", `printf '%s' "` + alias + `"`} {
			got, n, err := m.RestoreShellFor(script, "fixture", 4096, config)
			var failure *protocol.Error
			ok := errors.As(err, &failure)
			if !ok || failure.Code != "REDACTION_ALIAS_UNSAFE_CONTEXT" || got != "" || n != 0 {
				t.Fatalf("unsafe value admitted: %q => %q (%d, %v)", value, got, n, err)
			}
			if strings.Contains(failure.Message, value) && value != "" && len(value) > 4 {
				t.Fatal("error leaked a synthetic secret", failure)
			}
		}
		if got, n, err := m.RestoreFor(alias, "fixture", 4096, config); err != nil || n != 1 || got != value {
			t.Fatalf("data channel lost bytes: %q => %q (%d, %v)", value, got, n, err)
		}
	}
	for _, value := range []string{"10.23.45.67", "2001:db8::17", "db.example.invalid", "/var/log/service.log", "fixture-private-term", "abc_DEF+0123/4567=="} {
		alias := m.alias("SECRET", value, "fixture", true)
		if got, n, err := m.RestoreShellFor("echo "+alias, "fixture", 4096, config); err != nil || n != 1 || got != "echo "+value {
			t.Fatalf("safe reference blocked: %q (%v)", got, err)
		}
	}
}
func TestKnownValuesAreBoundedAndRespectTypeBoundaries(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "a"
	for _, sample := range []string{"PASSWORD=admin", "TOKEN=dev", "SECRET=true", "KEY=123456"} {
		_ = e.Text(sample)
	}
	ordinary := "admin /dev/null true test.sh 123456"
	if e.Text(ordinary) != ordinary {
		t.Fatal("short/ordinary value polluted global index")
	}
	raw := "fixture-unlabelled-credential"
	_, report := e.TextWithReport("PASSWORD=" + raw)
	e.Map.CommitDetections(report)
	if strings.Contains(e.Text("value: "+raw), raw) {
		t.Fatal("known credential escaped without label")
	}
	// Disable fresh network recognition to isolate the known-value index.
	_ = e.Text("10.0.0.1 foo.com")
	e.Config.Network = false
	if e.Text("10.0.0.10 api.foo.com") != "10.0.0.10 api.foo.com" {
		t.Fatal("known address matched substring")
	}
}
func TestInputSplitContract(t *testing.T) {
	for _, ordinary := range []string{"ls", "ps", "systemd", "sd-login", "s", "sd", "sdxv"} {
		head, tail := SplitInput(ordinary)
		if head != ordinary || tail != "" {
			t.Fatal("ordinary input buffered", ordinary)
		}
	}
	m := &Mapper{}
	alias := m.Alias("IP", "10.11.12.13")
	for split := len(AliasPrefix); split < len(alias); split++ {
		head, tail := SplitInput("curl http://" + alias[:split])
		if head != "curl http://" || tail != alias[:split] {
			t.Fatal(split, head, tail)
		}
		head, tail = SplitInput(tail + alias[split:] + "\n")
		if tail != "" || head != alias+"\n" {
			t.Fatal("tail not completed")
		}
	}
}
func TestMapperConcurrentSharing(t *testing.T) {
	m := &Mapper{}
	var group sync.WaitGroup
	for i := 0; i < 8; i++ {
		group.Go(func() {
			e := New(ruleConfig(), m)
			e.HostID = "a"
			for j := 0; j < 100; j++ {
				safe := e.Text("PASSWORD=fixture-12345")
				if _, _, err := m.Restore(safe, "a", 1000); err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
}
func TestScreenExplicitBase64TermAndHardLines(t *testing.T) {
	e := New(ruleConfig(), nil)
	value := "QWxhZGRpbjpvcGVuIHNlc2FtZTEyMzQ1Njc4OTA="
	e.Config.CustomTerms = []string{value}
	screen := screenFixture([]string{value + "    ", "normal"}, nil)
	if got := e.Screen(screen); strings.Contains(strings.Join(got.Lines, ""), value) {
		t.Fatal("padded base64 leaked")
	}
	for _, wrapped := range []bool{false, true} {
		input := screenFixture([]string{value[:20], value[20:]}, []bool{wrapped, false})
		got := e.Screen(input)
		if wrapped && strings.Contains(strings.Join(got.Lines, ""), value) {
			t.Fatal("wrapped base64 leaked")
		}
		if !wrapped && strings.Join(got.Lines, "\n") != strings.Join(input.Lines, "\n") {
			t.Fatal("hard lines were joined")
		}
	}
}
func BenchmarkKnownIndexScreen(b *testing.B) {
	e := New(ruleConfig(), nil)
	for i := 0; i < 1000; i++ {
		_ = e.Text(fmt.Sprintf("TOKEN=fixture-%08d-long-value", i))
	}
	text := strings.Repeat("normal operational log line 200 OK\n", 1000)
	_ = e.Text(text)
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = e.Text(text)
	}
}
func TestModelLoopbackFilterAndCustomOverride(t *testing.T) {
	if modelValueAllowed("127.0.0.1", "IP") || modelValueAllowed("0.0.0.0", "IP") {
		t.Fatal("loopback model false positive")
	}
	e := New(ruleConfig(), nil)
	e.Config.CustomTerms = []string{"127.0.0.1"}
	if got, err := e.Filter(context.Background(), "127.0.0.1"); err != nil || got == "127.0.0.1" {
		t.Fatal("explicit term lost", got, err)
	}
}

func screenFixture(lines []string, wrapped []bool) protocol.TerminalScreen {
	return protocol.TerminalScreen{Lines: lines, Wrapped: wrapped}
}

func TestRestoredShortValuesCannotEchoOrLeakThroughErrors(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "a"
	token := strings.TrimPrefix(e.Text("PASSWORD=admin"), "PASSWORD=")
	if e.Text("admin /dev/null") != "admin /dev/null" {
		t.Fatal("detection alone polluted context")
	}
	if _, _, err := e.Map.RestoreFor(token, "a", 100, e.Config); err != nil {
		t.Fatal(err)
	}
	e.Map.CommitRestores([]string{token})
	if strings.Contains(e.Text("admin"), "admin") {
		t.Fatal("referenced short credential can be echoed")
	}
	err := e.Error(protocol.Fail("REMOTE_PATH_INVALID", "chdir /prefixadminsuffix failed"), nil)
	if strings.Contains(err.Message, "admin") {
		t.Fatal("restored value escaped via error", err)
	}
	config := e.Config
	config.Secrets = false
	if _, _, err := e.Map.RestoreFor(token, "a", 100, config); err == nil {
		t.Fatal("restore allowed without matching output protection")
	}
}
func TestKnownOnlyObservationDoesNotGrantSecretSource(t *testing.T) {
	m := &Mapper{}
	a := New(ruleConfig(), m)
	a.HostID = "a"
	b := New(ruleConfig(), m)
	b.HostID = "b"
	alias := a.Text("10.21.22.23")
	_ = a.Text("PASSWORD=10.21.22.23")
	_ = b.Text("10.21.22.23")
	if _, _, err := m.Restore(alias, "b", 100); err == nil {
		t.Fatal("ordinary network observation granted secret origin")
	}
}

func TestMapperLRUEvictionAndRefresh(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := &Mapper{Limit: 2, now: func() time.Time { return now }}
	a := m.Alias("IP", "10.0.0.1")
	now = now.Add(time.Minute)
	b := m.Alias("IP", "10.0.0.2")
	now = now.Add(time.Minute)
	// Restoring a refreshes its recency so b becomes the LRU victim.
	if got, n, err := m.Restore(a, "", 1024); err != nil || n != 1 || got != "10.0.0.1" {
		t.Fatalf("restore a failed: %q %d %v", got, n, err)
	}
	now = now.Add(time.Minute)
	c := m.Alias("IP", "10.0.0.3")
	if !HasAlias(c) || c == AliasCapacity {
		t.Fatalf("expected LRU eviction to make room for c, got %q", c)
	}
	if _, _, err := m.Restore(b, "", 1024); err == nil {
		t.Fatal("expected LRU victim b to be evicted")
	} else {
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Code != "REDACTION_ALIAS_EXPIRED" {
			t.Fatalf("expected REDACTION_ALIAS_EXPIRED for evicted alias, got %v", err)
		}
	}
	if got, _, err := m.Restore(a, "", 1024); err != nil || got != "10.0.0.1" {
		t.Fatalf("refreshed alias a should remain active: %q %v", got, err)
	}
	entries, _, bytesUsed, _ := m.Stats()
	if entries != 2 || bytesUsed <= 0 {
		t.Fatalf("unexpected mapper accounting: entries=%d bytes=%d", entries, bytesUsed)
	}
}

func TestMapperIdleTTLExpirationAndDynamicUpdate(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m := NewMapper()
	m.now = func() time.Time { return now }
	m.SetIdleTTL(6 * time.Hour)

	e := New(ruleConfig(), m)
	e.HostID = "h1"
	safeA, repA := e.TextWithReport("10.10.0.1")
	m.RecordCommittedHits("h1", repA, now)
	now = now.Add(4 * time.Hour)
	safeB, repB := e.TextWithReport("10.10.0.2")
	m.RecordCommittedHits("h1", repB, now)

	// Touch B at +5h; at +7h A has been idle 7h (>6h) while B has only been idle 2h.
	now = now.Add(time.Hour)
	if _, _, err := m.Restore(safeB, "h1", 1024); err != nil {
		t.Fatalf("expected B active before TTL: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if _, _, err := m.Restore(safeA, "h1", 1024); err == nil {
		t.Fatal("expected idle A to expire after 7h > 6h")
	}
	if got, _, err := m.Restore(safeB, "h1", 1024); err != nil || got != "10.10.0.2" {
		t.Fatalf("expected recently-used B to stay alive: %q %v", got, err)
	}
	if count := m.CommittedCount(); count != 1 {
		t.Fatalf("expected committed count 1 after A expired, got %d", count)
	}
	// Shortening IdleTTL immediately reclaims entries older than the new threshold.
	now = now.Add(2 * time.Hour)
	if removed := m.SetIdleTTL(time.Hour); removed != 1 {
		t.Fatalf("expected SetIdleTTL(1h) to prune B immediately, removed=%d", removed)
	}
	if entries, _, bytesUsed, _ := m.Stats(); entries != 0 || bytesUsed <= 0 || bytesUsed > m.maxBytes() || m.CommittedCount() != 0 {
		t.Fatalf("expected retired aliases with bounded protection evidence: entries=%d bytes=%d committed=%d", entries, bytesUsed, m.CommittedCount())
	}
	// A fresh observation of 10.10.0.1 issues a brand-new alias token.
	freshA := m.Alias("IP", "10.10.0.1")
	if freshA == safeA || !HasAlias(freshA) {
		t.Fatalf("expected new alias after expiration: old=%q new=%q", safeA, freshA)
	}
}
