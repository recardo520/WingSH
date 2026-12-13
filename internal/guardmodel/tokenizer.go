package guardmodel

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"
)

type token struct{ ID, Start, End int }
type alignedRune struct {
	value      rune
	start, end int
}
type pieceNode struct {
	next  map[byte]*pieceNode
	id    int
	score float64
}
type tokenizer struct {
	root         *pieceNode
	trie         []uint32
	replacements []byte
	unknown      float64
}

func loadTokenizer(path string) (*tokenizer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Normalizer struct {
			Normalizers []struct {
				Type  string
				Chars string `json:"precompiled_charsmap"`
			}
		}
		Model struct {
			Type         string
			UnkID        int  `json:"unk_id"`
			ByteFallback bool `json:"byte_fallback"`
			Vocab        []json.RawMessage
		}
	}
	if err = json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg.Model.Type != "Unigram" || cfg.Model.UnkID != 3 || cfg.Model.ByteFallback || len(cfg.Model.Vocab) != 40003 || len(cfg.Normalizer.Normalizers) != 1 || cfg.Normalizer.Normalizers[0].Type != "Precompiled" {
		return nil, fmt.Errorf("unsupported tokenizer")
	}
	chars, err := base64.StdEncoding.DecodeString(cfg.Normalizer.Normalizers[0].Chars)
	if err != nil || len(chars) < 8 {
		return nil, fmt.Errorf("invalid normalizer")
	}
	n := int(binary.LittleEndian.Uint32(chars))
	if n == 0 || n%4 != 0 || n > len(chars)-4 {
		return nil, fmt.Errorf("invalid normalizer trie")
	}
	t := &tokenizer{root: &pieceNode{id: -1}, trie: make([]uint32, n/4), replacements: chars[n+4:], unknown: math.Inf(1)}
	for i := range t.trie {
		t.trie[i] = binary.LittleEndian.Uint32(chars[4+i*4:])
	}
	for id, raw := range cfg.Model.Vocab {
		var pair []json.RawMessage
		if json.Unmarshal(raw, &pair) != nil || len(pair) != 2 {
			return nil, fmt.Errorf("invalid vocabulary")
		}
		var s string
		var score float64
		if json.Unmarshal(pair[0], &s) != nil || json.Unmarshal(pair[1], &score) != nil || s == "" || math.IsNaN(score) || math.IsInf(score, 0) {
			return nil, fmt.Errorf("invalid vocabulary entry")
		}
		t.unknown = math.Min(t.unknown, score)
		node := t.root
		for i := range len(s) {
			if node.next == nil {
				node.next = map[byte]*pieceNode{}
			}
			if node.next[s[i]] == nil {
				node.next[s[i]] = &pieceNode{id: -1}
			}
			node = node.next[s[i]]
		}
		node.id, node.score = id, score
	}
	t.unknown -= 10
	return t, nil
}

// SentencePiece stores its normalization rules in a Darts double-array trie.
// Interpret the downloaded table, rather than substituting a generic NFKC pass.
func (t *tokenizer) replacement(s string) (string, bool) {
	offset := func(u uint32) uint32 { return (u >> 10) << ((u >> 6) & 8) }
	p := offset(t.trie[0])
	for i := range len(s) {
		if s[i] == 0 {
			break
		}
		p ^= uint32(s[i])
		if int(p) >= len(t.trie) {
			return "", false
		}
		u := t.trie[p]
		if u&0x800000ff != uint32(s[i]) {
			return "", false
		}
		p ^= offset(u)
		if u&0x100 != 0 {
			if int(p) >= len(t.trie) {
				return "", false
			}
			start := int(t.trie[p] & 0x7fffffff)
			if start >= len(t.replacements) {
				return "", false
			}
			for end := start; end < len(t.replacements); end++ {
				if t.replacements[end] == 0 {
					return string(t.replacements[start:end]), true
				}
			}
			return "", false
		}
	}
	return "", false
}

func (t *tokenizer) normalize(text string, base int) []alignedRune {
	var out []alignedRune
	appendPart := func(original, replacement string, at int) {
		var positions []int
		for i := range original {
			positions = append(positions, i)
		}
		for i, r := range []rune(replacement) {
			j := positions[min(i, len(positions)-1)]
			_, size := utf8.DecodeRuneInString(original[j:])
			out = append(out, alignedRune{r, base + at + j, base + at + j + size})
		}
	}
	it := graphemes.FromString(text)
	at := 0
	for it.Next() {
		g := it.Value()
		if value, ok := t.replacement(g); len(g) < 6 && ok {
			appendPart(g, value, at)
		} else {
			for i, r := range g {
				original := string(r)
				value, ok := t.replacement(original)
				if !ok {
					value = original
				}
				appendPart(original, value, at+i)
			}
		}
		at += len(g)
	}
	return out
}

func (t *tokenizer) segment(chars []alignedRune) []token {
	if len(chars) == 0 {
		return nil
	}
	// Metaspace adds a synthetic word boundary without consuming input bytes.
	if chars[0].value != '▁' {
		chars = append([]alignedRune{{'▁', chars[0].start, chars[0].end}}, chars...)
	}
	var b strings.Builder
	var starts, ends []int
	for _, c := range chars {
		s := string(c.value)
		b.WriteString(s)
		for range len(s) {
			starts = append(starts, c.start)
			ends = append(ends, c.end)
		}
	}
	s := b.String()
	best := make([]float64, len(s)+1)
	prev := make([]int, len(s)+1)
	ids := make([]int, len(s)+1)
	for i := 1; i < len(best); i++ {
		best[i] = math.Inf(-1)
	}
	for at := 0; at < len(s); {
		_, size := utf8.DecodeRuneInString(s[at:])
		node := t.root
		single := false
		for end := at; end < len(s); end++ {
			node = node.next[s[end]]
			if node == nil {
				break
			}
			if node.id >= 0 {
				finish := end + 1
				if finish == at+size {
					single = true
				}
				score := best[at] + node.score
				if score > best[finish] {
					best[finish], prev[finish], ids[finish] = score, at, node.id
				}
			}
		}
		if !single {
			end := at + size
			score := best[at] + t.unknown
			if score > best[end] {
				best[end], prev[end], ids[end] = score, at, 3
			}
		}
		at += size
	}
	var rev []token
	for end := len(s); end > 0; {
		start := prev[end]
		rev = append(rev, token{ids[end], starts[start], ends[end-1]})
		end = start
	}
	out := make([]token, 0, len(rev))
	for i := len(rev) - 1; i >= 0; i-- {
		v := rev[i]
		if v.ID == 3 && len(out) > 0 && out[len(out)-1].ID == 3 {
			out[len(out)-1].End = v.End
		} else {
			out = append(out, v)
		}
	}
	return out
}

func space(r rune) bool { return unicode.IsSpace(r) || r == 0x85 }

func (t *tokenizer) ordinary(text string, base int) []token {
	chars := t.normalize(text, base)
	var out []token
	for at := 0; at < len(chars); {
		if space(chars[at].value) {
			end := at + 1
			for end < len(chars) && space(chars[end].value) {
				end++
			}
			// The model preserves whitespace only immediately after an ASCII digit.
			if at > 0 && chars[at-1].value >= '0' && chars[at-1].value <= '9' {
				for _, c := range chars[at:end] {
					c.value = '▁'
					out = append(out, t.segment([]alignedRune{c})...)
				}
			}
			at = end
			continue
		}
		end := at + 1
		for end < len(chars) && !space(chars[end].value) {
			end++
		}
		out = append(out, t.segment(chars[at:end])...)
		at = end
	}
	return out
}

func (t *tokenizer) encode(text string) ([]token, error) {
	if len(text) > 512<<10 || !utf8.ValidString(text) {
		return nil, fmt.Errorf("invalid model input")
	}
	out := make([]token, 0)
	specials := []struct {
		text string
		id   int
	}{{"<s>", 0}, {"<pad>", 1}, {"</s>", 2}, {"<unk>", 3}, {"<mask>", 40002}}
	for at := 0; at < len(text); {
		pos, which := len(text), -1
		for i, s := range specials {
			if p := strings.Index(text[at:], s.text); p >= 0 && at+p < pos {
				pos, which = at+p, i
			}
		}
		end := pos
		if which == 4 {
			for end > at {
				r, size := utf8.DecodeLastRuneInString(text[at:end])
				if !space(r) {
					break
				}
				end -= size
			}
		}
		out = append(out, t.ordinary(text[at:end], at)...)
		if which < 0 {
			break
		}
		s := specials[which]
		out = append(out, token{s.id, end, pos + len(s.text)})
		at = pos + len(s.text)
		if len(out) > 131072 {
			return nil, fmt.Errorf("model token limit exceeded")
		}
	}
	if len(out) > 131072 {
		return nil, fmt.Errorf("model token limit exceeded")
	}
	return out, nil
}
