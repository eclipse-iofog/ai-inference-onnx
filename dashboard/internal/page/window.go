package page

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/dashboard/internal/store"
)

const (
	// chartWindow is the span of every graph and of the summary numbers.
	chartWindow = 15 * time.Minute
	// bucketWidth is the time that one point of a graph covers.
	bucketWidth = 20 * time.Second
	bucketCount = int(chartWindow / bucketWidth)
	// holdDuration is how long the newest value of an engine is drawn when no newer snapshot arrived.
	holdDuration = 30 * time.Second
	// tailDuration is the time that the rate at the end of a graph is measured over.
	// An engine publishes an extra snapshot when a model changes state, so the newest step can be very short.
	tailDuration = 10 * time.Second
	// leastCover is the shortest time that gives a point a rate.
	leastCover = time.Second
)

// key is one model version.
type key struct {
	name, version string
}

func keyOf(item store.Model) key {
	return key{name: item.Name, version: item.Version}
}

// match selects model versions. A nil match selects all of them.
type match func(key) bool

func (m match) has(k key) bool {
	return m == nil || m(k)
}

func onlyKey(k key) match {
	return func(other key) bool { return other == k }
}

func onlyModel(name string) match {
	if name == "" {
		return nil
	}
	return func(other key) bool { return other.name == name }
}

// spread counts requests by the time they took. Its zero value has no requests.
type spread struct {
	// bounds are the upper bounds in seconds.
	bounds []float64
	// within counts the requests that took at most each bound, and then all of them.
	within []float64
	// partial is true when some requests have no count, or have counts for other bounds. No share is known then.
	partial bool
}

// add adds o. It does not change the slices of o.
func (s *spread) add(o spread) {
	s.partial = s.partial || o.partial
	switch {
	case o.empty():
	case s.empty():
		s.bounds, s.within = o.bounds, slices.Clone(o.within)
	case !slices.Equal(s.bounds, o.bounds):
		s.partial = true
	default:
		for i, n := range o.within {
			s.within[i] += n
		}
	}
}

func (s spread) empty() bool {
	return len(s.within) == 0 || s.within[len(s.within)-1] <= 0
}

// quantile returns the time in milliseconds within which the share q of the requests finished.
// It assumes that the requests between two bounds are spread evenly, as histogram_quantile in Prometheus does.
// over is true when the time is longer than the last bound, and the last bound is returned then.
func (s spread) quantile(q float64) (ms float64, over, known bool) {
	if s.partial || s.empty() {
		return 0, false, false
	}
	want := q * s.within[len(s.within)-1]
	lower, below := 0.0, 0.0
	for i, bound := range s.bounds {
		if n := s.within[i]; n >= want {
			return (lower + (bound-lower)*(want-below)/(n-below)) * 1000, false, true
		}
		lower, below = bound, s.within[i]
	}
	return lower * 1000, true, true
}

// spreadOf returns the increase between two snapshots of one version. It returns false when a count went down.
// Counts that appear, disappear, or change their bounds are a restart with another version of the engine, so it returns false too.
func spreadOf(older, newer store.Model, before, after []float64) (spread, bool) {
	if len(older.Buckets) != len(newer.Buckets) || !slices.Equal(before, after) {
		return spread{}, false
	}
	if len(newer.Buckets) == 0 {
		return spread{partial: newer.Success > older.Success}, true
	}
	out := spread{bounds: after, within: make([]float64, len(newer.Buckets))}
	for i, n := range newer.Buckets {
		if n < older.Buckets[i] {
			return spread{}, false
		}
		out.within[i] = float64(n - older.Buckets[i])
	}
	return out, true
}

// totals are counter increases. Durations are microseconds.
type totals struct {
	// known is false when no two snapshots could be compared.
	known                              bool
	success                            float64
	rejected, canceled, backend, other float64
	request, queue, compute            float64
	inferences, runs                   float64
	// times is how the time of the successful requests is spread.
	times spread
	// rate is requests per second. Rates of several engines are added.
	rate float64
	// elapsed is the longest time that the totals cover.
	elapsed time.Duration
}

func (t totals) failed() float64 {
	return t.rejected + t.canceled + t.backend + t.other
}

func (t totals) requests() float64 {
	return t.success + t.failed()
}

// perRequest returns the average of us in milliseconds. It returns false when no request finished.
// The engine adds the time of failed requests too, so they count here.
func (t totals) perRequest(us float64) (float64, bool) {
	if !t.known || t.requests() <= 0 {
		return 0, false
	}
	return us / t.requests() / 1000, true
}

func (t *totals) add(o totals) {
	t.known = t.known || o.known
	t.success += o.success
	t.rejected += o.rejected
	t.canceled += o.canceled
	t.backend += o.backend
	t.other += o.other
	t.request += o.request
	t.queue += o.queue
	t.compute += o.compute
	t.inferences += o.inferences
	t.runs += o.runs
	t.times.add(o.times)
	t.rate += o.rate
	t.elapsed = max(t.elapsed, o.elapsed)
}

func (t totals) scaled(f float64) totals {
	t.success *= f
	t.rejected *= f
	t.canceled *= f
	t.backend *= f
	t.other *= f
	t.request *= f
	t.queue *= f
	t.compute *= f
	t.inferences *= f
	t.runs *= f
	return t
}

// step is the increase between two snapshots of one engine.
type step struct {
	from, to time.Time
	by       map[key]totals
}

// stepsOf compares each snapshot in the window with the one before it.
// A version that is new, that is gone, or whose counters started again has no increase in that step.
func stepsOf(samples []store.Sample) []step {
	if len(samples) < 2 {
		return nil
	}
	start := samples[len(samples)-1].At.Add(-chartWindow)
	out := make([]step, 0, len(samples)-1)
	for i := 1; i < len(samples); i++ {
		older, newer := samples[i-1], samples[i]
		if newer.At.Before(start) || !newer.At.After(older.At) {
			continue
		}
		before := make(map[key]store.Model, len(older.Models))
		for _, item := range older.Models {
			before[keyOf(item)] = item
		}
		st := step{from: older.At, to: newer.At, by: make(map[key]totals, len(newer.Models))}
		for _, item := range newer.Models {
			old, ok := before[keyOf(item)]
			if !ok {
				continue
			}
			d, ok := increase(old, item)
			if !ok {
				continue
			}
			if d.times, ok = spreadOf(old, item, older.Bounds, newer.Bounds); ok {
				st.by[keyOf(item)] = d
			}
		}
		out = append(out, st)
	}
	return out
}

// increase returns newer minus older. It returns false when a counter went down, which is a restart.
func increase(older, newer store.Model) (totals, bool) {
	pairs := [...][2]uint64{
		{older.Success, newer.Success},
		{older.Failure.Rejected, newer.Failure.Rejected},
		{older.Failure.Canceled, newer.Failure.Canceled},
		{older.Failure.Backend, newer.Failure.Backend},
		{older.Failure.Other, newer.Failure.Other},
		{older.RequestDuration, newer.RequestDuration},
		{older.QueueDuration, newer.QueueDuration},
		{older.ComputeDuration, newer.ComputeDuration},
		{older.Count, newer.Count},
		{older.ExecCount, newer.ExecCount},
	}
	var d [len(pairs)]float64
	for i, pair := range pairs {
		if pair[1] < pair[0] {
			return totals{}, false
		}
		d[i] = float64(pair[1] - pair[0])
	}
	return totals{
		known: true, success: d[0], rejected: d[1], canceled: d[2], backend: d[3], other: d[4],
		request: d[5], queue: d[6], compute: d[7], inferences: d[8], runs: d[9],
	}, true
}

// totalsOf adds the steps of one engine.
func totalsOf(steps []step, m match) totals {
	var sum totals
	for _, st := range steps {
		for k, d := range st.by {
			if m.has(k) {
				sum.add(d)
			}
		}
	}
	return sum.over(steps)
}

// totalsByKey adds the steps of one engine for each version.
func totalsByKey(steps []step) map[key]totals {
	out := map[key]totals{}
	for _, st := range steps {
		for k, d := range st.by {
			sum := out[k]
			sum.add(d)
			out[k] = sum
		}
	}
	for k, sum := range out {
		out[k] = sum.over(steps)
	}
	return out
}

// over sets the time that the totals cover, and the rate in it.
func (t totals) over(steps []step) totals {
	if !t.known {
		return totals{}
	}
	t.elapsed = steps[len(steps)-1].to.Sub(steps[0].from)
	if seconds := t.elapsed.Seconds(); seconds > 0 {
		t.rate = t.requests() / seconds
	}
	return t
}

// buckets spread the increases of several engines over the points of a graph that ends at end.
// The time between two snapshots counts evenly toward each point it touches. Failures are whole numbers,
// so all of them count in the point in which they were reported.
// The newest rate of an engine continues to end, because engines do not publish at the same moment.
func buckets(engines [][]step, m match, end time.Time) []totals {
	out := make([]totals, bucketCount)
	covered := make([]time.Duration, bucketCount)
	start := end.Add(-chartWindow)
	for _, steps := range engines {
		seen := make([]time.Duration, bucketCount)
		// spread adds d, which was counted between from and to, to the points between from and until.
		spread := func(d totals, from, to, until time.Time) {
			even := d
			even.rejected, even.canceled, even.backend, even.other = 0, 0, 0, 0
			even.times = spread{}
			for b := max(0, int(from.Sub(start)/bucketWidth)); b < bucketCount; b++ {
				left := start.Add(time.Duration(b) * bucketWidth)
				if !left.Before(until) {
					break
				}
				shared := overlap(from, until, left, left.Add(bucketWidth))
				if shared <= 0 {
					continue
				}
				share := float64(shared) / float64(to.Sub(from))
				part := even.scaled(share)
				// The rate keeps the failures, spread like the successes.
				part.rate = d.requests() * share
				out[b].add(part)
				seen[b] += shared
			}
		}
		for _, st := range steps {
			d := st.sum(m)
			if !d.known {
				continue
			}
			failures := totals{known: true, rejected: d.rejected, canceled: d.canceled, backend: d.backend, other: d.other}
			at := min(int((st.to.Sub(start)-1)/bucketWidth), bucketCount-1)
			out[max(at, 0)].add(failures)
			spread(d, st.from, st.to, st.to)
		}
		if d, length := tail(steps, m); d.known {
			last := steps[len(steps)-1].to
			if gap := end.Sub(last); gap > 0 && gap < holdDuration {
				spread(d, last, last.Add(length), end)
			}
		}
		for b := range seen {
			covered[b] = max(covered[b], seen[b])
		}
	}
	for b := range out {
		if covered[b] < leastCover {
			out[b] = totals{}
			continue
		}
		out[b].elapsed = covered[b]
		out[b].rate /= covered[b].Seconds()
	}
	return out
}

func (s step) sum(m match) totals {
	var d totals
	for k, item := range s.by {
		if m.has(k) {
			d.add(item)
		}
	}
	return d
}

// tail returns the increase over the newest steps, and the time they cover.
// It has no value when they are too short to tell the rate.
func tail(steps []step, m match) (totals, time.Duration) {
	var d totals
	var length time.Duration
	for i := len(steps) - 1; i >= 0 && length < tailDuration; i-- {
		d.add(steps[i].sum(m))
		length += steps[i].to.Sub(steps[i].from)
	}
	if length < leastCover {
		return totals{}, 0
	}
	return d, length
}

func overlap(aFrom, aTo, bFrom, bTo time.Time) time.Duration {
	from, to := aFrom, aTo
	if bFrom.After(from) {
		from = bFrom
	}
	if bTo.Before(to) {
		to = bTo
	}
	return to.Sub(from)
}

// waitingOver returns the largest number of waiting requests of the selected versions in each point.
// A point without a snapshot has no value.
func waitingOver(samples []store.Sample, m match, end time.Time) []float64 {
	out := make([]float64, bucketCount)
	for b := range out {
		out[b] = math.NaN()
	}
	start := end.Add(-chartWindow)
	for i, sample := range samples {
		until := end
		if i+1 < len(samples) {
			until = samples[i+1].At
		}
		if limit := sample.At.Add(holdDuration); until.After(limit) {
			until = limit
		}
		if until.Before(start) {
			continue
		}
		if !slices.ContainsFunc(sample.Models, func(item store.Model) bool { return m.has(keyOf(item)) }) {
			continue
		}
		pending := waiting(sample.Models, m)
		first := max(0, int(sample.At.Sub(start)/bucketWidth))
		last := min(bucketCount-1, int(until.Sub(start)/bucketWidth))
		for b := first; b <= last; b++ {
			if math.IsNaN(out[b]) || pending > out[b] {
				out[b] = pending
			}
		}
	}
	return out
}

// waiting returns the requests that wait on the newest snapshot.
func waiting(models []store.Model, m match) float64 {
	var sum float64
	for _, item := range models {
		if m.has(keyOf(item)) {
			sum += float64(item.Pending)
		}
	}
	return sum
}

// compareKeys orders by name and then by version. Versions that are numbers are ordered as numbers.
func compareKeys(a, b key) int {
	if c := strings.Compare(a.name, b.name); c != 0 {
		return c
	}
	ai, aerr := strconv.ParseUint(a.version, 10, 64)
	bi, berr := strconv.ParseUint(b.version, 10, 64)
	if aerr == nil && berr == nil && ai != bi {
		if ai < bi {
			return -1
		}
		return 1
	}
	return strings.Compare(a.version, b.version)
}

// keysOver returns the versions in the window, in order.
func keysOver(samples []store.Sample) []key {
	if len(samples) == 0 {
		return nil
	}
	start := samples[len(samples)-1].At.Add(-chartWindow)
	seen := map[key]bool{}
	var out []key
	for _, sample := range samples {
		if sample.At.Before(start) {
			continue
		}
		for _, item := range sample.Models {
			k := keyOf(item)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
		}
	}
	slices.SortFunc(out, compareKeys)
	return out
}
