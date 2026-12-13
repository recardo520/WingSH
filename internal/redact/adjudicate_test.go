package redact

import (
	"context"
	"math"
	"strings"
	"testing"
	"wingsh/internal/protocol"
)

func TestDefaultConfidenceAndValidation(t *testing.T) {
	cfg, err := Normalize(Config{Mode: "rules+model"})
	if err != nil || cfg.ModelScore != .8 {
		t.Fatal(cfg, err)
	}
	for _, invalid := range []float32{.49, 1.01, float32(math.NaN()), float32(math.Inf(1))} {
		cfg.ModelScore = invalid
		if _, err := Normalize(cfg); err == nil {
			t.Fatal("invalid threshold accepted", invalid)
		}
	}
	for _, score := range []float32{.79, .8, .95} {
		e := New(ruleConfig(), nil)
		e.Config.Mode = "rules+model"
		e.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
			return []Span{{Start: 0, End: len(text), Kind: "private_person", Score: score}}, nil
		})
		safe, _, err := e.FilterWithReport(t.Context(), "Evelyn Parker")
		if err != nil || (safe != "Evelyn Parker") != (score >= .8) {
			t.Fatal(score, safe, err)
		}
		e.Config.ModelScore = .95
		safe, _, err = e.FilterWithReport(t.Context(), "Evelyn Parker")
		if err != nil || (safe != "Evelyn Parker") != (score >= .95) {
			t.Fatal("custom threshold ignored", score, safe, err)
		}
	}
	for _, score := range []float32{0, -1, 1.01, float32(math.NaN()), float32(math.Inf(1))} {
		e := New(ruleConfig(), nil)
		e.Config.Mode = "rules+model"
		e.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
			return []Span{{Start: 0, End: len(text), Kind: "private_person", Score: score}}, nil
		})
		if text, report, err := e.FilterWithReport(t.Context(), "Evelyn Parker"); err == nil || text != "" || len(report.Hits) > 0 {
			t.Fatal("invalid confidence released output", score, text, err)
		}
	}
}

func TestContextBoundariesPreserveAssignmentsAndEndpoints(t *testing.T) {
	input := `password="fixture-pass-A93"; timeout=30; enabled=true`
	e := New(ruleConfig(), nil)
	e.HostID = "fixture"
	e.Config.Mode = "rules+model"
	e.Detector = modelInputDetector(func(_ context.Context, text string) ([]Span, error) {
		return []Span{{Start: 0, End: len(text), Kind: "common_secret", Score: .99}}, nil
	})
	safe, report, err := e.FilterWithReport(t.Context(), input)
	if err != nil || strings.Contains(safe, "fixture-pass") || !strings.Contains(safe, `password="`) || !strings.HasSuffix(safe, `; timeout=30; enabled=true`) || len(report.Hits) != 1 || report.Hits[0].Engine != "rule+model" {
		t.Fatal(safe, report, err)
	}
	if restored, _, err := e.Map.Restore(safe, "fixture", 4096); err != nil || restored != input {
		t.Fatal(restored, err)
	}
	e = New(ruleConfig(), nil)
	for _, text := range []string{"/Applications/WingSH.app", "/src/main.cc:42", "file=widget.dev", "filename=build.run", "order=13800138000", "phone: previous line\norder=13800138000", "QWxhZGRpbjpvcGVuIHNlc2FtZTEyMzQ1Njc4OTA="} {
		if safe := e.Text(text); safe != text {
			t.Fatal("operational structure changed", text, safe)
		}
	}
	for _, text := range []string{"https://service.internal:443/health", "server_name edge.internal", "phone: 13800138000", "+86 13800138000", "PASSWORD=13800138000"} {
		if safe := e.Text(text); safe == text {
			t.Fatal("explicit evidence lost", text)
		}
	}
}

func TestExceptionsRespectCategoryHostAndExplicitEvidence(t *testing.T) {
	c := ruleConfig()
	c.AllowTerms = []AllowTerm{{Value: "10.23.45.67", Category: "network", HostID: "a"}, {Value: "user@example.com", Category: "pii"}}
	e := New(c, nil)
	e.HostID = "a"
	if safe := e.Text("10.23.45.67"); safe != "10.23.45.67" {
		t.Fatal(safe)
	}
	e.Config.Network = false
	if safe := e.Text("user@example.com"); safe != "user@example.com" {
		t.Fatal(safe)
	}
	e.Config.Network = true
	e.HostID = "b"
	if safe := e.Text("10.23.45.67"); safe == "10.23.45.67" {
		t.Fatal("scoped exception affected another host")
	}
	e.HostID = "a"
	if safe := e.Text("PASSWORD=10.23.45.67"); strings.Contains(safe, "10.23.45.67") {
		t.Fatal("exception overrode credential", safe)
	}
	e.Config.CustomTerms = []string{"10.23.45.67"}
	if safe := e.Text("10.23.45.67"); safe == "10.23.45.67" {
		t.Fatal("exception overrode user term")
	}
}

func TestPIIDisabledAppliesToKnownValuesAndRestores(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "fixture"
	_, report := e.TextWithReport("user@example.com")
	e.Map.CommitDetections(report)
	alias := report.Hits[0].Alias
	e.Map.CommitRestores([]string{alias})
	e.Config.PII = false
	e.Config.Network = false
	if safe := e.Text("user@example.com"); safe != "user@example.com" {
		t.Fatal("known/reference bypassed PII switch", safe)
	}
	if failure := e.Error(protocol.Fail("FIXTURE", "user@example.com"), nil); failure.Message != "user@example.com" {
		t.Fatal("PII switch bypassed in error projection", failure)
	}
	if _, err := e.Map.RestoreWithReport(alias, e.HostID, 4096, e.Config, false); DenyReason(err) != DenyCategory {
		t.Fatal("PII alias restored with protection off", err)
	}
}

func TestGlobalLearningRequiresDeliveryAndStrongFullEvidence(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "fixture"
	const value = "fictional-not-delivered-A93"
	_, report := e.TextWithReport("TOKEN=" + value)
	if safe := e.Text(value); safe != value {
		t.Fatal("allocation published pending evidence", safe)
	}
	e.Map.CommitDetections(report)
	if safe := e.Text(value); safe == value {
		t.Fatal("accepted strong evidence not published")
	}
	// A broad model hit may be conservatively masked in this response, but its
	// ordinary prefix must never become a global sensitive literal.
	input := "ordinary explanation TOKEN=fictional-actual-A93"
	e.Config.Mode = "rules+model"
	e.Detector = modelInputDetector(func(context.Context, string) ([]Span, error) {
		return []Span{{Start: 0, End: len(input), Kind: "common_secret", Score: .99}}, nil
	})
	_, report, err := e.FilterWithReport(t.Context(), input)
	if err != nil || len(report.Hits) != 1 || report.Hits[0].Promote {
		t.Fatal("model extension marked strong", report, err)
	}
	e.Map.CommitDetections(report)
	if hits := e.knownSpans(input); len(hits) != 0 {
		t.Fatal("model extension leaked into global index", hits)
	}
}
