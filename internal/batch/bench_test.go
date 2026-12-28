package batch

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

// The benchmarks use one 224x224 RGB image as FP32, a common input for vision models.
var imageShape = []int64{1, 3, 224, 224}

func imageSignature() Signature {
	return Signature{
		Inputs:       []TensorSpec{{Name: "x", Datatype: TypeFP32, Shape: []int64{-1, 3, 224, 224}}},
		Outputs:      []TensorSpec{{Name: "y", Datatype: TypeFP32, Shape: []int64{-1, 1000}}},
		MaxBatchSize: 1,
	}
}

// imageValues returns the image as numbers with four decimals, and as little-endian bytes.
func imageValues() ([]float32, []byte) {
	values := make([]float32, 3*224*224)
	raw := make([]byte, 0, 4*len(values))
	for i := range values {
		values[i] = float32(i*7919%10000) / 10000
		raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(values[i]))
	}
	return values, raw
}

func BenchmarkDecodeJSONImage(b *testing.B) {
	values, _ := imageValues()
	body, err := json.Marshal(map[string]any{
		"inputs": []any{map[string]any{"name": "x", "datatype": "FP32", "shape": imageShape, "data": values}},
	})
	if err != nil {
		b.Fatal(err)
	}
	sig := imageSignature()
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		if _, err := DecodeHTTP(sig, body, NoHeaderLength); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeRawImage(b *testing.B) {
	_, raw := imageValues()
	sig := imageSignature()
	b.SetBytes(int64(len(raw)))
	for b.Loop() {
		if _, err := DecodeHTTP(sig, raw, 0); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEncodeJSONImage(b *testing.B) {
	benchmarkEncodeImage(b, false)
}

func BenchmarkEncodeBinaryImage(b *testing.B) {
	benchmarkEncodeImage(b, true)
}

func benchmarkEncodeImage(b *testing.B, asBinary bool) {
	b.Helper()
	_, raw := imageValues()
	response := Response{
		ModelName:    "image",
		ModelVersion: "1",
		Outputs: []ResponseOutput{{
			Tensor: Tensor{Name: "y", Datatype: TypeFP32, Shape: imageShape, Data: raw},
			Binary: asBinary,
		}},
	}
	b.SetBytes(int64(len(raw)))
	for b.Loop() {
		if _, err := EncodeHTTP(response); err != nil {
			b.Fatal(err)
		}
	}
}
