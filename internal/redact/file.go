package redact

import (
	"context"
	"strings"
)

// FilterFile preserves non-sensitive bytes and line endings. Each physical
// line of a multiline value has its own alias, so restoring a unified patch
// preserves both its line prefixes and hunk counts.
func (e *Engine) FilterFile(ctx context.Context, text string) (string, error) {
	spans, err := e.detect(ctx, text)
	if err != nil {
		return "", err
	}
	// Detect credentials split by terminal controls without rewriting the file.
	// The original pass also scans data inside literal control payloads.
	var offsets []int
	state := byte(0)
	plain := stripANSIProjected(text, &state, &offsets)
	if plain != text {
		for _, span := range e.Spans(plain) {
			part := e.fileDetection(detection{Span: span, engine: "rule", strong: true}, plain[span.Start:span.End])
			span.Start, span.End = offsets[span.Start], offsets[span.End-1]+1
			part.Start, part.End = span.Start, span.End
			spans = append(spans, part)
		}
		spans = mergeDetections(spans)
	}
	var lines []detection
	for _, span := range spans {
		span = e.fileDetection(span, text[span.Start:span.End])
		fragmented := strings.ContainsAny(text[span.Start:span.End], "\r\n")
		for start := span.Start; start < span.End; {
			end := span.End
			if at := strings.IndexAny(text[start:end], "\r\n"); at >= 0 {
				end = start + at
			}
			if end > start {
				part := span
				part.Start, part.End = start, end
				// Line fragments are reversible transport data, not independent
				// evidence that this literal is secret everywhere it occurs.
				part.fragmentOnly = fragmented
				lines = append(lines, part)
			}
			start = end + 1
		}
	}
	return e.replaceDetected(text, lines), nil
}

// A new per-line/control-preserving alias inherits source permission from the
// original known value. Merely observing it on another host cannot grant that
// host permission to restore it.
func (e *Engine) fileDetection(span detection, value string) detection {
	if !knownKind(span.Kind) {
		return span
	}
	e.Map.mu.Lock()
	defer e.Map.mu.Unlock()
	if source := e.Map.values[value]; source != nil && (!source.restricted || source.sources[e.HostID]) {
		span.Kind = source.kind
		span.engine = source.originEngine
	}
	return span
}
