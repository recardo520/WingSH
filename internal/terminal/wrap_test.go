package terminal

import (
	"reflect"
	"strings"
	"testing"
)

func TestWideGlyphsWrapWithoutDroppingBytes(t *testing.T) {
	for _, columns := range []int{4, 5, 8, 9, 40} {
		for _, text := range []string{"中文国路终端", "a中文国路终端", "联系人：张三，家庭住址：北京市朝阳区建国路88号。", "ab😀cd🦊ef"} {
			for _, fragmented := range []bool{false, true} {
				m, err := New(columns, 40)
				if err != nil {
					t.Fatal(err)
				}
				if fragmented {
					for i := range len(text) {
						if err = m.Append([]byte(text[i : i+1])); err != nil {
							t.Fatal(err)
						}
						_ = m.Snapshot()
					}
				} else if err = m.Append([]byte(text)); err != nil {
					t.Fatal(err)
				}
				screen := m.Snapshot()
				var joined strings.Builder
				for _, line := range screen.Lines {
					joined.WriteString(strings.TrimRight(line, " "))
				}
				if joined.String() != text {
					t.Errorf("columns=%d fragmented=%v: got %q want %q", columns, fragmented, joined.String(), text)
				}
				m.Close()
			}
		}
	}
}

func TestWrappedRowsTrackPrintHardBreaksAndPreview(t *testing.T) {
	for _, fragmented := range []bool{false, true} {
		m, err := New(8, 4)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		input := "123456789\r\nhard\r\n"
		if fragmented {
			for i := range len(input) {
				if err = m.Append([]byte(input[i : i+1])); err != nil {
					t.Fatal(err)
				}
				_ = m.Snapshot()
			}
		} else {
			if err = m.Append([]byte(input)); err != nil {
				t.Fatal(err)
			}
		}
		got := m.Snapshot()
		if !reflect.DeepEqual(got.Wrapped, []bool{true, false, false, false}) {
			t.Fatal("hard break/preview confused with wrap", fragmented, got.Wrapped)
		}
	}
	m, _ := New(8, 3)
	t.Cleanup(m.Close)
	_ = m.Append([]byte("12345678\r\nnext"))
	if m.Snapshot().Wrapped[0] {
		t.Fatal("full width plus newline guessed as soft wrap")
	}
}
func TestWrappedRowsMoveWithScrollInsertDeleteAndAltScreen(t *testing.T) {
	m, _ := New(8, 3)
	t.Cleanup(m.Close)
	_ = m.Append([]byte("a\r\n123456789"))
	if !m.Snapshot().Wrapped[1] {
		t.Fatal("missing initial continuation")
	}
	_ = m.Append([]byte("\r\n"))
	if got := m.Snapshot().Wrapped; !reflect.DeepEqual(got, []bool{true, false, false}) {
		t.Fatal("scroll lost continuation", got)
	}
	_ = m.Append([]byte("\x1b[1;1H\x1b[L"))
	if got := m.Snapshot().Wrapped; !reflect.DeepEqual(got, []bool{false, true, false}) {
		t.Fatal("insert lost continuation", got)
	}
	_ = m.Append([]byte("\x1b[M"))
	if got := m.Snapshot().Wrapped; !reflect.DeepEqual(got, []bool{true, false, false}) {
		t.Fatal("delete lost continuation", got)
	}
	_ = m.Append([]byte("\x1b[?1049h"))
	if m.Snapshot().Wrapped[0] {
		t.Fatal("alternate screen inherited wraps")
	}
	_ = m.Append([]byte("\x1b[?1049l"))
	if !m.Snapshot().Wrapped[0] {
		t.Fatal("main screen lost wraps")
	}
	_ = m.Append([]byte("\x1b[2J"))
	if m.Snapshot().Wrapped[0] {
		t.Fatal("erase retained wrap")
	}
}
func TestWrappedRowsResize(t *testing.T) {
	m, _ := New(8, 4)
	t.Cleanup(m.Close)
	_ = m.Append([]byte("123456789"))
	if err := m.Resize(8, 5); err != nil {
		t.Fatal(err)
	}
	if got := m.Snapshot().Wrapped; len(got) != 5 || !got[0] {
		t.Fatal("height resize lost continuation", got)
	}
	if err := m.Resize(12, 5); err != nil {
		t.Fatal(err)
	}
	if got := m.Snapshot().Wrapped; !got[0] {
		t.Fatal("width resize lost logical adjacency", got)
	}
}
