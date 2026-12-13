package guardmodel

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func fixtureWindowLogits(_ context.Context, ids []int) ([]float32, error) {
	out := make([]float32, len(ids)*classes)
	for i, id := range ids {
		label := 0
		if id == 7 {
			label = 13 // A deterministic secret label, independent of byte offsets.
		}
		out[i*classes+label] = 10
	}
	return out, nil
}

func TestRepeatedWindowsReusePredictionsWithoutReusingOffsets(t *testing.T) {
	tokens := make([]token, 6000)
	for i := range tokens {
		tokens[i] = token{7 + i%4, i * 3, (i + 1) * 3}
	}
	calls := 0
	got, err := detectTokens(t.Context(), tokens, func(ctx context.Context, ids []int) ([]float32, error) {
		calls++
		return fixtureWindowLogits(ctx, ids)
	})
	if err != nil {
		t.Fatal(err)
	}
	var want []Span
	seen := map[Span]bool{}
	windows := 0
	for start := 0; start < len(tokens); start += 382 {
		end := min(start+510, len(tokens))
		ids := []int{0}
		for _, tok := range tokens[start:end] {
			ids = append(ids, tok.ID)
		}
		ids = append(ids, 2)
		logits, _ := fixtureWindowLogits(t.Context(), ids)
		spans, err := decode(tokens[start:end], logits)
		if err != nil {
			t.Fatal(err)
		}
		for _, span := range spans {
			if !seen[span] {
				want = append(want, span)
				seen[span] = true
			}
		}
		windows++
		if end == len(tokens) {
			break
		}
	}
	if !reflect.DeepEqual(got, want) || len(got) < 1000 || calls != 3 || calls >= windows {
		t.Fatalf("predictions changed or repeated inference survived: calls=%d windows=%d spans=%d/%d", calls, windows, len(got), len(want))
	}
}

func TestWindowCacheNeverSkipsDistinctInputsOrCancellation(t *testing.T) {
	tokens := make([]token, 1400)
	for i := range tokens {
		tokens[i] = token{7 + i, i, i + 1}
	}
	calls := 0
	_, err := detectTokens(t.Context(), tokens, func(ctx context.Context, ids []int) ([]float32, error) {
		calls++
		return fixtureWindowLogits(ctx, ids)
	})
	if err != nil || calls != 4 {
		t.Fatal("different contexts reused predictions", calls, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	got, err := detectTokens(ctx, tokens[:2], func(ctx context.Context, ids []int) ([]float32, error) {
		cancel()
		return fixtureWindowLogits(ctx, ids)
	})
	if !errors.Is(err, context.Canceled) || got != nil {
		t.Fatal("cancelled detection returned partial evidence", got, err)
	}
	got, err = detectTokens(t.Context(), tokens, func(context.Context, []int) ([]float32, error) {
		return nil, errors.New("fixture prediction failure")
	})
	if err == nil || got != nil {
		t.Fatal("failed prediction returned partial evidence", got, err)
	}
}
