package redact

import (
	"sort"
	"strings"
)

// The tokenizer recognizes <mask> as one token. Opaque conversion aliases are
// already protected: their random bytes add no detection evidence. Compact only
// those ranges, keeping all surrounding text and a byte projection for results.
const modelMask = "<mask>"

type modelInputPart struct {
	start, end    int
	originalStart int
	originalEnd   int
	masked        bool
}

func compactModelInput(text string, protected [][2]int) (string, []modelInputPart) {
	if len(protected) == 0 {
		return text, nil
	}
	sort.Slice(protected, func(i, j int) bool { return protected[i][0] < protected[j][0] })
	var out strings.Builder
	var parts []modelInputPart
	appendPart := func(start, end int, masked bool) {
		if start == end {
			return
		}
		at := out.Len()
		if masked {
			out.WriteString(modelMask)
		} else {
			out.WriteString(text[start:end])
		}
		parts = append(parts, modelInputPart{at, out.Len(), start, end, masked})
	}
	pos := 0
	for i := 0; i < len(protected); {
		start, end := protected[i][0], protected[i][1]
		i++
		for i < len(protected) && protected[i][0] <= end {
			end = max(end, protected[i][1])
			i++
		}
		appendPart(pos, start, false)
		appendPart(start, end, true)
		pos = end
	}
	appendPart(pos, len(text), false)
	return out.String(), parts
}

// A detection inside a mask projects to its complete protected range. The
// normal protected-range subtraction then removes it; detections crossing a
// mask retain the unprotected text on both sides without shifting UTF-8 bytes.
func projectModelSpan(span Span, parts []modelInputPart) Span {
	if len(parts) == 0 {
		return span
	}
	first := parts[sort.Search(len(parts), func(i int) bool { return parts[i].end > span.Start })]
	last := parts[sort.Search(len(parts), func(i int) bool { return parts[i].end >= span.End })]
	if first.masked {
		span.Start = first.originalStart
	} else {
		span.Start = first.originalStart + span.Start - first.start
	}
	if last.masked {
		span.End = last.originalEnd
	} else {
		span.End = last.originalStart + span.End - last.start
	}
	return span
}

// Reuse the linear multi-pattern scanner: rescanning an entire large log once
// per detected value would turn repetitive-log protection into quadratic work.
// Values remain request-local and are never added to the reversible mapper here.
func SpreadModelSpans(text string, spans []Span) []Span {
	seen := map[string]Span{}
	values := []knownValue{}
	for _, span := range spans {
		value := text[span.Start:span.End]
		if len(value) >= 8 && seen[value].End == 0 {
			seen[value] = span
			values = append(values, knownValue{value: value, kind: span.Kind, eligible: true, referenced: true})
		}
	}
	if len(values) == 0 {
		return spans
	}
	out := append([]Span(nil), spans...)
	for _, span := range buildKnownIndex(values).scan(text, true) {
		span.Kind = strings.TrimPrefix(span.Kind, "REFERENCED:")
		span.Score = seen[text[span.Start:span.End]].Score
		out = append(out, span)
	}
	return out
}
