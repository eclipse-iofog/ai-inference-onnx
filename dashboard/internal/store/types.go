package store

import "time"

const (
	// StateReady is a model version that can serve.
	StateReady = "READY"
	// StateLoading is a model version that is loading.
	StateLoading = "LOADING"
	// StateUnavailable is a model version that cannot serve.
	StateUnavailable = "UNAVAILABLE"
)

// Ratio is a non-negative quotient of two counters.
// Known is false when the divisor is zero. The quotient is not computed in that case,
// and Numerator and Divisor are zero.
type Ratio struct {
	// Known is false when the divisor is zero.
	Known bool
	// Numerator is the dividend when Known is true.
	Numerator uint64
	// Divisor is the divisor when Known is true.
	Divisor uint64
}

// Whole returns the quotient truncated toward zero.
// It returns 0 when Known is false.
func (r Ratio) Whole() uint64 {
	if !r.Known || r.Divisor == 0 {
		return 0
	}
	return r.Numerator / r.Divisor
}

// Failure counts requests that did not return a result, by reason.
type Failure struct {
	// Rejected counts queue timeout and a full queue.
	Rejected uint64
	// Canceled counts a caller cancel.
	Canceled uint64
	// Backend counts a runtime failure.
	Backend uint64
	// Other counts any other failure.
	Other uint64
}

// Sum is the total of the four reasons.
func (f Failure) Sum() uint64 {
	return f.Rejected + f.Canceled + f.Backend + f.Other
}

// Model is one model version on one snapshot.
type Model struct {
	// Name is the model name.
	Name string
	// Version is the model version.
	Version string
	// State is StateReady, StateLoading, or StateUnavailable.
	State string
	// Reason is empty when State is StateReady.
	Reason string
	// Success is the number of requests that returned a result.
	Success uint64
	// Failure counts requests that did not return a result.
	Failure Failure
	// Count is the sum of batch sizes.
	Count uint64
	// ExecCount is the number of batches that were executed.
	ExecCount uint64
	// Pending is the number of requests waiting on the in-flight batch.
	Pending uint64
	// RequestDuration is the cumulative end-to-end time, in microseconds.
	RequestDuration uint64
	// QueueDuration is the cumulative time waiting to run, in microseconds.
	QueueDuration uint64
	// ComputeDuration is the cumulative run time, in microseconds.
	ComputeDuration uint64
	// ModelReady is 1 when the version is ready and 0 otherwise.
	ModelReady uint64
	// Buckets counts the requests that returned a result within each of the snapshot's Bounds, and then all of them.
	// It is empty when the engine does not report it. It is shared with the store and must not be changed.
	Buckets []uint64
	// LoadTime is how long the version took to load. Zero means it was not loaded, or the engine does not report it.
	LoadTime time.Duration
}

// BatchSize is Count divided by ExecCount.
// Known is false when ExecCount is zero.
func (m Model) BatchSize() Ratio {
	return newRatio(m.Count, m.ExecCount)
}

// Sample is one kept snapshot for an engine.
type Sample struct {
	// At is when the snapshot was accepted.
	At time.Time
	// Models is the model list on this snapshot, ordered by name and then by version.
	// It is shared with the store and must not be changed.
	Models []Model
	// Bounds are the upper bounds of the models' Buckets, in seconds. It is empty when the engine does not report them.
	// It is shared with the store and must not be changed.
	Bounds []float64
}

// Engine is one engine from its newest snapshot.
// Samples are the snapshots still kept for it, oldest first.
type Engine struct {
	// Stale is true when the newest snapshot is at least 30 seconds old.
	// Time in which no snapshot could arrive does not count.
	// The other fields then describe the engine as it was at LastAt.
	Stale bool
	// LastAt is when the newest snapshot was accepted.
	LastAt time.Time
	// ServerID is the engine id.
	ServerID string
	// MicroserviceName is the platform microservice name. Empty means it was not set.
	MicroserviceName string
	// NodeUID is the platform node id. Empty means it was not set.
	NodeUID string
	// ApplicationName is the platform application name. Empty means it was not set.
	ApplicationName string
	// Live is the engine's live bit on the newest snapshot.
	Live bool
	// Ready is the engine's ready bit on the newest snapshot.
	Ready bool
	// NATSConnected is true when the newest snapshot says the leaf is connected.
	NATSConnected bool
	// ExecutionProviders is the provider chain on the newest snapshot, in the order the process appended it.
	// Empty means that snapshot did not name a provider.
	ExecutionProviders []string
	// ORTVersion is the ONNX Runtime version on the newest snapshot.
	// Empty means that snapshot did not name a version.
	ORTVersion string
	// QueueCapacity is how many requests may wait for each model version. Zero means the engine does not report it.
	QueueCapacity uint64
	// Bytes are the request bytes that were reserved at the newest snapshot.
	Bytes uint64
	// BytesLimit is the most request bytes that the engine reserves. Zero means the engine does not report it.
	BytesLimit uint64
	// Models is the newest snapshot's model list, ordered by name and then by version.
	Models []Model
	// Samples are kept snapshots, oldest first.
	Samples []Sample
}

func newRatio(numerator, divisor uint64) Ratio {
	if divisor == 0 {
		return Ratio{}
	}
	return Ratio{Known: true, Numerator: numerator, Divisor: divisor}
}
