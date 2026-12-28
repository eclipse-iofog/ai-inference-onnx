//go:build cgo

package main

import (
	"testing"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/config"
)

func TestSessionConfig(t *testing.T) {
	t.Parallel()
	got := sessionConfig(config.Config{IntraOpThreads: 2, InterOpThreads: 3, ParallelRuns: 5, ModelReload: config.ReloadCloseFirst}, nil)
	if got.IntraOp != 2 || got.InterOp != 3 || got.ParallelRuns != 5 || !got.CloseFirst || got.Cores != usableCores(cgroupRoot) {
		t.Fatalf("%+v", got)
	}
}
