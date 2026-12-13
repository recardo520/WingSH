package output

import (
	"strings"
	"unicode/utf8"
)

// Decoder retains incomplete code points between events. Invalid input is
// explicitly marked; callers retain the original bytes independently.
type Decoder struct{ pending []byte }

func (d *Decoder) Write(data []byte) (string, bool) {
	if len(d.pending) == 0 && utf8.Valid(data) {
		return string(data), false
	}
	b := data
	if len(d.pending) > 0 {
		b = append(d.pending, data...)
	}
	d.pending = nil
	var text strings.Builder
	text.Grow(len(b))
	invalid := false
	for len(b) > 0 {
		if !utf8.FullRune(b) {
			d.pending = append([]byte(nil), b...)
			break
		}
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			invalid = true
		}
		text.WriteRune(r)
		b = b[n:]
	}
	return text.String(), invalid
}
func (d *Decoder) Finish() (string, bool) {
	if len(d.pending) == 0 {
		return "", false
	}
	d.pending = nil
	return string(utf8.RuneError), true
}
