package batch

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestParallelRuns(t *testing.T) {
	r := newRig(t, rigOptions{maxBatch: 2, runs: 2, capacity: 2, held: true})
	ctx := context.Background()
	first := r.submit(ctx, rowsRequest(1, 1))
	r.slot.waitEntered(t)
	second := r.submit(ctx, rowsRequest(1, 2))
	r.slot.waitEntered(t)

	// Both runs are taken. The next two requests wait and share a batch.
	third := r.submitQueued(ctx, t, rowsRequest(1, 3), 1)
	fourth := r.submitQueued(ctx, t, rowsRequest(1, 4), 2)
	if _, err := r.b.Infer(ctx, rowsRequest(1, 5)); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("full queue: %v", err)
	}
	if n := r.slot.callCount(); n != 2 {
		t.Fatalf("%d batches run", n)
	}
	r.slot.release()
	r.slot.waitEntered(t)
	if got := r.slot.call(t, 2).inputs[0].Shape[0]; got != 2 {
		t.Fatalf("the waiting requests ran with %d rows", got)
	}
	r.slot.releaseAll()
	for i, p := range []*pending{first, second, third, fourth} {
		resp, err := p.result(t)
		if err != nil {
			t.Fatal(err)
		}
		wantOutput(t, resp, []int64{1, 1}, float32(i+1))
		resp.Release()
	}
}

func TestParallelRunsKeepTheDelay(t *testing.T) {
	r := newRig(t, rigOptions{maxBatch: 4, runs: 2, delay: time.Millisecond, held: true})
	ctx := context.Background()
	first := r.submitQueued(ctx, t, rowsRequest(1, 1), 1)
	second := r.submitQueued(ctx, t, rowsRequest(1, 2), 2)
	waitFor(t, "a delay timer", func() bool { return r.clock.pending() == 1 })
	r.clock.Advance(time.Millisecond)
	r.slot.waitEntered(t)
	if got := r.slot.call(t, 0).inputs[0].Shape[0]; got != 2 {
		t.Fatalf("batch of %d rows", got)
	}
	r.slot.releaseAll()
	for _, p := range []*pending{first, second} {
		resp, err := p.result(t)
		if err != nil {
			t.Fatal(err)
		}
		resp.Release()
	}
}

func TestNegativeRuns(t *testing.T) {
	if _, err := New(Config{Slot: newFakeSlot(false).run, Pool: newRecordingPool(t), Capacity: 1, Runs: -1}); !errors.Is(err, errRuns) {
		t.Fatalf("error %v", err)
	}
}
