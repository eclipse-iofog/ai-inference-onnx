package session

import (
	"sync"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/ort"
)

// threads is the intra-op thread count of one model. override is the value of its model file.
func (c Config) threads(override *int) int {
	if override != nil {
		return *override
	}
	return c.IntraOp
}

// runs is how many runs of one version may be active at a time. override is the value of its model file.
// Without a setting, a CPU model gets as many runs as fit on the cores, and an accelerator gets one.
func (c Config) runs(threads int, override *int) int {
	switch {
	case override != nil:
		return max(*override, 1)
	case c.ParallelRuns > 0:
		return c.ParallelRuns
	case threads < 1 || !c.cpuOnly():
		// Zero threads lets the runtime use every core for one run.
		return 1
	default:
		return max(c.Cores/threads, 1)
	}
}

func (c Config) cpuOnly() bool {
	for _, provider := range c.Providers {
		if provider.Name != ort.CPUExecutionProvider {
			return false
		}
	}
	return true
}

// runLimit lets a number of runs be active at a time. The number may change while runs are active.
type runLimit struct {
	mu     sync.Mutex
	freed  *sync.Cond
	limit  int
	active int
}

func newRunLimit(limit int) *runLimit {
	l := &runLimit{limit: max(limit, 1)}
	l.freed = sync.NewCond(&l.mu)
	return l
}

func (l *runLimit) set(limit int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limit = max(limit, 1)
	l.freed.Broadcast()
}

func (l *runLimit) acquire() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for l.active >= l.limit {
		l.freed.Wait()
	}
	l.active++
}

func (l *runLimit) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.active--
	// One place is free, so one waiting run is enough. A raised limit wakes all of them in set.
	l.freed.Signal()
}
