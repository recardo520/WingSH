package redact

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

// Unlike a privacy alias, this marker can never be restored as input.
const secretMask = "[protected]"

type SecretFilter struct {
	index  *knownIndex
	locked bool
}

var unavailable = &SecretFilter{locked: true}

func LockedSecretFilter() *SecretFilter { return unavailable }

// Match multiline private keys even when a PTY inserts CRs between lines.
// Opaque binary blobs use path protection rather than an unbounded trie.
func SecretLiterals(b []byte) []string {
	if len(b) == 0 || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil
	}
	if len(b) > 256<<10 {
		return nil
	}
	result := []string{string(b)}
	if bytes.ContainsAny(b, "\r\n") {
		for _, line := range bytes.FieldsFunc(b, func(r rune) bool { return r == '\r' || r == '\n' }) {
			result = append(result, string(line))
		}
	}
	return result
}
func NewSecretFilter(values []string) *SecretFilter {
	list := make([]knownValue, 0, len(values))
	for _, s := range values {
		if s != "" {
			list = append(list, knownValue{value: s, eligible: true, kind: "CUSTOM"})
		}
	}
	return &SecretFilter{index: buildKnownIndex(list)}
}

func (f *SecretFilter) Mask(s string) string {
	if f == nil || s == "" {
		return s
	}
	var stream SecretStream
	return string(stream.Push(f, []byte(s), true))
}

type SecretStream struct {
	filter *SecretFilter
	tail   []byte
	masked int
}

// Finish releases an unmatched prefix only after a clean EOF. A timeout
// or disconnect can have interrupted the stream in the middle of a value.
func (s *SecretStream) Finish(f *SecretFilter, complete bool) []byte {
	if len(s.tail) == 0 {
		*s = SecretStream{}
		return nil
	}
	if !complete {
		clear(s.tail)
		*s = SecretStream{}
		return []byte(secretMask)
	}
	out := s.Push(f, nil, true)
	*s = SecretStream{}
	return out
}

// Keep only the longest possible unfinished literal. If a match overlaps
// that suffix, remember its covered bytes until they are safe to release.
func (s *SecretStream) Push(f *SecretFilter, b []byte, final bool) []byte {
	if f == nil && s.filter == nil {
		return b
	}
	var prefix []byte
	if f != s.filter {
		if len(s.tail) > 0 && f != nil && !f.locked && f.index.maxBytes > 0 {
			// Rotation retains previous literals. Keep matching across the
			// generation boundary, but never release a previously held prefix.
			s.masked = len(s.tail)
			s.filter = f
		} else {
			if len(s.tail) > 0 {
				prefix = []byte(secretMask)
				clear(s.tail)
			}
			*s = SecretStream{filter: f}
		}
	}
	if f == nil {
		return append(prefix, b...)
	}
	if f.locked {
		return []byte(secretMask)
	}
	if f.index.maxBytes == 0 {
		return append(prefix, b...)
	}
	raw := append(s.tail, b...)
	node := int32(0)
	k := f.index
	// Each position has at most one longest match. Shorter suffix hits
	// are already contained in that same interval.
	marks := make([]int, len(raw)+1)
	if s.masked != 0 {
		marks[0]++
		marks[s.masked]--
	}
	for i, ch := range raw {
		node = k.advance(node, ch)
		hit := node
		if k.nodes[hit].output == 0 {
			hit = k.nodes[hit].suffix
		}
		if hit != 0 {
			marks[i+1-int(k.nodes[hit].depth)]++
			marks[i+1]--
		}
	}
	cut := len(raw)
	if !final {
		for node != 0 && !k.nodes[node].continuation {
			node = k.nodes[node].fail
		}
		cut -= int(k.nodes[node].depth)
	}
	var out strings.Builder
	out.Write(prefix)
	depth := 0
	s.masked = 0
	for i, v := range raw {
		prev := depth
		depth += marks[i]
		if i < cut {
			if depth == 0 {
				out.WriteByte(v)
			} else if prev == 0 {
				out.WriteString(secretMask)
			}
		} else if depth > 0 {
			s.masked = i + 1 - cut
		}
	}
	s.tail = bytes.Clone(raw[cut:])
	clear(raw)
	return []byte(out.String())
}
