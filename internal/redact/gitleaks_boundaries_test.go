package redact

import (
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/report"
)

func TestGitleaksInvalidFindingFailsClosed(t *testing.T) {
	text := "healthy\ncredential=secret-value\nnext healthy\n"
	// Build the same preceding-LF table as the production adapter.
	lines := []int{0}
	for i := range text {
		if text[i] == '\n' {
			lines = append(lines, i)
		}
	}
	finding := report.Finding{StartLine: 1, EndLine: 1, StartColumn: 2, Match: "credential=secret-value", Secret: "secret-value"}
	rule := config.Rule{Regex: regexp.MustCompile(`credential=(\S+)`), SecretGroup: 1}
	cases := []struct {
		name   string
		mutate func(*report.Finding, *config.Rule)
	}{
		{"negative line", func(f *report.Finding, _ *config.Rule) { f.StartLine = -1 }},
		{"missing line", func(f *report.Finding, _ *config.Rule) { f.StartLine = 99 }},
		{"negative end line", func(f *report.Finding, _ *config.Rule) { f.EndLine = -1 }},
		{"missing end line", func(f *report.Finding, _ *config.Rule) { f.EndLine = 99 }},
		{"zero column", func(f *report.Finding, _ *config.Rule) { f.StartColumn = 0 }},
		{"overflow column", func(f *report.Finding, _ *config.Rule) { f.StartColumn = math.MaxInt }},
		{"column beyond line", func(f *report.Finding, _ *config.Rule) { f.StartColumn = 30 }},
		{"mismatch", func(f *report.Finding, _ *config.Rule) { f.Match = "wrong" }},
		{"missing regex", func(_ *report.Finding, r *config.Rule) { r.Regex = nil }},
		{"overflow capture", func(_ *report.Finding, r *config.Rule) { r.SecretGroup = math.MaxInt }},
		{"negative capture", func(_ *report.Finding, r *config.Rule) { r.SecretGroup = -1 }},
		{"unmatched capture", func(_ *report.Finding, r *config.Rule) {
			r.Regex = regexp.MustCompile(`credential=secret-value(other)?`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, r := finding, rule
			tc.mutate(&f, &r)
			span := gitleaksFindingSpan(text, lines, f, r)
			safe := New(ruleConfig(), NewDisplayMapper()).Replace(text, []Span{span})
			if strings.Contains(safe, "secret-value") {
				t.Fatal("malformed finding leaked its line", safe)
			}
			if f.StartLine == 1 && f.EndLine == 1 && !strings.Contains(safe, "next healthy") {
				t.Fatal("fallback consumed unrelated lines", safe)
			}
		})
	}
}

func TestCredentialCaptureInvalidBoundsAndWhitespace(t *testing.T) {
	text := "healthy\npassword=   \t\r\nhealthy\n"
	r := config.Rule{Tags: []string{"wingsh-trim-secret-space"}}
	for _, bounds := range [][2]int{{-1, 2}, {1, math.MaxInt}, {5, 2}, {0, 0}, {17, 22}} {
		span := credentialCapture(text, bounds[0], bounds[1], r)
		if span.Start < 0 || span.End > len(text) || span.Start >= span.End {
			t.Fatal("invalid fallback bounds", span)
		}
		if safe := New(ruleConfig(), NewDisplayMapper()).Replace(text, []Span{span}); strings.Contains(safe, "password=") {
			t.Fatal("capture did not fail closed", safe)
		}
	}
	multi := "healthy\nsecret-first\nsecret-second\nhealthy"
	span := findingFallback(multi, []int{0, 7, 20, 34}, report.Finding{StartLine: 1, EndLine: 2})
	if value := multi[span.Start:span.End]; !strings.Contains(value, "secret-first") || !strings.Contains(value, "secret-second") {
		t.Fatal("multiline fallback leaked a continuation", value)
	}
	for _, lines := range [][]int{nil, {-1}, {len(text)}, {math.MaxInt}} {
		span := gitleaksFindingSpan(text, lines, report.Finding{Match: "bad"}, config.Rule{})
		if span.Start != 0 || span.End != len(text) {
			t.Fatal("unknown location did not hide the entire input", span)
		}
	}
}

func TestGitleaksFallbackSurvivesResponseFilters(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "fixture"
	existing := e.alias("SECRET", "already-hidden")
	text := "healthy\npassword=untrusted " + existing + " secret_value=still-secret\nnext healthy"
	lines := []int{0, 7, strings.LastIndexByte(text, '\n')}
	span := gitleaksFindingSpan(text, lines, report.Finding{StartLine: 1, EndLine: 1, StartColumn: 0}, config.Rule{})
	spans := e.filterExceptions(text, excludeConfigSyntax(text, withoutProtected(text, []Span{span}), false))
	var report RedactReport
	safe := e.WithReport(&report).replaceDetected(text, mergeDetections(detections(spans, "rule")))
	if len(report.Hits) != 2 {
		t.Fatal("fallback fragments lost coverage", safe, report)
	}
	if safe != "healthy\n"+strings.Join([]string{report.Hits[0].Alias, existing, report.Hits[1].Alias}, "")+"\nnext healthy" {
		t.Fatal("fallback did not cover its complete line around the protected alias", safe)
	}
	for _, hit := range report.Hits {
		if hit.Promote {
			t.Fatal("uncertain fallback became global detection evidence")
		}
	}
	for _, hit := range report.Hits {
		if _, _, err := e.Map.Restore(hit.Alias, "fixture", len(text)+64); err != nil {
			t.Fatal("fallback lost source-host attribution", err)
		}
	}
}
