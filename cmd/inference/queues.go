package main

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/batch"
)

// inferQueues keeps one queue for each model version.
// The queue uses the batch size, delay and number of parallel runs recorded for that version.
// When these or the inputs and outputs change, a new queue takes over and the old one runs empty.
type inferQueues struct {
	mu           sync.Mutex
	items        map[batch.Key]*versionQueue
	capacity     int
	delayDefault time.Duration
	pool         batch.Pool
	logger       *slog.Logger
	clock        batch.Clock
	slot         func(name, version string, revision uint64) batch.Slot
	admit        func(name, version string, revision uint64) error
	recorder     batch.Recorder
	settings     func(name, version string) (queueSettings, bool)
}

// queueSettings are the values one version's queue is built with.
type queueSettings struct {
	maxBatch int
	delay    time.Duration
	runs     int
}

type versionQueue struct {
	batcher  *batch.Batcher
	settings queueSettings
	revision uint64
	waiting  *waitingTotal
}

// waitingTotal is how many requests of one version wait, in the current queue and in older ones that run empty.
type waitingTotal struct {
	mu    sync.Mutex
	total uint64
}

// queueRecorder reports the waiting requests of one queue as part of the version's total.
type queueRecorder struct {
	batch.Recorder
	waiting *waitingTotal
	last    uint64
}

func (r *queueRecorder) SetPending(model, version string, waiting uint64) {
	r.waiting.mu.Lock()
	defer r.waiting.mu.Unlock()
	r.waiting.total += waiting - r.last
	r.last = waiting
	r.Recorder.SetPending(model, version, r.waiting.total)
}

func (q *inferQueues) submit(ctx context.Context, name, version string, req *batch.Request) (*batch.Reply, error) {
	if q == nil {
		return nil, batch.NotFound(fmt.Sprintf("model %q was not found", name))
	}
	var revision uint64
	if req != nil {
		revision = req.Revision
	}
	b, err := q.batcher(name, version, revision)
	if err != nil {
		return nil, err
	}
	return b.Infer(ctx, req)
}

func (q *inferQueues) batcher(name, version string, revision uint64) (*batch.Batcher, error) {
	if q.admit != nil {
		if err := q.admit(name, version, revision); err != nil {
			return nil, err
		}
	}
	settings, ok := q.lookup(name, version)
	if !ok {
		return nil, batch.NotFound(fmt.Sprintf("version %q was not found", version))
	}
	key := batch.Key{Model: name, Version: version}
	q.mu.Lock()
	defer q.mu.Unlock()
	if item := q.items[key]; item != nil && item.settings == settings && item.revision == revision {
		return item.batcher, nil
	}
	var slot batch.Slot
	if q.slot != nil {
		slot = q.slot(name, version, revision)
	}
	var admit func() error
	if q.admit != nil {
		admit = func() error { return q.admit(name, version, revision) }
	}
	waiting := &waitingTotal{}
	if item := q.items[key]; item != nil {
		waiting = item.waiting
	}
	var recorder batch.Recorder
	if q.recorder != nil {
		recorder = &queueRecorder{Recorder: q.recorder, waiting: waiting}
	}
	created, err := batch.New(batch.Config{
		Key:          key,
		MaxBatchSize: settings.maxBatch,
		Delay:        settings.delay,
		Runs:         settings.runs,
		Capacity:     q.capacity,
		Admit:        admit,
		Pool:         q.pool,
		Clock:        q.clock,
		Slot:         slot,
		Logger:       q.logger,
		Recorder:     recorder,
	})
	if err != nil {
		return nil, err
	}
	if q.items == nil {
		q.items = make(map[batch.Key]*versionQueue)
	}
	q.items[key] = &versionQueue{batcher: created, settings: settings, revision: revision, waiting: waiting}
	return created, nil
}

func (q *inferQueues) lookup(name, version string) (queueSettings, bool) {
	if q.settings == nil {
		return queueSettings{}, false
	}
	return q.settings(name, version)
}

// delayFromMicroseconds converts a recorded queue delay.
// A negative value stays negative so the queue reports it instead of waiting.
func delayFromMicroseconds(us int) time.Duration {
	if us < 0 {
		return time.Duration(us) * time.Microsecond
	}
	return unsignedDelay(uint64(us))
}

func unsignedDelay(us uint64) time.Duration {
	const maxMicros = uint64(math.MaxInt64 / int64(time.Microsecond))
	if us > maxMicros {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(us) * time.Microsecond
}
