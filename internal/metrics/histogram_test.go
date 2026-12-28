package metrics

import (
	"testing"
	"time"
)

func TestHistograms(t *testing.T) {
	t.Parallel()
	reg := New()
	reg.Record(Execution{
		Model: "add", Version: "1", Ran: true, Compute: 20 * time.Millisecond,
		Requests: []Request{
			{Success: true, BatchSize: 2, Elapsed: 30 * time.Millisecond, Queued: 10 * time.Millisecond},
			{Success: true, BatchSize: 1, Elapsed: 60 * time.Millisecond, Queued: 40 * time.Millisecond},
		},
	})
	// A refusal ends at once, and a failed batch answers nobody. Neither may make the request times look better.
	reg.Record(Execution{Model: "add", Version: "1", Requests: []Request{{Reason: ReasonRejected}}})
	reg.Record(Execution{Model: "add", Version: "1", Ran: true, Compute: 2 * time.Second})

	types, samples := parseBody(t, scrape(t, reg))
	requireTypes(t, types)
	for _, want := range []struct {
		name   string
		count  float64
		sum    float64
		le     string
		within float64
	}{
		{nameRequestTime, 2, 0.09, "0.05", 1},
		{nameQueueTime, 2, 0.05, "0.01", 1},
		{nameRunTime, 2, 2.02, "0.025", 1},
		{nameBatchSize, 1, 3, "2", 0},
		{nameBatchSize, 1, 3, "4", 1},
	} {
		requireValue(t, samples, want.name+"_count", labels("add", "1"), want.count)
		requireValue(t, samples, want.name+"_sum", labels("add", "1"), want.sum)
		bucket := labels("add", "1")
		bucket["le"] = want.le
		requireValue(t, samples, want.name+"_bucket", bucket, want.within)
	}

	reg.Remove("add", "1")
	_, samples = parseBody(t, scrape(t, reg))
	for _, name := range []string{nameRequestTime, nameQueueTime, nameRunTime, nameBatchSize} {
		requireAbsent(t, samples, name+"_count", labels("add", "1"))
	}
}

func TestLimitsAndLoadTime(t *testing.T) {
	t.Parallel()
	reg := New()
	reg.SetQueueCapacity(64)
	held := int64(0)
	reg.WatchBytes(func() int64 { return held }, 1000)
	held = 300
	reg.Observe([]ModelState{{Model: "add", Version: "1", State: StateReady, LoadTime: 1500 * time.Millisecond}})

	types, samples := parseBody(t, scrape(t, reg))
	requireTypes(t, types)
	requireValue(t, samples, nameQueueCapacity, nil, 64)
	requireValue(t, samples, nameBytes, nil, 300)
	requireValue(t, samples, nameBytesLimit, nil, 1000)
	requireValue(t, samples, nameLoadTime, labels("add", "1"), 1.5)

	// The time of the last load stays while no session is open, and goes with the version.
	reg.Observe([]ModelState{{Model: "add", Version: "1", State: StateLoading}})
	_, samples = parseBody(t, scrape(t, reg))
	requireValue(t, samples, nameLoadTime, labels("add", "1"), 1.5)
	reg.Observe(nil)
	_, samples = parseBody(t, scrape(t, reg))
	requireAbsent(t, samples, nameLoadTime, labels("add", "1"))
}

func TestLateRunOfARemovedVersion(t *testing.T) {
	t.Parallel()
	reg := New()
	list := []ModelState{{Model: "add", Version: "1", State: StateReady}}
	reg.Observe(list)
	reg.Observe(nil)
	reg.Record(ran("add", "1", Request{Success: true, BatchSize: 1}))
	reg.Observe(nil)
	_, samples := parseBody(t, scrape(t, reg))
	requireAbsent(t, samples, nameSuccess, labels("add", "1"))
	requireAbsent(t, samples, nameRequestTime+"_count", labels("add", "1"))

	// A version that comes back keeps its series.
	reg.Observe(list)
	reg.Record(ran("add", "1", Request{Success: true, BatchSize: 1}))
	reg.Observe(list)
	_, samples = parseBody(t, scrape(t, reg))
	requireValue(t, samples, nameSuccess, labels("add", "1"), 1)
}
