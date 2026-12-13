package terminal

import (
	"bytes"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func newModel(t *testing.T, cols, rows int) *Model {
	t.Helper()
	m, err := New(cols, rows)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}
func appendModel(t *testing.T, m *Model, text string) {
	t.Helper()
	if err := m.Append([]byte(text)); err != nil {
		t.Fatal(err)
	}
}
func TestScreenUnicodeAndRawWatermark(t *testing.T) {
	m := newModel(t, 20, 4)
	data := []byte("中文 e\u0301")
	for _, b := range data {
		if err := m.Append([]byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	s := m.Snapshot()
	if !strings.HasPrefix(s.Lines[0], "中文 e\u0301") || s.CursorX != 6 || s.AppliedThrough != uint64(len(data)) {
		t.Fatalf("screen: %+v", s)
	}
	p, _, err := m.Read(0)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	for _, e := range p.Events {
		raw = append(raw, e.Data...)
	}
	if !bytes.Equal(raw, data) || p.NextAfter != s.AppliedThrough {
		t.Fatal("raw and screen diverged")
	}
}
func TestScreenAlternateResizeAndRecovery(t *testing.T) {
	m := newModel(t, 20, 5)
	appendModel(t, m, "main\x1b[?1049h\x1b[2J\x1b[2;3H\x1b[31m中文\x1b[0m\x1b[?25l")
	s := m.Snapshot()
	if !s.Alternate || !s.CursorHidden || s.Epoch < 2 || !strings.HasPrefix(s.Lines[1], "  中文") {
		t.Fatalf("alt: %+v", s)
	}
	restored := newModel(t, 20, 5)
	appendModel(t, restored, s.ANSI)
	r := restored.Snapshot()
	if strings.Join(r.Lines, "\n") != strings.Join(s.Lines, "\n") || r.CursorX != s.CursorX || r.CursorY != s.CursorY || r.Alternate != s.Alternate {
		t.Fatalf("recovery mismatch\n%+v\n%+v", s, r)
	}
	if got, want := restored.vt.CellAt(2, 1).Style, m.vt.CellAt(2, 1).Style; !got.Equal(&want) {
		t.Fatal("color lost")
	}
	appendModel(t, m, "\x1b[?1049l")
	if s2 := m.Snapshot(); s2.Alternate || s2.Epoch <= s.Epoch || !strings.HasPrefix(s2.Lines[0], "main") {
		t.Fatalf("main: %+v", s2)
	}
	if err := m.Resize(40, 10); err != nil {
		t.Fatal(err)
	}
	if s3 := m.Snapshot(); s3.Columns != 40 || s3.Rows != 10 || s3.Epoch <= s.Epoch {
		t.Fatalf("resize: %+v", s3)
	}
}

func TestSnapshotANSIDoesNotScrollShorterViewport(t *testing.T) {
	m := newModel(t, 100, 30)
	appendModel(t, m, "Last login: Thu Nov 26 00:40:12 2026\r\n[root@VM-32-5-centos ~]# ")
	s := m.Snapshot()
	if s.CursorX != 25 || s.CursorY != 1 {
		t.Fatalf("unexpected source cursor: (%d,%d)", s.CursorX, s.CursorY)
	}
	shorter := newModel(t, 100, 24)
	appendModel(t, shorter, s.ANSI)
	r := shorter.Snapshot()
	if !strings.HasPrefix(r.Lines[0], "Last login:") || !strings.HasPrefix(r.Lines[1], "[root@VM-32-5-centos ~]# ") || r.CursorX != 25 || r.CursorY != 1 {
		t.Fatalf("cursor shifted on shorter viewport: cursor=(%d,%d) line0=%q line1=%q", r.CursorX, r.CursorY, r.Lines[0], r.Lines[1])
	}
}
func TestScrollingRegionAndQueries(t *testing.T) {
	m := newModel(t, 10, 5)
	appendModel(t, m, "\x1b[1;1Hfixed\x1b[2;4r\x1b[2;1Ha\r\nb\r\nc\r\nd")
	s := m.Snapshot()
	if !strings.HasPrefix(s.Lines[0], "fixed") || !strings.HasPrefix(s.Lines[1], "b") || !strings.HasPrefix(s.Lines[3], "d") {
		t.Fatalf("scroll: %+v", s)
	}
	appendModel(t, m, "\x1b[6n")
	select {
	case reply := <-m.Replies:
		if !strings.HasSuffix(string(reply), "R") {
			t.Fatalf("reply=%q", reply)
		}
	case <-time.After(time.Second):
		t.Fatal("query blocked")
	}
}
func TestRetentionAndReplyFloodAreBounded(t *testing.T) {
	m := newModel(t, 80, 24)
	chunk := bytes.Repeat([]byte("x"), 16<<10)
	for range 400 {
		if err := m.Append(chunk); err != nil {
			t.Fatal(err)
		}
	}
	if m.bytes > MaxBytes || m.count > MaxEvents {
		t.Fatal("unbounded output")
	}
	if _, _, err := m.Read(0); err == nil {
		t.Fatal("missing cursor expiry")
	} else {
		var e *protocol.Error
		if !errors.As(err, &e) || e.Code != "CURSOR_EXPIRED" {
			t.Fatal(err)
		}
	}
	// Bursts are delivered in order, even when the transport temporarily lags.
	const queries = 600
	done := make(chan error, 1)
	go func() { done <- m.Append(bytes.Repeat([]byte("\x1b[6n"), queries)) }()
	for range queries {
		select {
		case reply := <-m.Replies:
			if !strings.HasSuffix(string(reply), "R") {
				t.Fatalf("invalid reply: %q", reply)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("query reply lost")
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}

}
func BenchmarkModelThroughput(b *testing.B) {
	m, _ := New(120, 40)
	defer m.Close()
	chunk := bytes.Repeat([]byte("line 中文\r\n"), 100)
	b.SetBytes(int64(len(chunk)))
	b.ResetTimer()
	for range b.N {
		if err := m.Append(chunk); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCombiningSurvivesLaterPrintable(t *testing.T) {
	m := newModel(t, 20, 4)
	for _, part := range []string{"e", "\u0301", "X"} {
		appendModel(t, m, part)
	}
	if s := m.Snapshot(); !strings.HasPrefix(s.Lines[0], "e\u0301X") {
		t.Fatalf("cross-block combining lost: %q", s.Lines[0])
	}
}

func TestSnapshotRestoresIncrementalParserAndScrolling(t *testing.T) {
	for _, prefix := range []string{"e", "\x1b[31me", "\x1b[2;4r\x1b[4;1He", "\x1b[2;4r\x1b[4;1H中文\x1b["} {
		t.Run(prefix, func(t *testing.T) {
			m := newModel(t, 20, 5)
			appendModel(t, m, prefix)
			s := m.Snapshot()
			r := newModel(t, 20, 5)
			appendModel(t, r, s.ANSI)
			suffix := "\u0301X\r\nY"
			if strings.HasSuffix(prefix, "\x1b[") {
				suffix = "2;3Hrestored"
			}
			appendModel(t, m, suffix)
			appendModel(t, r, suffix)
			a, b := m.Snapshot(), r.Snapshot()
			if strings.Join(a.Lines, "\n") != strings.Join(b.Lines, "\n") || a.CursorX != b.CursorX || a.CursorY != b.CursorY {
				t.Fatalf("continuation differs\n%+v\n%+v", a, b)
			}
		})
	}
}
func TestOversizedSequenceIsDiscardedAndSnapshotResumes(t *testing.T) {
	for _, prefix := range []string{"\x1b]52;c;", "\x1bPq", "\x1b["} {
		for _, terminator := range []string{"\x07", "\x1b\\"} {
			if prefix == "\x1bPq" && terminator == "\x07" {
				continue
			}
			if prefix == "\x1b[" {
				terminator = "m"
			}
			m := newModel(t, 20, 4)
			appendModel(t, m, "before\r\n"+prefix+strings.Repeat("1", 9000))
			r := newModel(t, 20, 4)
			appendModel(t, r, m.Snapshot().ANSI)
			for _, model := range []*Model{m, r} {
				appendModel(t, model, strings.Repeat("2", 9000)+terminator+"after")
				s := model.Snapshot()
				if !strings.HasPrefix(s.Lines[0], "before") || !strings.HasPrefix(s.Lines[1], "after") {
					t.Fatalf("discard/parser recovery failed: prefix=%q terminator=%q restored=%t lines=%q", prefix, terminator, model == r, s.Lines)
				}
			}
		}
	}
}

func TestCloseUnblocksReplyBackpressure(t *testing.T) {
	m := newModel(t, 20, 4)
	done := make(chan error, 1)
	go func() { done <- m.Append(bytes.Repeat([]byte("\x1b[6n"), 2000)) }()
	deadline := time.After(2 * time.Second)
	for len(m.Replies) < cap(m.Replies) {
		select {
		case err := <-done:
			t.Fatalf("reply pump did not backpressure: %v", err)
		case <-deadline:
			t.Fatal("reply queue did not fill")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	closed := make(chan struct{})
	go func() { m.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked on parser lock")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Append not unblocked")
	}
	if err := m.Append([]byte("later")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("closed model accepted output", err)
	}
}

func TestHundredMiBHasBoundedRetention(t *testing.T) {
	if os.Getenv("WINGSH_STRESS") != "1" {
		t.Skip("set WINGSH_STRESS=1 for throughput and retention validation")
	}
	m := newModel(t, 120, 40)
	row := []byte(strings.Repeat("x", 110) + "\r\n")
	chunk := bytes.Repeat(row, (16<<10)/len(row))
	start := time.Now()
	written := 0
	for written < 100<<20 {
		if err := m.Append(chunk); err != nil {
			t.Fatal(err)
		}
		written += len(chunk)
	}
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	if m.bytes > MaxBytes || m.count > MaxEvents {
		t.Fatalf("unbounded retention: %d/%d", m.bytes, m.count)
	}
	t.Logf("parsed=%.1f MiB elapsed=%s throughput=%.2f MiB/s retained=%d bytes heap_alloc=%d", float64(written)/(1<<20), time.Since(start), float64(written)/(1<<20)/time.Since(start).Seconds(), m.bytes, stats.HeapAlloc)
}

func TestReplayCheckpointPreservesPrimaryBufferAndSplitParser(t *testing.T) {
	m := newModel(t, 30, 6)
	appendModel(t, m, "primary-preserved\x1b[?1049h\x1b[2Jalternate\x1b[")
	var checkpoint *protocol.TerminalScreen
	m.SetRecorder(func(_ protocol.TerminalEvent, screen *protocol.TerminalScreen) {
		if screen != nil {
			checkpoint = screen
		}
	})
	if checkpoint == nil {
		t.Fatal("missing initial checkpoint")
	}
	replay, err := NewReplay(30, 6)
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	if err = replay.Append([]byte(checkpoint.ANSI)); err != nil {
		t.Fatal(err)
	}
	suffix := "31m colored\x1b[0m\x1b[?1049l\r\nrestored"
	appendModel(t, m, suffix)
	appendModel(t, replay, suffix)
	got, want := replay.Snapshot(), m.Snapshot()
	if strings.Join(got.Lines, "\n") != strings.Join(want.Lines, "\n") || got.CursorX != want.CursorX || got.CursorY != want.CursorY || got.Alternate {
		t.Fatalf("inactive buffer/parser lost\ngot=%+v\nwant=%+v", got, want)
	}
}
func TestReplayDiscardsAutomaticQueryReplies(t *testing.T) {
	m, err := NewReplay(20, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err = m.Append([]byte(strings.Repeat("\x1b[6n\x1b[c", 100))); err != nil {
		t.Fatal(err)
	}
	select {
	case reply := <-m.Replies:
		t.Fatalf("replay emitted input: %q", reply)
	case err := <-m.Errors:
		t.Fatal(err)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestSeqMatchesSnapshotAppliedThrough(t *testing.T) {
	m := newModel(t, 40, 10)
	if m.Seq() != 0 || m.Seq() != m.Snapshot().AppliedThrough {
		t.Fatalf("initial seq mismatch: %d", m.Seq())
	}
	appendModel(t, m, "hello")
	if got, want := m.Seq(), m.Snapshot().AppliedThrough; got == 0 || got != want {
		t.Fatalf("after append seq=%d want=%d", got, want)
	}
	if err := m.Resize(60, 15); err != nil {
		t.Fatal(err)
	}
	if got, want := m.Seq(), m.Snapshot().AppliedThrough; got != want {
		t.Fatalf("after resize seq=%d want=%d", got, want)
	}
	last := m.Seq()
	m.Close()
	if m.Seq() != last {
		t.Fatalf("after close seq=%d want=%d", m.Seq(), last)
	}
}
