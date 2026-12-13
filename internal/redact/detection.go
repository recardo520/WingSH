package redact

import (
	"context"
	"sort"
	"strings"
)

type detection struct {
	Span
	engine       string
	strong       bool
	fragmentOnly bool
}

func detections(spans []Span, engine string) []detection {
	out := make([]detection, len(spans))
	for i, span := range spans {
		out[i] = detection{Span: span, engine: engine, strong: engine == "rule"}
	}
	return out
}

// Both detectors see the same text. No alias is allocated until inference has
// succeeded; provenance distinguishes joint hits from independent model additions.
func (e *Engine) detect(ctx context.Context, text string) ([]detection, error) {
	var out []detection
	if e.Config.Mode == "rules+model" {
		spans, err := e.modelSpans(ctx, text)
		if err != nil {
			return nil, err
		}
		out = detections(spans, "model_only")
	}
	out = append(out, detections(e.Spans(text), "rule")...)
	return mergeDetections(out), nil
}

func mergeDetections(spans []detection) []detection {
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	out := make([]detection, 0, len(spans))
	for _, v := range spans {
		if len(out) == 0 || v.Start >= out[len(out)-1].End {
			out = append(out, v)
			continue
		}
		prior := &out[len(out)-1]
		// Do not globally learn weak model-only extensions around a rule hit.
		prior.strong = prior.strong && (v.End <= prior.End || v.strong) || v.strong && v.Start <= prior.Start && v.End >= prior.End
		prior.End = max(prior.End, v.End)
		prior.failClosed = prior.failClosed || v.failClosed
		if prior.engine != v.engine {
			prior.engine = "rule+model"
		}
		if prior.RuleID == "" {
			prior.RuleID = v.RuleID
		}
		if v.Score > prior.Score {
			prior.Score = v.Score
		}
		// Union the complete protected range, retaining the stricter category
		// and provenance rules even when the model supplied its first evidence.
		if kindPriority(v.Kind) > kindPriority(prior.Kind) || kindPriority(v.Kind) == kindPriority(prior.Kind) && knownKind(prior.Kind) && !knownKind(v.Kind) {
			prior.Kind = v.Kind
			if v.RuleID != "" {
				prior.RuleID = v.RuleID
			}
		}
	}
	return out
}

func (e *Engine) detectedAlias(v detection, value string) string {
	copy := *e
	copy.reportEngine = v.engine
	copy.reportRuleID = v.RuleID
	copy.reportScore = v.Score
	copy.reportWeak = !v.strong || v.failClosed
	return copy.aliasWithEvidence(v.Kind, value, v.fragmentOnly)
}

func (e *Engine) replaceDetected(text string, spans []detection) string {
	e, release := e.scopeAliases()
	defer release()
	var out strings.Builder
	pos := 0
	for _, v := range spans {
		out.WriteString(text[pos:v.Start])
		out.WriteString(e.detectedAlias(v, text[v.Start:v.End]))
		pos = v.End
	}
	out.WriteString(text[pos:])
	return out.String()
}
