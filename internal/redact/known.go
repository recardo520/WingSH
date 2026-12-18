package redact

import (
	"net/netip"
	"strings"
)

// Compact Aho-Corasick index: storage is linear in the retained values, scanning
// does not restart once per mapping. Snapshots only retain strings already owned
// by the mapper. Rebuild lazily after a batch of newly detected values.
type knownNode struct {
	edge, fail, output, suffix int32
	depth                      int32
	continuation               bool
}
type knownEdge struct {
	to, next int32
	char     byte
}
type knownValue struct {
	value, kind          string
	eligible, referenced bool
}
type knownIndex struct {
	nodes    []knownNode
	edges    []knownEdge
	values   []knownValue
	maxBytes int
}

func (k *knownIndex) child(node int32, c byte) int32 {
	for edge := k.nodes[node].edge; edge != 0; edge = k.edges[edge].next {
		if k.edges[edge].char == c {
			return k.edges[edge].to
		}
	}
	return 0
}
func buildKnownIndex(values []knownValue) *knownIndex {
	k := &knownIndex{nodes: []knownNode{{}}, edges: []knownEdge{{}}, values: []knownValue{{}}}
	for _, v := range values {
		k.maxBytes = max(k.maxBytes, len(v.value))
		node := int32(0)
		for i := range len(v.value) {
			next := k.child(node, v.value[i])
			if next == 0 {
				next = int32(len(k.nodes))
				k.nodes = append(k.nodes, knownNode{depth: k.nodes[node].depth + 1})
				k.edges = append(k.edges, knownEdge{to: next, next: k.nodes[node].edge, char: v.value[i]})
				k.nodes[node].edge = int32(len(k.edges) - 1)
			}
			node = next
			if i+1 < len(v.value) {
				k.nodes[node].continuation = true
			}
		}
		k.values = append(k.values, v)
		k.nodes[node].output = int32(len(k.values) - 1)
	}
	queue := []int32{0}
	for head := 0; head < len(queue); head++ {
		node := queue[head]
		for edge := k.nodes[node].edge; edge != 0; edge = k.edges[edge].next {
			child := k.edges[edge].to
			queue = append(queue, child)
			if node == 0 {
				continue
			}
			f := k.nodes[node].fail
			for f != 0 && k.child(f, k.edges[edge].char) == 0 {
				f = k.nodes[f].fail
			}
			k.nodes[child].fail = k.child(f, k.edges[edge].char)
			suffix := k.nodes[child].fail
			if k.nodes[suffix].output == 0 {
				suffix = k.nodes[suffix].suffix
			}
			k.nodes[child].suffix = suffix
		}
	}
	return k
}

// Shared by privacy aliases and irreversible secret masking. Output policy
// (boundaries, overlap and buffering) stays with the consumer.
func (k *knownIndex) advance(node int32, ch byte) int32 {
	for {
		next := k.child(node, ch)
		if next != 0 || node == 0 {
			return next
		}
		node = k.nodes[node].fail
	}
}

// Extend a proposed line boundary through complete overlapping literals. A
// prefix that can still continue across that boundary must remain unpublished.
// Only multiline values are placed in this index; ordinary logs keep flushing
// one line at a time. Scanning stops as soon as no earlier prefix can continue.
func (k *knownIndex) multilineCut(s string, cut int, final bool) int {
	node := int32(0)
	pending := false
	for i := range len(s) {
		node = k.advance(node, s[i])
		for match := node; match != 0; match = k.nodes[match].suffix {
			if at := k.nodes[match].output; at != 0 {
				v := k.values[at]
				start := i + 1 - len(v.value)
				if start < cut && i+1 > cut && (referencedBoundary(s, start, i+1, v.kind, v.referenced)) {
					cut = i + 1
				}
			}
		}
		if i+1 >= cut {
			pending = false
			for prefix := node; prefix != 0; prefix = k.nodes[prefix].fail {
				if k.nodes[prefix].continuation {
					pending = i+1-int(k.nodes[prefix].depth) < cut
					break
				}
			}
			if !pending {
				return cut
			}
		}
	}
	if pending && !final {
		return 0
	}
	return cut
}

// Only values eligible for global rechecking invalidate this immutable index.
// Adding an unrelated, short model entity or another source host does not.
func (m *Mapper) knownSnapshot() (*knownIndex, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(m.currentTime())
	if m.index == nil || m.indexVersion != m.knownVersion {
		values := make([]knownValue, 0, len(m.values))
		for _, v := range m.values {
			if v.known || v.referenced {
				values = append(values, knownValue{v.value, v.kind, v.known, v.referenced})
			}
		}
		m.index = buildKnownIndex(values)
		m.indexVersion = m.knownVersion
	}
	return m.index, m.knownVersion
}

func (k *knownIndex) scan(s string, strict bool) []Span {
	node := int32(0)
	best := map[int]Span{}
	for i := range len(s) {
		node = k.advance(node, s[i])
		for match := node; match != 0; match = k.nodes[match].suffix {
			if k.nodes[match].output == 0 {
				continue
			}
			v := k.values[k.nodes[match].output]
			start := i + 1 - len(v.value)
			if (v.eligible || strict && v.referenced) && (referencedBoundary(s, start, i+1, v.kind, strict && v.referenced)) {
				if old, ok := best[start]; !ok || old.End < i+1 {
					prefix := "KNOWN:"
					if strict && v.referenced {
						prefix = "REFERENCED:"
					}
					best[start] = Span{Start: start, End: i + 1, Kind: prefix + v.kind}
				}
			}
		}
	}
	out := make([]Span, 0, len(best))
	for _, v := range best {
		out = append(out, v)
	}
	return out
}
func knownBoundary(s string, a, b int, kind string) bool {
	// Explicit custom terms keep exact substring semantics. Other values must not
	// cut identifiers, a larger address or a parent/subdomain into fake pieces.
	if kind == "CUSTOM" {
		return true
	}
	if kind == "HOST" {
		if _, err := netip.ParseAddr(s[a:b]); err == nil {
			kind = "IP"
		} else if strings.Contains(s[a:b], ".") && !strings.ContainsAny(s[a:b], "/\\") {
			kind = "DOMAIN"
		}
	}
	validBoundary := boundary(s, a, b)
	if kind == "IP" || kind == "PHONE" || kind == "ID" || kind == "CARD" {
		validBoundary = structuredBoundary(s, a, b)
	}
	if !validBoundary {
		return false
	}
	if kind == "IP" || kind == "DOMAIN" {
		return (a == 0 || !strings.ContainsRune(".-:%", rune(s[a-1]))) && (b == len(s) || !strings.ContainsRune(".-%", rune(s[b])))
	}
	return true
}

// Restored credentials must be hidden even when reflected inside larger text.
// Referencing an address/person does not turn it into a substring rule.
func referencedBoundary(s string, a, b int, kind string, referenced bool) bool {
	return referenced && kind == "SECRET" || knownBoundary(s, a, b, kind)
}
