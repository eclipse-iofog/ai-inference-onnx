package batch

import (
	"container/list"
	"context"
	"math"
	"runtime"
	"sync"
	"time"
)

const (
	// jsonCost is how many times JSON text counts while it is decoded.
	// Decoding holds the text and at most one copy of the strings in it. Tensors are counted on their own.
	jsonCost = 2

	// BodyGrace is how long a body may take before its size counts.
	BodyGrace = 10 * time.Second
	// bodyRate is the lowest rate, in bytes per second, at which a body may arrive after BodyGrace.
	bodyRate = 64 << 10

	// minSlack is the least memory that finished requests may leave behind on top of the limit.
	minSlack = 16 << 20
)

// Budget limits the request bytes that all callers hold at the same time.
// Every transport reserves from the same budget. A nil budget has no limit.
type Budget struct {
	mu      sync.Mutex
	limit   int64
	used    int64
	waiters list.List

	// left is how many bytes finished requests left behind since the last collection this budget started.
	left int64
	// collect frees them. It is runtime.GC outside tests.
	collect func()
}

// room is one Wait call that is queued for bytes. ready is closed once the bytes are counted for it.
type room struct {
	bytes int64
	ready chan struct{}
}

// NewBudget returns a budget of limit bytes. A limit below one counts as one.
func NewBudget(limit int) *Budget {
	return &Budget{limit: int64(max(limit, 1)), collect: runtime.GC}
}

// Used returns the bytes that are reserved now.
func (b *Budget) Used() int64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// Hold returns a hold of zero bytes. The caller must call Release on it, whatever the outcome of the request.
func (b *Budget) Hold() *Hold {
	return &Hold{budget: b}
}

// Reserve takes n bytes. It returns ErrBusy and takes nothing when they do not fit.
// A request larger than the whole budget takes all of it, so it can run when no other request holds bytes.
// The caller must call Release on the returned hold, whatever the outcome of the request.
func (b *Budget) Reserve(n int64) (*Hold, error) {
	h := b.Hold()
	if err := h.Grow(n); err != nil {
		return nil, err
	}
	return h, nil
}

// Wait is Reserve for a caller that can wait up to d for other requests to give bytes back.
// Waiting callers are served in order. ErrBusy means d elapsed. A context error means ctx ended first.
func (b *Budget) Wait(ctx context.Context, n int64, d time.Duration) (*Hold, error) {
	if b == nil {
		return &Hold{}, nil
	}
	want := min(max(n, 0), b.limit)
	b.mu.Lock()
	if b.waiters.Len() == 0 && want <= b.limit-b.used {
		b.used += want
		b.mu.Unlock()
		b.tidy()
		return &Hold{budget: b, asked: n, taken: want}, nil
	}
	w := &room{bytes: want, ready: make(chan struct{})}
	place := b.waiters.PushBack(w)
	b.mu.Unlock()

	timer := time.NewTimer(d)
	defer timer.Stop()
	err := ErrBusy
	select {
	case <-w.ready:
		b.tidy()
		return &Hold{budget: b, asked: n, taken: want}, nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-timer.C:
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case <-w.ready:
		// The bytes were counted while this call was giving up.
		b.give(want)
	default:
		b.waiters.Remove(place)
		b.wake()
	}
	return nil, err
}

// Discard records n bytes that were received and are no longer used, such as a slice that was copied into its upload.
func (b *Budget) Discard(n int) {
	if b == nil || n <= 0 {
		return
	}
	b.mu.Lock()
	b.left += int64(n)
	b.mu.Unlock()
	b.tidy()
}

// tidy frees the bytes of finished requests before they and the reserved bytes together pass the limit by an eighth.
// The Go runtime alone would wait until the heap has doubled, so memory could reach twice the limit.
func (b *Budget) tidy() {
	b.mu.Lock()
	due := b.left > 0 && b.used+b.left > b.limit+max(b.limit/8, minSlack)
	if due {
		b.left = 0
	}
	b.mu.Unlock()
	if due {
		b.collect()
	}
}

// give returns n bytes and serves the callers that wait. The caller holds mu.
func (b *Budget) give(n int64) {
	b.used -= n
	b.wake()
}

// wake counts bytes for waiting callers, in order, until the next one does not fit. The caller holds mu.
func (b *Budget) wake() {
	for front := b.waiters.Front(); front != nil; front = b.waiters.Front() {
		w, ok := front.Value.(*room)
		if !ok || w.bytes > b.limit-b.used {
			return
		}
		b.used += w.bytes
		b.waiters.Remove(front)
		close(w.ready)
	}
}

// Hold is the bytes one request has reserved. One goroutine uses it at a time. A nil hold has no limit.
type Hold struct {
	budget *Budget
	// asked is what the request needs. taken is what the budget counts for it.
	asked int64
	taken int64
}

// Grow raises the reservation to n bytes. It returns ErrBusy and changes nothing when they do not fit.
// A smaller n changes nothing.
func (h *Hold) Grow(n int64) error {
	if h == nil || h.budget == nil || n <= h.asked {
		return nil
	}
	b := h.budget
	want := min(n, b.limit)
	b.mu.Lock()
	if want-h.taken > b.limit-b.used {
		b.mu.Unlock()
		return ErrBusy
	}
	b.used += want - h.taken
	b.mu.Unlock()
	h.asked, h.taken = n, want
	b.tidy()
	return nil
}

// add raises the reservation by n bytes.
func (h *Hold) add(n int64) error {
	if h == nil || n <= 0 {
		return nil
	}
	if n > math.MaxInt64-h.asked {
		return h.Grow(math.MaxInt64)
	}
	return h.Grow(h.asked + n)
}

// Shrink lowers the reservation to n bytes. A larger n changes nothing.
func (h *Hold) Shrink(n int64) {
	if h == nil || h.budget == nil || n >= h.asked {
		return
	}
	b := h.budget
	want := min(max(n, 0), b.limit)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.give(h.taken - want)
	h.asked, h.taken = n, want
}

// Release gives the bytes back. A second call does nothing.
func (h *Hold) Release() {
	if h == nil || h.budget == nil {
		return
	}
	h.budget.mu.Lock()
	h.budget.left += h.taken
	h.budget.mu.Unlock()
	h.Shrink(0)
}

// BodyTime returns how long a body may take when size bytes of it have arrived.
// A caller that keeps sending at a steady rate is not cut off.
func BodyTime(size int64) time.Duration {
	return BodyGrace + time.Duration(max(size, 0)/bodyRate)*time.Second
}
