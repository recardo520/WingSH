package redact

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"wingsh/internal/protocol"
)

func ruleConfig() Config { c := DefaultConfig(); c.Mode = "rules"; return c }

func TestModelURLProtectionKeepsOnlySafeLocalEndpoints(t *testing.T) {
	for _, value := range []string{"https://internal_gateway/private_path", "https://intranet/report?credential=fictional-value", "http://localhost:8080/?session=fictional", "http://127.0.0.1:8080/#fictional-session", "https://user:fictional@localhost/private"} {
		if !modelValueAllowed(value, "URL") {
			t.Errorf("model URL protection disabled: %q", value)
		}
	}
	for _, value := range []string{"http://localhost:8080/health", "http://127.0.0.1:8080/ready", "http://[::1]/health", "/app/main.go", "nginx.service", "not a URL"} {
		if modelValueAllowed(value, "URL") {
			t.Errorf("operational false positive accepted: %q", value)
		}
	}
}

type wholeURLDetector struct{}

func (wholeURLDetector) Version() string { return "fixture-url-v1" }
func (wholeURLDetector) Detect(_ context.Context, s string) ([]Span, error) {
	return []Span{{Start: 0, End: len(s), Kind: "url", Score: 1}}, nil
}

func TestModelURLFindsValuesOutsideDomainRules(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	engine := New(config, nil)
	engine.HostID, engine.Detector = "fixture", wholeURLDetector{}
	input := "https://intranet/private_path?session=fictional-session-value"
	if got := engine.Text(input); strings.Contains(got, "https://intranet/") || strings.Contains(got, "fictional-session-value") {
		t.Fatal("rules must protect the single-label host and explicit session credential")
	}
	got, err := engine.Filter(context.Background(), input)
	if err != nil || got == input || strings.Contains(got, "fictional-session-value") || !strings.Contains(got, "/private_path?session=") {
		t.Fatal("model URL fallback did not protect private URL", err)
	}
	if restored, _, err := engine.Map.Restore(got, "fixture", 4096); err != nil || restored != input {
		t.Fatal("URL alias did not preserve its original bytes", err)
	}
	for _, input := range []string{
		"postgres://fixture:fixturePgSecret24@db.conversion.invalid:5432/app",
		"https://10.22.33.44:8443/private_path?session=fictional-session-value",
		"https://[2001:db8::beef]:8443/private_path?session=a%2Fb%3D%3D&next=fictional",
		"http://localhost:8080/private_path?session=fictional-session-value#fictional-fragment",
	} {
		engine := New(config, nil)
		engine.HostID, engine.Detector = "fixture", wholeURLDetector{}
		first, err := engine.Filter(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		second, err := engine.Filter(context.Background(), first)
		if err != nil || second != first {
			t.Fatal("model URL projection changed on reread", input, err)
		}
		if restored, _, err := engine.Map.Restore(first, "fixture", 4096); err != nil || restored != input {
			t.Fatal("model URL projection changed raw URL bytes", input, err)
		}
		if strings.Contains(input, "session=") && (strings.Contains(first, "fictional-session-value") || strings.Contains(first, "a%2Fb%3D%3D") || !strings.Contains(first, "/private_path?session=")) {
			t.Fatal("URL query escaped protection or path was lost", first)
		}
	}
}
func TestCredentialsPreserveQuotesEscapesAndLengthMetadata(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "fixture"
	for _, input := range []string{
		`{"api_key":"fixture-api-key","nested":{"client_secret":"fixture-nested-secret"},"retries":3}`,
		`{"password":"fixture\"quoted\\value","password_length":20}`,
		`{"password":"fixture-secret","DB_PASSWORD_LENGTH":"20"}`,
	} {
		masked := e.Text(input)
		if !json.Valid([]byte(masked)) || strings.Contains(masked, "fixture-") {
			t.Fatalf("invalid or exposed JSON: %s", masked)
		}
		if restored, _, err := e.Map.Restore(masked, "fixture", 4096); err != nil || restored != input {
			t.Fatal("quote-preserving round trip failed", restored, err)
		}
	}
	for _, input := range []string{"DB_PASSWORD_LENGTH=20", "TOKEN_MIN_LENGTH=8", `SECRET_MAX_LENGTH="128"`} {
		if got := New(ruleConfig(), nil).Text(input); got != input {
			t.Errorf("length metadata masked: %q => %q", input, got)
		}
	}
	for _, input := range []string{"PASSWORD=20", "TOKEN=123456", "DB_PASSWORD_LENGTH=fixture-not-a-length"} {
		if got := New(ruleConfig(), nil).Text(input); got == input {
			t.Errorf("credential escaped protection: %s", input)
		}
	}
	c := ruleConfig()
	c.CustomTerms = []string{"20"}
	if got := New(c, nil).Text("DB_PASSWORD_LENGTH=20"); strings.HasSuffix(got, "=20") {
		t.Fatal("length exemption overrode explicit custom term", got)
	}
}

func TestModelCardRequiresDigitsAndChecksum(t *testing.T) {
	for _, value := range []string{"200 401 404 500", "1234567890123456", "HTTP 4111111111111111", "1234-5678-9012"} {
		if modelValueAllowed(value, "CARD") {
			t.Errorf("non-card accepted: %q", value)
		}
	}
	for _, value := range []string{"4111111111111111", "4111 1111 1111 1111", "4111-1111-1111-1111"} {
		if !modelValueAllowed(value, "CARD") {
			t.Errorf("synthetic valid card rejected: %q", value)
		}
	}
}
func TestRulesAndOperationalFalsePositives(t *testing.T) {
	c := ruleConfig()
	c.CustomTerms = []string{"project-orchid", "127.0.0.1"}
	e := New(c, nil)
	for _, sample := range []string{
		"PASSWORD=fixture-password", `{"api_key":"fixture-api-key"}`, "Authorization: Bearer fixture-token", "Cookie: session=fixture-cookie", "postgres://user:fixture-password@db.internal:5432/db",
		fixtureGitHub, fixtureAWS, fixtureOpenAI, fixtureJWT, "project-orchid", "127.0.0.1", "10.12.34.56", "2001:db8::beef", "db.internal", "user@example.com", "phone: 13800138000", "身份证: 11010519491231002X", "card=4111111111111111",
	} {
		got := e.Text(sample)
		if got == sample || !HasAlias(got) {
			t.Errorf("unredacted fixture %q => %q", sample, got)
		}
	}
	for _, sample := range []string{
		"nginx/1.24.0: 502 Bad Gateway", "systemd[1]: nginx.service: Failed with result 'exit-code'", "Docker version 27.0.1, build abc123", "panic: runtime error at /app/main.go:42", "Node.js v22.1.0 /app/index.js:10", "listen 0.0.0.0:8080 localhost [::1]:5432", "order=11010519491231002X", "order=4111111111111111", "PORT=5432 PATH=/usr/local/bin", "WINGSH_HOST=web1",
	} {
		if got := New(ruleConfig(), nil).Text(sample); got != sample {
			t.Errorf("false positive %q => %q", sample, got)
		}
	}
	if got := e.Text("PASSWORD=127.0.0.1"); strings.Contains(got, "127.0.0.1") {
		t.Fatal("whitelist defeated credentials", got)
	}
}
func TestPEMANSIAndStableAliases(t *testing.T) {
	e := New(ruleConfig(), nil)
	for _, text := range []string{"-----BEGIN PRIVATE KEY-----\nshort-secret\n-----END PRIVATE KEY-----", "-----BEGIN RSA PRIVATE KEY-----\nshort-secret", "pass\x1b[31mword=fixture-password\x1b[0m", "\x1b]8;;https://private.internal\x07label\x1b]8;;\x07"} {
		got := e.Text(text)
		if strings.Contains(got, "short-secret") || strings.Contains(got, "fixture-password") || strings.Contains(got, "private.internal") || strings.Contains(got, "\x1b") {
			t.Fatal("leak", got)
		}
	}
	a := e.Text("10.1.2.3:5432")
	if a != e.Text("10.1.2.3:5432") || !strings.HasSuffix(a, ":5432") {
		t.Fatal("unstable network alias", a)
	}
	m := &Mapper{Limit: 1}
	first := m.Alias("IP", "a")
	second := m.Alias("IP", "b")
	if !HasAlias(first) || !HasAlias(second) || second == AliasCapacity || second == first {
		t.Fatalf("LRU eviction did not allocate fresh alias: first=%q second=%q", first, second)
	}
	if _, _, err := m.Restore(first, "", 1024); err == nil {
		t.Fatal("evicted alias remained restorable")
	}
	if got := m.Alias("IP", "b"); got != second {
		t.Fatalf("active alias not retained: got=%q want=%q", got, second)
	}
}
func TestScreenSoftWrapPreservesModelAndMachineFields(t *testing.T) {
	e := New(ruleConfig(), nil)
	screen := protocol.TerminalScreen{Lines: []string{"API_TOKEN=fixture-", "credential", "normal"}, Wrapped: []bool{true, false, false}, ANSI: "raw fixture-credential"}
	got := e.Screen(screen)
	if got.ANSI != "" || strings.Contains(strings.Join(got.Lines, ""), "fixture-") || screen.ANSI == "" || screen.Lines[0] != "API_TOKEN=fixture-" || len(got.Lines) != len(screen.Lines) {
		t.Fatal("screen leak or mutation", got)
	}
	failure := protocol.Fail("UNCHANGED_CODE", "token=fixture-secret")
	failure.Details = map[string]any{"connection_id": "db.internal", "input_lease": "10.1.2.3", "execution_digest": "private.internal", "nested": []any{map[string]any{"message": "token=fixture-secret"}}}
	projected := e.Error(failure, nil)
	b, _ := json.Marshal(projected)
	if strings.Contains(string(b), "fixture-secret") || projected.Details["connection_id"] != "db.internal" || projected.Details["input_lease"] != "10.1.2.3" || failure.Message != "token=fixture-secret" {
		t.Fatal("projection corrupted protocol", string(b))
	}
}

func TestOperationalIdentifiersAndNetworkBoundaries(t *testing.T) {
	e := New(ruleConfig(), nil)
	for _, sample := range []string{
		"/Users/dev/projects/wingsh", "/var/lib/docker/containers/abcdefghijklmnopqrstuvwxyz1234567890",
		strings.Repeat("a1b2", 10), strings.Repeat("f012", 16),
		"wingsh.db index.html style.css nginx.pid docker.sock multi-user.target archive.tar.gz",
		"fmt.Println http.Handler os.Exit", "[::ffff:127.0.0.1]:80 [::ffff:0.0.0.0]:80",
		"prefix2001:db8::beefsuffix", "x10.12.34.56suffix",
		"api.example.com", "https://example.sh/path", "hostname=internal.customsuffix", "example.technology",
	} {
		if got := e.Text(sample); got != sample {
			t.Errorf("operational value changed: %q => %q", sample, got)
		}
	}
	for _, sample := range []string{"db.internal:5432", "[2001:db8::beef]:443", "[::ffff:10.12.34.56]:443", "TOKEN=QWxhZGRpbjpvcGVuIHNlc2FtZTEyMzQ1Njc4OTA=", "TOKEN=" + strings.Repeat("a", 64)} {
		if got := e.Text(sample); got == sample {
			t.Errorf("sensitive value unchanged: %q", sample)
		}
	}
}

func TestGeneratedPlaceholderVocabulary(t *testing.T) {
	for _, sample := range []string{"<IP>", "<URL>", "<DATE>", "<ID>", "<EMAIL>", "<DOMAIN>", "<ACCOUNT>"} {
		if HasPlaceholder(sample) {
			t.Errorf("ordinary tag rejected: %s", sample)
		}
	}
	for _, sample := range []string{"<IP_1>", "<SECRET_10000>", "<PERSON_23>", "<REDACTED_IP>", "<REDACTED_LONG_LINE>"} {
		if !HasPlaceholder(sample) {
			t.Errorf("generated alias not recognized: %s", sample)
		}
	}
}
