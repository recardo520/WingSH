package core

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

// Keep controls for the local VT only. Color changes and split control strings
// must not break matching of a known literal across transport frames.
func terminalChunk(raw []byte, state *byte, mask func([]byte) []byte) []byte {
	var out []byte
	start := 0
	for i := 0; i < len(raw); {
		ch, n := utf8.DecodeRune(raw[i:])
		if *state == 0 && ch >= 32 && (ch < 127 || ch >= 160) {
			i += n
			continue
		}
		if i > start {
			out = append(out, mask(raw[start:i])...)
		}
		part := raw[i : i+n]
		before := *state
		redact.StripANSIChunk(string(part), state)
		if before == 0 && (ch == '\n' || ch == '\t') {
			out = append(out, mask(part)...)
		} else {
			out = append(out, part...)
		}
		i += n
		start = i
	}
	if start < len(raw) {
		out = append(out, mask(raw[start:])...)
	}
	return out
}

var cellStyle = regexp.MustCompile(`\x1b\[[0-9:;]*m`)

// Only VT-generated SGR may decorate an unchanged, already filtered row.
// Cursor positioning is regenerated locally; do not relay OSC, DCS, replies,
// hyperlinks, or partial parser state to either client.
func displayFrame(s protocol.TerminalScreen, rendered string, text string, history string) string {
	var frame strings.Builder
	frame.WriteString("\x1b[0m\x1b[?25l\x1b[?7l\x1b[H\x1b[2J\x1b[3J")
	if history != "" {
		for _, line := range strings.Split(history, "\n") {
			frame.WriteString(line)
			frame.WriteString("\r\n")
		}
		for i := 1; i < s.Rows; i++ {
			frame.WriteString("\r\n")
		}
	}
	styles := strings.Split(rendered, "\n")
	for i, line := range strings.Split(text, "\n") {
		if i >= s.Rows {
			break
		}
		if i < len(styles) {
			plain := cellStyle.ReplaceAllString(styles[i], "")
			if strings.TrimRight(plain, " ") == line && redact.StripANSI(plain) == plain {
				line = styles[i]
			}
		}
		fmt.Fprintf(&frame, "\x1b[%d;1H%s\x1b[0m", i+1, line)
	}
	fmt.Fprintf(&frame, "\x1b[%d;%dH\x1b[?7h", s.CursorY+1, s.CursorX+1)
	if !s.CursorHidden {
		frame.WriteString("\x1b[?25h")
	}
	return frame.String()
}

func (c *Core) projectPod(ctx context.Context, st *clusterStream, v protocol.KubeStream, after uint64, ai bool) (protocol.KubeStream, error) {
	screen, styled, history := st.screen.Display(after, !ai)
	v.NextAfter = screen.AppliedThrough
	if screen.Lines == nil {
		return v, nil
	}
	for i := range screen.Lines {
		screen.Lines[i] = strings.TrimRight(screen.Lines[i], " ")
	}
	output := protocol.KubeResult{Text: strings.TrimRight(strings.Join(screen.Lines, "\n"), "\n")}
	if err := c.filterKube(ctx, st.binding, st.snap, &output); err != nil {
		return protocol.KubeStream{}, err
	}
	if ai {
		v.Text = output.Text
		return v, nil
	}
	past := protocol.KubeResult{Text: strings.Join(history, "\n")}
	if err := c.filterKube(ctx, st.binding, st.snap, &past); err != nil {
		return protocol.KubeStream{}, err
	}
	v.Columns, v.Rows = screen.Columns, screen.Rows
	v.Frame = displayFrame(screen, styled, output.Text, past.Text)
	if len(v.Frame) > 1<<20 {
		return protocol.KubeStream{}, protocol.Fail("QUOTA_EXCEEDED", "Projected terminal frame too large")
	}
	return v, nil
}
