package redact

import (
	"context"
	"sort"
	"strings"

	"wingsh/internal/protocol"
)

type pendingPart struct {
	seq   uint64
	bytes int
}
type streamLine struct {
	text   string
	parts  []pendingPart
	long   bool
	pemEnd string
	table  tablePIIState
	ansi   byte
}
type safeEvent struct {
	report     RedactReport
	event      protocol.OutputEvent
	pending    int
	tableSpans []Span
}
type streamPart struct {
	seq        uint64
	start, end int
}

// Stream has no client cursor. Readers share stable event cursors, while known
// values learned elsewhere are also protected when rereading cached output.
// The owner serializes Append/Page with its own per-task mutex.
type Stream struct {
	Engine         *Engine
	Last           uint64
	Safe           uint64
	First          uint64
	ModelCalls     uint64
	literalIndex   *knownIndex
	literalVersion uint64
	events         map[uint64]*safeEvent
	lines          map[string]*streamLine
}

func NewStream(e *Engine) *Stream {
	return &Stream{Engine: e, First: 1, events: map[uint64]*safeEvent{}, lines: map[string]*streamLine{}}
}

// DiscardBefore bounds historical-reader caches without discarding unresolved
// stream state. Callers retain page-boundary context before advancing this floor.
func (s *Stream) DiscardBefore(first uint64) {
	first = min(first, s.Safe+1)
	for seq := s.First; seq < first; seq++ {
		delete(s.events, seq)
	}
	s.First = max(s.First, first)
}

func (s *Stream) Append(events []protocol.OutputEvent, first uint64, final bool) error {
	return s.AppendContext(context.Background(), events, first, final)
}
func (s *Stream) AppendContext(ctx context.Context, events []protocol.OutputEvent, first uint64, final bool) error {
	previous := s.Engine
	engine, release := previous.scopeAliases()
	s.Engine = engine
	defer func() { s.Engine = previous; release() }()
	if first > 1 && s.Last < first-1 {
		return protocol.Fail("REDACTION_CONTEXT_LOST", "脱敏前置输出已丢失，无法安全重建检测上下文")
	}
	s.refreshMultilineIndex()
	for _, ev := range events {
		if ev.Seq <= s.Last {
			continue
		}
		if ev.Seq != s.Last+1 {
			return protocol.Fail("REDACTION_CONTEXT_LOST", "脱敏输出序列不连续")
		}
		s.Last = ev.Seq
		copy := ev
		copy.Text = ""
		copy.Data = nil
		line := s.lines[ev.Stream]
		if line == nil {
			line = &streamLine{}
			s.lines[ev.Stream] = line
		}
		text := stripANSI(ev.Text, &line.ansi)
		s.events[ev.Seq] = &safeEvent{event: copy, pending: len(text)}
		if text != "" {
			line.text += text
			line.parts = append(line.parts, pendingPart{ev.Seq, len(text)})
		}
		if err := s.flush(ctx, line, false); err != nil {
			return err
		}
	}
	// Recheck unresolved context even when there are no new events (for example,
	// after another task learned a value or a previous read hit the size limit).
	for _, line := range s.lines {
		if err := s.flush(ctx, line, final); err != nil {
			return err
		}
	}
	ready := s.Safe
	for seq := s.Safe + 1; seq <= s.Last; seq++ {
		ev := s.events[seq]
		if ev == nil || ev.pending > 0 {
			break
		}
		ready = seq
	}
	if s.Engine.Config.Mode == "rules+model" {
		if err := s.modelBatch(ctx, ready); err != nil {
			return err
		}
	} else {
		s.Safe = ready
	}
	// Evicted original events are no longer addressable by callers. Keep only
	// unresolved fragments needed to finish a logical line/PEM block safely.
	for seq := s.First; seq < first && seq <= s.Safe; seq++ {
		delete(s.events, seq)
	}
	s.First = max(s.First, min(first, s.Safe+1))
	return nil
}

func (s *Stream) refreshMultilineIndex() {
	k, version := s.Engine.Map.knownSnapshot()
	if s.literalIndex != nil && s.literalVersion == version {
		return
	}
	values := []knownValue{}
	for _, v := range k.values[1:] {
		if !strings.Contains(v.value, "\n") {
			continue
		}
		if !v.referenced && !s.Engine.Config.Secrets && v.kind == "SECRET" {
			continue
		}
		values = append(values, v)
	}
	s.literalVersion = version
	for _, term := range s.Engine.Config.CustomTerms {
		if strings.Contains(term, "\n") {
			values = append(values, knownValue{value: term, kind: "CUSTOM", eligible: true})
		}
	}
	s.literalIndex = buildKnownIndex(values)
}

func (s *Stream) flush(ctx context.Context, line *streamLine, final bool) error {
	for len(line.text) > 0 {
		n := strings.IndexByte(line.text, '\n') + 1
		pem := pemStart.FindStringIndex(line.text)
		maskingPEM := line.pemEnd != ""
		closedPEM := false
		if maskingPEM {
			if at := strings.Index(line.text, line.pemEnd); at >= 0 {
				n = at + len(line.pemEnd)
				closedPEM = true
			} else if final {
				n = len(line.text)
			} else {
				// Retain only enough bytes to recognize an END marker split
				// across events. A mismatched key type must never end masking.
				n = len(line.text) - len(line.pemEnd) + 1
				if n <= 0 {
					return nil
				}
			}
		} else if s.Engine.Config.Secrets && pem != nil && (n == 0 || pem[0] < n) {
			if end := pemBlockEnd(line.text, pem); end >= 0 {
				n = end
			} else if !final && len(line.text) <= 64<<10 {
				return nil
			} else if !final {
				line.pemEnd = strings.Replace(line.text[pem[0]:pem[1]], "BEGIN", "END", 1)
				continue
			} else {
				n = len(line.text)
			}
		} else if n == 0 && !final && len(line.text) <= 64<<10 {
			return nil
		}
		if n == 0 {
			n = len(line.text)
		}
		if !maskingPEM && !line.long {
			n = s.literalIndex.multilineCut(line.text, n, final)
			if n == 0 {
				if len(line.text) > 64<<10 {
					return protocol.Fail("QUOTA_EXCEEDED", "跨行敏感值匹配上下文超过 64 KiB")
				}
				return nil
			}
		}
		text := line.text[:n]
		var safe string
		var report RedactReport
		var tableSpans []Span
		if s.Engine.Config.Enabled() && s.Engine.Config.PII {
			tableSpans = s.Engine.filterExceptions(text, line.table.spans(text))
		}
		if maskingPEM {
			safe = "<REDACTED_PEM_BLOCK>"
			report.Hits = append(report.Hits, Hit{Category: "secret", Engine: "rule", Count: 1})
		} else if line.long {
			safe = ""
		} else if len(text) > 64<<10 {
			// A delimiter-free value may extend arbitrarily beyond the window.
			// Mask the entire overlong logical line rather than expose a prefix
			// whose classification could change when the remaining bytes arrive.
			safe = "<REDACTED_LONG_LINE>"
			report.Hits = append(report.Hits, Hit{Category: "secret", Engine: "rule", Count: 1})
			line.long = !strings.HasSuffix(text, "\n") && !final
		} else if s.Engine.Config.Mode == "rules+model" {
			// Keep complete original logical lines behind the Safe cursor until
			// modelBatch has successfully detected and replaced the whole batch.
			// No reader can observe these unprocessed bytes, including on error.
			safe = text
		} else {
			spans := append(s.Engine.Spans(text), tableSpans...)
			safe = s.Engine.reporting(&report).Replace(text, spans)
		}
		if line.long && strings.HasSuffix(text, "\n") {
			line.long = false
			safe += "\n"
		}
		remaining, last := n, uint64(0)
		for remaining > 0 && len(line.parts) > 0 {
			part := &line.parts[0]
			take := min(remaining, part.bytes)
			s.events[part.seq].pending -= take
			part.bytes -= take
			remaining -= take
			last = part.seq
			if part.bytes == 0 {
				line.parts = line.parts[1:]
			}
		}
		if last != 0 {
			if s.Engine.Config.Mode == "rules+model" && safe == text {
				base := len(s.events[last].event.Text)
				for _, span := range tableSpans {
					span.Start += base
					span.End += base
					s.events[last].tableSpans = append(s.events[last].tableSpans, span)
				}
			}
			s.events[last].event.Text += safe
			s.events[last].report.Add(report)
		}
		line.text = line.text[n:]
		if closedPEM {
			line.pemEnd = ""
		}
	}
	return nil
}

func (s *Stream) Page(after, first uint64) (protocol.OutputPage, error) {
	p, _, err := s.PageWithReport(after, first)
	return p, err
}
func (s *Stream) PageWithReport(after, first uint64) (protocol.OutputPage, RedactReport, error) {
	previous := s.Engine
	engine, release := previous.scopeAliases()
	s.Engine = engine
	defer func() { s.Engine = previous; release() }()
	extra := map[uint64]RedactReport{}
	p := protocol.OutputPage{Redacted: true, Events: []protocol.OutputEvent{}, FirstAvailableSeq: first, LastSeq: s.Last, NextAfter: after}
	if after > s.Last {
		return p, RedactReport{}, protocol.Fail("INVALID_ARGUMENT", "游标超过当前输出末尾")
	}
	if after < first-1 {
		err := protocol.Fail("CURSOR_EXPIRED", "输出已超出内存保留窗口")
		err.Details["first_available_seq"] = first
		return p, RedactReport{}, err
	}
	size := 0
	for seq := after + 1; seq <= s.Safe; seq++ {
		v := s.events[seq]
		if v == nil {
			return p, RedactReport{}, protocol.Fail("REDACTION_CONTEXT_LOST", "脱敏视图上下文已丢失")
		}
		event := v.event
		// A sequence is indivisible. Allow one expanded event up to the CLI's
		// delivery cap instead of deleting its content at the normal page size.
		if len(p.Events) >= 128 || len(p.Events) > 0 && size+len(event.Text) > 64<<10 {
			p.HasMore = true
			break
		}
		if !s.Engine.aliasUse.Pin(event.Text) {
			return protocol.OutputPage{}, RedactReport{}, protocol.Fail("REDACTION_ALIAS_EXPIRED", "缓存中的代号已过期，请重新读取原始输出生成代号")
		}
		p.Events = append(p.Events, event)
		size += len(event.Text)
		p.NextAfter = seq
	}
	if len(p.Events) > 0 {
		if err := s.projectPage(p.Events, after, p.NextAfter, extra); err != nil {
			return protocol.OutputPage{}, RedactReport{}, err
		}
		// Alias expansion can enlarge a page. Apply the wire limit again without
		// advancing over an event that the caller has not actually received.
		size = 0
		for i := range p.Events {
			event := &p.Events[i]
			if len(event.Text) > 256<<10 {
				return protocol.OutputPage{}, RedactReport{}, protocol.Fail("QUOTA_EXCEEDED", "单个脱敏事件超过 256 KiB；未删除内容或推进游标")
			}
			if i > 0 && size+len(event.Text) > 64<<10 {
				p.Events = p.Events[:i]
				p.NextAfter = p.Events[i-1].Seq
				p.HasMore = true
				break
			}
			size += len(event.Text)
		}
	}
	if s.Safe < s.Last {
		if next := s.events[s.Safe+1]; next != nil && next.pending == 0 {
			p.HasMore = true
		}
	}
	var report RedactReport
	for _, ev := range p.Events {
		all := RedactReport{}
		all.Add(s.events[ev.Seq].report)
		all.Add(extra[ev.Seq])
		report.ModelPartial = report.ModelPartial || all.ModelPartial
		for _, h := range all.Hits {
			h.Seq = ev.Seq
			report.Hits = append(report.Hits, h)
		}
	}
	p.ModelPartial = report.ModelPartial
	p.PreparedThrough = s.Safe
	p.Preparing = len(p.Events) == 0 && s.Safe < s.Last
	return p, report, nil
}

// Recheck only this page plus enough context to cover the longest known value
// and its boundary bytes. Keep the rule/model cache immutable: later pages and
// independent readers need the original safe fragments to recognize a value
// spanning their cursor. Never concatenate the entire retained task history.
func (s *Stream) projectPage(events []protocol.OutputEvent, after, end uint64, reports map[uint64]RedactReport) error {
	k, _ := s.Engine.Map.knownSnapshot()
	if k.maxBytes == 0 {
		return nil
	}
	streams := map[string]bool{}
	for _, ev := range events {
		streams[ev.Stream] = true
	}
	for stream := range streams {
		before, err := s.pageContext(stream, after, -1, k.maxBytes+1)
		if err != nil {
			return err
		}
		afterText, err := s.pageContext(stream, end+1, 1, k.maxBytes+1)
		if err != nil {
			return err
		}
		var buffer strings.Builder
		buffer.WriteString(before)
		var parts []streamPart
		for i, ev := range events {
			if ev.Stream != stream {
				continue
			}
			start := buffer.Len()
			buffer.WriteString(ev.Text)
			parts = append(parts, streamPart{uint64(i), start, buffer.Len()})
		}
		buffer.WriteString(afterText)
		text := buffer.String()
		spans := mergeSpans(s.Engine.knownSpansWith(text, k))
		s.projectParts(text, parts, spans, "rule", func(index uint64, text string, report RedactReport) {
			events[index].Text = text
			reports[events[index].Seq] = report
		})
	}
	return nil
}

func (s *Stream) pageContext(stream string, seq uint64, direction int, limit int) (string, error) {
	var pieces []string
	for seq >= s.First && seq <= s.Safe && limit > 0 {
		ev := s.events[seq]
		if ev == nil {
			return "", protocol.Fail("REDACTION_CONTEXT_LOST", "脱敏视图上下文已丢失")
		}
		if ev.event.Stream == stream && len(ev.event.Text) > 0 {
			text := ev.event.Text
			if len(text) > limit {
				if direction < 0 {
					text = text[len(text)-limit:]
				} else {
					text = text[:limit]
				}
			}
			pieces = append(pieces, text)
			limit -= len(text)
		}
		if direction < 0 {
			seq--
		} else {
			seq++
		}
	}
	if direction < 0 {
		for a, b := 0, len(pieces)-1; a < b; a, b = a+1, b-1 {
			pieces[a], pieces[b] = pieces[b], pieces[a]
		}
	}
	return strings.Join(pieces, ""), nil
}

// Model inference advances in fixed batches, independently of the caller's
// cursor. Only a complete successful batch is committed to the shared view.
func (s *Stream) modelBatch(ctx context.Context, ready uint64) error {
	texts := map[string]string{}
	tableSpans := map[string][]detection{}
	parts := map[string][]streamPart{}
	end := s.Safe
	size := 0
	for seq := s.Safe + 1; seq <= ready; seq++ {
		ev := s.events[seq].event
		if len(ev.Text) > 512<<10 {
			return protocol.Fail("QUOTA_EXCEEDED", "单个输出事件超过模型检测上限；未删除内容或推进游标")
		}
		if seq > s.Safe+1 && (size+len(ev.Text) > 64<<10 || seq-s.Safe > 128) {
			break
		}
		start := len(texts[ev.Stream])
		for _, span := range s.events[seq].tableSpans {
			span.Start += start
			span.End += start
			tableSpans[ev.Stream] = append(tableSpans[ev.Stream], detection{Span: span, engine: "rule", strong: true})
		}
		texts[ev.Stream] += ev.Text
		parts[ev.Stream] = append(parts[ev.Stream], streamPart{seq, start, start + len(ev.Text)})
		size += len(ev.Text)
		end = seq
	}
	if end == s.Safe {
		return nil
	}
	streams := make([]string, 0, len(texts))
	for stream := range texts {
		streams = append(streams, stream)
	}
	sort.Strings(streams)
	detected := map[string][]detection{}
	partial := map[string]bool{}
	for _, stream := range streams {
		var report RedactReport
		spans, err := s.Engine.WithReport(&report).detect(ctx, texts[stream])
		if err != nil {
			return err
		}
		s.ModelCalls++
		detected[stream] = mergeDetections(append(spans, tableSpans[stream]...))
		partial[stream] = report.ModelPartial
	}
	for _, stream := range streams {
		s.projectDetectedParts(texts[stream], parts[stream], detected[stream], func(seq uint64, text string, report RedactReport) {
			report.ModelPartial = partial[stream]
			s.events[seq].event.Text = text
			s.events[seq].tableSpans = nil
			s.events[seq].report.Add(report)
		})
	}
	s.Safe = end
	return nil
}

// Keep original event sequence numbers and streams. A spanning value gets one
// alias at its first byte; its later fragments never appear on cursor reads.
func (s *Stream) projectParts(text string, parts []streamPart, spans []Span, engine string, write func(uint64, string, RedactReport)) {
	s.projectDetectedParts(text, parts, detections(spans, engine), write)
}

func (s *Stream) projectDetectedParts(text string, parts []streamPart, spans []detection, write func(uint64, string, RedactReport)) {
	next := 0
	for _, p := range parts {
		var report RedactReport
		e := s.Engine.reporting(&report)
		for next < len(spans) && spans[next].End <= p.start {
			next++
		}
		var out strings.Builder
		pos := p.start
		for at := next; at < len(spans) && spans[at].Start < p.end; at++ {
			span := spans[at]
			left, right := max(span.Start, p.start), min(span.End, p.end)
			out.WriteString(text[pos:left])
			if span.Start >= p.start {
				out.WriteString(e.detectedAlias(span, text[span.Start:span.End]))
			}
			pos = right
		}
		out.WriteString(text[pos:p.end])
		write(p.seq, out.String(), report)
	}
}
