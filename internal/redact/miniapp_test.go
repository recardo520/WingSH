package redact

import (
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestTencentAndMiniAppCredentialsAcrossReadPaths(t *testing.T) {
	for _, sample := range []struct {
		name, input string
		values      []string
	}{
		{"tencent-id", "SecretId=AKID" + strings.Repeat("a", 32), []string{"AKID" + strings.Repeat("a", 32)}},
		{"tencent-bare-id", "AKID" + strings.Repeat("a", 32), []string{"AKID" + strings.Repeat("a", 32)}},
		{"tencent-sdk", `{"secretId":"fictional-id","secretKey":"fictional-key","token":"fictional-sts"}`, []string{"fictional-id", "fictional-key", "fictional-sts"}},
		{"tencent-env", "TENCENTCLOUD_SECRET_ID=fictional-id\nTENCENTCLOUD_SECRET_KEY=fictional-key", []string{"fictional-id", "fictional-key"}},
		{"wechat-json", `{"AppSecret":"fictional-secret","session_key":"fictional-session==","access_token":"fictional-access"}`, []string{"fictional-secret", "fictional-session==", "fictional-access"}},
		{"wechat-properties", "wechat.miniapp.appSecret=fictional-secret", []string{"fictional-secret"}},
		{"wechat-compact", "WX_APPSECRET=fictional-secret\nSESSIONKEY=fictional-session", []string{"fictional-secret", "fictional-session"}},
		{"wechat-aes", "EncodingAESKey: fictional-aes", []string{"fictional-aes"}},
		{"wechat-payment", "apiV3Key=fictional-v3\napiv3_key=fictional-key\nmch_key=fictional-mch", []string{"fictional-v3", "fictional-key", "fictional-mch"}},
		{"qq", "QQ_APP_SECRET=fictional-secret\nQQ_SESSION_KEY=fictional-session", []string{"fictional-secret", "fictional-session"}},
		{"douyin", `{"app_secret":"fictional-secret","session_key":"fictional-session"}`, []string{"fictional-secret", "fictional-session"}},
		{"baidu", "client_secret: fictional-secret\naccess_token: fictional-token", []string{"fictional-secret", "fictional-token"}},
		{"kuaishou", "appSecret: fictional-secret\nrefreshToken: fictional-refresh", []string{"fictional-secret", "fictional-refresh"}},
		{"alipay", "appPrivateKey=fictional-private\nALIPAY_PRIVATE_KEY=fictional-key", []string{"fictional-private", "fictional-key"}},
		{"env-ampersand", "APP_SECRET=fictional&a=b#tail", []string{"fictional&a=b#tail"}},
		{"json-quotes", `{"appSecret":"fictional\"quote&tail","sessionKey":"fictional\\path"}`, []string{`fictional\"quote&tail`, `fictional\\path`}},
	} {
		for _, channel := range []string{"text", "screen", "byte-stream"} {
			t.Run(sample.name+"/"+channel, func(t *testing.T) {
				e := New(ruleConfig(), nil)
				e.HostID = "fixture"
				input := sample.input + "\n"
				var safe string
				switch channel {
				case "text":
					safe = e.Text(input)
				case "screen":
					screen, err := e.FilterScreen(t.Context(), protocol.TerminalScreen{Lines: strings.Split(input, "\n")})
					if err != nil {
						t.Fatal(err)
					}
					safe = strings.Join(screen.Lines, "\n")
				case "byte-stream":
					stream := NewStream(e)
					for i := range len(input) {
						err := stream.Append([]protocol.OutputEvent{{Seq: uint64(i + 1), Stream: "stdout", Text: input[i : i+1]}}, 1, i == len(input)-1)
						if err != nil {
							t.Fatal(err)
						}
						if i < len(input)-1 && !strings.Contains(input[:i+1], "\n") {
							page, err := stream.Page(0, 1)
							if err != nil || len(page.Events) != 0 {
								t.Fatal("partial credential published", err)
							}
						}
					}
					page, err := stream.Page(0, 1)
					if err != nil {
						t.Fatal(err)
					}
					safe = joined(page)
				}
				for _, value := range sample.values {
					if strings.Contains(safe, value) {
						t.Fatal("credential leaked", channel)
					}
				}
				if !HasAlias(safe) {
					t.Fatal("expected reversible credential alias")
				}
				restored, _, err := e.Map.Restore(safe, "fixture", 8192)
				if err != nil || restored != input {
					t.Fatalf("round trip changed syntax: %q, %v", restored, err)
				}
			})
		}
	}
}

func TestMiniAppPublicConfigurationRemainsReadable(t *testing.T) {
	for _, input := range []string{
		`{"appid":"` + fixtureWeChatAppID + `","client_key":"public-miniapp","grant_type":"client_credential"}`,
		"appId=" + fixtureWeChatAppID + "\nappVersion=1.24.0\napiPath=/sns/jscode2session\n",
		"token_count=12\nsecret_enabled=true\nsession_key_length=24\nappSecretLength=32\nsecretIdLength=36\n",
		"accessTokenExpiresIn=7200\nsecretKeyVersion=2\nEncodingAESKeyEnabled=true\n",
		"AKIDexample\npackage_AKID" + strings.Repeat("a", 32),
	} {
		e := New(ruleConfig(), nil)
		if safe := e.Text(input); safe != input {
			t.Fatalf("public configuration changed: %q => %q", input, safe)
		}
	}
}

func TestMiniAppCredentialURLPreservesOtherParameters(t *testing.T) {
	for _, value := range []string{"fictional-secret", "fictional%26secret%3Dtail", "fictional+secret/with=padding=="} {
		input := "https://api.weixin.qq.com/sns/jscode2session?appid=" + fixtureWeChatAppID + "&secret=" + value + "&grant_type=authorization_code#documentation"
		c := ruleConfig()
		c.Network = false
		e := New(c, nil)
		e.HostID = "fixture"
		safe := e.Text(input)
		if strings.Contains(safe, value) || !strings.Contains(safe, "?appid="+fixtureWeChatAppID+"&secret=") || !strings.Contains(safe, "&grant_type=authorization_code#documentation") {
			t.Fatal("URL credential leaked or public query parameters lost", safe)
		}
		restored, _, err := e.Map.Restore(safe, "fixture", 4096)
		if err != nil || restored != input {
			t.Fatal("URL raw bytes changed", err)
		}
	}
}

func TestTencentCandidateDoesNotTruncateLongOrAdjacentIDs(t *testing.T) {
	value := "AKID" + strings.Repeat("aB7z", 80)
	input := value + ";" + value
	spans := credentialSpans(input)
	if len(spans) != 2 {
		t.Fatal("adjacent identifiers lost", spans)
	}
	for _, span := range spans {
		if input[span.Start:span.End] != value {
			t.Fatal("identifier was truncated")
		}
	}
}
