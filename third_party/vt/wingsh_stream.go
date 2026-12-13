package vt

import (
	"fmt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"strings"
)

// WingSH patch to upstream v0.1.0 (upstream issue #1039): the last grapheme
// must survive Write boundaries even after a screen has been observed. Render a
// reversible preview, then combine subsequent input before committing it.
// Callers serialize all parser/screen access. Scrollback is disabled by WingSH.
type streamPreview struct {
	screen  Screen
	phantom bool
	last    rune
	single  int
}

func (e *Emulator) restorePreview() {
	if e.preview == nil {
		return
	}
	*e.scr = e.preview.screen
	e.atPhantom, e.lastChar, e.gsingle = e.preview.phantom, e.preview.last, e.preview.single
	e.preview = nil
}

func (e *Emulator) previewGrapheme() {
	data := e.grapheme
	for len(data) > 0 {
		cluster, width := ansi.FirstGraphemeCluster(data, ansi.GraphemeWidth)
		if len(cluster) == 0 {
			return
		}
		if len(cluster) == len(data) {
			// Commit complete preceding clusters; keep only the last cluster, so a
			// non-ASCII stream does not accumulate the full lifetime's output.
			e.grapheme = append(e.grapheme[:0], cluster...)
			snapshot := *e.scr
			snapshot.wrapped = append([]bool(nil), e.scr.wrapped...)
			buffer := *e.scr.buf
			buffer.Buffer = e.scr.buf.Buffer.Clone()
			buffer.Touched = nil
			snapshot.buf = &buffer
			if e.scr.scrollback != nil {
				sb := *e.scr.scrollback
				sb.lines = append([]uv.Line(nil), sb.lines...)
				snapshot.scrollback = &sb
			}
			e.preview = &streamPreview{snapshot, e.atPhantom, e.lastChar, e.gsingle}
			e.handleGrapheme(string(cluster), width)
			return
		}
		e.handleGrapheme(string(cluster), width)
		data = data[len(cluster):]
	}
}

// SnapshotANSI restores the active display and the incremental input state used
// by WingSH. Switching main/alternate screen still requires a new snapshot:
// this format intentionally excludes the inactive screen and scrollback.
func (e *Emulator) SnapshotANSI() string { return e.snapshotANSI(true) }

// SnapshotReplayANSI also restores the inactive primary screen when the active
// screen is alternate. A historical replay may later receive an alternate-screen
// exit without the live core's epoch-resync mechanism. Mode 1047 switches buffers
// without overwriting the primary screen's saved cursor with the replay cursor.
func (e *Emulator) SnapshotReplayANSI() string {
	if !e.IsAltScreen() {
		return e.SnapshotANSI()
	}
	primary := *e
	primary.scr = &primary.scrs[0]
	primary.preview = nil
	primary.partial = nil
	primary.grapheme = nil
	return primary.SnapshotANSI() + e.snapshotANSI(false)
}
func (e *Emulator) snapshotANSI(reset bool) string {
	scr := e.scr
	if e.preview != nil {
		scr = &e.preview.screen
	}
	var b strings.Builder
	if reset {
		b.WriteString("\x1bc")
	}
	if e.IsAltScreen() {
		if reset {
			b.WriteString("\x1b[?1049h")
		} else {
			b.WriteString("\x1b[?1047h")
		}
	}
	b.WriteString("\x1b[?7l")
	// Position each non-empty row explicitly instead of writing height-1 CRLFs,
	// so restoring a taller snapshot into a temporarily shorter viewport never
	// scrolls top lines off-screen and shifts the cursor below the prompt.
	for row, line := range strings.Split(scr.buf.Render(), "\n") {
		if line == "" {
			continue
		}
		fmt.Fprintf(&b, "\x1b[%d;1H%s", row+1, line)
	}
	fmt.Fprintf(&b, "\x1b[%d;%dr", scr.scroll.Min.Y+1, scr.scroll.Max.Y)
	// Save the cursor before setting the active input modes. Absolute positioning
	// with origin disabled restores saved coordinates even with scroll margins.
	b.WriteString("\x1b[?6l")
	fmt.Fprintf(&b, "\x1b[%d;%dH", scr.saved.Y+1, scr.saved.X+1)
	b.WriteString("\x1b[0m" + scr.saved.Pen.String() + "\x1b7")
	for mode, setting := range e.modes {
		if mode == ansi.ModeAltScreen || mode == ansi.ModeAltScreenSaveCursor || mode == ansi.ModeSaveCursor {
			continue
		}
		if setting == ansi.ModeSet {
			b.WriteString(ansi.SetMode(mode))
		} else {
			b.WriteString(ansi.ResetMode(mode))
		}
	}
	if e.isModeSet(ansi.ModeLeftRightMargin) {
		fmt.Fprintf(&b, "\x1b[%d;%ds", scr.scroll.Min.X+1, scr.scroll.Max.X)
	}
	x, y := scr.cur.X, scr.cur.Y
	if e.isModeSet(ansi.ModeOrigin) {
		x -= scr.scroll.Min.X
		y -= scr.scroll.Min.Y
	}
	fmt.Fprintf(&b, "\x1b[%d;%dH", y+1, x+1)
	b.WriteString("\x1b[0m" + scr.cur.Pen.String())
	style := int(scr.cur.Style)*2 + 1
	if scr.cur.Steady {
		style++
	}
	fmt.Fprintf(&b, "\x1b[%d q", style)
	if scr.cur.Hidden {
		b.WriteString("\x1b[?25l")
	} else {
		b.WriteString("\x1b[?25h")
	}
	if e.preview != nil {
		b.Write(e.grapheme)
	}
	b.Write(e.partial)
	return b.String()
}

// Full-width scrolls move line ownership rather than copying every cell in
// every row. Partial-width margins retain the upstream cell-wise path.
func (s *Screen) shiftFullLines(y, n int, down bool) bool {
	if s.scroll.Min.X != 0 || s.scroll.Max.X != s.buf.Width() {
		return false
	}
	end := s.scroll.Max.Y
	n = min(n, end-y)
	if n <= 0 {
		return true
	}
	var scratch [16]uv.Line
	retired := scratch[:0]
	if n > len(scratch) {
		retired = make([]uv.Line, 0, n)
	}
	lines := s.buf.Lines
	if down {
		retired = append(retired, lines[end-n:end]...)
		copy(lines[y+n:end], lines[y:end-n])
		copy(lines[y:y+n], retired)
	} else {
		retired = append(retired, lines[y:y+n]...)
		copy(lines[y:end-n], lines[y+n:end])
		copy(lines[end-n:end], retired)
	}
	filler := uv.EmptyCell
	if blank := s.blankCell(); blank != nil {
		filler = *blank
	}
	for _, line := range retired {
		for x := range line {
			line[x] = filler
		}
	}
	for row := y; row < end; row++ {
		s.buf.TouchLine(0, row, s.buf.Width())
	}
	return true
}

// DisableScrollback releases both screen histories. Upstream SetScrollbackSize(0)
// keeps its default history; it cannot be used to enforce WingSH's memory bound.
func (e *Emulator) DisableScrollback() { e.scrs[0].SetScrollback(nil); e.scrs[1].SetScrollback(nil) }

// WrappedRows returns an owned snapshot of actual automatic line continuations.
func (e *Emulator) WrappedRows() []bool { return append([]bool(nil), e.scr.wrapped...) }
