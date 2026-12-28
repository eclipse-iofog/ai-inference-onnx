package store

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const fixtureEngineA = `{
  "schema": 1,
  "server_id": "engine-a",
  "live": true,
  "ready": true,
  "nats_connected": true,
  "node_uid": "node-1",
  "microservice_name": "wafer-engine",
  "application_name": "line",
  "models": [
    {
      "model": "wafer-defect",
      "version": "1",
      "state": "READY",
      "reason": "",
      "inference_request_success": 2,
      "inference_request_failure": {"REJECTED": 0, "CANCELED": 0, "BACKEND": 0, "OTHER": 0},
      "inference_count": 2,
      "inference_exec_count": 2,
      "inference_pending_request_count": 0,
      "inference_request_duration_us": 100,
      "inference_queue_duration_us": 10,
      "inference_compute_infer_duration_us": 80,
      "inference_model_ready": 1
    }
  ]
}`

const fixtureEngineB = `{
  "schema": 1,
  "server_id": "engine-b",
  "live": true,
  "ready": true,
  "nats_connected": true,
  "node_uid": "node-2",
  "microservice_name": "wafer-engine-b",
  "application_name": "line",
  "models": [
    {
      "model": "wafer-defect",
      "version": "1",
      "state": "READY",
      "reason": "",
      "inference_request_success": 2,
      "inference_request_failure": {"REJECTED": 0, "CANCELED": 0, "BACKEND": 0, "OTHER": 1},
      "inference_count": 8,
      "inference_exec_count": 2,
      "inference_pending_request_count": 1,
      "inference_request_duration_us": 300,
      "inference_queue_duration_us": 0,
      "inference_compute_infer_duration_us": 0,
      "inference_model_ready": 1
    }
  ]
}`

func fixtureAt() time.Time {
	return time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
}

func keepFixtures(t *testing.T) *Store {
	t.Helper()
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	if !s.Accept([]byte(fixtureEngineA)) {
		t.Fatal("engine-a was dropped")
	}
	now = at.Add(10 * time.Second)
	if !s.Accept([]byte(fixtureEngineB)) {
		t.Fatal("engine-b was dropped")
	}
	return s
}

func keepEngineA(t *testing.T) *Store {
	t.Helper()
	at := fixtureAt()
	s := New(func() time.Time { return at })
	if !s.Accept([]byte(fixtureEngineA)) {
		t.Fatal("engine-a was dropped")
	}
	return s
}

func TestFixturesAreKept(t *testing.T) {
	s := keepFixtures(t)
	engines := s.Engines()
	if len(engines) != 2 {
		t.Fatalf("engines %d", len(engines))
	}
	if engines[0].ServerID != "engine-a" || engines[1].ServerID != "engine-b" {
		t.Fatalf("order %s %s", engines[0].ServerID, engines[1].ServerID)
	}

	a := engines[0]
	if a.MicroserviceName != "wafer-engine" || a.NodeUID != "node-1" || a.ApplicationName != "line" {
		t.Fatalf("engine-a identity %+v", a)
	}
	if !a.Live || !a.Ready || !a.NATSConnected {
		t.Fatal("engine-a flags")
	}
	if len(a.Samples) != 1 || !a.Samples[0].At.Equal(fixtureAt()) {
		t.Fatalf("engine-a samples %d", len(a.Samples))
	}
	if len(a.Models) != 1 {
		t.Fatalf("engine-a models %d", len(a.Models))
	}
	modelA := a.Models[0]
	if modelA.Name != "wafer-defect" || modelA.Version != "1" || modelA.State != StateReady || modelA.Reason != "" {
		t.Fatalf("engine-a model %+v", modelA)
	}
	batchA := modelA.BatchSize()
	if !batchA.Known || batchA.Numerator != 2 || batchA.Divisor != 2 || batchA.Whole() != 1 {
		t.Fatalf("engine-a batch %+v", batchA)
	}
	if modelA.Failure.Sum() != 0 || modelA.Pending != 0 || modelA.QueueDuration != 10 || modelA.ComputeDuration != 80 || modelA.ModelReady != 1 {
		t.Fatalf("engine-a counters %+v", modelA)
	}

	b := engines[1]
	if b.MicroserviceName != "wafer-engine-b" || b.NodeUID != "node-2" || b.ApplicationName != "line" {
		t.Fatalf("engine-b identity %+v", b)
	}
	if len(b.Samples) != 1 || !b.Samples[0].At.Equal(fixtureAt().Add(10*time.Second)) {
		t.Fatal("engine-b receipt")
	}
	modelB := b.Models[0]
	if modelB.Pending != 1 || modelB.Failure.Other != 1 || modelB.Failure.Sum() != 1 {
		t.Fatalf("engine-b failure %+v pending %d", modelB.Failure, modelB.Pending)
	}
	if modelB.Failure.Rejected != 0 || modelB.Failure.Canceled != 0 || modelB.Failure.Backend != 0 {
		t.Fatalf("engine-b other reasons %+v", modelB.Failure)
	}
	batchB := modelB.BatchSize()
	if !batchB.Known || batchB.Numerator != 8 || batchB.Divisor != 2 || batchB.Whole() != 4 {
		t.Fatalf("engine-b batch %+v", batchB)
	}
}

func TestOneServerIDIsOneEngine(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	if !s.Accept([]byte(fixtureEngineA)) {
		t.Fatal("first snapshot was dropped")
	}
	now = at.Add(10 * time.Second)
	second := strings.Replace(fixtureEngineA, `"inference_pending_request_count": 0`, `"inference_pending_request_count": 7`, 1)
	if !s.Accept([]byte(second)) {
		t.Fatal("second snapshot was dropped")
	}
	engines := s.Engines()
	if len(engines) != 1 {
		t.Fatalf("engines %d", len(engines))
	}
	eng := engines[0]
	if eng.ServerID != "engine-a" || len(eng.Samples) != 2 {
		t.Fatalf("samples %d", len(eng.Samples))
	}
	if !eng.Samples[0].At.Equal(at) || eng.Samples[0].Models[0].Pending != 0 {
		t.Fatal("oldest sample")
	}
	if !eng.Samples[1].At.Equal(at.Add(10*time.Second)) || eng.Samples[1].Models[0].Pending != 7 {
		t.Fatal("newest sample")
	}
	if eng.Models[0].Pending != 7 {
		t.Fatalf("newest pending %d", eng.Models[0].Pending)
	}
}

func TestDroppedDocumentLeavesTheEngine(t *testing.T) {
	for _, tc := range droppedBodies() {
		t.Run(tc.name, func(t *testing.T) {
			if bytes.Equal(tc.body, []byte(fixtureEngineA)) {
				t.Fatal("case did not change the fixture")
			}
			s := keepEngineA(t)
			if s.Accept(tc.body) {
				t.Fatal("dropped document was kept")
			}
			engines := s.Engines()
			if len(engines) != 1 || engines[0].ServerID != "engine-a" || len(engines[0].Samples) != 1 {
				t.Fatalf("engines %d", len(engines))
			}
			if engines[0].Models[0].Name != "wafer-defect" {
				t.Fatal("kept model was erased")
			}

			fresh := New(func() time.Time { return fixtureAt() })
			if fresh.Accept(tc.body) {
				t.Fatal("dropped document was kept on an empty store")
			}
			if _, ok := fresh.Lookup("engine-a"); ok {
				t.Fatal("an unknown engine was found")
			}
		})
	}
}

func TestOldSnapshotsAreDropped(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	for i := range 200 {
		now = at.Add(time.Duration(i) * 10 * time.Second)
		if !s.Accept(withPending(i)) {
			t.Fatalf("sample %d was dropped", i)
		}
	}
	eng, ok := s.Lookup("engine-a")
	// 15 minutes are 90 steps, which need 91 snapshots.
	if !ok || len(eng.Samples) < 91 || len(eng.Samples) > 92 {
		t.Fatalf("samples %d", len(eng.Samples))
	}
	if eng.Samples[len(eng.Samples)-1].Models[0].Pending != 199 || !eng.LastAt.Equal(now) {
		t.Fatal("newest sample")
	}
}

func TestSampleLimitDropsOldest(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	for i := range sampleLimit + 1 {
		now = at.Add(time.Duration(i) * time.Millisecond)
		if !s.Accept(withPending(i)) {
			t.Fatalf("sample %d was dropped", i)
		}
	}
	eng, ok := s.Lookup("engine-a")
	if !ok || len(eng.Samples) != sampleLimit {
		t.Fatalf("samples %d", len(eng.Samples))
	}
	if eng.Samples[0].Models[0].Pending != 1 || eng.Samples[sampleLimit-1].Models[0].Pending != sampleLimit {
		t.Fatalf("ends %d %d", eng.Samples[0].Models[0].Pending, eng.Samples[sampleLimit-1].Models[0].Pending)
	}
}

func TestEngineLimitReplacesOnlyStaleEngines(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	accept := func(id string) bool { return s.Accept([]byte(counterSnapshot(id, "wafer-defect", "1", 1, 10))) }
	for i := range engineLimit {
		if i == 1 {
			now = at.Add(5 * time.Second)
		}
		if !accept("engine-" + strconv.Itoa(i)) {
			t.Fatalf("engine %d was dropped", i)
		}
	}
	if accept("one-more") {
		t.Fatal("a live engine was replaced")
	}
	now = at.Add(31 * time.Second)
	if !accept("one-more") || accept("two-more") {
		t.Fatal("only the stale engine must make room")
	}
	if _, ok := s.Lookup("engine-0"); ok || len(s.Engines()) != engineLimit {
		t.Fatalf("engines %d", len(s.Engines()))
	}
}

func TestPauseDoesNotMakeAnEngineStale(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	s.Resume()
	if !s.Accept([]byte(fixtureEngineA)) {
		t.Fatal("engine-a was dropped")
	}
	stale := func() bool {
		t.Helper()
		eng, ok := s.Lookup("engine-a")
		if !ok {
			t.Fatal("engine-a was forgotten")
		}
		return eng.Stale
	}
	now = at.Add(10 * time.Second)
	s.Pause()
	now = at.Add(3 * time.Hour)
	s.Pause()
	if stale() {
		t.Fatal("stale during the pause")
	}
	s.Resume()
	now = now.Add(19 * time.Second)
	if stale() {
		t.Fatal("the pause counted toward the age")
	}
	now = now.Add(time.Second)
	if !stale() {
		t.Fatal("a silent engine stayed live after the pause")
	}
	// A snapshot ends a pause by itself, and the history before the gap is dropped.
	s.Pause()
	now = now.Add(time.Minute)
	if !s.Accept([]byte(fixtureEngineA)) {
		t.Fatal("engine-a was dropped")
	}
	now = now.Add(30 * time.Second)
	if eng, _ := s.Lookup("engine-a"); !eng.Stale || len(eng.Samples) != 1 {
		t.Fatalf("stale %t samples %d", eng.Stale, len(eng.Samples))
	}
	var none *Store
	none.Pause()
	none.Resume()
}

func TestEngineIsStaleAt30SecondsAndForgottenAfterAnHour(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	if !s.Accept([]byte(fixtureEngineA)) {
		t.Fatal("engine-a was dropped")
	}
	for _, tc := range []struct {
		age   time.Duration
		kept  bool
		stale bool
	}{
		{29 * time.Second, true, false},
		{30 * time.Second, true, true},
		{time.Hour - time.Second, true, true},
		{time.Hour, false, false},
	} {
		now = at.Add(tc.age)
		eng, ok := s.Lookup("engine-a")
		if ok != tc.kept || eng.Stale != tc.stale || len(s.Engines()) != map[bool]int{true: 1}[tc.kept] {
			t.Fatalf("age %s: kept %t stale %t engines %d", tc.age, ok, eng.Stale, len(s.Engines()))
		}
		if ok && (!eng.LastAt.Equal(at) || len(eng.Samples) != 1 || eng.Models[0].Name != "wafer-defect") {
			t.Fatalf("age %s: the last snapshot was lost", tc.age)
		}
	}
}

func TestGapDropsTheOlderSnapshots(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	for _, age := range []time.Duration{0, 10 * time.Second, 41 * time.Second} {
		now = at.Add(age)
		if !s.Accept([]byte(fixtureEngineA)) {
			t.Fatal("engine-a was dropped")
		}
	}
	eng, ok := s.Lookup("engine-a")
	if !ok || eng.Stale || len(eng.Samples) != 1 || !eng.LastAt.Equal(now) {
		t.Fatalf("stale %t samples %d", eng.Stale, len(eng.Samples))
	}
}

func TestRestartedEngineReplacesItsOldID(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	restarted := strings.Replace(fixtureEngineA, `"server_id": "engine-a"`, `"server_id": "engine-a2"`, 1)
	otherNode := strings.Replace(fixtureEngineA, `"server_id": "engine-a"`, `"server_id": "engine-a3"`, 1)
	otherNode = strings.Replace(otherNode, `"node_uid": "node-1"`, `"node_uid": "node-3"`, 1)
	accept := func(bodies ...string) {
		t.Helper()
		for _, body := range bodies {
			if !s.Accept([]byte(body)) {
				t.Fatal("snapshot was dropped")
			}
		}
	}
	accept(fixtureEngineA, otherNode)
	now = at.Add(20 * time.Second)
	accept(restarted)
	if len(s.Engines()) != 3 {
		t.Fatal("a live engine was replaced")
	}
	now = at.Add(35 * time.Second)
	if _, ok := s.Lookup("engine-a"); ok {
		t.Fatal("the old id stayed")
	}
	if _, ok := s.Lookup("engine-a2"); !ok {
		t.Fatal("the new id was lost")
	}
	if other, ok := s.Lookup("engine-a3"); !ok || !other.Stale {
		t.Fatal("the same microservice on another node was replaced")
	}
}

func TestUnnamedEnginesDoNotReplaceEachOther(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	if !s.Accept([]byte(counterSnapshot("engine-a", "wafer-defect", "1", 1, 10))) {
		t.Fatal("engine-a was dropped")
	}
	now = at.Add(40 * time.Second)
	if !s.Accept([]byte(counterSnapshot("engine-b", "wafer-defect", "1", 1, 10))) {
		t.Fatal("engine-b was dropped")
	}
	engines := s.Engines()
	if len(engines) != 2 || !engines[0].Stale || engines[1].Stale {
		t.Fatalf("engines %d", len(engines))
	}
}

func TestZeroExecDoesNotDivide(t *testing.T) {
	at := fixtureAt()
	s := New(func() time.Time { return at })
	body := strings.Replace(fixtureEngineA, `"inference_exec_count": 2`, `"inference_exec_count": 0`, 1)
	if !s.Accept([]byte(body)) {
		t.Fatal("snapshot was dropped")
	}
	eng, ok := s.Lookup("engine-a")
	if !ok || len(eng.Models) != 1 {
		t.Fatal("engine missing")
	}
	batch := eng.Models[0].BatchSize()
	if batch.Known || batch.Numerator != 0 || batch.Divisor != 0 || batch.Whole() != 0 {
		t.Fatalf("batch %+v", batch)
	}
	if eng.Models[0].Count != 2 {
		t.Fatalf("count %d", eng.Models[0].Count)
	}
}

func TestImageFieldIsIgnored(t *testing.T) {
	at := fixtureAt()
	now := at
	s := New(func() time.Time { return now })
	body := strings.Replace(fixtureEngineA, "{\n", "{\n  \"image\": \"cpu\",\n", 1)
	body = strings.Replace(body, `"model": "wafer-defect"`, `"image": "cpu", "model": "wafer-defect"`, 1)
	if !s.Accept([]byte(body)) {
		t.Fatal("engine-a was dropped")
	}
	now = at.Add(10 * time.Second)
	if !s.Accept([]byte(fixtureEngineB)) {
		t.Fatal("engine-b was dropped")
	}
	eng, ok := s.Lookup("engine-a")
	if !ok || eng.MicroserviceName != "wafer-engine" || eng.Models[0].Name != "wafer-defect" {
		t.Fatalf("engine-a %+v", eng.ServerID)
	}
	if eng.ORTVersion != "" || len(eng.ExecutionProviders) != 0 {
		t.Fatalf("runtime %+v %q", eng.ExecutionProviders, eng.ORTVersion)
	}
}

func TestRuntimeFields(t *testing.T) {
	at := fixtureAt()
	s := New(func() time.Time { return at })
	body := strings.Replace(fixtureEngineA, `"nats_connected": true,`, `"nats_connected": true, "execution_providers": ["TensorrtExecutionProvider", "", "CUDAExecutionProvider"], "ort_version": "1.31.0",`, 1)
	if !s.Accept([]byte(body)) {
		t.Fatal("snapshot was dropped")
	}
	eng, ok := s.Lookup("engine-a")
	if !ok || eng.ORTVersion != "1.31.0" || len(eng.ExecutionProviders) != 2 || eng.ExecutionProviders[0] != "TensorrtExecutionProvider" || eng.ExecutionProviders[1] != "CUDAExecutionProvider" {
		t.Fatalf("runtime %+v %q", eng.ExecutionProviders, eng.ORTVersion)
	}
}

func TestSpreadAndLimitFields(t *testing.T) {
	with := func(bounds, buckets, more string) []byte {
		body := strings.Replace(fixtureEngineA, `"live": true,`, `"live": true, "inference_request_seconds_le": `+bounds+`,`+more, 1)
		return []byte(strings.Replace(body, `"inference_model_ready": 1`, `"inference_model_ready": 1, "inference_model_load_seconds": 1.5, "inference_request_seconds_bucket": `+buckets, 1))
	}
	s := New(fixtureAt)
	if !s.Accept(with(`[0.0005, 1]`, `[1, 1, 2]`, `"inference_queue_capacity": 8, "inference_inflight_bytes": 5, "inference_inflight_bytes_limit": 10,`)) {
		t.Fatal("snapshot was dropped")
	}
	eng, _ := s.Lookup("engine-a")
	model := eng.Models[0]
	if eng.QueueCapacity != 8 || eng.Bytes != 5 || eng.BytesLimit != 10 || model.LoadTime != 1500*time.Millisecond {
		t.Fatalf("limits %+v", eng)
	}
	if !slices.Equal(eng.Samples[0].Bounds, []float64{0.0005, 1}) || !slices.Equal(model.Buckets, []uint64{1, 1, 2}) {
		t.Fatalf("spread %v %v", eng.Samples[0].Bounds, model.Buckets)
	}
	rising := make([]string, boundLimit+1)
	for i := range rising {
		rising[i] = strconv.Itoa(i + 1)
	}
	for name, body := range map[string][]byte{
		"bounds fall":         with(`[1, 0.5]`, `[1, 1, 2]`, ""),
		"bound is zero":       with(`[0, 1]`, `[1, 1, 2]`, ""),
		"bound is too large":  with(`[1, 1e999]`, `[1, 1, 2]`, ""),
		"bounds are text":     with(`"1"`, `[1, 1, 2]`, ""),
		"too many bounds":     with(`[`+strings.Join(rising, ",")+`]`, `[0`+strings.Repeat(",0", len(rising))+`]`, ""),
		"counts fall":         with(`[0.5, 1]`, `[2, 1, 2]`, ""),
		"a count is missing":  with(`[0.5, 1]`, `[1, 2]`, ""),
		"count is a fraction": with(`[0.5, 1]`, `[1, 1.5, 2]`, ""),
		"counts, no bounds":   with(`[]`, `[1]`, ""),
		"capacity is text":    with(`[0.5, 1]`, `[1, 1, 2]`, `"inference_queue_capacity": "8",`),
		"bytes are negative":  with(`[0.5, 1]`, `[1, 1, 2]`, `"inference_inflight_bytes": -1,`),
		"limit is null":       with(`[0.5, 1]`, `[1, 1, 2]`, `"inference_inflight_bytes_limit": null,`),
		"load is negative":    bytes.Replace(with(`[0.5, 1]`, `[1, 1, 2]`, ""), []byte("1.5"), []byte("-1"), 1),
		"load is too long":    bytes.Replace(with(`[0.5, 1]`, `[1, 1, 2]`, ""), []byte("1.5"), []byte("1e300"), 1),
	} {
		if New(fixtureAt).Accept(body) {
			t.Errorf("%s: the snapshot was kept", name)
		}
	}
}

func TestVersionsAreOrderedAsNumbers(t *testing.T) {
	at := fixtureAt()
	s := New(func() time.Time { return at })
	const body = `{
	  "schema": 1,
	  "server_id": "engine-a",
	  "live": true,
	  "ready": true,
	  "nats_connected": true,
	  "models": [
	    {
	      "model": "wafer-defect",
	      "version": "10",
	      "state": "LOADING",
	      "reason": "reading",
	      "inference_request_success": 3,
	      "inference_request_failure": {"REJECTED": 0, "CANCELED": 0, "BACKEND": 0, "OTHER": 0},
	      "inference_count": 3,
	      "inference_exec_count": 1,
	      "inference_pending_request_count": 0,
	      "inference_request_duration_us": 300,
	      "inference_queue_duration_us": 0,
	      "inference_compute_infer_duration_us": 0,
	      "inference_model_ready": 0
	    },
	    {
	      "model": "wafer-defect",
	      "version": "9",
	      "state": "UNAVAILABLE",
	      "reason": "missing",
	      "inference_request_success": 1,
	      "inference_request_failure": {"REJECTED": 1, "CANCELED": 0, "BACKEND": 0, "OTHER": 0},
	      "inference_count": 1,
	      "inference_exec_count": 1,
	      "inference_pending_request_count": 0,
	      "inference_request_duration_us": 10,
	      "inference_queue_duration_us": 0,
	      "inference_compute_infer_duration_us": 0,
	      "inference_model_ready": 0
	    }
	  ]
	}`
	if !s.Accept([]byte(body)) {
		t.Fatal("snapshot was dropped")
	}
	eng, ok := s.Lookup("engine-a")
	if !ok || len(eng.Models) != 2 {
		t.Fatalf("models %d", len(eng.Models))
	}
	if eng.Models[0].Version != "9" || eng.Models[1].Version != "10" {
		t.Fatalf("order %s %s", eng.Models[0].Version, eng.Models[1].Version)
	}
	if eng.Models[0].State != StateUnavailable || eng.Models[1].State != StateLoading {
		t.Fatalf("states %s %s", eng.Models[0].State, eng.Models[1].State)
	}
}

func TestEmptyStore(t *testing.T) {
	s := New(func() time.Time { return fixtureAt() })
	if len(s.Engines()) != 0 {
		t.Fatal("new store was not empty")
	}
	if _, ok := s.Lookup("engine-a"); ok {
		t.Fatal("an unknown engine was found")
	}
	var empty *Store
	if empty.Accept([]byte(fixtureEngineA)) || len(empty.Engines()) != 0 {
		t.Fatal("nil store kept a snapshot")
	}
	if _, ok := empty.Lookup("engine-a"); ok {
		t.Fatal("an unknown engine was found")
	}
}

func TestNilClockKeepsAFreshSnapshot(t *testing.T) {
	s := New(nil)
	if !s.Accept([]byte(fixtureEngineA)) {
		t.Fatal("snapshot was dropped")
	}
	engines := s.Engines()
	if len(engines) != 1 || engines[0].ServerID != "engine-a" {
		t.Fatalf("engines %d", len(engines))
	}
}

func TestAcceptRacesWithReads(t *testing.T) {
	at := fixtureAt()
	s := New(func() time.Time { return at })
	var group sync.WaitGroup
	var dropped atomic.Int32
	for range 8 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 40 {
				if !s.Accept([]byte(fixtureEngineA)) {
					dropped.Add(1)
				}
				_ = s.Engines()
				_, _ = s.Lookup("engine-a")
			}
		}()
	}
	group.Wait()
	if dropped.Load() != 0 {
		t.Fatal("a valid snapshot was dropped")
	}
	if len(s.Engines()) != 1 {
		t.Fatal("race lost the engine")
	}
}

func droppedBodies() []struct {
	name string
	body []byte
} {
	return []struct {
		name string
		body []byte
	}{
		{name: "schema 2", body: []byte(strings.Replace(fixtureEngineA, `"schema": 1`, `"schema": 2`, 1))},
		{name: "fractional schema", body: []byte(strings.Replace(fixtureEngineA, `"schema": 1`, `"schema": 1.5`, 1))},
		{name: "null models", body: []byte(`{"schema":1,"server_id":"engine-a","live":true,"ready":true,"nats_connected":true,"models":null}`)},
		{name: "missing models", body: []byte(`{"schema":1,"server_id":"engine-a","live":true,"ready":true,"nats_connected":true}`)},
		{name: "missing failure key", body: []byte(strings.Replace(fixtureEngineA, `, "OTHER": 0`, "", 1))},
		{name: "negative counter", body: []byte(strings.Replace(fixtureEngineA, `"inference_request_success": 2`, `"inference_request_success": -1`, 1))},
		{name: "fractional counter", body: []byte(strings.Replace(fixtureEngineA, `"inference_request_success": 2`, `"inference_request_success": 1.5`, 1))},
		{name: "string counter", body: []byte(strings.Replace(fixtureEngineA, `"inference_count": 2`, `"inference_count": "2"`, 1))},
		{name: "state", body: []byte(strings.Replace(fixtureEngineA, `"state": "READY"`, `"state": "OFFLINE"`, 1))},
		{name: "dotted server id", body: []byte(strings.Replace(fixtureEngineA, `"server_id": "engine-a"`, `"server_id": "engine.a"`, 1))},
		{name: "star server id", body: []byte(strings.Replace(fixtureEngineA, `"server_id": "engine-a"`, `"server_id": "eng*"`, 1))},
		{name: "greater server id", body: []byte(strings.Replace(fixtureEngineA, `"server_id": "engine-a"`, `"server_id": "eng>"`, 1))},
		{name: "slash server id", body: []byte(strings.Replace(fixtureEngineA, `"server_id": "engine-a"`, `"server_id": "eng/1"`, 1))},
		{name: "empty server id", body: []byte(strings.Replace(fixtureEngineA, `"server_id": "engine-a"`, `"server_id": ""`, 1))},
		{name: "missing live", body: []byte(strings.Replace(fixtureEngineA, "  \"live\": true,\n", "", 1))},
		{name: "provider string", body: []byte(strings.Replace(fixtureEngineA, `"nats_connected": true,`, `"nats_connected": true, "execution_providers": "CPUExecutionProvider",`, 1))},
		{name: "version number", body: []byte(strings.Replace(fixtureEngineA, `"nats_connected": true,`, `"nats_connected": true, "ort_version": 1,`, 1))},
		{name: "same model twice", body: []byte(strings.Replace(counterSnapshot("engine-a", "m", "1", 1, 1), `"models": [`, `"models": [`+modelOf(counterSnapshot("engine-a", "m", "1", 1, 1))+",", 1))},
		{name: "too many models", body: []byte(strings.Replace(fixtureEngineA, `"models": [`, `"models": [`+strings.Repeat("0,", modelLimit), 1))},
		{name: "not an object", body: []byte(`[]`)},
		{name: "not utf-8", body: []byte("{\"schema\":1,\"server_id\":\"a\xffb\",\"live\":true,\"ready\":true,\"nats_connected\":true,\"models\":[]}")},
		{name: "trailing value", body: append([]byte(fixtureEngineA), []byte(`{"schema":1}`)...)},
	}
}

// modelOf returns the only model of a counterSnapshot.
func modelOf(body string) string {
	_, model, _ := strings.Cut(body, `"models": [`)
	model, _, _ = strings.Cut(model, "}]")
	return model + "}"
}

func withPending(n int) []byte {
	return []byte(strings.Replace(fixtureEngineA,
		`"inference_pending_request_count": 0`,
		`"inference_pending_request_count": `+strconv.Itoa(n), 1))
}

func counterSnapshot(serverID, model, version string, success, duration int) string {
	return `{
	  "schema": 1,
	  "server_id": "` + serverID + `",
	  "live": true,
	  "ready": true,
	  "nats_connected": true,
	  "models": [{
	    "model": "` + model + `",
	    "version": "` + version + `",
	    "state": "READY",
	    "reason": "",
	    "inference_request_success": ` + strconv.Itoa(success) + `,
	    "inference_request_failure": {"REJECTED": 0, "CANCELED": 0, "BACKEND": 0, "OTHER": 0},
	    "inference_count": 1,
	    "inference_exec_count": 1,
	    "inference_pending_request_count": 0,
	    "inference_request_duration_us": ` + strconv.Itoa(duration) + `,
	    "inference_queue_duration_us": 0,
	    "inference_compute_infer_duration_us": 0,
	    "inference_model_ready": 1
	  }]
	}`
}
