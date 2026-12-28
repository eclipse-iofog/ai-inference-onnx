// Package store keeps the engine snapshots of the last 15 minutes in memory.
// An engine is stale 30 seconds after its newest snapshot, and is forgotten one hour after it.
package store

import (
	"slices"
	"sync"
	"time"
)

// keepDuration is how long a snapshot is kept. The snapshot before that time is kept too,
// because an increase is the difference between two snapshots.
const keepDuration = 15 * time.Minute

const (
	// sampleLimit is the most snapshots of one engine. It is 15 minutes at one snapshot a second.
	sampleLimit = 1000
	// engineLimit is the most engines. A new engine then replaces the stale one that is silent for longest.
	engineLimit = 1000
	// modelLimit is the most model versions on one snapshot.
	modelLimit = 1000
)

// sweepInterval limits how often the engines are searched for old ones.
const sweepInterval = time.Second

// staleDuration is how long the newest snapshot keeps an engine live.
const staleDuration = 30 * time.Second

// forgetDuration is how long an engine is kept after its newest snapshot.
const forgetDuration = time.Hour

// Clock reports the current time.
// It must not call the store. Tests move the clock instead of sleeping.
type Clock func() time.Time

// Store keeps schema 1 snapshots in memory.
// A restart is a new empty store. A document this store cannot read is dropped
// and does not remove an engine that was already kept.
type Store struct {
	mu      sync.Mutex
	now     Clock
	engines map[string]*engineRec
	swept   time.Time
	// pausedAt is set while snapshots cannot arrive. paused is the length of earlier pauses.
	pausedAt time.Time
	paused   time.Duration
}

type engineRec struct {
	samples []sample
}

type sample struct {
	at time.Time
	// heard is at without the pauses.
	heard time.Time
	snap  snapshot
}

type snapshot struct {
	serverID           string
	microserviceName   string
	nodeUID            string
	applicationName    string
	live               bool
	ready              bool
	natsConnected      bool
	executionProviders []string
	ortVersion         string
	bounds             []float64
	queueCapacity      uint64
	bytes              uint64
	bytesLimit         uint64
	models             []Model
}

// New returns an empty store.
// now is read when a snapshot is kept and when the live view is read.
// A nil clock reads the wall clock.
func New(now Clock) *Store {
	return &Store{now: now, engines: map[string]*engineRec{}}
}

// Accept keeps body when it is one schema 1 snapshot and there is room for its engine.
// It returns false when the body is dropped. A drop does not remove an engine already kept.
// The receipt time is the store clock.
func (s *Store) Accept(body []byte) bool {
	if s == nil {
		return false
	}
	doc, ok := decode(body)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.clock()
	// A snapshot that arrives ends a pause.
	s.resume(at)
	s.sweep(at)
	return s.keep(doc, at)
}

// Pause says that snapshots cannot arrive. No engine becomes stale or is forgotten until Resume.
func (s *Store) Pause() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pausedAt.IsZero() {
		s.pausedAt = s.clock()
	}
}

// Resume says that snapshots can arrive again. The time since Pause does not count toward the age of an engine.
func (s *Store) Resume() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resume(s.clock())
}

func (s *Store) resume(now time.Time) {
	if s.pausedAt.IsZero() {
		return
	}
	s.paused += now.Sub(s.pausedAt)
	s.pausedAt = time.Time{}
}

// heard returns now without the time in which snapshots could not arrive.
func (s *Store) heard(now time.Time) time.Time {
	if !s.pausedAt.IsZero() {
		now = s.pausedAt
	}
	return now.Add(-s.paused)
}

// Engines returns every kept engine, ordered by server id. Stale engines are included.
func (s *Store) Engines() []Engine {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	s.sweep(now)
	ids := make([]string, 0, len(s.engines))
	for id := range s.engines {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]Engine, 0, len(ids))
	for _, id := range ids {
		out = append(out, engineView(id, s.engines[id], s.heard(now)))
	}
	return out
}

// Lookup returns the kept engine for serverID.
// It returns false when the id was never kept, or was forgotten.
func (s *Store) Lookup(serverID string) (Engine, bool) {
	if s == nil {
		return Engine{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	s.sweep(now)
	rec := s.engines[serverID]
	if rec == nil {
		return Engine{}, false
	}
	return engineView(serverID, rec, s.heard(now)), true
}

func (s *Store) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// service is the platform identity of an engine. It stays the same when a restart gives the engine a new id.
type service struct {
	node, application, microservice string
}

func (e *engineRec) newest() sample {
	return e.samples[len(e.samples)-1]
}

// stale reports whether the engine is silent at heard, which is a time without the pauses.
func (e *engineRec) stale(heard time.Time) bool {
	return !heard.Before(e.newest().heard.Add(staleDuration))
}

// service returns the platform identity. It returns false when the platform did not set all of it.
func (e *engineRec) service() (service, bool) {
	snap := e.newest().snap
	key := service{node: snap.nodeUID, application: snap.applicationName, microservice: snap.microserviceName}
	return key, key.node != "" && key.application != "" && key.microservice != ""
}

// sweep forgets engines whose newest snapshot is an hour old.
// It also forgets a stale engine when the same microservice publishes under a newer id.
func (s *Store) sweep(now time.Time) {
	if since := now.Sub(s.swept); since >= 0 && since < sweepInterval {
		return
	}
	s.swept = now
	heard := s.heard(now)
	latest := make(map[service]time.Time, len(s.engines))
	for id, rec := range s.engines {
		if !heard.Before(rec.newest().heard.Add(forgetDuration)) {
			delete(s.engines, id)
			continue
		}
		if key, ok := rec.service(); ok && rec.newest().at.After(latest[key]) {
			latest[key] = rec.newest().at
		}
	}
	for id, rec := range s.engines {
		if key, ok := rec.service(); ok && rec.stale(heard) && rec.newest().at.Before(latest[key]) {
			delete(s.engines, id)
		}
	}
}

// keep adds doc to its engine. It returns false when there is no room for another engine.
// After a gap of 30 seconds the older snapshots are dropped,
// so that no rate is computed over the time without data.
func (s *Store) keep(doc snapshot, at time.Time) bool {
	if s.engines == nil {
		s.engines = map[string]*engineRec{}
	}
	rec := s.engines[doc.serverID]
	if rec == nil {
		if len(s.engines) >= engineLimit && !s.dropStale(at) {
			return false
		}
		rec = &engineRec{}
		s.engines[doc.serverID] = rec
	} else if at.Sub(rec.newest().at) >= staleDuration {
		rec.samples = nil
	}
	for len(rec.samples) >= sampleLimit || len(rec.samples) > 1 && at.Sub(rec.samples[1].at) > keepDuration {
		rec.samples[0] = sample{}
		rec.samples = rec.samples[1:]
	}
	rec.samples = append(rec.samples, sample{at: at, heard: s.heard(at), snap: doc})
	return true
}

// dropStale forgets the stale engine that is silent for longest. It returns false when no engine is stale.
func (s *Store) dropStale(now time.Time) bool {
	heard := s.heard(now)
	oldest := ""
	for id, rec := range s.engines {
		if rec.stale(heard) && (oldest == "" || rec.newest().at.Before(s.engines[oldest].newest().at)) {
			oldest = id
		}
	}
	if oldest == "" {
		return false
	}
	delete(s.engines, oldest)
	return true
}

// engineView returns the engine at heard. The models of the samples are shared, because a kept snapshot never changes.
func engineView(id string, rec *engineRec, heard time.Time) Engine {
	last := rec.newest()
	samples := make([]Sample, len(rec.samples))
	for i, item := range rec.samples {
		samples[i] = Sample{At: item.at, Models: item.snap.models, Bounds: item.snap.bounds}
	}
	snap := last.snap
	return Engine{
		Stale:              rec.stale(heard),
		LastAt:             last.at,
		ServerID:           id,
		MicroserviceName:   snap.microserviceName,
		NodeUID:            snap.nodeUID,
		ApplicationName:    snap.applicationName,
		Live:               snap.live,
		Ready:              snap.ready,
		NATSConnected:      snap.natsConnected,
		ExecutionProviders: cloneStrings(snap.executionProviders),
		ORTVersion:         snap.ortVersion,
		QueueCapacity:      snap.queueCapacity,
		Bytes:              snap.bytes,
		BytesLimit:         snap.bytesLimit,
		Models:             cloneModels(snap.models),
		Samples:            samples,
	}
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneModels(in []Model) []Model {
	if len(in) == 0 {
		return nil
	}
	out := make([]Model, len(in))
	copy(out, in)
	return out
}
