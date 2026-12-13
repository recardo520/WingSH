package guardmodel

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func modelDirectory(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("WINGSH_GUARD_MODEL")
	if dir == "" {
		t.Skip("set WINGSH_GUARD_MODEL to the verified official model directory")
	}
	return dir
}

func modelCacheDirectory(t testing.TB) string {
	t.Helper()
	base, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	// A stable path also lets Core ML reuse its separate device execution cache.
	return filepath.Join(base, "WingSH", "model-tests", "guardmodel")
}

func TestFloat16(t *testing.T) {
	for _, c := range []struct {
		value float32
		bits  uint16
	}{{0, 0}, {1, 0x3c00}, {-2, 0xc000}, {65504, 0x7bff}, {65520, 0x7c00}, {float32(math.Inf(1)), 0x7c00}, {float32(math.Ldexp(1, -24)), 1}, {float32(math.Ldexp(1, -25)), 0}, {1 + 1.0/2048, 0x3c00}, {1 + 3.0/2048, 0x3c02}} {
		if got := float16(c.value); got != c.bits {
			t.Errorf("%g: %x != %x", c.value, got, c.bits)
		}
	}
}

func TestCompiledCacheIntegrity(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "model.mil")
	if err := os.WriteFile(path, []byte("model"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := recordCompiled(dir); err != nil {
		t.Fatal(err)
	}
	if err := verifyCompiled(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyCompiled(dir); err == nil {
		t.Fatal("same-size cache corruption accepted")
	}
}

func TestNativeCacheReuse(t *testing.T) {
	if !nativeAvailable() {
		t.Skip("Core ML requires an arm64 macOS build with cgo")
	}
	w, err := readWeights(modelDirectory(t))
	if err != nil {
		t.Fatal(err)
	}
	cache := modelCacheDirectory(t)
	path := filepath.Join(cache, CacheVersion()+".mlmodelc")
	ids := []int{0, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 14937, 2}
	var predictions [3][]float32
	t.Run("concurrent readers", func(t *testing.T) {
		for i := range predictions {
			t.Run(string(rune('a'+i)), func(t *testing.T) {
				t.Parallel()
				m, err := openCoreML(w, cache)
				if err != nil {
					t.Fatal(err)
				}
				defer m.close()
				predictions[i], err = m.logits(ids)
				if err != nil {
					t.Fatal(err)
				}
			})
		}
	})
	for _, got := range predictions {
		if len(got) != len(ids)*classes || !reflect.DeepEqual(got, predictions[0]) {
			t.Fatal("concurrent loads changed predictions")
		}
	}
	if err = verifyCompiled(path); err != nil {
		t.Fatal("loading changed the compiled inventory", err)
	}
	before, err := os.Stat(filepath.Join(path, inventoryName))
	if err != nil {
		t.Fatal(err)
	}
	model, err := openCoreML(w, cache)
	if err != nil {
		t.Fatal(err)
	}
	model.close()
	after, err := os.Stat(filepath.Join(path, inventoryName))
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("repeated loads recompiled the model", err)
	}
	if err = verifyCompiled(path); err != nil {
		t.Fatal(err)
	}
}

func TestQuantizedLinearAndCancellation(t *testing.T) {
	l := quantLinear{in: 4, out: 2, weight: []int8{1, 2, 3, 4, -1, 0, 1, 0}, sums: []int32{10, 0}, scale: []float32{1, 2}, bias: []float32{0, 1}}
	out, err := l.apply(context.Background(), []float32{0, 85, 170, 255})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out, []float32{1700, 341}) {
		t.Fatal(out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = l.apply(ctx, []float32{0, 1, 2, 3}); err == nil {
		t.Fatal("cancelled CPU work accepted")
	}
}

func TestReferenceTokenizer(t *testing.T) {
	tok, err := loadTokenizer(filepath.Join(modelDirectory(t), "tokenizer.json"))
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("WINGSH_GUARD_REFERENCE")
	if path == "" {
		t.Skip("set WINGSH_GUARD_REFERENCE to tools/privacy/privacy-eval.py output")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text   string
		Tokens []token
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		got, err := tok.encode(c.Text)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.Tokens) {
			at := 0
			for at < min(len(got), len(c.Tokens)) && got[at] == c.Tokens[at] {
				at++
			}
			t.Errorf("case %d: tokenization mismatch at %d (length %d/%d)\ngot  %v\nwant %v", i, at, len(got), len(c.Tokens), got[at:min(at+3, len(got))], c.Tokens[at:min(at+3, len(c.Tokens))])
		}
	}
}

func TestConvertedCoreMLWeights(t *testing.T) {
	w, err := readWeights(modelDirectory(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.coreMLBlob(); err != nil {
		t.Fatal(err)
	}
}

func TestCPUReferenceLogits(t *testing.T) {
	w, err := readWeights(modelDirectory(t))
	if err != nil {
		t.Fatal(err)
	}
	m, err := loadCPU(w)
	if err != nil {
		t.Fatal(err)
	}
	base := os.Getenv("WINGSH_GUARD_BENCH_DIR")
	if base == "" {
		t.Skip("set WINGSH_GUARD_BENCH_DIR to reference benchmark directory")
	}
	data, err := os.ReadFile(filepath.Join(base, "bench-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	var inputs []struct {
		Tokens int
		IDs    []int
	}
	if err = json.Unmarshal(data, &inputs); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(base, "ort-benchmark.json"))
	if err != nil {
		t.Fatal(err)
	}
	var refs struct {
		Results []struct {
			Backend string
			Tokens  int
			Logits  [][]float32
		}
	}
	if err = json.Unmarshal(data, &refs); err != nil {
		t.Fatal(err)
	}
	for _, in := range inputs {
		got, err := m.logits(context.Background(), in.IDs)
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range refs.Results {
			if ref.Tokens != in.Tokens || ref.Backend != "ORT CPU 4 threads" {
				continue
			}
			same := 0
			var maxdiff float64
			for i, row := range ref.Logits {
				a, b := 0, 0
				for j, v := range row {
					if v > row[a] {
						a = j
					}
					if got[i*classes+j] > got[i*classes+b] {
						b = j
					}
					maxdiff = max(maxdiff, math.Abs(float64(got[i*classes+j]-v)))
				}
				if a == b {
					same++
				}
			}
			t.Logf("%d tokens: %d/%d identical labels; max logit difference %.5f", in.Tokens, same, in.Tokens, maxdiff)
			if same*100 < in.Tokens*99 {
				t.Errorf("CPU labels diverged")
			}
		}
	}
}

func TestDecodeRejectsInvalidAndUsesEntityThreshold(t *testing.T) {
	tokens := []token{{10, 0, 1}, {11, 1, 2}}
	logits := make([]float32, 4*classes)
	logits[classes+13] = 10
	logits[2*classes+14] = 10
	got, err := decode(tokens, logits)
	if err != nil || len(got) != 1 || got[0].Start != 0 || got[0].End != 2 || got[0].Kind != "common_secret" || got[0].Score < .99 || got[0].Score > 1 {
		t.Fatal(got, err)
	}
	logits[2*classes+14] = 1
	got, err = decode(tokens, logits)
	if err != nil || len(got) != 0 {
		t.Fatal("low-confidence entity retained", got, err)
	}
	logits[classes] = float32(math.NaN())
	if _, err = decode(tokens, logits); err == nil {
		t.Fatal("NaN accepted")
	}
	if _, err = decode(tokens, nil); err == nil {
		t.Fatal("invalid shape accepted")
	}
}

func TestBackendLatency(t *testing.T) {
	if os.Getenv("WINGSH_GUARD_LATENCY") != "1" {
		t.Skip("opt-in backend latency")
	}
	m, err := Open(modelDirectory(t), modelCacheDirectory(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if nativeAvailable() && m.native == nil {
		t.Fatal(m.Backend())
	}
	for _, n := range []int{8, 16, 24, 32, 128, 512} {
		ids := make([]int, n)
		ids[0] = 0
		for i := 1; i < n-1; i++ {
			ids[i] = 14937
		}
		ids[n-1] = 2
		for _, backend := range []string{"Go CPU", "CoreML"} {
			if backend == "CoreML" && m.native == nil {
				continue
			}
			var samples []float64
			for i := 0; i < 7; i++ {
				start := time.Now()
				var err error
				if backend == "Go CPU" {
					_, err = m.cpu.logits(context.Background(), ids)
				} else {
					_, err = m.native.logits(ids)
				}
				if err != nil {
					t.Fatal(err)
				}
				if i >= 2 {
					samples = append(samples, float64(time.Since(start))/float64(time.Millisecond))
				}
			}
			slices.Sort(samples)
			t.Logf("%s %d tokens: median %.3f ms", backend, n, samples[2])
		}
	}
}
