package redact

import (
	"context"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

type modelInputDetector func(context.Context, string) ([]Span, error)

func (modelInputDetector) Version() string { return "model-input-fixture" }
func (d modelInputDetector) Detect(ctx context.Context, text string) ([]Span, error) {
	return d(ctx, text)
}

func TestModelInputReceivesOriginalCredentialsAndUnicode(t *testing.T) {
	for _, display := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "display"}[display], func(t *testing.T) {
			config := ruleConfig()
			config.Mode = "rules+model"
			var mapper *Mapper
			if display {
				mapper = NewDisplayMapper()
			}
			e := New(config, mapper)
			e.HostID = "fixture"
			input := "前🙂 TOKEN=fictional-first 联系人：张三；TOKEN=fictional-second 姓名：张三。"
			e.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
				if text != input {
					t.Fatal("model did not receive the original credential context", text)
				}
				return (&fixtureDetector{}).Detect(t.Context(), text)
			})
			safe, report, err := e.FilterWithReport(t.Context(), input)
			if err != nil || strings.Contains(safe, "张三") || strings.Contains(safe, "fictional-") || reportCount(report) != 4 || !strings.Contains(safe, "前🙂") {
				t.Fatal("model spans or reports shifted", safe, report, err)
			}
			if !display {
				restored, _, err := e.Map.Restore(safe, "fixture", 4096)
				if err != nil || restored != input {
					t.Fatal("compaction changed conversion values", restored, err)
				}
			}
		})
	}
}

func TestModelInputCrossingMasksKeepsUnprotectedNeighbors(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	e := New(config, nil)
	e.HostID = "fixture"
	alias := e.Map.Alias("SECRET", "fictional-hidden")
	input := "张" + alias + "三"
	e.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
		if text != "张<mask>三" {
			t.Fatal(text)
		}
		return []Span{{Start: 0, End: len(text), Kind: "private_person", Score: 1}}, nil
	})
	spans, err := e.modelSpans(t.Context(), input)
	if err != nil || len(spans) != 2 || input[spans[0].Start:spans[0].End] != "张" || input[spans[1].Start:spans[1].End] != "三" {
		t.Fatal("cross-mask model detection was lost or overwrote an alias", spans, err)
	}
	// Detection confined to any part of the internal marker must never alter
	// the externally visible alias or generate additional hit evidence.
	e.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
		at := strings.Index(text, modelMask)
		return []Span{{Start: at + 1, End: at + len(modelMask) - 1, Kind: "common_secret", Score: 1}}, nil
	})
	spans, err = e.modelSpans(t.Context(), input)
	if err != nil || len(spans) != 0 {
		t.Fatal("internal marker became a new sensitive value", spans, err)
	}
}

func TestModelInputRejectsInvalidCompactOffsets(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	for _, invalid := range []Span{{Start: -1, End: 1, Kind: "private_person", Score: 1}, {Start: 0, End: 1000, Kind: "private_person", Score: 1}, {Start: 1, End: 2, Kind: "private_person", Score: 1}, {Start: 0, End: 0, Kind: "private_person", Score: 1}} {
		e := New(config, nil)
		e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) { return []Span{invalid}, nil })
		safe, report, err := e.FilterWithReport(t.Context(), "张三 TOKEN=fictional-hidden")
		if err == nil || safe != "" || len(report.Hits) != 0 {
			t.Fatal("invalid compact offset did not fail closed", invalid, safe, err)
		}
	}
}

func TestModelInputLongRepeatedCredentialsRetainReportsAndTail(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	e := New(config, nil)
	e.HostID = "fixture"
	e.Detector = modelInputDetector(func(ctx context.Context, text string) ([]Span, error) {
		if strings.Contains(text, AliasPrefix) || strings.Count(text, "TOKEN=fictional_oversize_A9x7 ") != 1200 || !strings.Contains(text, "张三") {
			t.Fatal("model input lost the original long-output context", len(text))
		}
		return (&fixtureDetector{}).Detect(ctx, text)
	})
	s := NewStream(e)
	raw := strings.Repeat("TOKEN=fictional_oversize_A9x7 ", 1200) + "联系人：张三\n"
	if err := s.AppendContext(t.Context(), []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: raw}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, report, err := s.PageWithReport(0, 1)
	if err != nil || strings.Contains(joined(page), "fictional_") || strings.Contains(joined(page), "张三") || reportCount(report) != 1201 {
		t.Fatal("long model output lost protection or attribution", reportCount(report), err)
	}
}
