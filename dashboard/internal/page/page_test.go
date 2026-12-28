package page_test

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/dashboard/internal/page"
	"github.com/eclipse-iofog/ai-inference-onnx/dashboard/internal/store"
)

var up = page.View{Connection: page.ConnectionUp}

// model holds the counters of one model version. Durations are microseconds.
type model struct {
	name, version, state, reason       string
	success, rejected, backend, cancel uint64
	request, queue, compute            uint64
	count, runs, pending               uint64
	// buckets and load are sent only when they are set, as an older engine does not have them.
	buckets []uint64
	load    float64
}

type engine struct {
	id, name, app, node string
	notReady            bool
	providers           []string
	models              []model
	bounds              []float64
	// limits are the queue capacity, the reserved bytes, and their limit.
	limits []uint64
}

// clockStore is a store whose time the test sets.
type clockStore struct {
	*store.Store
	now time.Time
}

func newStore() *clockStore {
	s := &clockStore{now: time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)}
	s.Store = store.New(func() time.Time { return s.now })
	return s
}

func (s *clockStore) send(t *testing.T, eng engine) {
	t.Helper()
	models := make([]map[string]any, 0, len(eng.models))
	for _, m := range eng.models {
		state := m.state
		if state == "" {
			state = store.StateReady
		}
		models = append(models, map[string]any{
			"model": m.name, "version": m.version, "state": state, "reason": m.reason,
			"inference_request_success":       m.success,
			"inference_request_failure":       map[string]any{"REJECTED": m.rejected, "CANCELED": m.cancel, "BACKEND": m.backend, "OTHER": 0},
			"inference_count":                 m.count,
			"inference_exec_count":            m.runs,
			"inference_pending_request_count": m.pending,
			"inference_request_duration_us":   m.request, "inference_queue_duration_us": m.queue,
			"inference_compute_infer_duration_us": m.compute, "inference_model_ready": 0,
		})
		if m.buckets != nil {
			models[len(models)-1]["inference_request_seconds_bucket"] = m.buckets
		}
		if m.load > 0 {
			models[len(models)-1]["inference_model_load_seconds"] = m.load
		}
	}
	doc := map[string]any{
		"schema": 1, "server_id": eng.id, "live": true, "ready": !eng.notReady, "nats_connected": true,
		"node_uid": eng.node, "microservice_name": eng.name, "application_name": eng.app,
		"execution_providers": eng.providers, "ort_version": "1.31.0", "models": models,
	}
	if eng.bounds != nil {
		doc["inference_request_seconds_le"] = eng.bounds
	}
	if eng.limits != nil {
		doc["inference_queue_capacity"], doc["inference_inflight_bytes"], doc["inference_inflight_bytes_limit"] = eng.limits[0], eng.limits[1], eng.limits[2]
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Accept(body) {
		t.Fatal("snapshot was dropped")
	}
}

func (s *clockStore) after(d time.Duration) { s.now = s.now.Add(d) }

func render(t *testing.T, write func(io.Writer) error) string {
	t.Helper()
	var b strings.Builder
	if err := write(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func overview(t *testing.T, s *clockStore, view page.View) string {
	t.Helper()
	return render(t, func(w io.Writer) error { return page.Overview(w, s.Store, view) })
}

func engines(t *testing.T, s *clockStore, filter page.Filter) string {
	t.Helper()
	return render(t, func(w io.Writer) error { return page.Engines(w, s.Store, filter, up) })
}

func models(t *testing.T, s *clockStore, filter page.Filter) string {
	t.Helper()
	return render(t, func(w io.Writer) error { return page.Models(w, s.Store, filter, up) })
}

func enginePage(t *testing.T, s *clockStore, id, model string) string {
	t.Helper()
	return render(t, func(w io.Writer) error { return page.Engine(w, s.Store, id, model, up) })
}

func contains(t *testing.T, body string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !strings.Contains(body, text) {
			t.Fatalf("missing %q in\n%s", text, body)
		}
	}
}

func lacks(t *testing.T, body string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(body, text) {
			t.Fatalf("unexpected %q in\n%s", text, body)
		}
	}
}

var tags = regexp.MustCompile(`<[^>]*>`)

// row returns the text of the table row with the name, one space between cells.
func row(t *testing.T, body, name string) string {
	t.Helper()
	for _, part := range strings.Split(body, "<tr class=")[1:] {
		part, _, _ = strings.Cut(part, "</tr>")
		if strings.Contains(part, ">"+name+"<") {
			_, part, _ = strings.Cut(part, ">")
			part = regexp.MustCompile(`<title>.*?</title>`).ReplaceAllString(part, "")
			return strings.Join(strings.Fields(tags.ReplaceAllString(part, " ")), " ")
		}
	}
	t.Fatalf("no row %q in\n%s", name, body)
	return ""
}

// busy sends snapshots over 100 seconds, so that the figures have simple values.
func busy(t *testing.T) *clockStore {
	t.Helper()
	s := newStore()
	first := engine{id: "engine-a", name: "inspect", app: "quality", node: "node-1", providers: []string{"CUDAExecutionProvider", "CPUExecutionProvider"},
		models: []model{{name: "surface", version: "3", success: 1000, request: 9e9, queue: 9e9, compute: 9e9, count: 1000, runs: 1000}}}
	s.send(t, first)
	for range 5 {
		s.after(20 * time.Second)
		m := &first.models[0]
		m.success += 196
		m.rejected += 4
		m.request += 200 * 100_000
		m.queue += 200 * 70_000
		m.compute += 200 * 30_000
		m.count += 196
		m.runs += 98
		m.pending = 7
		s.send(t, first)
	}
	return s
}

func TestFiguresAreTheIncreaseInTheWindow(t *testing.T) {
	s := busy(t)
	first := overview(t, s, up)
	contains(t, first,
		`<div class="figure-value">10.0<span class="figure-unit">per second</span></div><div>1,000 in 2 minutes</div>`,
		`<div class="figure-value is-warning">2.0<span class="figure-unit">%</span></div><div>20 rejected</div>`,
		`<div class="figure-value">100<span class="figure-unit">ms</span></div><div>30 running, 70 waiting</div>`,
		"1 engine on 1 node",
		"surface waits longer than it runs", "70 ms in the queue, 30 ms running. 20 requests were rejected.",
		`href="/engines/engine-a?model=surface"`,
	)
	if got := row(t, first, "inspect"); got != "inspect quality node-1 Overloaded 1 of 1 10.0 2.0% 100 ms" {
		t.Fatalf("engine row %q", got)
	}
	if got := row(t, models(t, s, page.Filter{}), "surface"); got != "surface v3 Ready inspect on node-1 10.0 2.0% 7 100 ms" {
		t.Fatalf("model row %q", got)
	}
	one := enginePage(t, s, "engine-a", "")
	contains(t, one, "<h1>inspect</h1>", ">Overloaded</span>", "<dt>Runs on</dt><dd>CUDA, then CPU</dd>", ">1.31.0</dd>", "All for surface",
		"Rejected: queue full or timeout: 4", "Running the model: 30 ms", "Waiting in the queue: 70 ms", "surface v3: 10.0")
	if got := row(t, one, "surface"); got != "surface v3 Ready 10.0 2.0% 7 2.0 – 100 ms" {
		t.Fatalf("engine model row %q", got)
	}
}

// spreadEngine sends two snapshots. Between them, 100 requests finish: 90 within 10 ms and 10 between 10 and 20 ms.
func spreadEngine(t *testing.T, s *clockStore, id string) {
	t.Helper()
	eng := engine{id: id, bounds: []float64{0.01, 0.02}, limits: []uint64{8, 96 << 20, 128 << 20}, models: []model{
		{name: "surface", version: "3", success: 1000, buckets: []uint64{0, 0, 1000}, load: 1.24},
		{name: "idle", version: "1", buckets: []uint64{0, 0, 0}, pending: 2},
	}}
	s.send(t, eng)
	s.after(10 * time.Second)
	m := &eng.models[0]
	m.success, m.request, m.compute, m.pending = 1100, 100*8_000, 100*8_000, 7
	m.buckets = []uint64{90, 100, 1100}
	s.send(t, eng)
}

func TestSpreadAndLimits(t *testing.T) {
	s := newStore()
	spreadEngine(t, s, "engine-a")
	body := enginePage(t, s, "engine-a", "")
	contains(t, body,
		`<div>95% finish within</div><div class="figure-value">15<span class="figure-unit">ms</span></div>`,
		`<div>Waiting now</div><div class="figure-value is-warning">9<`,
		`<div>Request memory</div><div class="figure-value">75.0<span class="figure-unit">%</span></div><div>96.0 of 128 MiB reserved</div>`,
	)
	if got := row(t, body, "surface"); got != "surface v3 Ready 10.0 0% 7 of 8 – 1.2 s 8.0 ms 95% within 15 ms" {
		t.Fatalf("row %q", got)
	}
	if got := row(t, body, "idle"); got != "idle v1 Ready 0 0% 2 of 8 – – No requests" {
		t.Fatalf("idle row %q", got)
	}
	contains(t, body, `<td class="num is-warning">7 of 8</td>`, `<td class="num">2 of 8</td>`)
	contains(t, row(t, models(t, s, page.Filter{}), "surface"), "7 8.0 ms 95% within 15 ms")
	idle := enginePage(t, s, "engine-a", "idle")
	contains(t, idle, `<div>95% finish within</div><div class="figure-value">–</div><div>No finished requests</div>`, `<div class="figure-value">2<`)
}

// TestOlderEngineHidesTheSpread has one engine that does not send the spread, so no time is true for both.
func TestOlderEngineHidesTheSpread(t *testing.T) {
	s := newStore()
	spreadEngine(t, s, "engine-a")
	contains(t, overview(t, s, up), `<div class="figure-value">15<span class="figure-unit">ms</span></div><div>Requests with a result</div>`)
	old := engine{id: "engine-old", models: []model{{name: "surface", version: "3"}}}
	s.send(t, old)
	s.after(10 * time.Second)
	old.models[0].success, old.models[0].request, old.models[0].compute = 10, 90_000, 90_000
	s.send(t, old)
	body := overview(t, s, up)
	contains(t, body, `<div class="figure-value">–</div><div>An older engine does not report it</div>`)
	contains(t, row(t, body, "engine-a"), "95% within 15 ms")
	lacks(t, row(t, body, "engine-old"), "95%")
	one := enginePage(t, s, "engine-old", "")
	contains(t, one, "This engine does not report it")
	if got := row(t, one, "surface"); got != "surface v3 Ready 1.0 0% 0 – – 9.0 ms" {
		t.Fatalf("row of the older engine %q", got)
	}
}

// TestUpgradeWithTheSameIDKeepsTheSpread replaces an idle older engine by one that sends the spread. No counter goes down.
func TestUpgradeWithTheSameIDKeepsTheSpread(t *testing.T) {
	s := newStore()
	s.send(t, engine{id: "engine-a", models: []model{{name: "surface", version: "3"}}})
	s.after(10 * time.Second)
	eng := engine{id: "engine-a", bounds: []float64{0.01, 0.02}, models: []model{{name: "surface", version: "3", success: 5, buckets: []uint64{5, 5, 5}}}}
	s.send(t, eng)
	s.after(10 * time.Second)
	eng.models[0].success, eng.models[0].buckets = 105, []uint64{105, 105, 105}
	s.send(t, eng)
	contains(t, overview(t, s, up), `<div>95% finish within</div><div class="figure-value">9.5<`)
}

func TestOneSnapshotHasNoFigures(t *testing.T) {
	s := newStore()
	s.send(t, engine{id: "engine-a", node: "node-1", models: []model{{name: "surface", version: "3", success: 500, request: 5e6, compute: 5e6}}})
	body := overview(t, s, up)
	contains(t, body, "Waiting for more data", "No finished requests", "Nothing at the moment.", "Waiting for the next snapshot.")
	if got := row(t, body, "engine-a"); got != "engine-a node-1 Ready 1 of 1 – – No requests" {
		t.Fatalf("row %q", got)
	}
}

func TestRestartedCountersAreNotNegative(t *testing.T) {
	s := newStore()
	eng := engine{id: "engine-a", models: []model{{name: "surface", version: "3", success: 1000, request: 1e6, compute: 1e6}}}
	s.send(t, eng)
	for _, success := range []uint64{5, 105} {
		s.after(10 * time.Second)
		eng.models[0].success, eng.models[0].request, eng.models[0].compute = success, success*1000, success*1000
		s.send(t, eng)
	}
	contains(t, overview(t, s, up), ">1.0<span class=\"figure-unit\">ms</span>", "100 in 1 minute")
}

func TestWindowIsFifteenMinutes(t *testing.T) {
	s := newStore()
	eng := engine{id: "engine-a", models: []model{{name: "surface", version: "3"}}}
	for i := range 121 {
		if i > 0 {
			s.after(10 * time.Second)
		}
		// The first five minutes are much slower than the rest.
		step := uint64(1000)
		if i <= 29 {
			step = 1_000_000
		}
		eng.models[0].success += 10
		eng.models[0].request += 10 * step
		eng.models[0].compute += 10 * step
		s.send(t, eng)
	}
	body := enginePage(t, s, "engine-a", "")
	contains(t, body, "per second</span></div><div>910 in 15 minutes", `data-time="2026-10-16T12:05:00Z">12:05</text>`, `data-time="2026-10-16T12:20:00Z">12:20</text>`)
	contains(t, body, ">1.0<span class=\"figure-unit\">per second</span>", ">1.0<span class=\"figure-unit\">ms</span>")
	lacks(t, body, "2026-10-16T12:04", "1,000 ms")
	if n := strings.Count(body, "surface v3: 1.0\n") + strings.Count(body, "surface v3: 1.0</title>"); n != 45 {
		t.Fatalf("points with the steady rate %d", n)
	}
}

func TestSilentEngineStaysVisible(t *testing.T) {
	s := busy(t)
	s.send(t, engine{id: "engine-b", name: "count", node: "node-2", models: []model{{name: "pallets", version: "1"}}})
	s.after(29 * time.Second)
	lacks(t, overview(t, s, up), "sends no data")
	s.after(time.Second)
	s.send(t, engine{id: "engine-b", name: "count", node: "node-2", models: []model{{name: "pallets", version: "1"}}})
	body := overview(t, s, up)
	contains(t, body, "<strong>inspect sends no data</strong>Last data at <time", `datetime="2026-10-16T12:01:40Z">12:01:40 UTC</time>. The engine stopped`, "1 without data")
	if got := row(t, body, "inspect"); got != "inspect quality node-1 No data – – – Last data 12:01:40 UTC" {
		t.Fatalf("row %q", got)
	}
	if strings.Index(body, ">inspect</a>") > strings.Index(body, ">count</a>") {
		t.Fatal("the silent engine is not first")
	}
	list := models(t, s, page.Filter{})
	contains(t, list, "1 model on 1 engine", "pallets")
	lacks(t, list, "surface")
	contains(t, enginePage(t, s, "engine-a", ""), "This engine sends no data", ">No data</span>", "30 running, 70 waiting")

	// An engine that was silent before the connection was lost stays on the list.
	down := overview(t, s, page.View{Connection: page.ConnectionDown})
	contains(t, down, "NATS is not connected.", "inspect sends no data")

	s.after(time.Hour)
	contains(t, overview(t, s, up), "No engines.")
	contains(t, enginePage(t, s, "engine-a", ""), "This engine is unknown.")
}

func TestModelFaultsAreListedWithTheirReason(t *testing.T) {
	s := newStore()
	eng := engine{id: "engine-a", name: "yard", node: "gate", models: []model{
		{name: "broken", version: "5", state: store.StateUnavailable, reason: "several ONNX files and no model.onnx"},
		{name: "old", version: "1", reason: "model.onnx: model file could not be opened"},
		{name: "wrong", version: "1"},
		{name: "young", version: "1", state: store.StateLoading, reason: "model is loading"},
	}}
	s.send(t, eng)
	s.after(10 * time.Second)
	eng.models[2].backend = 1
	s.send(t, eng)
	s.send(t, engine{id: "engine-b", name: "empty", notReady: true})
	body := overview(t, s, up)
	contains(t, body,
		"broken is unavailable</strong>Several ONNX files and no model.onnx. Calls to this model are refused.",
		"wrong fails</strong>1 request failed while the model ran.",
		"old was not updated</strong>model.onnx: model file could not be opened. The model that was loaded before still serves.",
		"empty has no models", ">4</span>", "1 unavailable, 1 loading", ">100<span class=\"figure-unit\">%</span></div><div>1 failed in the model",
	)
	lacks(t, body, "young is", "Nothing at the moment.")
	contains(t, row(t, body, "yard"), "Degraded 2 of 4")
	contains(t, row(t, body, "empty"), "Not ready 0 of 0")
	list := models(t, s, page.Filter{})
	contains(t, row(t, list, "broken"), "Several ONNX files and no model.onnx. Unavailable")
	lacks(t, row(t, list, "young"), "model is loading")
	contains(t, enginePage(t, s, "engine-a", ""), "broken is unavailable", "2 more models need attention, see the table below.")
}

func TestShortWaitIsNotOverloaded(t *testing.T) {
	s := newStore()
	eng := engine{id: "engine-a", models: []model{{name: "small", version: "1"}}}
	s.send(t, eng)
	s.after(10 * time.Second)
	eng.models[0].success, eng.models[0].request, eng.models[0].queue, eng.models[0].compute = 100, 100*5_400, 100*5_000, 100*400
	s.send(t, eng)
	body := overview(t, s, up)
	contains(t, body, "Nothing at the moment.", "0.40 running, 5.0 waiting")
	contains(t, row(t, body, "engine-a"), "Ready 1 of 1 10.0 0% 5.4 ms")
}

// TestRejectedRequestsCountInTheAverage has the time of the rejected requests in the counters, as the engine reports it.
func TestRejectedRequestsCountInTheAverage(t *testing.T) {
	s := newStore()
	eng := engine{id: "engine-a", models: []model{{name: "small", version: "1"}}}
	s.send(t, eng)
	s.after(10 * time.Second)
	eng.models[0].success, eng.models[0].rejected = 1, 99
	eng.models[0].queue, eng.models[0].compute, eng.models[0].request = 100*1_000_000, 100*10_000, 100*1_010_000
	s.send(t, eng)
	contains(t, overview(t, s, up), "10 running, 1,000 waiting", "small waits longer than it runs</strong>1,000 ms in the queue, 10 ms running. 99 requests were rejected.")
}

func TestLostConnectionKeepsTheLastValues(t *testing.T) {
	s := busy(t)
	s.after(5 * time.Second)
	s.Pause()
	s.after(2 * time.Hour)
	body := overview(t, s, page.View{Connection: page.ConnectionDown})
	contains(t, body, "NATS is not connected.", ">10.0<", "surface waits longer than it runs")
	lacks(t, body, "sends no data", "without data")
	s.Resume()
	lacks(t, overview(t, s, up), "sends no data")
	s.after(25 * time.Second)
	contains(t, overview(t, s, up), "inspect sends no data")
}

func TestEngineThatIsNotReadyKeepsItsFigures(t *testing.T) {
	s := busy(t)
	s.after(10 * time.Second)
	s.send(t, engine{id: "engine-a", name: "inspect", app: "quality", node: "node-1", notReady: true,
		models: []model{{name: "surface", version: "3", state: store.StateUnavailable, reason: "no file", success: 1980, rejected: 20, request: 9_100_000_000, queue: 9_070_000_000, compute: 9_030_000_000, count: 1980, runs: 1490}}})
	contains(t, overview(t, s, up), "surface is unavailable", "20 rejected", `>0<span class="figure-unit">of 1</span>`)
}

func TestManyModels(t *testing.T) {
	s := newStore()
	eng := engine{id: "engine-a"}
	for i := range 400 {
		eng.models = append(eng.models, model{name: "m" + strconv.Itoa(1000+i), version: "1", pending: 1})
	}
	for range 90 {
		for i := range eng.models {
			eng.models[i].success += uint64(1 + i/390) // the last ten are the busiest
		}
		s.send(t, eng)
		s.after(10 * time.Second)
	}
	start := time.Now()
	body := enginePage(t, s, "engine-a", "")
	took := time.Since(start)
	t.Logf("400 models: %s, %d bytes", took, len(body))
	if took > 5*time.Second {
		t.Fatalf("the page took %s", took)
	}
	contains(t, body, "390 other models: 39.0", "390 other models: 390", `class="line series-10" x2="16" y1="6" y2="6"/></svg>m1399 v1</li>`, `class="line series-other" x2="16" y1="6" y2="6"/></svg>390 other models</li>`)
	contains(t, enginePage(t, s, "engine-a", "m1000"), `class="line series-other" x2="16" y1="6" y2="6"/></svg>m1000 v1</li>`)
}

func TestLoadingEngineIsNotAFault(t *testing.T) {
	s := newStore()
	s.send(t, engine{id: "engine-a", notReady: true, models: []model{{name: "young", version: "1", state: store.StateLoading, reason: "model is loading"}}})
	body := overview(t, s, up)
	contains(t, body, "Nothing at the moment.", "1 loading")
	contains(t, row(t, body, "engine-a"), "Loading 0 of 1")
}

func TestListsAreFiltered(t *testing.T) {
	s := busy(t)
	s.send(t, engine{id: "engine-b", name: "count", app: "logistics", node: "node-2", models: []model{
		{name: "pallets", version: "10"}, {name: "pallets", version: "9"}, {name: "gate", version: "1", state: store.StateLoading},
	}})
	all := engines(t, s, page.Filter{})
	contains(t, all, `>Needs attention <span class="mono">1</span>`, ">inspect</a>", ">count</a>")
	for _, filter := range []page.Filter{{State: "attention"}, {Text: "QUAL"}, {Text: " node-1 "}, {Text: "engine-a"}} {
		body := engines(t, s, filter)
		contains(t, body, ">inspect</a>")
		lacks(t, body, ">count</a>")
	}
	contains(t, engines(t, s, page.Filter{Text: "missing"}), "No engine matches.")

	list := models(t, s, page.Filter{})
	contains(t, list, "4 models on 2 engines", `>Ready <span class="mono">3</span>`)
	if strings.Index(list, ">gate<") > strings.Index(list, ">pallets<") || strings.Index(list, ">v9<") > strings.Index(list, ">v10<") {
		t.Fatal("order of the models")
	}
	loading := models(t, s, page.Filter{State: "loading", Text: "count"})
	contains(t, loading, ">gate<", `href="/models?q=count&amp;state=ready"`, `value="count"`, `name="state" value="loading"`, "next=%2Fmodels%3Fq%3Dcount%26state%3Dloading")
	lacks(t, loading, ">pallets<", ">surface<")
	contains(t, models(t, s, page.Filter{Text: "missing"}), "No model matches.")
}

func TestOneModelOnAnEngine(t *testing.T) {
	s := newStore()
	eng := engine{id: "engine-a", name: "inspect", models: []model{{name: "labels", version: "1"}, {name: "surface", version: "3"}}}
	s.send(t, eng)
	s.after(10 * time.Second)
	eng.models[0].success, eng.models[1].success = 10, 20
	s.send(t, eng)
	all := enginePage(t, s, "engine-a", "")
	contains(t, all, ">3.0<span", "labels v1: 1.0", "surface v3: 2.0", `href="/engines/engine-a?model=surface"`)
	one := enginePage(t, s, "engine-a", "surface")
	contains(t, one, ">2.0<span", "Show all models", `class="line series-2"`)
	lacks(t, one, "labels", "series-1")
	missing := enginePage(t, s, "engine-a", "missing")
	if strings.Count(missing, "This model is not on the latest snapshot.") != 5 {
		t.Fatal("missing model")
	}
	lacks(t, missing, `class="plot"`)
}

func TestLongListsAreCut(t *testing.T) {
	s := newStore()
	for i := range 12 {
		s.send(t, engine{id: "engine-" + strconv.Itoa(i), name: "e" + strconv.Itoa(i), node: "aVeryLongGeneratedNodeIdentifier" + strconv.Itoa(i), models: []model{
			{name: "broken", version: "5", state: store.StateUnavailable, reason: "no file"},
		}})
	}
	body := overview(t, s, up)
	if n := strings.Count(body, `class="engine"`); n != 10 {
		t.Fatalf("engines %d", n)
	}
	if n := strings.Count(body, "broken is unavailable</strong>"); n != 8 {
		t.Fatalf("issues %d", n)
	}
	contains(t, body, "<div>4 more</div>", `title="aVeryLongGeneratedNodeIdentifier0">aVeryLongGen…</td>`)
	if n := strings.Count(engines(t, s, page.Filter{}), `class="engine"`); n != 12 {
		t.Fatalf("all engines %d", n)
	}
	contains(t, models(t, s, page.Filter{}), "and 7 more")
}

func TestSnapshotTextIsEscaped(t *testing.T) {
	const evil = `"><script>alert(1)</script>`
	s := newStore()
	eng := engine{id: `eng"<i`, name: evil, app: evil, node: evil, providers: []string{evil}, models: []model{
		{name: evil, version: evil}, {name: evil + "2", version: evil, state: store.StateUnavailable, reason: evil},
	}}
	s.send(t, eng)
	s.after(10 * time.Second)
	eng.models[0].success, eng.models[0].pending = 5, 3
	s.send(t, eng)
	for _, body := range []string{
		overview(t, s, up), engines(t, s, page.Filter{Text: "script", State: evil}), engines(t, s, page.Filter{Text: evil}),
		models(t, s, page.Filter{Text: evil}), enginePage(t, s, eng.id, ""), enginePage(t, s, eng.id, evil),
	} {
		lacks(t, body, "<script>", `eng"<i`)
	}
}

func TestConnectionIsShown(t *testing.T) {
	s := newStore()
	for conn, want := range map[page.Connection]string{
		page.ConnectionUp: "Connected to NATS", page.ConnectionDown: "NATS is not connected.", page.ConnectionNotConfigured: "NATS is not configured.",
	} {
		body := overview(t, s, page.View{Connection: conn})
		contains(t, body, want, "No engines.")
		if strings.Contains(body, "conn-up") != (conn == page.ConnectionUp) {
			t.Fatalf("connection %d", conn)
		}
	}
	var none *store.Store
	contains(t, render(t, func(w io.Writer) error { return page.Overview(w, none, up) }), "No engines.")
}

func TestParseTheme(t *testing.T) {
	for value, want := range map[string]page.Theme{"light": page.ThemeLight, "dark": page.ThemeDark, "": page.ThemeAuto, "Dark": page.ThemeAuto} {
		if got := page.ParseTheme(value); got != want {
			t.Fatalf("ParseTheme(%q) = %q", value, got)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestWriterErrors(t *testing.T) {
	s := busy(t)
	for _, w := range []io.Writer{nil, brokenWriter{}} {
		for name, err := range map[string]error{
			"overview": page.Overview(w, s.Store, up), "engines": page.Engines(w, s.Store, page.Filter{}, up),
			"models": page.Models(w, s.Store, page.Filter{}, up), "engine": page.Engine(w, s.Store, "engine-a", "", up),
		} {
			if err == nil || !strings.HasPrefix(err.Error(), "render "+name+": ") {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
}

func TestRenderRaces(t *testing.T) {
	s := busy(t)
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 10 {
				_ = page.Overview(io.Discard, s.Store, up)
				_ = page.Engine(io.Discard, s.Store, "engine-a", "", up)
			}
		})
		group.Go(func() {
			for range 10 {
				_ = s.Accept([]byte(`{"schema":1,"server_id":"engine-c","live":true,"ready":true,"nats_connected":true,"models":[]}`))
			}
		})
	}
	group.Wait()
}
