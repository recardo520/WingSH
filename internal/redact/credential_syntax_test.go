package redact

import (
	"context"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestCredentialSyntaxCoverageAndRoundTrip(t *testing.T) {
	cases := []struct {
		name, input string
		hidden      []string
		visible     []string
	}{
		{"cli", "ubuntu 123 mysql -h localhost -P3306 -p'fixture mysql phrase' app\n/usr/bin/redis-cli -a \"fixture redis phrase\" ping\ncurl -u 'app:fixture curl phrase' https://github.com/health\nworker --password 'fixture flag phrase' --token=fixture-flag-token",
			[]string{"fixture mysql phrase", "fixture redis phrase", "fixture curl phrase", "fixture flag phrase", "fixture-flag-token"}, []string{"-P3306", "https://github.com/health", "--password '"}},
		{"arrays", "$config['db_password'] = 'fixture array phrase';\n['api_token' => \"fixture map phrase\", 'port' => 3306];\nAPP_KEY=base64:fixture-app-key==\ntls.key: fixture-tls-material", []string{"fixture array phrase", "fixture map phrase", "fixture-app-key", "fixture-tls-material"}, []string{"['db_password'] = '", "'api_token' => \"", "'port' => 3306", "tls.key:"}},
		{"chinese", "连接10.2.3.4失败，请联系手机13800138000核实\n密码：fixtureChinesePass，重试\n密钥='fixture chinese phrase'\n", []string{"10.2.3.4", "13800138000", "fixtureChinesePass", "fixture chinese phrase"}, []string{"连接", "失败，请联系手机", "核实", "，重试"}},
		{"auth", "Authorization: Bearer fixture-bearer-token\nAuthorization: Basic Zml4dHVyZTpwYXNz\n", []string{"fixture-bearer-token", "Zml4dHVyZTpwYXNz"}, []string{"Authorization: Bearer ", "Authorization: Basic "}},
		{"quoted-auth", `{"Authorization": "Bearer fixture-quoted-token", "port": 8080}`, []string{"fixture-quoted-token"}, []string{`"Authorization": "Bearer `, `", "port": 8080`}},
		{"webhook", "https://open.feishu.cn/open-apis/bot/v2/hook/fixture-hook-id?lang=zh\nhttps://open.larksuite.com/open-apis/bot/v2/hook/fixture-lark-id", []string{"fixture-hook-id", "fixture-lark-id"}, []string{"https://open.feishu.cn/open-apis/bot/v2/hook/", "?lang=zh"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"rules", "rules+model"} {
				cfg := ruleConfig()
				cfg.Mode = mode
				e := New(cfg, nil)
				e.HostID = "fixture"
				e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, nil })
				got, report, err := e.FilterWithReport(t.Context(), tc.input)
				if err != nil {
					t.Fatal(err)
				}
				for _, value := range tc.hidden {
					if strings.Contains(got, value) {
						t.Errorf("%s leaked %q: %s", mode, value, got)
					}
				}
				for _, value := range tc.visible {
					if !strings.Contains(got, value) {
						t.Errorf("%s lost %q: %s", mode, value, got)
					}
				}
				if restored, _, err := e.Map.Restore(got, "fixture", 1<<20); err != nil || restored != tc.input {
					t.Fatal("source bytes changed on restore", restored, err)
				}
				e.Map.CommitDetections(report)
				if again, err := e.Filter(t.Context(), got); err != nil || again != got {
					t.Fatal("re-reading changed aliases", again, err)
				}
			}
		})
	}
}

func TestCredentialSyntaxPreservesOperationalArguments(t *testing.T) {
	for _, input := range []string{
		"ssh -p 2222 root@localhost", "docker run -p 8080:80 nginx", "mysql -p production_db",
		"mysql --port=3306 -P 3306", "redis-cli -a --raw", "redis-cli -a\nworker -a public",
		"mysql; worker -p8080", "mysql | worker -p8080", "redis-cli && worker -a public",
		"curl -u app https://github.com/health", "APP_NAME=app APP_ENV=production APP_KEY_LENGTH=32",
		"$config['port'] = 3306; $config['token_count'] = 5;", "tls.cert: public-certificate",
		"https://open.feishu.cn.evil.example/open-apis/bot/v2/hook/public-route",
		"https://open.feishu.cn/docs/public-route", "https://example.com/open-apis/bot/v2/hook/public-route",
		"连接id10.2.3.4suffix失败，手机x13800138000x核实", "git@github.com:org/app.git (fetch)",
		"Dec 02 18:05:39 status:200 server error threading.local()",
	} {
		if got := New(ruleConfig(), nil).Text(input); got != input {
			t.Errorf("operational text changed: %q => %q", input, got)
		}
	}
}

func TestModelKeepsChineseStructuredDetections(t *testing.T) {
	for _, value := range []struct{ text, kind string }{{"10.2.3.4", "ip_address"}, {"13800138000", "phone"}} {
		for _, framing := range [][2]string{{"连接", "失败"}, {"prefix", "suffix"}} {
			cfg := ruleConfig()
			cfg.Mode = "rules+model"
			e := New(cfg, nil)
			e.Detector = modelInputDetector(func(_ context.Context, s string) ([]Span, error) {
				at := strings.Index(s, value.text)
				return []Span{{Start: at, End: at + len(value.text), Kind: value.kind, Score: 1}}, nil
			})
			input := framing[0] + value.text + framing[1]
			spans, err := e.modelSpans(t.Context(), input)
			if err != nil || (len(spans) > 0) != (framing[0] == "连接") {
				t.Fatal("model boundary failed", input, spans, err)
			}
		}
	}
}

func TestURLQueryPreservesOptionsAndProtectsEncodedKeys(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		cfg := ruleConfig()
		cfg.Mode = mode
		e := New(cfg, nil)
		e.HostID, e.Detector = "fixture", wholeURLDetector{}
		input := "postgres://svc:fixture-pass@db.internal:5432/prod?sslmode=require&connect_timeout=5&next=public&%74oken=fixture%2Ftoken&session=fixture-session&empty="
		got, report, err := e.FilterWithReport(t.Context(), input)
		if err != nil || strings.Contains(got, "fixture") || strings.Contains(got, "db.internal") || !strings.Contains(got, ":5432/prod?sslmode=require&connect_timeout=5&next=public&%74oken=") || !strings.HasSuffix(got, "&empty=") {
			t.Fatal("URL components changed or credential leaked", got, err)
		}
		for _, hit := range report.Hits {
			if hit.RuleID == "" {
				t.Fatal("missing detection evidence", report)
			}
		}
		if restored, _, err := e.Map.Restore(got, "fixture", 4096); err != nil || restored != input {
			t.Fatal("URL bytes changed on restore", restored, err)
		}
	}
}

func TestCredentialSyntaxSwitchesAndStreaming(t *testing.T) {
	input := "mysql -pfixture-cli\nAPP_KEY=fixture-app\n密码：fixture-zh\nhttps://open.feishu.cn/open-apis/bot/v2/hook/fixture-hook\n"
	cfg := ruleConfig()
	cfg.Secrets, cfg.Network, cfg.PII = false, false, false
	if got := New(cfg, nil).Text(input); got != input {
		t.Fatal("disabled category still redacted", got)
	}
	cfg.Secrets = true
	e := New(cfg, nil)
	e.HostID = "fixture"
	stream := NewStream(e)
	var events []protocol.OutputEvent
	for i := range len(input) {
		events = append(events, protocol.OutputEvent{Seq: uint64(i + 1), Stream: "stdout", Text: input[i : i+1]})
	}
	if err := stream.Append(events, 1, true); err != nil {
		t.Fatal(err)
	}
	page, err := stream.Page(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	for _, event := range page.Events {
		got.WriteString(event.Text)
	}
	if strings.Contains(got.String(), "fixture-") {
		t.Fatal("split credential leaked", got.String())
	}
	if restored, _, err := e.Map.Restore(got.String(), "fixture", 4096); err != nil || restored != input {
		t.Fatal("stream restore failed", restored, err)
	}
}

func TestAttachedMySQLAliasKeepsRestoreGuards(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "fixture"
	input := "mysql -pfixture-password"
	masked := e.Text(input)
	if restored, _, err := e.Map.RestoreShellFor(masked, "fixture", 4096, e.Config); err != nil || restored != input {
		t.Fatal("attached password failed to restore", restored, err)
	}
	for _, bad := range []string{strings.Replace(masked, "mysql", "worker", 1), strings.Replace(masked, "mysql", "mysql; worker", 1), strings.Replace(masked, "mysql", "xmysql", 1)} {
		if _, _, err := e.Map.Restore(bad, "fixture", 4096); err == nil {
			t.Fatal("arbitrary prefix accepted", bad)
		}
	}
	if _, _, err := e.Map.Restore(masked, "other-host", 4096); err == nil {
		t.Fatal("cross-host restore accepted")
	}
	unsafe := e.Text("mysql -p'fixture;touch /tmp/fixture'")
	if _, _, err := e.Map.RestoreShellFor(unsafe, "fixture", 4096, e.Config); err == nil {
		t.Fatal("shell-unsafe password accepted")
	}
}

func TestRedisPassAndSignedDownloadBoundaries(t *testing.T) {
	for _, input := range []string{
		"redis-cli --pass FixtureRedisArgument128 -p 6379 PING",
		"redis-cli --pass=FixtureRedisArgument128 -p 6379 PING",
		"redis-cli --pass='FixtureRedisArgument128 phrase' -p 6379 PING",
		"redis-cli --pass \"FixtureRedisArgument128 phrase\" -p 6379 PING",
	} {
		e := New(ruleConfig(), nil)
		e.HostID = "fixture"
		safe, err := e.FilterFile(t.Context(), input)
		if err != nil || strings.Contains(safe, "FixtureRedisArgument128") || strings.Contains(safe, "phrase") || !strings.Contains(safe, "-p 6379 PING") {
			t.Fatal("Redis password leaked or flags changed", safe, err)
		}
		if restored, _, err := e.Map.Restore(safe, "fixture", 4096); err != nil || restored != input {
			t.Fatal("Redis argument did not round trip", err)
		}
	}
	for _, input := range []string{
		"worker --pass public -p 6379",
		"redis-cli; worker --pass=public",
		"AWS_ACCESS_KEY_ID_LENGTH=20 signature_algorithm=sha256 sign_count=3",
		"https://downloads.example.com/a?signature_algorithm=sha256&sign_count=3&expires=1800000000",
	} {
		if got := New(ruleConfig(), nil).Text(input); got != input {
			t.Fatal("non-credential option changed", input, got)
		}
	}
}

func TestXMLAndEscapedJSONCredentialBoundaries(t *testing.T) {
	for _, input := range []string{
		`<settings><password>FixtureXML&lt;&amp;155</password><url>https://repo.maven.apache.org</url></settings>`,
		`<settings><password><![CDATA[FixtureXML155 with < >]]></password></settings>`,
		`<ns:password>FixtureNamespace155</ns:password>`,
		`{"message":"{\"password\":\"FixtureEscaped155\\\"tail\",\"port\":8080}"}`,
	} {
		e := New(ruleConfig(), nil)
		e.HostID = "fixture"
		safe, err := e.Filter(t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(safe, "Fixture") || strings.Contains(safe, "tail") {
			t.Errorf("credential suffix leaked: %s", safe)
		}
		if restored, _, err := e.Map.Restore(safe, "fixture", 1<<20); err != nil || restored != input {
			t.Fatal("syntax not exactly reversible", err)
		}
	}
	for _, input := range []string{
		`<password_length>32</password_length><token_count>4</token_count>`,
		`<settings><id>central</id><url>https://repo.maven.apache.org</url></settings>`,
		`<password>public</token>`,
		`{"message":"{\"token_count\":\"4\",\"password_length\":32}"}`,
	} {
		if got := New(ruleConfig(), nil).Text(input); got != input {
			t.Errorf("ordinary syntax changed: %q => %q", input, got)
		}
	}
}

func TestPhoneTableContextDoesNotMaskIdentifierColumns(t *testing.T) {
	cases := []struct {
		input  string
		hidden bool
	}{
		{"id | phone | note\n7 | 13800138000 | NULL\n", true},
		{"| id | phone | note |\n|---|---|---|\n| 7 | 13800138000 | NULL |\n", true},
		{"id\tphone\tnote\n7\t13800138000\tNULL\n", true},
		{"id | phone | note\n13800138000 | NULL | ok\n", false},
		{"id | phone_count | note\n7 | 13800138000 | ok\n", false},
		{"id | phone | note\n13800138000 | changed shape\n", false},
		{"status | result | note\n7 | 13800138000 | ok\n", false},
	}
	for _, tc := range cases {
		e := New(ruleConfig(), nil)
		e.HostID = "fixture"
		out, err := e.Filter(t.Context(), tc.input)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "13800138000") == tc.hidden {
			t.Errorf("wrong column protection: %q => %q", tc.input, out)
		}
		if restored, _, err := e.Map.Restore(out, "fixture", 1<<20); err != nil || restored != tc.input {
			t.Fatal("table changed during restoration", err)
		}
	}
}

func TestPhoneTableStreamContextAndFaults(t *testing.T) {
	for _, mode := range []string{"off", "rules", "rules+model"} {
		t.Run(mode, func(t *testing.T) {
			cfg := ruleConfig()
			cfg.Mode = mode
			e := New(cfg, nil)
			e.HostID = "fixture"
			e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, nil })
			stream := NewStream(e)
			events := []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "id | phone | note\n"}, {Seq: 2, Stream: "stderr", Text: "7 | 13800138001 | ordinary\n"}}
			seq := uint64(2)
			for i := 0; i < 40; i++ {
				seq++
				events = append(events, protocol.OutputEvent{Seq: seq, Stream: "stdout", Text: "7 | 13800138000 | NULL\n"})
			}
			seq++
			events = append(events, protocol.OutputEvent{Seq: seq, Stream: "stdout", Text: "query complete\n7 | 13800138002 | ordinary\n"})
			for i, event := range events {
				if err := stream.Append([]protocol.OutputEvent{event}, 1, i == len(events)-1); err != nil {
					t.Fatal(err)
				}
			}
			page, err := stream.Page(0, 1)
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			for _, event := range page.Events {
				out.WriteString(event.Text)
			}
			if strings.Contains(out.String(), "13800138000") != (mode == "off") {
				t.Fatal("table protection failed or ignored off switch")
			}
			for _, ordinary := range []string{"13800138001", "13800138002", "id | phone | note", "query complete"} {
				if !strings.Contains(out.String(), ordinary) {
					t.Fatal("table context crossed channel or unrelated output boundary", ordinary)
				}
			}
		})
	}
	// A model failure cannot allocate a table alias or publish unprocessed rows.
	cfg := ruleConfig()
	cfg.Mode = "rules+model"
	e := New(cfg, nil)
	e.HostID = "fixture"
	e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, context.DeadlineExceeded })
	stream := NewStream(e)
	if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "id | phone | note\n7 | 13800138000 | NULL\n"}}, 1, true); err == nil {
		t.Fatal("model failure ignored")
	}
	if entries, _, _, _ := e.Map.Stats(); entries != 0 {
		t.Fatal("failed inference allocated table aliases")
	}
	if stream.Safe != 0 {
		t.Fatal("failed inference advanced readable cursor")
	}
}

func TestPhoneTableStreamExceptionsAndLongRows(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		t.Run(mode, func(t *testing.T) {
			cfg := ruleConfig()
			cfg.Mode = mode
			cfg.AllowTerms = []AllowTerm{{Value: "13800138000", Category: "pii", HostID: "fixture"}}
			e := New(cfg, nil)
			e.HostID = "fixture"
			e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, nil })
			stream := NewStream(e)
			for i, text := range []string{"id | phone | note\n", "7 | 13800138000 | NULL\n"} {
				if err := stream.Append([]protocol.OutputEvent{{Seq: uint64(i + 1), Stream: "stdout", Text: text}}, 1, i == 1); err != nil {
					t.Fatal(err)
				}
			}
			page, err := stream.Page(0, 1)
			if err != nil {
				t.Fatal(err)
			}
			var safe strings.Builder
			for _, event := range page.Events {
				safe.WriteString(event.Text)
			}
			if !strings.Contains(safe.String(), "13800138000") {
				t.Fatal("table bypassed scoped PII exception")
			}
			cfg.AllowTerms = nil
			e = New(cfg, nil)
			e.HostID = "fixture"
			e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, nil })
			stream = NewStream(e)
			input := "id | phone | note\n7 | 13800138000 | " + strings.Repeat("x", 65<<10) + "\n"
			if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true); err != nil {
				t.Fatal(err)
			}
			page, err = stream.Page(0, 1)
			if err != nil {
				t.Fatal(err)
			}
			safe.Reset()
			for _, event := range page.Events {
				safe.WriteString(event.Text)
			}
			if strings.Contains(safe.String(), "13800138000") || !strings.Contains(safe.String(), "<REDACTED_LONG_LINE>") {
				t.Fatal("overlong table row leaked or lost explicit protection marker")
			}
		})
	}
}
