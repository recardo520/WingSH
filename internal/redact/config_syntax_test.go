package redact

import (
	"context"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestConfigSyntaxPreservedAcrossAllReadPaths(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		for _, input := range []string{
			"application-miniapp.properties\napplication.properties\nmessages.properties\n",
			"wechat.miniapp.app=example-app-id\n",
			"secret: ${HX_MINIAPP_SECRET:}\n",
			"secret: ${HX_MINIAPP_SECRET}\n",
			"secret: ${HX_MINIAPP_SECRET:-}\n",
		} {
			for _, channel := range []string{"filter", "screen", "stream"} {
				t.Run(mode+"/"+channel+"/"+strings.TrimSpace(input), func(t *testing.T) {
					config := ruleConfig()
					config.Mode = mode
					engine := New(config, nil)
					// Exercise syntax protection even when the model misclassifies each
					// complete filename, property key or reference prefix as sensitive.
					engine.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
						var spans []Span
						for _, value := range []string{"application-miniapp.properties", "application.properties", "messages.properties", "wechat.miniapp.app", "${HX_MINIAPP_SECRET:", "${HX_MINIAPP_SECRET}", "${HX_MINIAPP_SECRET:-}"} {
							at := strings.Index(text, value)
							if at >= 0 {
								spans = append(spans, Span{Start: at, End: at + len(value), Kind: "common_secret", Score: 1})
							}
						}
						return spans, nil
					})
					var safe string
					var err error
					switch channel {
					case "filter":
						safe, err = engine.Filter(t.Context(), input)
					case "screen":
						var view protocol.TerminalScreen
						view, err = engine.FilterScreen(t.Context(), protocol.TerminalScreen{Lines: strings.Split(input, "\n")})
						safe = strings.Join(view.Lines, "\n")
					case "stream":
						stream := NewStream(engine)
						err = stream.AppendContext(t.Context(), []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true)
						if err == nil {
							var page protocol.OutputPage
							page, err = stream.Page(0, 1)
							safe = joined(page)
						}
					}
					if err != nil || safe != input {
						t.Fatalf("ordinary config changed: %q => %q, %v", input, safe, err)
					}
				})
			}
		}
	}
}

func TestReferenceDefaultsAndExplicitSecretsRemainProtected(t *testing.T) {
	for _, input := range []string{
		"secret: ${HX_MINIAPP_SECRET:fictional-default}",
		"secret: ${HX_MINIAPP_SECRET:-fictional-default}",
		"secret: ${OUTER:${INNER:fictional-default}}",
		"secret: ${OUTER:${INNER:}fictional-default}",
		`{"secret":"${HX_MINIAPP_SECRET:fictional-default}"}`,
	} {
		engine := New(ruleConfig(), nil)
		engine.HostID = "fixture"
		safe := engine.Text(input)
		if strings.Contains(safe, "fictional-default") || !strings.Contains(safe, "${") || !strings.HasSuffix(safe, input[len(input)-1:]) {
			t.Fatal("default leaked or syntax lost", input, safe)
		}
		restored, _, err := engine.Map.Restore(safe, "fixture", 4096)
		if err != nil || restored != input {
			t.Fatal("reference cannot round trip", input, safe, restored, err)
		}
	}
	for _, input := range []string{"https://application.internal/health", "hostname=application.internal", "PASSWORD=application.properties", "PASSWORD=wechat.miniapp.app", "PASSWORD=127.0.0.1:80"} {
		if safe := New(ruleConfig(), nil).Text(input); safe == input {
			t.Fatal("syntax exception bypassed explicit sensitive context", input)
		}
	}
	config := ruleConfig()
	config.CustomTerms = []string{"application.properties", "${HX_MINIAPP_SECRET:}"}
	engine := New(config, nil)
	for _, input := range config.CustomTerms {
		if safe := engine.Text(input); safe == input {
			t.Fatal("syntax exception bypassed custom protection", input)
		}
	}
}

func TestModelCannotMaskSafeEndpointPortButRulesKeepCredentials(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	for _, input := range []string{"listen on 0.0.0.0:80", "listen on 127.0.0.1:8080", "listen on [::1]:8080"} {
		engine := New(config, nil)
		engine.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) {
			at := strings.LastIndexByte(input, ':') + 1
			return []Span{{Start: at, End: len(input), Kind: "common_secret", Score: 1}}, nil
		})
		safe, err := engine.Filter(t.Context(), input)
		if err != nil || safe != input {
			t.Fatal("safe endpoint port masked", safe, err)
		}
	}
}

func TestConfigSyntaxDoesNotRevivePreviouslyMisclassifiedValues(t *testing.T) {
	engine := New(ruleConfig(), nil)
	engine.HostID = "fixture"
	engine.alias("DOMAIN", "application.properties")
	engine.alias("DOMAIN", "wechat.miniapp.app")
	engine.alias("SECRET", "${HX_MINIAPP_SECRET:")
	input := "application.properties\nwechat.miniapp.app=fixture\nsecret: ${HX_MINIAPP_SECRET:}\n"
	safe, report := engine.TextWithReport(input)
	if safe != input || reportCount(report) != 0 {
		t.Fatal("old false-positive mappings overrode config syntax", safe, report)
	}
	stream := NewStream(engine)
	if err := stream.AppendContext(t.Context(), []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, report, err := stream.PageWithReport(0, 1)
	if err != nil || joined(page) != input || reportCount(report) != 0 {
		t.Fatal("page recheck revived old false positives", page, report, err)
	}
}
