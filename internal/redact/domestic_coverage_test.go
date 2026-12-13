package redact

import (
	"strings"
	"testing"
	"wingsh/internal/protocol"
)

func TestDomesticCredentialParts(t *testing.T) {
	key := strings.Repeat("f7J2m8Q9r4T6v3X5z", 2)
	secret := strings.Repeat("q7W2e9R4t6Y3u8I5o", 2)
	for _, sample := range []struct {
		name, input string
		values      []string
	}{
		{"deepseek", "deepseek: sk-" + strings.Repeat("7e2c9a4d0f6b8e3c", 2) + "\n", []string{"sk-" + strings.Repeat("7e2c9a4d0f6b8e3c", 2)}},
		{"alibaba", "ALIBABA_ACCESS_KEY_ID=LTAI" + key[:20] + "\nALIBABA_SECRET_KEY=" + secret[:30] + "\n", []string{"LTAI" + key[:20], secret[:30]}},
		{"agora", "agora key: " + strings.ToLower(key) + "\nagora secret: " + strings.ToLower(secret) + "\n", []string{strings.ToLower(key), strings.ToLower(secret)}},
		{"faceplusplus", "faceplusplus api key: " + key + "\nfaceplusplus api secret: " + secret + "\n", []string{key, secret}},
		{"lark-app", "lark app id: cli_" + key[:16] + "\nlark app secret: " + secret + "\n", []string{secret}},
		{"lark-tenant", "lark tenant token: t-" + key + "\n", []string{"t-" + key}},
		{"lark-user", "lark user token: u-" + key + "\n", []string{"u-" + key}},
		{"lark-app-token", "lark app token: a-" + key + "\n", []string{"a-" + key}},
		{"feishu-app", "飞书 app id: cli_" + key[:16] + "\n飞书 app secret: " + secret + "\n", []string{secret}},
		{"feishu-tenant", "feishu tenant token: t-" + key + "\n", []string{"t-" + key}},
		{"shengwang", "声网 key: " + strings.ToLower(key) + "\n声网 secret: " + strings.ToLower(secret) + "\n", []string{strings.ToLower(key), strings.ToLower(secret)}},
		{"facepp", "facepp api key: " + key + "\nfacepp api secret: " + secret + "\n", []string{key, secret}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			check := func(e *Engine, output string) {
				t.Helper()
				for _, v := range sample.values {
					if strings.Contains(output, v) {
						t.Fatal("credential part leaked")
					}
				}
				restored, _, err := e.Map.Restore(output, "fixture", 8192)
				if err != nil || restored != StripANSI(sample.input) {
					t.Fatal("credential parts did not round trip", err)
				}
			}
			e := New(ruleConfig(), nil)
			e.HostID = "fixture"
			check(e, e.Text(sample.input))
			for split := 1; split < len(sample.input); split++ {
				e := New(ruleConfig(), nil)
				e.HostID = "fixture"
				stream := NewStream(e)
				if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: sample.input[:split]}}, 1, false); err != nil {
					t.Fatal(err)
				}
				if err := stream.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: sample.input[split:]}}, 1, true); err != nil {
					t.Fatal(err)
				}
				p, err := stream.Page(0, 1)
				if err != nil {
					t.Fatal(err)
				}
				check(e, joined(p))
			}
		})
	}
}
