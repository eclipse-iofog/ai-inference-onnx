//go:build cgo

package session

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/ort"
)

// BenchmarkRunAdd runs the committed model. The model does almost no work,
// so the result is the cost of a call around the runtime.
func BenchmarkRunAdd(b *testing.B) {
	if err := ort.Init(); err != nil {
		b.Fatal(err)
	}
	pool, err := NewPool(DefaultCeiling)
	if err != nil {
		b.Fatal(err)
	}
	repo, err := Load(Config{
		ModelsRoot:    filepath.Join("..", "..", "testdata", "models"),
		KnowledgeRoot: b.TempDir(),
		IntraOp:       1,
		InterOp:       1,
		Providers:     []ort.Provider{{Name: ort.CPUExecutionProvider}},
	}, pool)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := repo.Close(); err != nil {
			b.Error(err)
		}
	})
	inputs := addInputs(float32Bytes(1, 1, 1, 1, 1, 1), float32Bytes(2, 2, 2, 2, 2, 2))
	for b.Loop() {
		outputs, err := repo.Run(context.Background(), "add", "", inputs)
		if err != nil {
			b.Fatal(err)
		}
		for _, out := range outputs {
			repo.Release(out)
		}
	}
}
