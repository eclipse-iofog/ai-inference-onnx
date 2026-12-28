package metrics

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	dto "github.com/prometheus/client_model/go"
)

const schemaVersion = 1

// subjectPrefix is the core subject that carries one engine snapshot.
const subjectPrefix = "inference.metrics.engines."

// ModelState is one model version after its state has been stored.
type ModelState struct {
	// Model is the model name. A dotted name is one value.
	Model string
	// Version is the model version.
	Version string
	// State is ready, loading, or unavailable.
	State State
	// Reason is empty when State is ready, unless new files could not be loaded and the old model still serves.
	Reason string
	// ReloadFailures counts the changes of the model that could not be loaded while the old model kept serving.
	ReloadFailures uint64
	// LoadTime is how long the open session took to load. Zero means no session is open.
	LoadTime time.Duration
}

// SnapshotMeta is the process identity and the answers copied into one snapshot.
type SnapshotMeta struct {
	// ServerID is the resolved id of this process.
	ServerID string
	// MicroserviceName is set only when the platform provided it.
	MicroserviceName string
	// NodeUID is set only when the platform provided it.
	NodeUID string
	// ApplicationName is set only when the platform provided it.
	ApplicationName string
	// Live is the same answer as server live.
	Live bool
	// Ready is the same answer as server ready.
	Ready bool
	// NATSConnected is true only while the leaf is connected.
	NATSConnected bool
	// ExecutionProviders is the provider chain appended for every session, in that order.
	// An empty list means the runtime library did not load.
	ExecutionProviders []string
	// ORTVersion is the loaded ONNX Runtime version.
	// Empty means the runtime library did not load.
	ORTVersion string
}

// Subject is the core subject for one engine snapshot.
func Subject(serverID string) string {
	return subjectPrefix + serverID
}

// Observe records the model list.
// A version that remains keeps its counters. A version that is gone is removed, and so are the series that its last run adds after that.
// Ready is 1. Loading and unavailable are 0.
func (r *Registry) Observe(models []ModelState) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next := make(map[versionKey]ModelState, len(models))
	reloads := make(map[string]uint64)
	for _, item := range models {
		key := versionKey{model: item.Model, version: item.Version}
		next[key] = item
		r.SetState(item.Model, item.Version, item.State)
		if item.LoadTime > 0 {
			r.loadTime.WithLabelValues(item.Model, item.Version).Set(item.LoadTime.Seconds())
		}
		// Older lists may arrive late, so a lower total changes nothing.
		total := max(reloads[item.Model], r.reloads[item.Model], item.ReloadFailures)
		reloads[item.Model] = total
	}
	for model, total := range reloads {
		r.reloadFailure.WithLabelValues(model).Add(float64(total - r.reloads[model]))
	}
	for model := range r.reloads {
		if _, ok := reloads[model]; !ok {
			r.reloadFailure.DeleteLabelValues(model)
		}
	}
	r.reloads = reloads
	for key := range r.known {
		if _, ok := next[key]; !ok {
			r.gone[key] = struct{}{}
		}
	}
	for key := range r.gone {
		if _, ok := next[key]; ok {
			delete(r.gone, key)
			continue
		}
		r.Remove(key.model, key.version)
	}
	r.known = next
}

// Snapshot writes one JSON document from the model list Observe stored and the counters recorded since.
// The document is not retained.
func (r *Registry) Snapshot(meta SnapshotMeta) ([]byte, error) {
	if r == nil {
		return nil, errNoRegistry
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	families, err := r.prom.Gather()
	if err != nil && len(families) == 0 {
		return nil, err
	}
	values := gaugesAndCounters(families)
	models := make([]snapshotModel, 0, len(r.known))
	times := requestBuckets(families)
	for _, item := range r.known {
		doc := modelDocument(item, values)
		doc.RequestBuckets = times[versionKey{model: item.Model, version: item.Version}]
		if doc.RequestBuckets == nil {
			doc.RequestBuckets = make([]uint64, len(timeBuckets)+1)
		}
		models = append(models, doc)
	}
	sortModels(models)
	providers := meta.ExecutionProviders
	if providers == nil {
		providers = []string{}
	}
	doc := snapshotDoc{
		Schema:             schemaVersion,
		ServerID:           meta.ServerID,
		Live:               meta.Live,
		Ready:              meta.Ready,
		NATSConnected:      meta.NATSConnected,
		ExecutionProviders: providers,
		ORTVersion:         meta.ORTVersion,
		Models:             models,
		MicroserviceName:   meta.MicroserviceName,
		NodeUID:            meta.NodeUID,
		ApplicationName:    meta.ApplicationName,
		RequestBounds:      timeBuckets,
		QueueCapacity:      optional(values, nameQueueCapacity),
		Bytes:              optional(values, nameBytes),
		BytesLimit:         optional(values, nameBytesLimit),
	}
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return body, nil
}

type snapshotDoc struct {
	Schema             int             `json:"schema"`
	ServerID           string          `json:"server_id"`
	Live               bool            `json:"live"`
	Ready              bool            `json:"ready"`
	NATSConnected      bool            `json:"nats_connected"`
	ExecutionProviders []string        `json:"execution_providers"`
	ORTVersion         string          `json:"ort_version"`
	Models             []snapshotModel `json:"models"`
	MicroserviceName   string          `json:"microservice_name,omitempty"`
	NodeUID            string          `json:"node_uid,omitempty"`
	ApplicationName    string          `json:"application_name,omitempty"`
	// RequestBounds are the upper bounds of RequestBuckets on every model, in seconds, without the last one, which has no limit.
	RequestBounds []float64 `json:"inference_request_seconds_le"`
	QueueCapacity *uint64   `json:"inference_queue_capacity,omitempty"`
	Bytes         *uint64   `json:"inference_inflight_bytes,omitempty"`
	BytesLimit    *uint64   `json:"inference_inflight_bytes_limit,omitempty"`
}

type snapshotModel struct {
	Model   string `json:"model"`
	Version string `json:"version"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Success uint64 `json:"inference_request_success"`
	Failure counts `json:"inference_request_failure"`
	Count   uint64 `json:"inference_count"`
	Exec    uint64 `json:"inference_exec_count"`
	Pending uint64 `json:"inference_pending_request_count"`
	Elapsed uint64 `json:"inference_request_duration_us"`
	Waiting uint64 `json:"inference_queue_duration_us"`
	Compute uint64 `json:"inference_compute_infer_duration_us"`
	Ready   uint64 `json:"inference_model_ready"`
	// RequestBuckets counts the requests that returned a result within each bound. The last number is all of them.
	RequestBuckets []uint64 `json:"inference_request_seconds_bucket"`
	// LoadTime is in seconds. It is absent until the version was loaded once.
	LoadTime float64 `json:"inference_model_load_seconds,omitempty"`
}

type counts struct {
	Rejected uint64 `json:"REJECTED"`
	Canceled uint64 `json:"CANCELED"`
	Backend  uint64 `json:"BACKEND"`
	Other    uint64 `json:"OTHER"`
}

type seriesKey struct {
	name    string
	model   string
	version string
	reason  string
}

func modelDocument(item ModelState, values map[seriesKey]float64) snapshotModel {
	labels := seriesKey{model: item.Model, version: item.Version}
	return snapshotModel{
		Model:   item.Model,
		Version: item.Version,
		State:   string(item.State),
		Reason:  item.Reason,
		Success: whole(values[labels.named(nameSuccess)]),
		Failure: counts{
			Rejected: whole(values[labels.named(nameFailure).withReason(string(ReasonRejected))]),
			Canceled: whole(values[labels.named(nameFailure).withReason(string(ReasonCanceled))]),
			Backend:  whole(values[labels.named(nameFailure).withReason(string(ReasonBackend))]),
			Other:    whole(values[labels.named(nameFailure).withReason(string(ReasonOther))]),
		},
		Count:   whole(values[labels.named(nameCount)]),
		Exec:    whole(values[labels.named(nameExec)]),
		Pending: whole(values[labels.named(namePending)]),
		Elapsed: whole(values[labels.named(nameElapsed)]),
		Waiting: whole(values[labels.named(nameWaiting)]),
		Compute: whole(values[labels.named(nameCompute)]),
		Ready:   whole(values[labels.named(nameReady)]),

		LoadTime: values[labels.named(nameLoadTime)],
	}
}

func (k seriesKey) named(name string) seriesKey {
	k.name = name
	return k
}

func (k seriesKey) withReason(reason string) seriesKey {
	k.reason = reason
	return k
}

func sortModels(models []snapshotModel) {
	slices.SortFunc(models, func(a, b snapshotModel) int {
		if c := strings.Compare(a.Model, b.Model); c != 0 {
			return c
		}
		return compareVersion(a.Version, b.Version)
	})
}

func compareVersion(a, b string) int {
	ai, aerr := strconv.ParseUint(a, 10, 64)
	bi, berr := strconv.ParseUint(b, 10, 64)
	if aerr == nil && berr == nil && ai != bi {
		if ai < bi {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}

// optional returns the value of a series without labels, or nil when this process does not have it.
func optional(values map[seriesKey]float64, name string) *uint64 {
	value, ok := values[seriesKey{name: name}]
	if !ok {
		return nil
	}
	n := whole(value)
	return &n
}

// requestBuckets returns the cumulative counts of the request time for each version, one for each bound and then the total.
func requestBuckets(families []*dto.MetricFamily) map[versionKey][]uint64 {
	out := make(map[versionKey][]uint64)
	for _, family := range families {
		if family.GetName() != nameRequestTime {
			continue
		}
		for _, metric := range family.GetMetric() {
			var key versionKey
			for _, label := range metric.GetLabel() {
				switch label.GetName() {
				case "model":
					key.model = label.GetValue()
				case "version":
					key.version = label.GetValue()
				}
			}
			histogram := metric.GetHistogram()
			counts := make([]uint64, 0, len(timeBuckets)+1)
			for _, bucket := range histogram.GetBucket() {
				counts = append(counts, bucket.GetCumulativeCount())
			}
			out[key] = append(counts, histogram.GetSampleCount())
		}
	}
	return out
}

func gaugesAndCounters(families []*dto.MetricFamily) map[seriesKey]float64 {
	values := make(map[seriesKey]float64)
	for _, family := range families {
		name := family.GetName()
		for _, metric := range family.GetMetric() {
			value, ok := metricValue(metric)
			if !ok {
				continue
			}
			key := seriesKey{name: name}
			for _, label := range metric.GetLabel() {
				switch label.GetName() {
				case "model":
					key.model = label.GetValue()
				case "version":
					key.version = label.GetValue()
				case "reason":
					key.reason = label.GetValue()
				}
			}
			values[key] = value
		}
	}
	return values
}

func metricValue(metric *dto.Metric) (float64, bool) {
	if metric.GetCounter() != nil {
		return metric.GetCounter().GetValue(), true
	}
	if metric.GetGauge() != nil {
		return metric.GetGauge().GetValue(), true
	}
	return 0, false
}

func whole(v float64) uint64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return uint64(math.Round(v))
}
