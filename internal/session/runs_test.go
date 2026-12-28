package session

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/ort"
)

func TestRuns(t *testing.T) {
	t.Parallel()
	cpu := []ort.Provider{{Name: ort.CPUExecutionProvider}}
	gpu := []ort.Provider{{Name: ort.CUDAExecutionProvider}}
	two, eight := 2, 8
	for _, tc := range []struct {
		name          string
		cfg           Config
		threads, runs *int
		want          int
	}{
		{name: "one per core", cfg: Config{IntraOp: 1, Cores: 4, Providers: cpu}, want: 4},
		{name: "threads share the cores", cfg: Config{IntraOp: 1, Cores: 5, Providers: cpu}, threads: &two, want: 2},
		{name: "more threads than cores", cfg: Config{IntraOp: 1, Cores: 4, Providers: cpu}, threads: &eight, want: 1},
		{name: "runtime default threads", cfg: Config{Cores: 4, Providers: cpu}, want: 1},
		{name: "accelerator", cfg: Config{IntraOp: 1, Cores: 4, Providers: gpu}, want: 1},
		{name: "server setting", cfg: Config{IntraOp: 1, Cores: 4, ParallelRuns: 1, Providers: cpu}, want: 1},
		{name: "server setting on an accelerator", cfg: Config{IntraOp: 1, ParallelRuns: 3, Providers: gpu}, want: 3},
		{name: "model file wins", cfg: Config{IntraOp: 1, Cores: 4, ParallelRuns: 1, Providers: cpu}, runs: &two, want: 2},
		{name: "unknown cores", cfg: Config{IntraOp: 1, Providers: cpu}, want: 1},
	} {
		if got := tc.cfg.runs(tc.cfg.threads(tc.threads), tc.runs); got != tc.want {
			t.Errorf("%s: %d runs, want %d", tc.name, got, tc.want)
		}
	}
}

func TestRunLimit(t *testing.T) {
	t.Parallel()
	limit := newRunLimit(2)
	var active, high atomic.Int32
	hold := make(chan struct{})
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			limit.acquire()
			defer limit.release()
			now := active.Add(1)
			for seen := high.Load(); now > seen && !high.CompareAndSwap(seen, now); seen = high.Load() {
			}
			<-hold
			active.Add(-1)
		}()
	}
	reaches := func(want int32) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); active.Load() != want; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%d active runs, want %d", active.Load(), want)
			}
		}
		time.Sleep(20 * time.Millisecond)
		if got := high.Load(); got != want {
			t.Fatalf("%d runs at a time, want %d", got, want)
		}
	}
	reaches(2)
	// A higher limit lets waiting runs start at once.
	limit.set(4)
	reaches(4)
	// A lower limit lets the active runs finish and holds back the others.
	limit.set(1)
	for range 4 {
		hold <- struct{}{}
	}
	high.Store(0)
	reaches(1)
	close(hold)
	wg.Wait()
	if limit.active != 0 {
		t.Fatalf("%d active runs at the end", limit.active)
	}
}
