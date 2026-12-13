package redact

import (
	"context"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestNetworkPolicyKeepsPublicDomainsAndCode(t *testing.T) {
	for _, input := range []string{
		"org.springframework.boot.loader.MainMethodRunner.run(MainMethodRunner.java:49)",
		"Dec 02 18:05:39 VM-0-10-ubuntu app[1735193]: at com.xxx.OrderService.test(OrderService.java:49)",
		"Dec 02 18:05:39 VM-0-10-ubuntu app[1735193]: at foo.bar.local(Local.java:49)",
		"2026-12-03T08:11:21.123+08:00 INFO service started",
		"Dec 02 18:05:39 server error host unreachable domain name",
		"status:200 code:500 pid:1735 uid:1000 port:8080 line:49 count:100",
		"server started host key Server: nginx server=nginx host=db cache:6379",
		"threading.local() pattern.test(input) regex.test(x) foo.bar.local(arg)",
		"example.test x.invalid host: db\nserver_name cache;",
		"java.lang.Thread.run com.foo.OrderService.save",
		"at foo.bar.local(Local.java:42)",
		"foo.bar.local()",
		"package foo.bar.local\nimport \"repo.internal/pkg\"\nfrom foo.bar.local import handler",
		"github.com docker.io deb.debian.org maven.apache.org registry.npmjs.org api.weixin.qq.com",
		"https://github.com/org/repo host=github.com server_name example.com; github.com:443",
		"http://mirrors.aliyun.com/ubuntu/",
		"notrds.amazonaws.com rds.amazonaws.com.evil.example customer.rds.amazonaws.com.evil.example",
		"127.0.0.1 0.0.0.0 [::1]:8080 [::]:80 localhost",
	} {
		t.Run(input, func(t *testing.T) {
			for _, mode := range []string{"rules", "rules+model"} {
				cfg := ruleConfig()
				cfg.Mode = mode
				e := New(cfg, nil)
				e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, nil })
				got, err := e.Filter(t.Context(), input)
				if err != nil || got != input {
					t.Fatalf("%s changed operational text: %q => %q, %v", mode, input, got, err)
				}
			}
		})
	}
}

func TestNetworkPolicyProtectsPrivateEndpoints(t *testing.T) {
	for _, value := range []string{
		"db.internal", "Db01.Internal", "DB01.CORP.LOCAL", "db.internal.",
		"redis.svc.cluster.local", "nas.home.arpa", "pg.corp", "app.lan", "x.intranet", "x.private", "x.localdomain", "api.svc", "x.localhost",
		"instance.rds.aliyuncs.com", "instance.region.rds.amazonaws.com", "instance.region.rds.amazonaws.com.cn", "instance.cdb.myqcloud.com", "instance.redis.myqcloud.com", "vm.internal.cloudapp.net",
		"10.2.3.4", "124.221.1.2", "2001:db8::17",
	} {
		for _, input := range []string{value, "host=" + value, value + "(connection refused)"} {
			e := New(ruleConfig(), nil)
			e.HostID = "fixture"
			got := e.Text(input)
			if strings.Contains(got, value) {
				t.Fatalf("private endpoint leaked: %q => %q", input, got)
			}
			if restored, _, err := e.Map.Restore(got, "fixture", 4096); err != nil || restored != input {
				t.Fatal("endpoint cannot round trip", input, restored, err)
			}
		}
	}
	for _, input := range []string{"https://internal_gateway/health", "ssh://cache:6379/"} {
		if got := New(ruleConfig(), nil).Text(input); got == input {
			t.Fatal("single-label endpoint leaked", input)
		}
	}
}

func TestManagedNetworkTargetsAcrossChannels(t *testing.T) {
	for _, address := range []string{"prod.example.com", "application.properties", "internal_gateway", "10.2.3.4", "2001:db8::17"} {
		cfg := ruleConfig()
		e := New(cfg, nil).WithHost(protocol.Host{Address: address})
		e.HostID = "fixture"
		projected := e.Host(protocol.Host{Address: address}).Address
		for _, channel := range []string{"text", "file", "screen", "stream", "job"} {
			var got string
			var err error
			switch channel {
			case "text":
				got = e.Text(address)
			case "file":
				got, err = e.FilterFile(t.Context(), address)
			case "screen":
				var screen protocol.TerminalScreen
				screen, err = e.FilterScreen(t.Context(), protocol.TerminalScreen{Lines: []string{address}})
				got = strings.Join(screen.Lines, "\n")
			case "stream":
				stream := NewStream(e)
				cut := len(address) / 2
				err = stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: address[:cut]}, {Seq: 2, Stream: "stdout", Text: address[cut:]}}, 1, true)
				if err == nil {
					var page protocol.OutputPage
					page, err = stream.Page(0, 1)
					got = joined(page)
				}
			case "job":
				got = e.Job(protocol.Job{Name: address}, protocol.Host{Address: address}).Name
			}
			if err != nil || got == address || got != projected {
				t.Fatalf("%s target differs across %s: %q vs %q, %v", address, channel, got, projected, err)
			}
			if restored, _, err := e.Map.Restore(got, "fixture", 4096); err != nil || restored != address {
				t.Fatal("target restore failed", channel, restored, err)
			}
		}
	}
	e := New(ruleConfig(), nil).WithHost(protocol.Host{Address: "prod.example.com"})
	for _, input := range []string{"PROD.EXAMPLE.COM.", "https://PROD.EXAMPLE.COM.:8443/health", "file=prod.example.com", "prod.example.com()"} {
		got := e.Text(input)
		if strings.Contains(strings.ToLower(got), "prod.example.com") {
			t.Fatal("target spelling leaked", input, got)
		}
		if restored, _, err := e.Map.Restore(got, "", 4096); err != nil || restored != input {
			t.Fatal("DNS spelling changed on restore", input, restored, err)
		}
	}
	for _, input := range []string{"sub.prod.example.com", "prod.example.com.evil.example", "notprod.example.com"} {
		if got := e.Text(input); got != input {
			t.Fatal("target cut a larger name", input, got)
		}
	}
}

func TestNetworkPolicyPriorityAndHistoricalMappings(t *testing.T) {
	cfg := ruleConfig()
	cfg.AllowTerms = []AllowTerm{{Value: "prod.example.com", Category: "network", HostID: "fixture"}}
	e := New(cfg, nil).WithHost(protocol.Host{Address: "prod.example.com"})
	e.HostID = "fixture"
	if got := e.Text("https://PROD.EXAMPLE.COM.:443/path"); got != "https://PROD.EXAMPLE.COM.:443/path" {
		t.Fatal("network exception ignored", got)
	}
	for _, input := range []string{"password=prod.example.com", "token=prod.example.com"} {
		got := e.Text(input)
		if strings.Contains(got, "prod.example.com") {
			t.Fatal("network exception overrode credential protection", input, got)
		}
		if restored, _, err := e.Map.Restore(got, "fixture", 4096); err != nil || restored != input {
			t.Fatal("credential restore changed bytes", restored, err)
		}
	}
	// Credential discoveries are intentionally retained. Use an independent
	// mapper for assertions about network-only exceptions below.
	e = New(cfg, nil).WithHost(protocol.Host{Address: "prod.example.com"})
	e.HostID = "other"
	if got := e.Text("prod.example.com"); got == "prod.example.com" {
		t.Fatal("host-scoped exception escaped scope")
	}
	e.HostID = "fixture"
	e.Config.CustomTerms = []string{"prod.example.com"}
	if got := e.Text("prod.example.com()"); got == "prod.example.com()" {
		t.Fatal("custom term lost precedence")
	}
	e.Config.CustomTerms = nil
	e.Config.HideHostMeta = true
	if got := e.Text("PROD.EXAMPLE.COM."); got == "PROD.EXAMPLE.COM." {
		t.Fatal("network exception overrode hidden metadata")
	}
	e.Config.Network = false
	if got := e.Text("PROD.EXAMPLE.COM."); got == "PROD.EXAMPLE.COM." {
		t.Fatal("network switch overrode hidden metadata")
	}
	e.Config.HideHostMeta = false
	if got := e.Text("prod.example.com"); got != "prod.example.com" {
		t.Fatal("network switch ignored", got)
	}

	// Seed and publish old rule discoveries, without deleting their restore data.
	e = New(ruleConfig(), nil)
	e.HostID = "fixture"
	for _, value := range []string{"github.com", "org.springframework.boot.loader.MainMethodRunner.run", "db.internal"} {
		alias := e.alias("DOMAIN", value)
		e.Map.CommitDetections(RedactReport{Hits: []Hit{{Alias: alias, Count: 1, Promote: true}}})
		if restored, _, err := e.Map.Restore(alias, "fixture", 4096); err != nil || restored != value {
			t.Fatal("historical alias lost restore", restored, err)
		}
		e.Map.CommitRestores([]string{alias})
		got := e.Text(value)
		if (got != value) != (value == "db.internal") {
			t.Fatal("historical mapping bypassed current policy", value, got)
		}
	}
	cfg = ruleConfig()
	cfg.CustomTerms = []string{"github.com"}
	custom := New(cfg, nil)
	_, report := custom.TextWithReport("github.com")
	custom.Map.CommitDetections(report)
	if got := custom.Text("github.com"); got == "github.com" {
		t.Fatal("historical reclassification dropped explicit custom protection")
	}
}

func TestPublicURLModelKeepsHostAndProtectsData(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		cfg := ruleConfig()
		cfg.Mode = mode
		e := New(cfg, nil)
		e.HostID = "fixture"
		e.Detector = wholeURLDetector{}
		input := "https://fixture-user:fixture-pass@github.com:443/org/repo?token=fixture-token#fixture-fragment"
		got, report, err := e.FilterWithReport(t.Context(), input)
		if err != nil || !strings.Contains(got, "github.com:443/org/repo?token=") || strings.Contains(got, "fixture-user") || strings.Contains(got, "fixture-pass") || strings.Contains(got, "fixture-token") {
			t.Fatal("URL data leaked or public hostname hidden", mode, got, err, report)
		}
		if mode == "rules+model" && strings.Contains(got, "fixture-fragment") {
			t.Fatal("model URL fragment leaked", got)
		}
		if restored, _, err := e.Map.Restore(got, "fixture", 4096); err != nil || restored != input {
			t.Fatal("URL restore changed bytes", restored, err)
		}
		plain := "https://github.com:443/org/repo"
		got, err = e.Filter(t.Context(), plain)
		if err != nil || got != plain {
			t.Fatal("public URL hidden", mode, got, err)
		}
	}
}

func TestNetworkURLAuthoritiesAndPunctuation(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		for _, input := range []string{
			"ssh://git@github.com/org/repo", "ssh://ubuntu@github.com/repo",
			"http://123/health", "http://localhost/health",
		} {
			cfg := ruleConfig()
			cfg.Mode = mode
			e := New(cfg, nil)
			e.Detector = wholeURLDetector{}
			got, report, err := e.FilterWithReport(t.Context(), input)
			if err != nil || got != input || len(report.Hits) != 0 {
				t.Errorf("%s public username/numeric hostname changed: %q => %q, %+v, %v", mode, input, got, report, err)
			}
		}
		for _, input := range []string{
			"ssh://ubuntu@10.0.0.1", "(https://db.internal)", "https://db.internal,",
			"https://db.internal;", "[https://db.internal]", "https://[2001:db8::17]",
			"(ssh://cache:6379)", "(https://db.internal/path_(part))",
		} {
			cfg := ruleConfig()
			cfg.Mode = mode
			e := New(cfg, nil)
			e.Detector = wholeURLDetector{}
			got, report, err := e.FilterWithReport(t.Context(), input)
			if err != nil || got == input || strings.Contains(got, "db.internal") || strings.Contains(got, "10.0.0.1") || strings.Contains(got, "2001:db8::17") {
				t.Errorf("%s endpoint leaked: %q => %q, %v", mode, input, got, err)
				continue
			}
			if strings.Contains(input, "ubuntu@") && !strings.Contains(got, "ubuntu@") {
				t.Errorf("username was hidden as credential: %q", got)
			}
			restored, _, err := e.Map.Restore(got, "", 4096)
			if err != nil || restored != input {
				t.Errorf("URL no longer round trips: %q => %q, %v", input, restored, err)
			}
			for _, hit := range report.Hits {
				if hit.RuleID == "" {
					t.Errorf("URL hit lacks rule evidence: %+v", hit)
				}
			}
			for _, suffix := range []string{")", ",", ";", "]", "/path_(part))"} {
				if strings.HasSuffix(input, suffix) && !strings.HasSuffix(got, suffix) {
					t.Errorf("URL punctuation lost: %q => %q", input, got)
				}
			}
		}
	}
}

func TestConfiguredSingleLabelAndOverlappingTargets(t *testing.T) {
	e := New(ruleConfig(), nil).WithNetworkTargets("cache", "prod", "prod.example.com", "example.test")
	for _, input := range []string{"host=cache", "cache:6379", "prod", "PROD.EXAMPLE.COM.", "https://example.test/path"} {
		got := e.Text(input)
		if got == input || strings.Contains(strings.ToLower(got), "prod.example.com") || strings.Contains(got, "example.test") {
			t.Fatalf("configured target leaked: %q => %q", input, got)
		}
		restored, _, err := e.Map.Restore(got, "", 4096)
		if err != nil || restored != input {
			t.Fatal("configured target cannot round trip", input, restored, err)
		}
	}
	for _, input := range []string{"sub.prod.example.com", "prod.example.com.evil", "notprod.example.com", "cache.worker", "othercache", "regex.test(x)"} {
		if got := e.Text(input); got != input {
			t.Errorf("target matcher cut larger name: %q => %q", input, got)
		}
	}
}

func TestHistoricalLogWordsReconsideredAndModelEmailURLContext(t *testing.T) {
	e := New(ruleConfig(), nil)
	input := "Dec 02 18:05:39 status:200 server error host=db"
	for _, value := range []string{"18", "status", "error", "db"} {
		alias := e.alias("DOMAIN", value)
		e.Map.CommitDetections(RedactReport{Hits: []Hit{{Alias: alias, Count: 1, Promote: true}}})
	}
	if got := e.Text(input); got != input {
		t.Fatal("old log aliases bypassed policy", got)
	}
	// The model can label URL userinfo as email rather than URL. Both labels
	// must preserve a public SSH username, independently of the rule scanner.
	cfg := ruleConfig()
	cfg.Mode = "rules+model"
	e = New(cfg, nil)
	e.Detector = modelInputDetector(func(_ context.Context, s string) ([]Span, error) {
		a := strings.Index(s, "git@github.com")
		if a < 0 {
			return nil, nil
		}
		return []Span{{Start: a, End: a + len("git@github.com"), Kind: "email", Score: 1}}, nil
	})
	input = "ssh://git@github.com/org/repo"
	got, err := e.Filter(t.Context(), input)
	if err != nil || got != input {
		t.Fatal("model email hid URL username", got, err)
	}
	alias := e.alias("EMAIL", "git@github.com")
	e.Map.CommitDetections(RedactReport{Hits: []Hit{{Alias: alias, Count: 1, Promote: true}}})
	if got := e.Text(input); got != input {
		t.Fatal("historical email hid URL username", got)
	}
	if got := e.Text("contact git@github.com"); got == "contact git@github.com" {
		t.Fatal("actual email lost protection")
	}
}

func BenchmarkNetworkOperationalLog(b *testing.B) {
	input := strings.Repeat("Dec 02 18:05:39 application[1735]: status:200 code:500 server error host unreachable\n", 1000)
	for _, name := range []string{"network-only", "all-rules"} {
		b.Run(name, func(b *testing.B) {
			cfg := ruleConfig()
			if name == "network-only" {
				cfg.Secrets, cfg.PII = false, false
			}
			e := New(cfg, nil).WithNetworkTargets("prod.example.com", "bastion.example.com", "cache")
			b.SetBytes(int64(len(input)))
			b.ReportAllocs()
			for b.Loop() {
				if got := e.Text(input); got != input {
					b.Fatal("operational log changed")
				}
			}
		})
	}
}
