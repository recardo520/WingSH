package guardmodel

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"wingsh/internal/guardmodel/kernel"
	"sync"
)

const hidden = 384
const heads = 12
const classes = 21

type quantLinear struct {
	in, out     int
	weight      []int8
	sums        []int32
	scale, bias []float32
}
type layerNorm struct{ gamma, beta []float32 }
type encoderLayer struct {
	qkv, projection, expand, contract quantLinear
	attentionNorm, outputNorm         layerNorm
	smooth                            []float32
}
type cpuModel struct {
	words, positions, types []float32
	embeddingNorm           layerNorm
	layers                  []encoderLayer
	classifier              quantLinear
}

func loadCPU(w *weights) (*cpuModel, error) {
	m := new(cpuModel)
	var err error
	if m.words, err = w.floats("inner.bert.embeddings.word_embeddings.weight_quantized"); err != nil {
		return nil, err
	}
	if m.positions, err = w.floats("inner.bert.embeddings.position_embeddings.weight_quantized"); err != nil {
		return nil, err
	}
	if m.types, err = w.floats("inner.bert.embeddings.token_type_embeddings.weight_quantized"); err != nil {
		return nil, err
	}
	norm := func(prefix string) (layerNorm, error) {
		g, e := w.floats(prefix + ".weight")
		if e != nil {
			return layerNorm{}, e
		}
		b, e := w.floats(prefix + ".bias")
		if e != nil {
			return layerNorm{}, e
		}
		if len(g) != hidden || len(b) != hidden {
			return layerNorm{}, fmt.Errorf("invalid layer normalization")
		}
		return layerNorm{g, b}, nil
	}
	linear := func(stem, bias string) (quantLinear, error) {
		d, raw, e := w.tensor(stem + "_quantized")
		if e != nil {
			return quantLinear{}, e
		}
		if d.Dtype != 3 || len(d.Shape) != 2 {
			return quantLinear{}, fmt.Errorf("invalid linear weights")
		}
		_, zero, e := w.tensor(stem + "_zero_point")
		if e != nil {
			return quantLinear{}, e
		}
		for _, v := range zero {
			if v != 0 {
				return quantLinear{}, fmt.Errorf("unsupported asymmetric matrix")
			}
		}
		s, e := w.floats(stem + "_scale")
		if e != nil {
			return quantLinear{}, e
		}
		b, e := w.floats(bias)
		if e != nil {
			return quantLinear{}, e
		}
		rows, cols := d.Shape[0], d.Shape[1]
		if len(raw) != rows*cols || len(s) != cols || len(b) != cols {
			return quantLinear{}, fmt.Errorf("invalid linear shape")
		}
		transposed := make([]int8, len(raw))
		for r := range rows {
			for c := range cols {
				transposed[c*rows+r] = int8(raw[r*cols+c])
			}
		}
		sums := make([]int32, cols)
		for col := range cols {
			for _, v := range transposed[col*rows : (col+1)*rows] {
				sums[col] += int32(v)
			}
		}
		return quantLinear{in: rows, out: cols, weight: transposed, sums: sums, scale: s, bias: b}, nil
	}
	if m.embeddingNorm, err = norm("inner.bert.embeddings.LayerNorm"); err != nil {
		return nil, err
	}
	for i := range 12 {
		prefix := fmt.Sprintf("inner.bert.encoder.layer.%d.", i)
		number := 1299 + i*16
		var layer encoderLayer
		if layer.qkv, err = linear(fmt.Sprintf("Attention_%d_qkv_weight", i), fmt.Sprintf("Attention_%d_qkv_bias", i)); err != nil {
			return nil, err
		}
		if layer.projection, err = linear(fmt.Sprintf("onnx::MatMul_%d", number), prefix+"attention.output.dense.bias"); err != nil {
			return nil, err
		}
		if layer.expand, err = linear(fmt.Sprintf("onnx::MatMul_%d", number+1), prefix+"intermediate.dense.bias"); err != nil {
			return nil, err
		}
		if layer.contract, err = linear(fmt.Sprintf("onnx::MatMul_%d", number+2), prefix+"output.dense.bias"); err != nil {
			return nil, err
		}
		if layer.attentionNorm, err = norm(prefix + "attention.output.LayerNorm"); err != nil {
			return nil, err
		}
		if layer.outputNorm, err = norm(prefix + "output.LayerNorm"); err != nil {
			return nil, err
		}
		if layer.smooth, err = w.floats(fmt.Sprintf("r15_smooth_inv_s_%d", i)); err != nil {
			return nil, err
		}
		if len(layer.smooth) != 1536 {
			return nil, fmt.Errorf("invalid smoothing factor")
		}
		m.layers = append(m.layers, layer)
	}
	if m.classifier, err = linear("onnx::MatMul_1478", "inner.classifier.bias"); err != nil {
		return nil, err
	}
	return m, nil
}

func parallel(ctx context.Context, n int, fn func(int)) error {
	workers := min(n, max(1, min(4, runtime.GOMAXPROCS(0)/2)))
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := worker; i < n; i += workers {
				if ctx.Err() != nil {
					return
				}
				fn(i)
			}
		}()
	}
	wg.Wait()
	return ctx.Err()
}

func (l quantLinear) apply(ctx context.Context, x []float32) ([]float32, error) {
	lo, hi := float32(0), float32(0)
	for _, v := range x {
		lo = min(lo, v)
		hi = max(hi, v)
	}
	scale := (hi - lo) / 255
	if scale == 0 {
		scale = 1
	}
	zero := int32(math.RoundToEven(float64(-lo / scale)))
	zero = max(0, min(255, zero))
	q := make([]int8, len(x))
	for i, v := range x {
		q[i] = int8(max(0, min(255, int(math.RoundToEven(float64(v/scale)))+int(zero))) - 128)
	}
	rows := len(x) / l.in
	out := make([]float32, rows*l.out)
	err := parallel(ctx, rows, func(row int) {
		a := q[row*l.in : (row+1)*l.in]
		dst := out[row*l.out : (row+1)*l.out]
		for col := range l.out {
			b := l.weight[col*l.in : (col+1)*l.in]
			sum := kernel.Dot(a, b) + (128-zero)*l.sums[col]
			dst[col] = float32(sum)*(scale*l.scale[col]) + l.bias[col]
		}
	})
	return out, err
}

func (l layerNorm) apply(x, residual []float32) {
	for row := 0; row < len(x); row += hidden {
		v := x[row : row+hidden]
		var sum float64
		for i := range v {
			if residual != nil {
				v[i] += residual[row+i]
			}
			sum += float64(v[i])
		}
		mean := sum / hidden
		var variance float64
		for _, a := range v {
			d := float64(a) - mean
			variance += d * d
		}
		inv := 1 / math.Sqrt(variance/hidden+1e-12)
		for i := range v {
			v[i] = float32((float64(v[i])-mean)*inv)*l.gamma[i] + l.beta[i]
		}
	}
}

func attention(ctx context.Context, qkv []float32, n int) ([]float32, error) {
	out := make([]float32, n*hidden)
	err := parallel(ctx, heads, func(head int) {
		scores := make([]float64, n)
		base := head * 32
		for query := range n {
			if ctx.Err() != nil {
				return
			}
			q := qkv[query*hidden*3+base : query*hidden*3+base+32]
			mx := math.Inf(-1)
			for key := range n {
				k := qkv[key*hidden*3+hidden+base : key*hidden*3+hidden+base+32]
				var dot float32
				for j := range 32 {
					dot += q[j] * k[j]
				}
				scores[key] = float64(dot) * 0.1767766952966369
				mx = max(mx, scores[key])
			}
			var sum float64
			for i := range scores {
				scores[i] = math.Exp(scores[i] - mx)
				sum += scores[i]
			}
			for key, score := range scores {
				p := float32(score / sum)
				v := qkv[key*hidden*3+hidden*2+base : key*hidden*3+hidden*2+base+32]
				for j := range 32 {
					out[query*hidden+base+j] += p * v[j]
				}
			}
		}
	})
	return out, err
}

func (m *cpuModel) logits(ctx context.Context, ids []int) ([]float32, error) {
	if len(ids) < 2 || len(ids) > 512 {
		return nil, fmt.Errorf("invalid model window")
	}
	x := make([]float32, len(ids)*hidden)
	for row, id := range ids {
		if id < 0 || id >= 40003 {
			return nil, fmt.Errorf("invalid token ID")
		}
		for j := range hidden {
			x[row*hidden+j] = (m.words[id*hidden+j] + m.types[j]) + m.positions[row*hidden+j]
		}
	}
	m.embeddingNorm.apply(x, nil)
	for _, l := range m.layers {
		q, err := l.qkv.apply(ctx, x)
		if err != nil {
			return nil, err
		}
		a, err := attention(ctx, q, len(ids))
		if err != nil {
			return nil, err
		}
		a, err = l.projection.apply(ctx, a)
		if err != nil {
			return nil, err
		}
		l.attentionNorm.apply(a, x)
		b, err := l.expand.apply(ctx, a)
		if err != nil {
			return nil, err
		}
		for i, v := range b {
			b[i] = float32(float64(v)*0.5*(1+math.Erf(float64(v)/math.Sqrt2))) * l.smooth[i%1536]
		}
		x, err = l.contract.apply(ctx, b)
		if err != nil {
			return nil, err
		}
		l.outputNorm.apply(x, a)
	}
	return m.classifier.apply(ctx, x)
}
