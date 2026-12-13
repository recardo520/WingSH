// Package guardmodel implements the pinned AstrLink Guard BERT token classifier.
// It is deliberately not a general ONNX runtime. Tensor locations and the Core
// ML program are generated from the official model by tools/privacy/privacy-native.py.
package guardmodel

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

//go:embed assets/layout.json
var layoutBytes []byte

type tensorDescriptor struct {
	Shape        []int
	Dtype        int
	Offset, Size int
	File         string
	Encoding     string
}
type parameter struct {
	Source                     string
	Transpose, FP32, Quantized bool
	Offset, Size               int
}
type blobHeader struct {
	Offset int
	Data   []byte
}
type modelLayout struct {
	ModelSHA   string `json:"model_sha"`
	DataSHA    string `json:"data_sha"`
	Tensors    map[string]tensorDescriptor
	BlobSize   int    `json:"blob_size"`
	BlobSHA    string `json:"blob_sha"`
	Headers    []blobHeader
	Parameters []parameter
}
type weights struct {
	layout modelLayout
	data   []byte
	graph  []byte
}

func readWeights(dir string) (*weights, error) {
	w := new(weights)
	if err := json.Unmarshal(layoutBytes, &w.layout); err != nil {
		return nil, err
	}
	for _, file := range []struct{ name, sha string }{{"model_int8.onnx", w.layout.ModelSHA}, {"model_int8.onnx_data", w.layout.DataSHA}, {"tokenizer.json", "0cf3b235ef125658015a6c8026a5fe6f28088bf825101a990ec18a10200feef4"}} {
		data, err := os.ReadFile(filepath.Join(dir, file.name))
		if err != nil {
			return nil, err
		}
		if fmt.Sprintf("%x", sha256.Sum256(data)) != file.sha {
			return nil, fmt.Errorf("model integrity mismatch")
		}
		if file.name == "model_int8.onnx_data" {
			w.data = data
		} else if file.name == "model_int8.onnx" {
			w.graph = data
		}
	}
	for _, d := range w.layout.Tensors {
		data := w.data
		if d.File != "" {
			data = w.graph
		}
		if d.Offset < 0 || d.Size < 0 || d.Offset > len(data)-d.Size {
			return nil, fmt.Errorf("invalid tensor range")
		}
	}
	return w, nil
}

func (w *weights) tensor(name string) (tensorDescriptor, []byte, error) {
	d, ok := w.layout.Tensors[name]
	if !ok {
		return d, nil, fmt.Errorf("unknown model tensor %s", name)
	}
	data := w.data
	if d.File != "" {
		data = w.graph
	}
	raw := data[d.Offset : d.Offset+d.Size]
	if d.Encoding == "varint" {
		var decoded []byte
		for len(raw) > 0 {
			v, n := binary.Uvarint(raw)
			if n <= 0 {
				return d, nil, fmt.Errorf("invalid tensor integer")
			}
			decoded = append(decoded, byte(v))
			raw = raw[n:]
		}
		raw = decoded
	}
	return d, raw, nil
}

func (w *weights) floats(name string) ([]float32, error) {
	d, raw, err := w.tensor(name)
	if err != nil {
		return nil, err
	}
	if d.Dtype == 1 {
		out := make([]float32, len(raw)/4)
		for i := range out {
			out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*4:]))
			if math.IsNaN(float64(out[i])) || math.IsInf(float64(out[i]), 0) {
				return nil, fmt.Errorf("invalid tensor value")
			}
		}
		return out, nil
	}
	if (d.Dtype != 2 && d.Dtype != 3) || !strings.HasSuffix(name, "_quantized") {
		return nil, fmt.Errorf("unsupported tensor encoding")
	}
	stem := strings.TrimSuffix(name, "_quantized")
	scale, err := w.floats(stem + "_scale")
	if err != nil {
		return nil, err
	}
	zd, zero, err := w.tensor(stem + "_zero_point")
	if err != nil {
		return nil, err
	}
	if len(d.Shape) != 2 || len(scale) != d.Shape[1] || len(zero) != len(scale) || zd.Dtype != d.Dtype {
		return nil, fmt.Errorf("invalid quantization shape")
	}
	out := make([]float32, len(raw))
	for i, v := range raw {
		col := i % len(scale)
		a, b := int(v), int(zero[col])
		if d.Dtype == 3 {
			a, b = int(int8(v)), int(int8(zero[col]))
		}
		out[i] = float32(a-b) * scale[col]
	}
	return out, nil
}

// Round-to-nearest, ties-to-even, including float32 subnormal/overflow cases.
func float16(value float32) uint16 {
	u := math.Float32bits(value)
	sign := uint16(u>>16) & 0x8000
	exponent := int((u>>23)&255) - 127 + 15
	mantissa := u & 0x7fffff
	if exponent >= 31 {
		if u&0x7fffffff > 0x7f800000 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	if exponent <= 0 {
		if exponent < -10 {
			return sign
		}
		mantissa |= 0x800000
		shift := uint(14 - exponent)
		rounded := mantissa >> shift
		rem := mantissa & ((1 << shift) - 1)
		half := uint32(1) << (shift - 1)
		if rem > half || (rem == half && rounded&1 != 0) {
			rounded++
		}
		return sign | uint16(rounded)
	}
	rounded := mantissa >> 13
	rem := mantissa & 0x1fff
	if rem > 0x1000 || (rem == 0x1000 && rounded&1 != 0) {
		rounded++
		if rounded == 0x400 {
			rounded = 0
			exponent++
			if exponent == 31 {
				return sign | 0x7c00
			}
		}
	}
	return sign | uint16(exponent<<10) | uint16(rounded)
}

func (w *weights) coreMLBlob() ([]byte, error) {
	if w.layout.BlobSize <= 0 || w.layout.BlobSize > 100<<20 {
		return nil, fmt.Errorf("invalid Core ML blob size")
	}
	out := make([]byte, w.layout.BlobSize)
	for _, h := range w.layout.Headers {
		if h.Offset < 0 || h.Offset > len(out)-len(h.Data) {
			return nil, fmt.Errorf("invalid blob header")
		}
		copy(out[h.Offset:], h.Data)
	}
	for _, p := range w.layout.Parameters {
		values, err := w.floats(p.Source)
		if err != nil {
			return nil, err
		}
		width := 2
		if p.FP32 {
			width = 4
		}
		if p.Offset < 0 || p.Size != len(values)*width || p.Offset > len(out)-p.Size {
			return nil, fmt.Errorf("invalid Core ML parameter")
		}
		d := w.layout.Tensors[p.Source]
		for i := range values {
			source := i
			if p.Transpose {
				if len(d.Shape) != 2 {
					return nil, fmt.Errorf("invalid transposed tensor")
				}
				source = (i%d.Shape[0])*d.Shape[1] + i/d.Shape[0]
			}
			at := p.Offset + i*width
			if p.FP32 {
				binary.LittleEndian.PutUint32(out[at:], math.Float32bits(values[source]))
			} else {
				binary.LittleEndian.PutUint16(out[at:], float16(values[source]))
			}
		}
	}
	if fmt.Sprintf("%x", sha256.Sum256(out)) != w.layout.BlobSHA {
		return nil, fmt.Errorf("Core ML weight conversion mismatch")
	}
	return out, nil
}
