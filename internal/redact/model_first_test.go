package redact

import (
	"context"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestModelFirstOriginalContextAndSingleReplacement(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	for _, channel := range []string{"filter", "screen", "stream"} {
		t.Run(channel, func(t *testing.T) {
			engine := New(config, nil)
			engine.HostID = "fixture"
			input := "TOKEN=fictional-first 姓名：张三\nPASSWORD=fictional-rule-only\n"
			calls := 0
			engine.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
				calls++
				if text != input {
					t.Fatalf("model received changed context: %q", text)
				}
				var spans []Span
				for _, entity := range []struct{ value, kind string }{{"fictional-first", "common_secret"}, {"张三", "private_person"}} {
					at := strings.Index(text, entity.value)
					spans = append(spans, Span{Start: at, End: at + len(entity.value), Kind: entity.kind, Score: 1})
				}
				return spans, nil
			})
			var safe string
			var report RedactReport
			var err error
			switch channel {
			case "filter":
				safe, report, err = engine.FilterWithReport(t.Context(), input)
			case "screen":
				var view protocol.TerminalScreen
				view, report, err = engine.FilterScreenWithReport(t.Context(), protocol.TerminalScreen{Lines: strings.Split(input, "\n")})
				safe = strings.Join(view.Lines, "\n")
			case "stream":
				stream := NewStream(engine)
				err = stream.AppendContext(t.Context(), []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input[:8]}, {Seq: 2, Stream: "stdout", Text: input[8:]}}, 1, true)
				if err == nil {
					var page protocol.OutputPage
					page, report, err = stream.PageWithReport(0, 1)
					safe = joined(page)
				}
			}
			if err != nil || calls != 1 || strings.Contains(safe, "fictional-") || strings.Contains(safe, "张三") {
				t.Fatal(safe, err, calls)
			}
			counts := map[string]int64{}
			for _, h := range report.Hits {
				counts[h.Engine] += h.Count
			}
			if counts["model_only"] != 1 || counts["rule+model"] != 1 || counts["rule"] != 1 || reportCount(report) != 3 {
				t.Fatal("duplicate or incorrect attribution", report)
			}
			restored, _, err := engine.Map.Restore(safe, "fixture", 4096)
			if err != nil || restored != input {
				t.Fatal("lost original bytes", restored, err)
			}
		})
	}
}

func TestModelFirstFailureDoesNotPublishRulesOrCandidates(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	engine := New(config, nil)
	engine.Detector = &fixtureDetector{fail: true}
	input := "TOKEN=fictional-secret\n"
	out, report, err := engine.FilterWithReport(t.Context(), input)
	entries, _, _, _ := engine.Map.Stats()
	if err == nil || out != "" || len(report.Hits) != 0 || entries != 0 {
		t.Fatal("failure allocated or published candidates", out, report, entries, err)
	}
	stream := NewStream(engine)
	if err := stream.AppendContext(t.Context(), []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true); err == nil {
		t.Fatal("model failure accepted")
	}
	page, report, err := stream.PageWithReport(0, 1)
	if err != nil || len(page.Events) != 0 || len(report.Hits) != 0 || stream.Safe != 0 {
		t.Fatal("unprocessed bytes became readable", page, err)
	}
}

func TestModelFirstStreamFailureAcrossStreamsRetriesOriginalBatch(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	engine := New(config, nil)
	engine.HostID = "fixture"
	fail := true
	engine.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
		if fail && strings.Contains(text, "stdout-secret") {
			return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "fixture")
		}
		return nil, nil
	})
	stream := NewStream(engine)
	events := []protocol.OutputEvent{{Seq: 1, Stream: "stderr", Text: "TOKEN=stderr-secret\n"}, {Seq: 2, Stream: "stdout", Text: "TOKEN=stdout-secret\n"}}
	if err := stream.AppendContext(t.Context(), events, 1, true); err == nil {
		t.Fatal("partial inference succeeded")
	}
	page, report, err := stream.PageWithReport(0, 1)
	entries, _, _, _ := engine.Map.Stats()
	if err != nil || len(page.Events) != 0 || len(report.Hits) != 0 || entries != 0 {
		t.Fatal("failed multi-stream batch published candidates", page, report, entries, err)
	}
	fail = false
	if err := stream.AppendContext(t.Context(), nil, 1, true); err != nil {
		t.Fatal(err)
	}
	page, report, err = stream.PageWithReport(0, 1)
	if err != nil || len(page.Events) != 2 || reportCount(report) != 2 || strings.Contains(joined(page), "stdout-secret") || strings.Contains(joined(page), "stderr-secret") {
		t.Fatal("original batch could not be retried safely", page, report, err)
	}
}

func TestCommittedModelOnlyValueDoesNotPolluteKnownIndex(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	engine := New(config, nil)
	engine.HostID = "fixture"
	input := "Contact: Alice Morgan"
	engine.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
		at := strings.Index(text, "Alice Morgan")
		return []Span{{Start: at, End: at + len("Alice Morgan"), Kind: "private_person", Score: 1}}, nil
	})
	_, first, err := engine.FilterWithReport(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	engine.Map.RecordCommittedHits("fixture", first, time.Now())
	engine.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return nil, nil })
	safe, again, err := engine.FilterWithReport(t.Context(), input)
	if err != nil || safe != input || len(again.Hits) != 0 {
		t.Fatal("weak model candidate polluted later responses", again, err)
	}
}

func TestModelAndRulesOverlapUnionKeepsStrictProvenance(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	engine := New(config, nil)
	engine.HostID = "fixture"
	input := "TOKEN=fictional-secret-value"
	engine.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) {
		return []Span{{Start: 6, End: len(input) - 6, Kind: "private_person", Score: 1}}, nil
	})
	safe, report, err := engine.FilterWithReport(t.Context(), input)
	if err != nil || strings.Contains(safe, "fictional") || len(report.Hits) != 1 || report.Hits[0].Engine != "rule+model" || report.Hits[0].Category != "secret" {
		t.Fatal(safe, report, err)
	}
	if _, _, err := engine.Map.Restore(strings.TrimPrefix(safe, "TOKEN="), "other-host", 4096); err == nil {
		t.Fatal("merged detection lost host restriction")
	}
}

func TestModelIPShapedCredentialKeepsHostRestriction(t *testing.T) {
	for _, network := range []bool{false, true} {
		config := ruleConfig()
		config.Mode, config.Network = "rules+model", network
		engine := New(config, nil)
		engine.HostID = "fixture"
		input := "The legacy credential is 10.23.45.67"
		engine.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) {
			at := strings.Index(input, "10.23.45.67")
			return []Span{{Start: at, End: len(input), Kind: "common_secret", Score: 1}}, nil
		})
		safe, report, err := engine.FilterWithReport(t.Context(), input)
		if err != nil || strings.Contains(safe, "10.23.45.67") || len(report.Hits) != 1 || report.Hits[0].Category != "secret" {
			t.Fatal("IP-shaped model credential lost protection", safe, report, err)
		}
		if _, _, err := engine.Map.Restore(aliasPattern.FindString(safe), "other-host", 4096); err == nil {
			t.Fatal("IP-shaped credential became cross-host network data")
		}
	}
}
