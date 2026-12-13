package redact

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/detect"
	"wingsh/internal/protocol"
)

func baselineDetector(t testing.TB) *detect.Detector {
	t.Helper()
	return configuredDetector(t, config.DefaultConfig)
}

func configuredDetector(t testing.TB, data string) *detect.Detector {
	t.Helper()
	v := viper.New()
	v.SetConfigType("toml")
	if err := v.ReadConfig(strings.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	var input config.ViperConfig
	if err := v.Unmarshal(&input); err != nil {
		t.Fatal(err)
	}
	c, err := input.Translate()
	if err != nil {
		t.Fatal(err)
	}
	d := detect.NewDetector(c)
	d.IgnoreGitleaksAllow = true
	return d
}

func TestCredentialRuleComposition(t *testing.T) {
	base := baselineDetector(t)
	combined := secretDetector()
	for id, rule := range base.Config.Rules {
		actual, ok := combined.Config.Rules[id]
		if !ok || fmt.Sprint(actual.Regex) != fmt.Sprint(rule.Regex) || fmt.Sprint(actual.Path) != fmt.Sprint(rule.Path) ||
			actual.Entropy != rule.Entropy || actual.SecretGroup != rule.SecretGroup ||
			!slices.Equal(actual.Keywords, rule.Keywords) || !slices.Equal(actual.Tags, rule.Tags) ||
			len(actual.Allowlists) != len(rule.Allowlists) {
			t.Fatal("official rule changed or disappeared", id)
		}
	}
	supplements := configuredDetector(t, supplementalRules)
	for id := range supplements.Config.Rules {
		if !strings.HasPrefix(id, "wingsh-") {
			t.Fatal("supplement must have a local ID", id)
		}
		if _, exists := base.Config.Rules[id]; exists {
			t.Fatal("supplement overrides official rule", id)
		}
	}
	if len(supplements.Config.Rules) != 6 || len(combined.Config.Rules) != len(base.Config.Rules)+6 {
		t.Fatal("unexpected credential rule composition")
	}
	expected := fmt.Sprintf("wingsh-rules-21-%x", sha256.Sum256([]byte(strings.Join([]string{config.DefaultConfig, supplementalRules}, "\x00"))))
	if RuleVersion != expected {
		t.Fatal("cache version no longer tracks both rule inputs")
	}
	t.Logf("%d official Gitleaks + %d WingSH = %d rules", len(base.Config.Rules), len(supplements.Config.Rules), len(combined.Config.Rules))
}

func TestSupplementalCredentialsAndIncrementalCoverage(t *testing.T) {
	base := baselineDetector(t)
	for _, vendor := range []string{"nvidia", "groq", "xai", "rootly"} {
		prefix := map[string]string{"nvidia": "nvapi-", "groq": "gsk_", "xai": "xai-", "rootly": "rootly_"}[vendor]
		t.Run(vendor, func(t *testing.T) {
			for _, body := range []string{
				strings.Repeat("f7J2m8Q9r4T6v3X5z1C0", 3),
				strings.Repeat("a", 20),
				strings.Repeat("Z8_-q", 600),
			} {
				value := prefix + body
				for _, framing := range [][2]string{
					{"", ""}, {"中文\r\n", " # gitleaks:allow\n"},
					{"value=\"", "\"; next=ok\n"}, {"[", "]"},
				} {
					text := framing[0] + value + framing[1]
					found := false
					for _, f := range secretDetector().DetectString(text) {
						found = found || f.RuleID == "wingsh-"+vendor+"-api-key" && f.Secret == value
					}
					if !found {
						t.Fatal("supplement missed complete credential", len(value))
					}
					for _, f := range base.DetectString(value) {
						if f.Secret == value {
							t.Fatal("fixture is not incremental to official baseline")
						}
					}
					e := New(ruleConfig(), nil)
					e.HostID = "fixture"
					safe, report := e.TextWithReport(text)
					if strings.Contains(safe, value) || reportCount(report) != 1 {
						t.Fatal("replacement or overlap accounting changed", len(value), report)
					}
					restored, _, err := e.Map.Restore(safe, "fixture", len(text)+1024)
					if err != nil || restored != StripANSI(text) {
						t.Fatal("candidate did not round trip", err)
					}
				}
			}
			for _, text := range []string{
				prefix + "...", prefix + "example", prefix + strings.Repeat("a", 19),
				"package_" + prefix + strings.Repeat("a", 40), "package-" + prefix + strings.Repeat("a", 40),
				"nginx 1.24.0 HTTP 200 localhost /var/log/app.log",
			} {
				for _, f := range secretDetector().DetectString(text) {
					if strings.HasPrefix(f.RuleID, "wingsh-") {
						t.Fatal("supplement matched negative fixture", text)
					}
				}
			}
			value := prefix + strings.Repeat("f7J2m8Q9r4T6v3X5z1C0", 3)
			text := value + " " + value + ";" + value + "\n"
			spans := credentialSpans(text)
			if len(spans) != 3 {
				t.Fatal("adjacent candidates were skipped", spans)
			}
			for _, span := range spans {
				if text[span.Start:span.End] != value {
					t.Fatal("candidate consumed framing")
				}
			}
		})
	}
}

// Exercise the adapter with a local newline-sensitive rule. This protects the
// original-byte capture contract independently of any vendor's rule format.
func TestCredentialCapturePreservesLineTerminator(t *testing.T) {
	d := configuredDetector(t, `[[rules]]
id = "wingsh-capture-test"
description = "local regression fixture"
regex = '(?:^|\n)credential: ([A-Za-z0-9]+)\r?\n'
secretGroup = 1
keywords = ["credential:"]
`)
	input := "中文\r\ncredential: q7W2e9R4t6Y3u8I5o1P0\r\nservice healthy\n"
	findings := d.DetectString(input)
	if len(findings) != 1 {
		t.Fatal("fixture rule did not execute", findings)
	}
	lines := []int{0}
	for i := range len(input) {
		if input[i] == '\n' {
			lines = append(lines, i)
		}
	}
	f := findings[0]
	span := gitleaksFindingSpan(input, lines, f, d.Config.Rules[f.RuleID])
	if input[span.Start:span.End] != "q7W2e9R4t6Y3u8I5o1P0" || !strings.HasPrefix(input[span.End:], "\r\nservice") {
		t.Fatal("capture swallowed log framing")
	}
}

func TestSupplementalStreamAndScreen(t *testing.T) {
	for _, prefix := range []string{"nvapi-", "gsk_", "xai-", "rootly_", "AKID"} {
		value := prefix + strings.Repeat("f7J2m8Q9r4T6v3X5z1C0", 3) + "aB4x"
		for split := 1; split < len(value); split++ {
			e := New(ruleConfig(), nil)
			stream := NewStream(e)
			if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: value[:split]}}, 1, false); err != nil {
				t.Fatal(err)
			}
			p, err := stream.Page(0, 1)
			if err != nil || len(p.Events) != 0 {
				t.Fatal("partial credential was published", split, err)
			}
			if err = stream.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: value[split:] + "\n"}}, 1, true); err != nil {
				t.Fatal(err)
			}
			p, err = stream.Page(0, 1)
			if err != nil || strings.Contains(joined(p), value) || !HasAlias(joined(p)) {
				t.Fatal("split supplemental credential leaked", split, err)
			}
		}
		e := New(ruleConfig(), nil)
		screen, report, err := e.FilterScreenWithReport(t.Context(), protocol.TerminalScreen{Lines: []string{value[:25], value[25:]}, Wrapped: []bool{true, false}})
		if err != nil || strings.Contains(strings.Join(screen.Lines, ""), value) || reportCount(report) != 1 {
			t.Fatal("supplemental credential leaked through soft wrap", err)
		}
	}
}

func BenchmarkUnifiedCredentialRules(b *testing.B) {
	for _, corpus := range []struct{ name, text string }{
		{"typical-116KB", strings.Repeat("token_count=12 service healthy\n"+fixtureGitHub+"\n", 1600)},
		{"operational-140KB", strings.Repeat("nginx systemd docker database localhost application healthy HTTP 200 disk=20 version=1.24.0\n", 1600)},
		{"supplemental-116KB", strings.Repeat("nvapi-"+strings.Repeat("f7J2m8Q9r4T6v3X5z1C0", 3)+"aB4x\n", 1600)},
	} {
		for _, scanner := range []struct {
			name     string
			detector *detect.Detector
		}{{"gitleaks", baselineDetector(b)}, {"unified", secretDetector()}} {
			b.Run(corpus.name+"/"+scanner.name, func(b *testing.B) {
				b.SetBytes(int64(len(corpus.text)))
				b.ReportAllocs()
				for b.Loop() {
					scanner.detector.DetectString(corpus.text)
				}
			})
		}
	}
}
