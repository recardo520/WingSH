package redact

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"wingsh/internal/protocol"
)

func TestKnownIndexOnlyTracksRecheckableValues(t *testing.T) {
	m := &Mapper{}
	index, version := m.knownSnapshot()
	alias := m.Alias("PERSON", "小明")
	other, current := m.knownSnapshot()
	if current != version || other != index {
		t.Fatal("short unreferenced model entity invalidated global index")
	}
	if _, _, err := m.Restore(alias, "", 1024); err != nil {
		t.Fatal(err)
	}
	m.CommitRestores([]string{alias})
	index, current = m.knownSnapshot()
	if current <= version || len(index.scan("小明", true)) != 1 {
		t.Fatal("referenced value did not become globally recheckable")
	}
	m.alias("PERSON", "小明", "another-host", false)
	if other, v := m.knownSnapshot(); v != current || other != index {
		t.Fatal("adding a source host invalidated the content index")
	}
}

func TestLargeSourceEventPreservesBoundedLogicalLines(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	e := New(config, nil)
	e.Detector = &fixtureDetector{}
	s := NewStream(e)
	text := strings.Repeat("ordinary diagnostic line\n", 4000) + "TOKEN=fictional_large_event\nDONE\n"
	if len(text) <= 64<<10 {
		t.Fatal("fixture must exceed a normal page")
	}
	if err := s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: text}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, err := s.Page(0, 1)
	if err != nil || page.NextAfter != 1 || strings.Count(joined(page), "ordinary diagnostic line\n") != 4000 || strings.Contains(joined(page), "fictional_large_event") || !strings.Contains(joined(page), "DONE") {
		t.Fatal("large event was discarded", err)
	}
}

func TestStreamPageRechecksOnlyBoundedContextAndPreservesCache(t *testing.T) {
	engine := New(ruleConfig(), nil)
	stream := NewStream(engine)
	const count = 32768
	value := "fictional newly learned value"
	text := value + strings.Repeat(" ordinary log", 80) + "\n"
	for seq := uint64(1); seq <= count; seq++ {
		stream.events[seq] = &safeEvent{event: protocol.OutputEvent{Seq: seq, Stream: "stdout", Text: text}}
	}
	stream.Last, stream.Safe = count, count
	alias := committedTestAlias(engine, "SECRET", value)
	// Tail reads inspect bounded context, so a distant history gap is irrelevant.
	delete(stream.events, 2)
	page, err := stream.Page(count-5, 1)
	if err != nil || len(page.Events) != 5 || strings.Contains(joined(page), value) || !strings.Contains(joined(page), alias) {
		t.Fatal("tail page was not protected independently of history", err)
	}
	if stream.events[1].event.Text != text || stream.events[count].event.Text != text {
		t.Fatal("page projection rewrote the shared rule/model cache")
	}
}

func TestStreamPageRechecksAcrossBothPageBoundaries(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		config := ruleConfig()
		config.Mode = mode
		engine := New(config, nil)
		engine.HostID, engine.Detector = "reader", &fixtureDetector{}
		stream := NewStream(engine)
		var events []protocol.OutputEvent
		for seq := 1; seq <= 140; seq++ {
			text := "normal line\n"
			if seq == 128 {
				text = "fictional first\n"
			} else if seq == 129 {
				text = "second line\n"
			}
			events = append(events, protocol.OutputEvent{Seq: uint64(seq), Stream: "stdout", Text: text})
		}
		if err := stream.Append(events, 1, true); err != nil {
			t.Fatal(err)
		}
		if err := stream.Append(nil, 1, true); err != nil {
			t.Fatal(err)
		}
		calls := stream.ModelCalls
		value := "fictional first\nsecond line"
		alias := committedTestAlias(engine, "SECRET", value)
		// Read the later page first, before the first fragment has been projected.
		tail, err := stream.Page(128, 1)
		if err != nil || strings.Contains(joined(tail), "second line") || tail.NextAfter != 140 {
			t.Fatal("backward context failed", mode, err)
		}
		head, err := stream.Page(0, 1)
		if err != nil || head.NextAfter != 128 || !head.HasMore || strings.Contains(joined(head), "fictional") || !strings.Contains(joined(head), alias) {
			t.Fatal("forward context failed", mode, err)
		}
		again, err := stream.Page(128, 1)
		if err != nil || joined(again) != joined(tail) || stream.ModelCalls != calls || stream.events[128].event.Text != "fictional first\n" {
			t.Fatal("reader order mutated the shared cache or replayed inference", mode, err)
		}
	}
}

func TestStreamKnownOverlapDoesNotGrantSource(t *testing.T) {
	engine := New(ruleConfig(), nil)
	engine.HostID = "reader"
	stream := NewStream(engine)
	if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "fictional first\nsecond line\nthird line\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	source := New(ruleConfig(), engine.Map)
	source.HostID = "source"
	committedTestAlias(source, "SECRET", "fictional first\nsecond line")
	committedTestAlias(source, "SECRET", "second line\nthird line")
	page, err := stream.Page(0, 1)
	alias := aliasPattern.FindString(joined(page))
	if err != nil || alias == "" || strings.Contains(joined(page), "second line") {
		t.Fatal("overlapping known values escaped projection", err)
	}
	if _, _, err := engine.Map.Restore(alias, "reader", 1024); err == nil {
		t.Fatal("merging known spans granted a new credential source")
	}
}

func BenchmarkStreamPageRetainedHistory(b *testing.B) {
	for _, count := range []int{128, 32768} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			engine := New(ruleConfig(), nil)
			stream := NewStream(engine)
			text := "fictional cached value " + strings.Repeat("normal log ", 90) + "\n"
			for seq := 1; seq <= count; seq++ {
				stream.events[uint64(seq)] = &safeEvent{event: protocol.OutputEvent{Seq: uint64(seq), Stream: "stdout", Text: text}}
			}
			stream.Last, stream.Safe = uint64(count), uint64(count)
			committedTestAlias(engine, "SECRET", "fictional cached value")
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := stream.Page(uint64(count-5), 1); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func joined(p protocol.OutputPage) string {
	var b strings.Builder
	for _, ev := range p.Events {
		if len(ev.Data) != 0 {
			panic("raw bytes in private view")
		}
		b.WriteString(ev.Text)
	}
	return b.String()
}
func TestStreamEverySplitAndReaderIndependentCursors(t *testing.T) {
	for _, text := range []string{"PASSWORD=fixture-password\n", "-----BEGIN PRIVATE KEY-----\nfixture-key-material\n-----END PRIVATE KEY-----\n", "项目代号-orchid\n", "pass\x1b[31mword=fixture-password\x1b[0m\n"} {
		for split := 1; split < len(text); split++ {
			c := ruleConfig()
			c.CustomTerms = []string{"项目代号-orchid"}
			s := NewStream(New(c, nil))
			if err := s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: text[:split]}}, 1, false); err != nil {
				t.Fatal(err)
			}
			before, err := s.Page(0, 1)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(joined(before), "fixture-") || strings.Contains(joined(before), "orchid") {
				t.Fatal("partial value released", split, joined(before))
			}
			if err = s.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: text[split:]}}, 1, true); err != nil {
				t.Fatal(err)
			}
			first, _ := s.Page(0, 1)
			again, _ := s.Page(0, 1)
			jump, _ := s.Page(1, 1)
			if first.NextAfter != 2 || joined(first) != joined(again) || strings.Contains(joined(first), "fixture-") || strings.Contains(joined(first), "orchid") || jump.NextAfter != 2 {
				t.Fatal("reader-dependent output", split, first)
			}
		}
	}
}

func TestStreamMultilineLiteralsAcrossEverySplit(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		for _, learned := range []bool{false, true} {
			for _, value := range []string{"line one\nline two\n", "虚构第一行\n第二行", "first\nsecond\nthird"} {
				for split := 1; split < len(value); split++ {
					config := ruleConfig()
					config.Mode = mode
					if !learned {
						config.CustomTerms = []string{value}
					}
					engine := New(config, nil)
					engine.HostID = "fixture"
					engine.Detector = &fixtureDetector{}
					if learned {
						committedTestAlias(engine, "SECRET", value)
					}
					stream := NewStream(engine)
					if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: value[:split]}}, 1, false); err != nil {
						t.Fatal(err)
					}
					before, err := stream.Page(0, 1)
					if err != nil || joined(before) != "" {
						t.Fatalf("multiline prefix released: mode=%s learned=%v split=%d text=%q err=%v", mode, learned, split, joined(before), err)
					}
					if err := stream.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: value[split:] + "\nnormal\n"}}, 1, true); err != nil {
						t.Fatal(err)
					}
					page, err := stream.Page(0, 1)
					alias := aliasPattern.FindString(joined(page))
					if err != nil || alias == "" || joined(page) != alias+"\nnormal\n" || page.NextAfter != 2 {
						t.Fatalf("multiline value not protected: mode=%s learned=%v split=%d text=%q err=%v", mode, learned, split, joined(page), err)
					}
					if restored, _, err := engine.Map.Restore(alias, "fixture", 1024); err != nil || restored != value {
						t.Fatal("multiline alias lost original bytes", restored, err)
					}
				}
			}
		}
	}
}

func TestStreamMultilineOverlapIndependentStreamsAndFinalPrefix(t *testing.T) {
	config := ruleConfig()
	config.CustomTerms = []string{"one\ntwo", "two\nthree"}
	engine := New(config, nil)
	stream := NewStream(engine)
	if err := stream.Append([]protocol.OutputEvent{
		{Seq: 1, Stream: "stdout", Text: "normal\none\n"},
		{Seq: 2, Stream: "stderr", Text: "unrelated\n"},
	}, 1, false); err != nil {
		t.Fatal(err)
	}
	before, err := stream.Page(0, 1)
	if err != nil || joined(before) != "" {
		t.Fatal("advanced past unresolved multiline prefix", before, err)
	}
	if err := stream.Append([]protocol.OutputEvent{{Seq: 3, Stream: "stdout", Text: "two\nthree\nafter\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, err := stream.Page(0, 1)
	alias := aliasPattern.FindString(joined(page))
	if err != nil || strings.Contains(joined(page), "one") || strings.Contains(joined(page), "two") || strings.Contains(joined(page), "three") || !strings.Contains(joined(page), "normal") || !strings.Contains(joined(page), "unrelated") || !strings.Contains(joined(page), "after") {
		t.Fatal("overlap or stdout/stderr mixing", joined(page), err)
	}
	if restored, _, err := engine.Map.Restore(alias, "", 1024); err != nil || restored != "one\ntwo\nthree" {
		t.Fatal("overlapping terms did not form one alias", restored, err)
	}
	stream = NewStream(New(config, nil))
	if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "one\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, err = stream.Page(0, 1)
	if err != nil || joined(page) != "one\n" {
		t.Fatal("unmatched final prefix changed", page, err)
	}
}

func TestStreamMultilineSingleBytesAndContextLimit(t *testing.T) {
	config := ruleConfig()
	value := "fictional first\n虚构第二行\nlast line"
	config.CustomTerms = []string{value}
	stream := NewStream(New(config, nil))
	for i := range len(value) {
		if err := stream.Append([]protocol.OutputEvent{{Seq: uint64(i + 1), Stream: "stdout", Text: value[i : i+1]}}, 1, false); err != nil {
			t.Fatal(err)
		}
		page, err := stream.Page(0, 1)
		if err != nil || i+1 < len(value) && joined(page) != "" {
			t.Fatal("bytewise multiline prefix leaked", i, joined(page), err)
		}
	}
	if err := stream.Append(nil, 1, true); err != nil {
		t.Fatal(err)
	}
	page, err := stream.Page(0, 1)
	alias := aliasPattern.FindString(joined(page))
	if err != nil || joined(page) != alias || alias == "" {
		t.Fatal("bytewise multiline value not protected", page, err)
	}
	engine := New(ruleConfig(), nil)
	committedTestAlias(engine, "SECRET", "head\n"+strings.Repeat("x", 70<<10))
	stream = NewStream(engine)
	err = stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "head\n" + strings.Repeat("x", 64<<10)}}, 1, false)
	if failure, ok := err.(*protocol.Error); !ok || failure.Code != "QUOTA_EXCEEDED" {
		t.Fatal("oversized partial multiline context was accepted", err)
	}
	if failure, ok := stream.Append(nil, 1, false).(*protocol.Error); !ok || failure.Code != "QUOTA_EXCEEDED" {
		t.Fatal("retry hid unresolved oversized context", failure)
	}
	page, err = stream.Page(0, 1)
	if err != nil || joined(page) != "" {
		t.Fatal("oversized multiline prefix released", page, err)
	}
}

func TestStreamCachedMultilineLearnedAfterRead(t *testing.T) {
	for _, mode := range []string{"rules", "rules+model"} {
		config := ruleConfig()
		config.Mode = mode
		engine := New(config, nil)
		engine.HostID, engine.Detector = "reader", &fixtureDetector{}
		stream := NewStream(engine)
		if err := stream.Append([]protocol.OutputEvent{
			{Seq: 1, Stream: "stdout", Text: "fictional first\n"},
			{Seq: 2, Stream: "stderr", Text: "normal stderr\n"},
			{Seq: 3, Stream: "stdout", Text: "second line\n"},
		}, 1, true); err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Page(0, 1); err != nil {
			t.Fatal(err)
		}
		calls, safe := stream.ModelCalls, stream.Safe
		source := New(ruleConfig(), engine.Map)
		source.HostID = "source"
		value := "fictional first\nsecond line"
		alias := committedTestAlias(source, "SECRET", value)
		page, err := stream.Page(0, 1)
		if err != nil || strings.Contains(joined(page), "fictional") || strings.Contains(joined(page), "second line") || !strings.Contains(joined(page), alias) || !strings.Contains(joined(page), "normal stderr") || stream.ModelCalls != calls || stream.Safe != safe {
			t.Fatal("cached multiline value escaped recheck", joined(page), err)
		}
		if _, _, err := engine.Map.Restore(alias, "reader", 1024); err == nil {
			t.Fatal("cache projection granted new secret provenance")
		}
		tail, err := stream.Page(1, 1)
		if err != nil || strings.Contains(joined(tail), "second line") || tail.NextAfter != 3 {
			t.Fatal("cursor read released a later secret fragment", tail, err)
		}
		again, err := stream.Page(0, 1)
		if err != nil || joined(again) != joined(page) {
			t.Fatal("cached multiline alias changed on reread", again, err)
		}
	}
}
func TestStreamIndependentStreamsAndFinalTail(t *testing.T) {
	s := NewStream(New(ruleConfig(), nil))
	events := []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "PASSWORD=fixture-"}, {Seq: 2, Stream: "stderr", Text: "normal\n"}}
	if err := s.Append(events, 1, false); err != nil {
		t.Fatal(err)
	}
	p, _ := s.Page(0, 1)
	if p.NextAfter != 0 || len(p.Events) != 0 {
		t.Fatal("advanced through pending line", p)
	}
	if err := s.Append([]protocol.OutputEvent{{Seq: 3, Stream: "stdout", Text: "password"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	p, _ = s.Page(0, 1)
	if p.NextAfter != 3 || !strings.Contains(joined(p), "normal") || strings.Contains(joined(p), "fixture") {
		t.Fatal("stream mixing/tail leak", p)
	}
	s = NewStream(New(ruleConfig(), nil))
	_ = s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "-----BEGIN PRIVATE KEY-----\npartial"}}, 1, false)
	p, _ = s.Page(0, 1)
	if len(p.Events) != 0 {
		t.Fatal("open PEM published")
	}
	_ = s.Append(nil, 1, true)
	p, _ = s.Page(0, 1)
	if strings.Contains(joined(p), "partial") || p.NextAfter != 1 {
		t.Fatal("unterminated PEM leaked", p)
	}
}
func TestStreamSingleBytesAndMismatchedPEMEnd(t *testing.T) {
	s := NewStream(New(ruleConfig(), nil))
	text := "-----BEGIN RSA PRIVATE KEY-----\nfixture-key\n-----END PRIVATE KEY-----\nstill-private\n-----END RSA PRIVATE KEY-----\nnormal\n"
	for i := range len(text) {
		if err := s.Append([]protocol.OutputEvent{{Seq: uint64(i + 1), Stream: "stdout", Text: text[i : i+1]}}, 1, false); err != nil {
			t.Fatal(err)
		}
		p, _ := s.Page(0, 1)
		if strings.Contains(joined(p), "fixture") || strings.Contains(joined(p), "still-private") {
			t.Fatal("PEM boundary leak", i, joined(p))
		}
	}
	if err := s.Append(nil, 1, true); err != nil {
		t.Fatal(err)
	}
	p, _ := s.Page(0, 1)
	if !strings.Contains(joined(p), "normal") {
		t.Fatal("PEM did not finish", p)
	}
}
func TestStreamContextLossLongLineAndEviction(t *testing.T) {
	s := NewStream(New(ruleConfig(), nil))
	if err := s.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: "secret fragment\n"}}, 2, false); err == nil {
		t.Fatal("context loss accepted")
	}
	s = NewStream(New(ruleConfig(), nil))
	for i := 1; i <= 8; i++ {
		if err := s.Append([]protocol.OutputEvent{{Seq: uint64(i), Stream: "stdout", Text: strings.Repeat("x", 16384)}}, 1, false); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Append([]protocol.OutputEvent{{Seq: 9, Stream: "stdout", Text: "tail\nnormal\n"}}, 1, true)
	p, _ := s.Page(0, 1)
	if strings.Contains(joined(p), "xxxx") || strings.Contains(joined(p), "tail") || !strings.Contains(joined(p), "normal") || p.NextAfter != 9 {
		t.Fatal("long line leaked or stuck", p)
	}
	if err := s.Append(nil, 5, true); err != nil {
		t.Fatal("valid incremental context lost", err)
	}
	if _, err := s.Page(0, 5); err == nil {
		t.Fatal("expired cursor accepted")
	}
	p, err := s.Page(4, 5)
	if err != nil || p.NextAfter != 9 {
		t.Fatal("incremental eviction broke cursor", p, err)
	}
}

func TestStreamANSIAcrossEventsAndLines(t *testing.T) {
	s := NewStream(New(ruleConfig(), nil))
	chunks := []string{"\x1b]8;;https://fixture-", "hidden.internal/secret\n", "still-hidden\x07visible\n", "-----BE\x1b[31mGIN PRIVATE KEY-----\n", "short-key\n", "-----END PRIVATE KEY-----\n"}
	for i, text := range chunks {
		if err := s.Append([]protocol.OutputEvent{{Seq: uint64(i + 1), Stream: "stdout", Text: text}}, 1, i == len(chunks)-1); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.Page(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	text := joined(page)
	if strings.Contains(text, "hidden") || strings.Contains(text, "short-key") || !strings.Contains(text, "visible") {
		t.Fatal("ANSI boundary leaked", text)
	}
}

type fixtureDetector struct{ fail bool }

func (d *fixtureDetector) Version() string { return "fixture-v1" }
func (d *fixtureDetector) Detect(_ context.Context, text string) ([]Span, error) {
	if d.fail {
		return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "fixture")
	}
	var out []Span
	for pos := 0; pos < len(text); {
		at := strings.Index(text[pos:], "张三")
		if at < 0 {
			break
		}
		at += pos
		out = append(out, Span{Start: at, End: at + len("张三"), Kind: "private_person", Score: 1})
		pos = at + len("张三")
	}
	return out, nil
}
func TestModelStreamBatchesCursorsFailureAndScreen(t *testing.T) {
	c := ruleConfig()
	c.Mode = "rules+model"
	e := New(c, nil)
	d := &fixtureDetector{}
	e.Detector = d
	s := NewStream(e)
	var events []protocol.OutputEvent
	for i := 1; i <= 300; i++ {
		events = append(events, protocol.OutputEvent{Seq: uint64(i), Stream: "stdout", Text: "联系人：张三\n"})
	}
	if err := s.Append(events, 1, true); err != nil {
		t.Fatal(err)
	}
	first, err := s.Page(0, 1)
	if err != nil || first.NextAfter != 128 || !first.HasMore || strings.Contains(joined(first), "张三") {
		t.Fatal(first, err)
	}
	before := s.Safe
	d.fail = true
	if err = s.Append(nil, 1, true); err == nil || s.Safe != before {
		t.Fatal("failed batch published", err, s.Safe)
	}
	d.fail = false
	if err = s.Append(nil, 1, true); err != nil {
		t.Fatal(err)
	}
	repeated, _ := s.Page(0, 1)
	if joined(first) != joined(repeated) {
		t.Fatal("reader-dependent model view")
	}
	second, err := s.Page(first.NextAfter, 1)
	if err != nil || second.NextAfter != 256 || strings.Contains(joined(second), "张三") {
		t.Fatal(second, err)
	}
	if err = s.Append(nil, 1, true); err != nil {
		t.Fatal(err)
	}
	last, err := s.Page(256, 1)
	if err != nil || last.NextAfter != 300 || last.HasMore {
		t.Fatal(last, err)
	}
	screen := protocol.TerminalScreen{Lines: []string{"联系人：张", "三", "normal"}, Wrapped: []bool{true, false, false}, ANSI: "fixture-raw"}
	projected, err := e.FilterScreen(context.Background(), screen)
	if err != nil || len(projected.Lines) != 3 || strings.Contains(strings.Join(projected.Lines, ""), "张三") || projected.ANSI != "" || screen.ANSI == "" {
		t.Fatal(projected, err)
	}
}

func TestOversizedPEMClosesAcrossEveryMarkerSplit(t *testing.T) {
	end := "-----END RSA PRIVATE KEY-----"
	for split := 0; split <= len(end); split++ {
		s := NewStream(New(ruleConfig(), nil))
		seq := uint64(0)
		appendText := func(text string, final bool) {
			seq++
			if err := s.Append([]protocol.OutputEvent{{Seq: seq, Stream: "stdout", Text: text}}, 1, final); err != nil {
				t.Fatal(err)
			}
		}
		appendText("-----BEGIN RSA PRIVATE KEY-----\n"+strings.Repeat("private-material", 6000), false)
		appendText("\n-----END PRIVATE KEY-----\nstill-private\n"+end[:split], false)
		before, err := s.Page(0, 1)
		if err != nil || strings.Contains(joined(before), "private-material") || strings.Contains(joined(before), "still-private") {
			t.Fatal("PEM leaked", split, err)
		}
		appendText(end[split:]+"\nnormal after PEM\nPASSWORD=fixture-secret\n", true)
		got, err := s.Page(0, 1)
		if err != nil || s.Safe != seq || strings.Contains(joined(got), "private-material") || strings.Contains(joined(got), "still-private") || strings.Contains(joined(got), "fixture-secret") || !strings.Contains(joined(got), "normal after PEM") {
			t.Fatal("oversized PEM did not recover safely", split, joined(got), err)
		}
	}
}

func TestModelJumpCursorNeverRewindsOrReleasesUndetectedEvents(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	engine := New(config, nil)
	engine.Detector = &fixtureDetector{}
	s := NewStream(engine)
	events := make([]protocol.OutputEvent, 300)
	for i := range events {
		events[i] = protocol.OutputEvent{Seq: uint64(i + 1), Stream: "stdout", Text: "联系人：张三\n"}
	}
	if err := s.Append(events, 1, true); err != nil {
		t.Fatal(err)
	}
	jump, err := s.Page(250, 1)
	if err != nil || jump.NextAfter != 250 || len(jump.Events) != 0 || !jump.HasMore || s.Safe != 128 {
		t.Fatal(jump, err, s.Safe)
	}
	if err = s.Append(nil, 1, true); err != nil {
		t.Fatal(err)
	}
	next, err := s.Page(jump.NextAfter, 1)
	if err != nil || next.NextAfter != 256 || len(next.Events) != 6 || next.Events[0].Seq != 251 || strings.Contains(joined(next), "张三") {
		t.Fatal(next, err)
	}
	// A reader jumping past an incomplete line also keeps its requested cursor;
	// no incomplete bytes are released while waiting for the line to finish.
	s = NewStream(engine)
	if err = s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "联系人：张"}}, 1, false); err != nil {
		t.Fatal(err)
	}
	pending, err := s.Page(1, 1)
	if err != nil || pending.NextAfter != 1 || len(pending.Events) != 0 || s.Safe != 0 {
		t.Fatal(pending, err)
	}
}

func TestModelStreamPreservesAliasSource(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	engine := New(config, nil)
	engine.HostID = "source-host"
	engine.Detector = &fixtureDetector{}
	stream := NewStream(engine)
	if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "联系人：张三\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, err := stream.Page(0, 1)
	if err != nil {
		t.Fatal(err)
	}
	alias := aliasPattern.FindString(joined(page))
	if alias == "" {
		t.Fatal("model did not produce alias", joined(page))
	}
	value, count, err := engine.Map.Restore(alias, "source-host", 1024)
	if err != nil || value != "张三" || count != 1 {
		t.Fatal("model alias lost source host", value, count, err)
	}
	if _, _, err := engine.Map.Restore(alias, "other-host", 1024); err == nil {
		t.Fatal("model alias allowed on unrelated host")
	}
}

func TestStreamRechecksCachedKnownValuesWithoutModelReplay(t *testing.T) {
	for _, value := range []string{"fixture-secret-value", "admin"} {
		t.Run(value, func(t *testing.T) {
			config := ruleConfig()
			config.Mode = "rules+model"
			engine := New(config, nil)
			engine.HostID = "reader"
			engine.Detector = &fixtureDetector{}
			stream := NewStream(engine)
			if err := stream.Append([]protocol.OutputEvent{
				{Seq: 1, Stream: "stdout", Text: "discarded\n"},
				{Seq: 2, Stream: "stdout", Text: "value " + value + "\n"},
			}, 1, true); err != nil {
				t.Fatal(err)
			}
			before, err := stream.Page(0, 1)
			if err != nil || !strings.Contains(joined(before), value) {
				t.Fatal("fixture not initially visible", before, err)
			}
			// Drop the raw prefix before learning elsewhere: refresh must use
			// retained safe events, without reconstructing the original stream.
			if err := stream.Append(nil, 2, true); err != nil {
				t.Fatal(err)
			}
			calls, safe := stream.ModelCalls, stream.Safe
			source := New(ruleConfig(), engine.Map)
			source.HostID = "source-host"
			text, report := source.TextWithReport("PASSWORD=" + value)
			source.Map.CommitDetections(report)
			alias := aliasPattern.FindString(text)
			if alias == "" {
				t.Fatal("credential not learned")
			}
			if value == "admin" {
				page, err := stream.Page(1, 2)
				if err != nil || !strings.Contains(joined(page), value) {
					t.Fatal("short credential polluted ordinary text", page, err)
				}
				if _, _, err := engine.Map.Restore(alias, "source-host", 1024); err != nil {
					t.Fatal(err)
				}
				engine.Map.CommitRestores([]string{alias})
			}
			page, err := stream.Page(1, 2)
			if err != nil || strings.Contains(joined(page), value) || !strings.Contains(joined(page), alias) || page.NextAfter != 2 || stream.Safe != safe || stream.ModelCalls != calls {
				t.Fatal("cached output not safely refreshed", page, err)
			}
			again, err := stream.Page(1, 2)
			if err != nil || joined(again) != joined(page) {
				t.Fatal("cache refresh remapped existing alias", again, err)
			}
			if _, _, err := engine.Map.Restore(alias, "reader", 1024); err == nil {
				t.Fatal("known-value projection granted a new source host")
			}
		})
	}
}

// Simulate the final accepted delivery instead of letting allocation publish
// evidence. Stream projection tests need previously committed strong values.
func committedTestAlias(e *Engine, kind, value string) string {
	var report RedactReport
	alias := e.WithReport(&report).alias(kind, value)
	e.Map.CommitDetections(report)
	return alias
}
