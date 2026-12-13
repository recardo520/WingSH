package redact

import (
	"strings"
	"unicode/utf8"
)

// MappingContext contains only already-redacted display text. It is never
// persisted, included in telemetry reports, or used for restoration rights.
type MappingContext struct {
	Before   string `json:"before"`
	After    string `json:"after"`
	HostID   string `json:"host_id"`
	Channel  string `json:"channel"`
	SourceID string `json:"source_id"`
}

func mappingContextBytes(c *MappingContext) int {
	if c == nil {
		return 0
	}
	return len(c.Before) + len(c.After) + len(c.HostID) + len(c.Channel) + len(c.SourceID) + 128
}

// Retain one recent example per entity, only after a delivery has committed.
// Display metadata shares the existing bounded observation budget; it cannot
// consume alias-conversion capacity or grant permission on another host.
func (m *Mapper) RecordCommittedContexts(host, channel, source, safe string, report RedactReport) {
	contexts := mappingContexts(safe, report)
	if len(contexts) == 0 {
		return
	}
	source = contextHead(source, 256)
	m.mu.Lock()
	defer m.mu.Unlock()
	for alias, context := range contexts {
		v := m.aliases[alias]
		if v == nil || v.hitCount == 0 || !v.observedHosts[host] {
			continue
		}
		context.HostID, context.Channel, context.SourceID = host, channel, source
		delta := mappingContextBytes(&context) - mappingContextBytes(v.context)
		if m.observationBytes+delta > 4<<20 {
			continue
		}
		m.observationBytes += delta
		v.context = &context
	}
}

func mappingContexts(safe string, report RedactReport) map[string]MappingContext {
	wanted := map[string]bool{}
	for _, hit := range report.Hits {
		if hit.Count > 0 && hit.Alias != "" {
			wanted[hit.Alias] = true
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	// Compact every alias before clipping a snippet. Otherwise a neighbouring
	// alias can be cut in half and look like an unexplained random string.
	const mask = "[已脱敏]"
	var text strings.Builder
	positions := map[string]int{}
	pos := 0
	for _, at := range aliasPattern.FindAllStringIndex(safe, -1) {
		text.WriteString(safe[pos:at[0]])
		alias := safe[at[0]:at[1]]
		if wanted[alias] {
			if _, exists := positions[alias]; !exists {
				positions[alias] = text.Len()
			}
		}
		text.WriteString(mask)
		pos = at[1]
	}
	text.WriteString(safe[pos:])
	compact := text.String()
	result := make(map[string]MappingContext, len(positions))
	for alias, at := range positions {
		before, after := compact[:at], compact[at+len(mask):]
		clipped := len(before) > 288
		if clipped {
			start := len(before) - 288
			for !utf8.RuneStart(before[start]) {
				start++
			}
			before = before[start:]
		}
		after = contextHead(after, 72)
		if line := strings.LastIndexAny(before, "\r\n"); line >= 0 {
			before = before[line+1:]
			clipped = false
		}
		if line := strings.IndexAny(after, "\r\n"); line >= 0 {
			after = after[:line]
		}
		// Clip a bounded byte window first, then at UTF-8 rune boundaries; avoid
		// allocating the entire long line once for every entity it contains.
		runes := []rune(before)
		if len(runes) > 72 {
			before = string(runes[len(runes)-72:])
			clipped = true
		} else {
			before = string(runes)
		}
		if clipped {
			before = "…" + before
		}
		result[alias] = MappingContext{Before: strings.Clone(before), After: strings.Clone(after)}
	}
	return result
}

func contextHead(s string, limit int) string {
	clipped := false
	if len(s) > limit*4 {
		clipped = true
		end := limit * 4
		for !utf8.RuneStart(s[end]) {
			end--
		}
		s = s[:end]
	}
	runes := []rune(s)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	if clipped {
		return string(runes) + "…"
	}
	return string(runes)
}
