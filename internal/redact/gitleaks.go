package redact

import (
	_ "embed"
	"slices"
	"strings"
	"sync"

	"github.com/rs/zerolog"
	"github.com/spf13/viper"
	"github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/detect"
	"github.com/zricethezav/gitleaks/v8/logging"
	"github.com/zricethezav/gitleaks/v8/report"
)

const gitleaksVersion = "8.30.1"

// Keep the official rules with their pinned dependency rather than a second
// copy that can drift from the detector version.
var gitleaksRules = config.DefaultConfig

//go:embed rules/wingsh.toml
var supplementalRules string

// Load only the pinned, embedded upstream config. Never read the user's cwd,
// environment, .gitleaksignore or baseline files as privacy bypass settings.
var secretDetector = sync.OnceValue(func() *detect.Detector {
	// Upstream trace logging includes original findings, including rejected
	// matches. This package's logger must stay silent at every log level.
	logging.Logger = zerolog.Nop()
	var input config.ViperConfig
	for i, data := range []string{gitleaksRules, supplementalRules} {
		v := viper.New()
		v.SetConfigType("toml")
		if err := v.ReadConfig(strings.NewReader(data)); err != nil {
			panic("invalid embedded credential rules: " + err.Error())
		}
		var source config.ViperConfig
		if err := v.Unmarshal(&source); err != nil {
			panic("invalid embedded credential rules: " + err.Error())
		}
		if i == 0 {
			input = source // Keep every official Gitleaks filter and entropy rule.
		} else {
			input.Rules = append(input.Rules, source.Rules...)
		}
	}
	cfg, err := input.Translate()
	if err != nil {
		panic("invalid embedded Gitleaks rules: " + err.Error())
	}
	d := detect.NewDetector(cfg)
	d.IgnoreGitleaksAllow = true
	// Scan literal output only: recursive decoding changes source offsets and
	// cannot be projected into reversible aliases without a separate contract.
	d.MaxDecodeDepth = 0
	return d
})

func credentialSpans(text string) []Span {
	d := secretDetector()
	findings := d.DetectString(text)
	if len(findings) == 0 {
		return nil
	}
	// Upstream columns count bytes from the preceding LF (not the following
	// byte); findings locate the full regex match, not its secret capture.
	lines := []int{0}
	for i := range len(text) {
		if text[i] == '\n' {
			lines = append(lines, i)
		}
	}
	spans := make([]Span, 0, len(findings))
	for _, f := range findings {
		if f.Secret != "" {
			span := gitleaksFindingSpan(text, lines, f, d.Config.Rules[f.RuleID])
			span.RuleID = f.RuleID
			spans = append(spans, span)
		}
	}
	// Both rule sources can detect the same value. Merge before aliasing and
	// reporting, so overlap never becomes a duplicate replacement or hit.
	return mergeSpans(spans)
}

// Unusable detector coordinates must hide source text, never terminate the
// process or silently discard a credential finding. Unknown lines hide the
// whole input; known lines include every line in a multiline finding.
func findingFallback(text string, lines []int, f report.Finding) Span {
	if f.StartLine < 0 || f.StartLine >= len(lines) || f.EndLine < f.StartLine || f.EndLine >= len(lines) {
		return Span{Start: 0, End: len(text), Kind: "SECRET", failClosed: true}
	}
	start := lines[f.StartLine]
	end := len(text)
	if f.EndLine+1 < len(lines) {
		end = lines[f.EndLine+1]
	}
	if start < 0 || start >= len(text) || start > end || end > len(text) || (start > 0 && text[start] != '\n') {
		return Span{Start: 0, End: len(text), Kind: "SECRET", failClosed: true}
	}
	if start > 0 {
		start++
	}
	if start >= end {
		return Span{Start: 0, End: len(text), Kind: "SECRET", failClosed: true}
	}
	return Span{Start: start, End: end, Kind: "SECRET", failClosed: true}
}

func gitleaksFindingSpan(text string, lines []int, f report.Finding, rule config.Rule) Span {
	fallback := func() Span { return findingFallback(text, lines, f) }
	if f.StartLine < 0 || f.StartLine >= len(lines) || f.EndLine < f.StartLine || f.EndLine >= len(lines) || rule.Regex == nil {
		return fallback()
	}
	base := lines[f.StartLine]
	// Validate before adding to prevent integer overflow and out-of-range slices.
	if base < 0 || base >= len(text) || f.StartColumn < 1 || f.StartColumn > len(text)-base {
		return fallback()
	}
	start := base + f.StartColumn - 1
	if f.StartLine+1 < len(lines) && start > lines[f.StartLine+1] {
		return fallback()
	}
	// Re-match original bytes: upstream trims LF from the reported match.
	groups := rule.Regex.FindStringSubmatchIndex(text[start:])
	if len(groups) < 2 || groups[0] != 0 || strings.Trim(text[start:start+groups[1]], "\n") != f.Match {
		return fallback()
	}
	group := rule.SecretGroup
	if group < 0 || group >= len(groups)/2 {
		return fallback()
	}
	if group == 0 && len(groups) > 2 {
		for i := 2; i < len(groups); i += 2 {
			if groups[i] >= 0 && groups[i+1] > groups[i] {
				group = i / 2
				break
			}
		}
	}
	if group > 0 {
		a, b := groups[group*2], groups[group*2+1]
		if a < 0 || b <= a {
			return fallback()
		}
		span := credentialCapture(text, start+a, start+b, rule)
		if strings.TrimSpace(text[start+a:start+b]) == "" && slices.Contains(rule.Tags, "wingsh-trim-secret-space") {
			return fallback()
		}
		return span
	}
	return credentialCapture(text, start, start+groups[1], rule)
}

func credentialCapture(text string, start, end int, rule config.Rule) Span {
	if start < 0 || start >= end || end > len(text) {
		return Span{Start: 0, End: len(text), Kind: "SECRET", failClosed: true}
	}
	// Preserve framing bytes for valid captures. Malformed whitespace-only
	// captures hide their entire line, including any neighbouring credential.
	if slices.Contains(rule.Tags, "wingsh-trim-secret-space") {
		value := text[start:end]
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			a := strings.LastIndexByte(text[:start], '\n') + 1
			b := len(text)
			if i := strings.IndexByte(text[end:], '\n'); i >= 0 {
				b = end + i
			}
			return Span{Start: a, End: b, Kind: "SECRET", failClosed: true}
		}
		start += strings.Index(value, trimmed)
		end = start + len(trimmed)
	}
	return Span{Start: start, End: end, Kind: "SECRET"}
}
