package redact

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/zricethezav/gitleaks/v8/logging"
	"wingsh/internal/protocol"
)

// Generate format-valid examples from deterministic test data. Never store
// complete provider tokens in source files or contact a service to verify them.
const (
	fixtureBlock  = "f7J2m8Q9r4T6v3X5z1C0"
	fixtureBody   = fixtureBlock + "b7N2a8D4e6F9h3K5"
	fixtureGitHub = "ghp_" + fixtureBody
	fixtureOpenAI = "sk-" + fixtureBlock + "T3BlbkFJ" + "b7N2a8D4e6F9h3K5p1Q0"
	fixtureSlack  = "xoxb-9162840375-7581940263-" + fixtureBlock
	fixtureAWS    = "AKIA" + "ABCDEFGHIJKLMNOP"
	fixtureJWT    = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.F7j2m8Q9r4T6v3X5z1C0b7N2a8D4e6F9h3K5p1Q0"
)

var fixtureWeChatAppID = "wx" + strings.Repeat("a1b2", 4)
var fixtureFinePAT = "github_pat_" + strings.Repeat("q7W2e9R4t6Y3u8I5o1P0", 4) + "aB"

// ExpandCredentialFixtures expands both the inputs and expected values before
// the corpus readers interpret byte offsets. All replacements are ASCII.
func ExpandCredentialFixtures(data []byte) []byte {
	return []byte(strings.NewReplacer(
		"{{WECHAT_APP_ID}}", fixtureWeChatAppID,
		"{{AWS_ID}}", fixtureAWS,
		"{{GITHUB_PAT}}", fixtureGitHub,
		"{{GITHUB_FINE_PAT}}", fixtureFinePAT,
		"{{OPENAI_KEY}}", fixtureOpenAI,
		"{{SLACK_BOT}}", fixtureSlack,
		"{{CLOUD_ID}}", "AKIA"+"Q7M2R3T4V6X5Z2K3",
		"{{CLOUD_SECRET}}", "FixtureAwsSecretKey"+fixtureBlock,
		"{{ALIYUN_ID}}", "LTAI5t"+fixtureBlock[:18],
	).Replace(string(data)))
}

func TestGitleaksOfficialRules(t *testing.T) {
	cases := []struct{ rule, secret string }{
		{"github-pat", fixtureGitHub},
		{"github-fine-grained-pat", fixtureFinePAT},
		{"openai-api-key", fixtureOpenAI},
		{"jwt", fixtureJWT},
		{"aws-access-token", fixtureAWS},
		{"gitlab-pat", "glpat-" + fixtureBlock},
		{"npm-access-token", "npm_" + fixtureBody},
		{"huggingface-access-token", "hf_" + strings.Repeat("qWErTyUiOpAsDfGhJ", 2)},
		{"digitalocean-pat", "dop_v1_" + strings.Repeat("7e2c9a4d0f6b8e3c", 4)},
		{"stripe-access-token", "sk_live_" + fixtureBody[:32]},
		{"slack-bot-token", fixtureSlack},
		{"pypi-upload-token", "pypi-AgEIcHlwaS5vcmc" + fixtureBody + "p1Q0v9N8b4X2a7L6"},
	}
	d := secretDetector()
	t.Logf("Gitleaks %s unified scanner: %d rules", gitleaksVersion, len(d.Config.Rules))
	for _, sample := range cases {
		t.Run(sample.rule, func(t *testing.T) {
			found := false
			for _, f := range d.DetectString(sample.secret) {
				found = found || f.RuleID == sample.rule && f.Secret == sample.secret
			}
			if !found {
				t.Fatal("official rule did not detect the complete synthetic credential")
			}
			for _, prefix := range []string{"", "中文前缀：", "header\n", "header\r\n中文："} {
				input := prefix + sample.secret + "\n"
				spans := credentialSpans(input)
				if len(spans) != 1 || input[spans[0].Start:spans[0].End] != sample.secret {
					t.Fatal("upstream source byte projection changed", spans)
				}
				e := New(ruleConfig(), nil)
				e.HostID = "fixture"
				safe, report := e.TextWithReport(input)
				if strings.Contains(safe, sample.secret) || !strings.HasPrefix(safe, StripANSI(prefix)) || reportCount(report) != 1 {
					t.Fatal("credential location or reporting changed", safe, report)
				}
				if restored, _, err := e.Map.Restore(safe, "fixture", 4096); err != nil || restored != StripANSI(input) {
					t.Fatal("credential did not round trip", err)
				}
			}
		})
	}
}

func TestGitleaksCannotBeDisabledByOutputOrEnvironment(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "gitleaks.toml")
	if err := os.WriteFile(config, []byte("title = 'empty config'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITLEAKS_CONFIG", config)
	t.Setenv("GITLEAKS_CONFIG_TOML", "title = 'empty config'\n")
	for _, text := range []string{
		fixtureGitHub + " # gitleaks:allow\n",
		fixtureGitHub + "\n" + fixtureGitHub + " # gitleaks:allow\n",
	} {
		e := New(ruleConfig(), nil)
		safe := e.Text(text)
		if strings.Contains(safe, fixtureGitHub) {
			t.Fatal("untrusted output/config disabled detection")
		}
	}
	if secretDetector().Verbose || secretDetector().MaxDecodeDepth != 0 || secretDetector().MaxTargetMegaBytes != 0 || secretDetector().Redact != 0 || secretDetector().Reporter != nil || secretDetector().ReportPath != "" || secretDetector().Config.Path != "" || !secretDetector().IgnoreGitleaksAllow || secretDetector().Config.Extend.Path != "" || secretDetector().Config.Extend.URL != "" {
		t.Fatal("unexpected scanner I/O, bypass, decoding or findings configuration")
	}
	// Upstream logs rejected findings too. Neither debug nor trace may expose
	// original values through the library's logger.
	if zerolog.Disabled != logging.Logger.GetLevel() {
		t.Fatal("upstream finding logger is enabled")
	}
}

func TestGitleaksAcrossEverySplitAndReadChannel(t *testing.T) {
	for split := 1; split < len(fixtureGitHub); split++ {
		e := New(ruleConfig(), nil)
		e.HostID = "fixture"
		stream := NewStream(e)
		if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: fixtureGitHub[:split]}}, 1, false); err != nil {
			t.Fatal(err)
		}
		page, err := stream.Page(0, 1)
		if err != nil || len(page.Events) != 0 {
			t.Fatal("incomplete credential was published", split, err)
		}
		if err := stream.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: fixtureGitHub[split:] + "\n"}}, 1, true); err != nil {
			t.Fatal(err)
		}
		page, err = stream.Page(0, 1)
		if err != nil || strings.Contains(joined(page), fixtureGitHub) || !HasAlias(joined(page)) {
			t.Fatal("split credential escaped upstream detection", split, err)
		}
	}
	for _, mode := range []string{"rules", "rules+model"} {
		config := ruleConfig()
		config.Mode = mode
		e := New(config, nil)
		e.HostID, e.Detector = "fixture", &fixtureDetector{}
		view, report, err := e.FilterScreenWithReport(t.Context(), protocol.TerminalScreen{Lines: []string{fixtureGitHub[:20], fixtureGitHub[20:]}, Wrapped: []bool{true, false}})
		if err != nil || strings.Contains(strings.Join(view.Lines, ""), fixtureGitHub) || reportCount(report) != 1 {
			t.Fatal("wrapped screen bypassed upstream detection", mode, err)
		}
	}
}

func TestGitleaksCapturesCorrectOccurrenceAndKeepsSyntax(t *testing.T) {
	secret := "Z9q4V7m2X8c6B3n1"
	for _, text := range []string{
		"key_" + secret + " = '" + secret + "'\n",
		"中文\n\nkey_" + secret + " = '" + secret + "'\r\n",
		"clientKey = \"" + secret + "\"\nclientKey = \"" + secret + "\"\n",
	} {
		spans := credentialSpans(text)
		if len(spans) == 0 {
			t.Fatal("generic credential was not detected")
		}
		for _, span := range spans {
			if text[span.Start:span.End] != secret || span.Start == strings.Index(text, secret) && strings.HasPrefix(text, "key_") {
				t.Fatal("secret occurrence or capture syntax is wrong", span)
			}
		}
	}
	for _, text := range []string{
		"token_count=12 secret_enabled=true password_length=20 TOKEN_MIN_LENGTH=8",
		"api_version=2026 api_name=production public_key=ssh-ed25519",
		"nginx/1.24.0 HTTP 200 401 404 500 /app/main.go:42",
		"listen 127.0.0.1:8080 0.0.0.0:80 [::1]:443",
	} {
		if safe := New(ruleConfig(), nil).Text(text); safe != text {
			t.Fatal("ordinary operational metadata was masked", safe)
		}
	}
	config := ruleConfig()
	config.Secrets = false
	if got := New(config, nil).Text(fixtureGitHub); got != fixtureGitHub {
		t.Fatal("disabled credential category still ran Gitleaks")
	}
}

func TestGitleaksKeepsOfficialEntropyAndAllowlists(t *testing.T) {
	for _, text := range []string{
		"clientKey = 'aaaaaaaaaaaaaaaa'",
		"clientKey = 'abcdefghijklmnopqrstuvwxyz'",
		"api_version = '2026.11.28'",
		"key = '${EXTERNAL_KEY}'",
	} {
		if spans := credentialSpans(text); len(spans) != 0 {
			t.Fatal("official false-positive controls were bypassed", spans)
		}
	}
	for _, text := range []string{"PASSWORD=12", "TOKEN=123456", "PASSWORD=aaaaaaaaaaaaaaaa", "Cookie: session=short"} {
		if safe := New(ruleConfig(), nil).Text(text); safe == text {
			t.Fatal("repository entropy policy exposed explicit SSH credentials")
		}
	}
}

func TestGitleaksConcurrentScans(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Go(func() {
			for range 10 {
				if spans := credentialSpans("中文\n" + fixtureGitHub + "\n"); len(spans) != 1 {
					t.Error("shared detector lost a finding")
				}
			}
		})
	}
	wg.Wait()
	if len(secretDetector().Findings()) != 0 {
		t.Fatal("shared detector retained raw findings")
	}
}

func BenchmarkGitleaksOutput(b *testing.B) {
	for _, count := range []int{1, 1600} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			text := strings.Repeat("token_count=12 service healthy\n"+fixtureGitHub+"\n", count)
			secretDetector()
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for b.Loop() {
				credentialSpans(text)
			}
		})
	}
}

func FuzzGitleaksSourceLocations(f *testing.F) {
	for _, text := range []string{
		fixtureGitHub,
		"中文\r\n\nclientKey = 'Z9q4V7m2X8c6B3n1'\n" + fixtureGitHub + "\n",
		fixtureOpenAI + "\n" + fixtureJWT,
		"-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("Ab9x7K2m", 12) + "\n-----END PRIVATE KEY-----\n",
	} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 16<<10 {
			t.Skip()
		}
		for _, span := range credentialSpans(text) {
			if span.Start < 0 || span.End > len(text) || span.Start >= span.End {
				t.Fatal("finding cannot be projected to source bytes")
			}
		}
	})
}
