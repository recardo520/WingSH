package guardmodel

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
)

type Span struct {
	Start int     `json:"start"`
	End   int     `json:"end"`
	Kind  string  `json:"kind"`
	Score float32 `json:"score,omitempty"`
}
type Backend struct {
	Name   string `json:"backend"`
	Detail string `json:"backend_detail,omitempty"`
}
type Model struct {
	tok     *tokenizer
	cpu     *cpuModel
	native  *nativeModel
	backend Backend
}

var kinds = []string{"email", "phone", "account", "payment_card", "ip_address", "url", "common_secret", "private_address", "private_date", "private_person"}

// Open loads only local, verified artifacts. forceCPU is for deterministic
// backend evaluation; the desktop always selects the available native backend.
func Open(dir, cache string, forceCPU bool) (*Model, error) {
	w, err := readWeights(dir)
	if err != nil {
		return nil, err
	}
	tok, err := loadTokenizer(filepath.Join(dir, "tokenizer.json"))
	if err != nil {
		return nil, err
	}
	cpu, err := loadCPU(w)
	if err != nil {
		return nil, err
	}
	m := &Model{tok: tok, cpu: cpu, backend: Backend{Name: "Go CPU"}}
	if !forceCPU && nativeAvailable() {
		m.native, err = openCoreML(w, cache)
		if err != nil {
			m.backend.Detail = err.Error()
		} else {
			m.backend.Name = "CoreML (automatic compute units)"
		}
	}
	return m, nil
}
func (m *Model) Close() {
	if m.native != nil {
		m.native.close()
		m.native = nil
	}
}
func (m *Model) Backend() Backend { return m.backend }

func (m *Model) logits(ctx context.Context, ids []int) ([]float32, error) {
	// A padded 512-token Core ML invocation loses to Go on very short inputs.
	if m.native != nil && len(ids) >= 16 {
		out, err := m.native.logits(ids)
		if err == nil {
			return out, nil
		}
		m.native.close()
		m.native = nil
		m.backend = Backend{Name: "Go CPU", Detail: err.Error()}
	}
	return m.cpu.logits(ctx, ids)
}

func decode(tokens []token, logits []float32) ([]Span, error) {
	if len(logits) != (len(tokens)+2)*classes {
		return nil, fmt.Errorf("invalid model output shape")
	}
	type scored struct {
		Span
		score float64
	}
	var spans []scored
	current := -1
	for i, t := range tokens {
		if t.Start == t.End {
			continue
		}
		row := logits[(i+1)*classes : (i+2)*classes]
		best := 0
		for j, v := range row {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return nil, fmt.Errorf("non-finite model output")
			}
			if v > row[best] {
				best = j
			}
		}
		if best == 0 {
			current = -1
			continue
		}
		var sum float64
		for _, v := range row {
			sum += math.Exp(float64(v - row[best]))
		}
		score := 1 / sum
		kind := kinds[(best-1)/2]
		if best%2 == 1 || current < 0 || spans[current].Kind != kind {
			spans = append(spans, scored{Span{Start: t.Start, End: t.End, Kind: kind}, score})
			current = len(spans) - 1
		} else {
			spans[current].End = t.End
			spans[current].score = min(spans[current].score, score)
		}
	}
	out := make([]Span, 0, len(spans))
	for _, s := range spans {
		if s.score >= 0.5 {
			s.Span.Score = float32(s.score)
			out = append(out, s.Span)
		}
	}
	return out, nil
}

func (m *Model) Detect(ctx context.Context, text string) ([]Span, error) {
	tokens, err := m.tok.encode(text)
	if err != nil {
		return nil, err
	}
	return detectTokens(ctx, tokens, m.logits)
}

func detectTokens(ctx context.Context, tokens []token, predict func(context.Context, []int) ([]float32, error)) ([]Span, error) {
	out := make([]Span, 0)
	type spanKey struct {
		start, end int
		kind       string
	}
	seen := make(map[spanKey]int)
	// Repeated log records often produce identical complete model windows. Reuse
	// only exact token sequences within this call, then decode at each window's
	// original offsets. Eight entries bound memory to about 352 KiB; no text,
	// predictions or state survive the request or cross a configuration change.
	const cacheLimit = 8
	cache := make(map[string][]float32)
	var keys [cacheLimit]string
	next := 0
	for start := 0; start < len(tokens); start += 382 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+510, len(tokens))
		window := tokens[start:end]
		ids := make([]int, 0, len(window)+2)
		ids = append(ids, 0)
		for _, t := range window {
			ids = append(ids, t.ID)
		}
		ids = append(ids, 2)
		var encoded [512 * 4]byte
		for i, id := range ids {
			binary.LittleEndian.PutUint32(encoded[i*4:], uint32(id))
		}
		key := string(encoded[:len(ids)*4])
		logits, ok := cache[key]
		if !ok {
			var err error
			logits, err = predict(ctx, ids)
			if err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			delete(cache, keys[next])
			keys[next] = key
			next = (next + 1) % cacheLimit
			cache[key] = logits
		}
		spans, err := decode(window, logits)
		if err != nil {
			return nil, err
		}
		for _, s := range spans {
			key := spanKey{s.Start, s.End, s.Kind}
			if index, exists := seen[key]; exists {
				out[index].Score = max(out[index].Score, s.Score)
			} else {
				seen[key] = len(out)
				out = append(out, s)
			}
		}
		if end == len(tokens) {
			break
		}
	}
	// Keep each window's positive spans for boundary coverage. The caller merges
	// overlaps with deterministic rules.
	return out, nil
}
