package core

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
)

type OutputSearchMatch struct {
	Seq        uint64 `json:"seq"`
	Stream     string `json:"stream"`
	Text       string `json:"text"`
	CrossChunk bool   `json:"cross_chunk,omitempty"`
}
type OutputSearchPage struct {
	Matches           []OutputSearchMatch       `json:"matches"`
	NextAfter         uint64                    `json:"next_after"`
	HasMore           bool                      `json:"has_more"`
	Coverage          string                    `json:"coverage"`
	FirstAvailableSeq uint64                    `json:"first_available_seq"`
	LastSeq           uint64                    `json:"last_seq"`
	Log               *protocol.OutputLogStatus `json:"log,omitempty"`
}

// Desktop-only literal search, bounded per call. It searches retained history
// through the same paged output owner and reports gaps instead of claiming full coverage.
func (c *Core) JobOutputSearch(id, query string, after uint64, limit int) (OutputSearchPage, error) {
	result := OutputSearchPage{Matches: []OutputSearchMatch{}, NextAfter: after, Coverage: "retained_history"}
	if query == "" || len(query) > 256 || !utf8.ValidString(query) || limit < 0 || limit > 100 {
		return result, protocol.Fail("INVALID_ARGUMENT", "搜索词须为 1–256 字节；每页最多 100 条事件")
	}
	if limit == 0 {
		limit = 50
	}
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	cursor := uint64(0)
	if after > 256 {
		cursor = after - 256
	}
	tails := map[string]string{}
	bytes := 0
	for pages := 0; pages < 16; pages++ {
		page, err := c.outputContext(ctx, protocol.ListParams{ID: id, After: cursor}, true)
		if err != nil {
			return result, err
		}
		result.Log = page.Log
		result.FirstAvailableSeq = page.FirstAvailableSeq
		result.LastSeq = page.LastSeq
		for _, event := range page.Events {
			prefix := tails[event.Stream]
			text := prefix + event.Text
			if event.Seq > after {
				index := strings.Index(text, query)
				// Ignore a hit completely contained in the preceding event's lookbehind.
				for index >= 0 && index+len(query) <= len(prefix) {
					offset := index + 1
					next := strings.Index(text[offset:], query)
					if next < 0 {
						index = -1
					} else {
						index = offset + next
					}
				}
				if index >= 0 {
					begin, end := max(0, index-160), min(len(text), index+len(query)+160)
					for begin > 0 && !utf8.RuneStart(text[begin]) {
						begin--
					}
					for end < len(text) && !utf8.RuneStart(text[end]) {
						end++
					}
					result.Matches = append(result.Matches, OutputSearchMatch{Seq: event.Seq, Stream: event.Stream, Text: text[begin:end], CrossChunk: index < len(prefix)})
				}
				result.NextAfter = event.Seq
				bytes += len(event.Text)
			}
			tail := max(0, len(text)-len(query)+1)
			tails[event.Stream] = text[tail:]
			if len(result.Matches) >= limit || bytes >= 1<<20 {
				result.HasMore = event.Seq < page.LastSeq || page.HasMore
				return result, nil
			}
		}
		result.NextAfter = max(result.NextAfter, page.NextAfter)
		if !page.HasMore {
			return result, nil
		}
		if page.NextAfter <= cursor {
			return result, protocol.Fail("STORAGE_UNAVAILABLE", "历史输出游标没有前进")
		}
		cursor = page.NextAfter
	}
	result.HasMore = true
	return result, nil
}
