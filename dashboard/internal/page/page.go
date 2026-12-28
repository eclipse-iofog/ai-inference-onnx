// Package page renders the overview, engines, engine, and models pages.
// Snapshot text is escaped. Numbers and graphs cover the last 15 minutes.
package page

import (
	"cmp"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/dashboard/internal/store"
)

const (
	// ConnectionUp means snapshots can be read.
	ConnectionUp Connection = iota
	// ConnectionNotConfigured means the server URL or the credentials path is unset.
	ConnectionNotConfigured
	// ConnectionDown means the subscription is not receiving snapshots.
	ConnectionDown
)

const (
	// overviewEngines and overviewIssues limit the lists of the overview. The engines page has all of them.
	overviewEngines = 10
	overviewIssues  = 8
	// rowEngines limits the engines that one model row names.
	rowEngines = 5
)

const missingModel = "This model is not on the latest snapshot."

// Connection is whether the dashboard is receiving snapshots.
type Connection int

// Theme is the color theme a page is rendered in.
// ThemeAuto follows the light or dark setting of the browser.
type Theme string

const (
	// ThemeAuto follows the browser setting.
	ThemeAuto Theme = ""
	// ThemeLight always renders the light theme.
	ThemeLight Theme = "light"
	// ThemeDark always renders the dark theme.
	ThemeDark Theme = "dark"
)

// ParseTheme returns the theme named by value.
// "light" and "dark" select that theme. Any other value is ThemeAuto.
func ParseTheme(value string) Theme {
	switch Theme(value) {
	case ThemeLight:
		return ThemeLight
	case ThemeDark:
		return ThemeDark
	default:
		return ThemeAuto
	}
}

// View is what every page needs to know about the request and the process.
type View struct {
	Connection Connection
	Theme      Theme
}

// Filter limits a list. Text matches names without regard to case.
type Filter struct {
	State string
	Text  string
}

type shell struct {
	Title      string
	Active     string
	Brand      brandFiles
	Version    string
	Theme      Theme
	Themes     []themeOption
	Connected  bool
	Connection string
	// Updated is the time of the newest snapshot. It is empty when there is none.
	Updated template.HTML
	Notice  *notice
}

type notice struct {
	Title string
	Text  string
	// Since is a time at the start of the text.
	Since   template.HTML
	Warning bool
}

type themeOption struct {
	Label  string
	Href   string
	Active bool
}

type figure struct {
	Label string
	Value string
	Unit  string
	Note  string
	Class string
}

type filterLink struct {
	Label  string
	Href   string
	Count  int
	Active bool
}

type cell struct {
	Text  string
	Class string
}

type timeCell struct {
	Known bool
	Value string
	Bar   template.HTML
	// Most is the time within which most requests finish. It is empty when it is not known.
	Most string
}

type engineRow struct {
	Href        string
	Name        string
	Application string
	Node        string
	NodeID      string
	Badge       badge
	Stale       bool
	Since       template.HTML
	Models      string
	Rate        string
	Failed      cell
	Time        timeCell
}

type engineTable struct {
	Rows []engineRow
}

type modelEngine struct {
	Href string
	Name string
	Node string
}

type modelRow struct {
	Name    string
	Version string
	Href    string
	Reason  string
	Badge   badge
	Engines []modelEngine
	More    int
	Rate    string
	Failed  cell
	Waiting cell
	Batch   string
	Load    string
	Time    timeCell
}

type overviewPage struct {
	shell
	Summary    string
	Empty      bool
	Figures    []figure
	Issues     []issue
	MoreIssues int
	IssueCount int
	Charts     []chartView
	Engines    engineTable
}

type listPage struct {
	shell
	Summary string
	Empty   bool
	Filters []filterLink
	Filter  Filter
	Search  string
	Engines engineTable
	Models  []modelRow
}

type detail struct {
	Label string
	Value string
	Mono  bool
}

type enginePage struct {
	shell
	Known    bool
	Name     string
	Node     string
	NodeID   string
	Badge    badge
	Stale    bool
	Selected string
	AllHref  string
	Details  []detail
	Figures  []figure
	Charts   []chartView
	Models   []modelRow
}

// Overview writes the first page: key figures, what needs attention, and the engines.
func Overview(w io.Writer, snapshots *store.Store, view View) error {
	engines := statesOf(snapshots.Engines())
	page := overviewPage{
		shell:   newShell("Overview", "overview", "/", view, engines),
		Summary: engineSummary(engines),
		Empty:   len(engines) == 0,
	}
	if !page.Empty {
		page.Issues = issuesOf(engines)
		page.IssueCount = len(page.Issues)
		if len(page.Issues) > overviewIssues {
			page.MoreIssues = len(page.Issues) - overviewIssues
			page.Issues = page.Issues[:overviewIssues]
		}
		page.Figures = overviewFigures(engines)
		page.Charts = overviewCharts(engines)
		page.Engines = tableOf(engines[:min(len(engines), overviewEngines)])
	}
	return write(w, "overview", page)
}

// Engines writes the list of engines.
func Engines(w io.Writer, snapshots *store.Store, filter Filter, view View) error {
	engines := statesOf(snapshots.Engines())
	attention := func(e engineState) bool { return e.condition.needsAttention() }
	ready := func(e engineState) bool { return e.condition == conditionReady }
	page := listPage{
		shell:   newShell("Engines", "engines", listPath("/engines", filter), view, engines),
		Summary: engineSummary(engines),
		Empty:   len(engines) == 0,
		Filter:  filter,
		Search:  "Find an engine",
		Filters: []filterLink{
			filterOf("/engines", filter, "", "All", len(engines)),
			filterOf("/engines", filter, "attention", "Needs attention", countOf(engines, attention)),
			filterOf("/engines", filter, "ready", "Ready", countOf(engines, ready)),
		},
	}
	shown := make([]engineState, 0, len(engines))
	for _, eng := range engines {
		if filter.State == "attention" && !attention(eng) || filter.State == "ready" && !ready(eng) {
			continue
		}
		if filter.matches(eng.MicroserviceName, eng.ApplicationName, eng.NodeUID, eng.ServerID) {
			shown = append(shown, eng)
		}
	}
	page.Engines = tableOf(shown)
	return write(w, "engines", page)
}

// Models writes the list of model versions on live engines.
func Models(w io.Writer, snapshots *store.Store, filter Filter, view View) error {
	engines := statesOf(snapshots.Engines())
	groups := modelGroups(engines)
	counts := map[string]int{}
	shown := make([]modelGroup, 0, len(groups))
	for _, group := range groups {
		counts[group.state]++
		if filter.State != "" && !strings.EqualFold(filter.State, group.state) {
			continue
		}
		names := []string{group.key.name}
		for _, eng := range group.engines {
			names = append(names, eng.name())
		}
		if filter.matches(names...) {
			shown = append(shown, group)
		}
	}
	live := countOf(engines, func(e engineState) bool { return !e.Stale })
	page := listPage{
		shell:   newShell("Models", "models", listPath("/models", filter), view, engines),
		Summary: count(float64(len(groups)), "model", "models") + " on " + count(float64(live), "engine", "engines"),
		Empty:   len(engines) == 0,
		Filter:  filter,
		Search:  "Find a model",
		Filters: []filterLink{
			filterOf("/models", filter, "", "All", len(groups)),
			filterOf("/models", filter, "unavailable", "Unavailable", counts[store.StateUnavailable]),
			filterOf("/models", filter, "loading", "Loading", counts[store.StateLoading]),
			filterOf("/models", filter, "ready", "Ready", counts[store.StateReady]),
		},
		Models: rowsOf(shown),
	}
	return write(w, "models", page)
}

// Engine writes the page of one engine.
// model limits the figures, the graphs, and the table to that model name. An empty name selects every model.
func Engine(w io.Writer, snapshots *store.Store, serverID, model string, view View) error {
	path := enginePath(serverID, model)
	found, ok := snapshots.Lookup(serverID)
	if !ok {
		return write(w, "engine", enginePage{shell: newShell("This engine is unknown.", "engines", path, view, nil)})
	}
	eng := stateOf(found)
	page := enginePage{
		shell:    newShell(eng.name(), "engines", path, view, []engineState{eng}),
		Known:    true,
		Name:     eng.name(),
		Node:     shortID(eng.NodeUID),
		NodeID:   eng.NodeUID,
		Badge:    eng.condition.badge(),
		Stale:    eng.Stale,
		Selected: model,
		AllHref:  enginePath(serverID, ""),
		Details:  detailsOf(eng),
		Figures:  engineFigures(eng, model),
		Charts:   engineCharts(eng, model),
		Models:   engineModels(eng, model),
	}
	if page.Notice == nil {
		page.Notice = engineNotice(eng)
	}
	return write(w, "engine", page)
}

func newShell(title, active, path string, view View, engines []engineState) shell {
	out := shell{
		Title:      title,
		Active:     active,
		Brand:      currentMark,
		Version:    staticVersion,
		Theme:      view.Theme,
		Connected:  view.Connection == ConnectionUp,
		Connection: "Connected to NATS",
		Themes: []themeOption{
			{Label: "Light", Href: themeHref("light", path), Active: view.Theme == ThemeLight},
			{Label: "Dark", Href: themeHref("dark", path), Active: view.Theme == ThemeDark},
			{Label: "Auto", Href: themeHref("auto", path), Active: view.Theme == ThemeAuto},
		},
	}
	if len(engines) > 0 {
		out.Updated = clock(newest(engines))
	}
	switch view.Connection {
	case ConnectionNotConfigured:
		out.Connection = "NATS is not configured."
		out.Notice = &notice{Title: out.Connection, Text: "Set NATS_SERVER_URL and NATS_CREDS_PATH, and start the dashboard again."}
	case ConnectionDown:
		out.Connection = "NATS is not connected."
		out.Notice = &notice{Title: out.Connection, Text: "The dashboard gets no new data and tries to connect again. The values below may be old."}
	default:
	}
	return out
}

func newest(engines []engineState) time.Time {
	var at time.Time
	for _, eng := range engines {
		if eng.LastAt.After(at) {
			at = eng.LastAt
		}
	}
	return at
}

func themeHref(set, back string) string {
	return "/theme?" + url.Values{"set": {set}, "next": {back}}.Encode()
}

func engineSummary(engines []engineState) string {
	nodes := map[string]bool{}
	for _, eng := range engines {
		if eng.NodeUID != "" {
			nodes[eng.NodeUID] = true
		}
	}
	text := count(float64(len(engines)), "engine", "engines")
	if len(nodes) > 0 {
		text += " on " + count(float64(len(nodes)), "node", "nodes")
	}
	return text
}

func countOf(engines []engineState, want func(engineState) bool) int {
	n := 0
	for _, eng := range engines {
		if want(eng) {
			n++
		}
	}
	return n
}

func (f Filter) matches(names ...string) bool {
	text := strings.ToLower(strings.TrimSpace(f.Text))
	if text == "" {
		return true
	}
	return slices.ContainsFunc(names, func(name string) bool {
		return strings.Contains(strings.ToLower(name), text)
	})
}

func listPath(path string, f Filter) string {
	query := url.Values{}
	if f.State != "" {
		query.Set("state", f.State)
	}
	if f.Text != "" {
		query.Set("q", f.Text)
	}
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}

func filterOf(path string, current Filter, state, label string, n int) filterLink {
	return filterLink{
		Label:  label,
		Href:   listPath(path, Filter{State: state, Text: current.Text}),
		Count:  n,
		Active: strings.EqualFold(current.State, state),
	}
}

func enginePath(serverID, model string) string {
	path := "/engines/" + url.PathEscape(serverID)
	if model == "" {
		return path
	}
	return path + "?model=" + url.QueryEscape(model)
}

// Figures

func rateFigure(t totals) figure {
	out := figure{Label: "Requests", Value: none, Note: "Waiting for more data"}
	if t.known {
		out.Value, out.Unit = formatRate(t.rate), "per second"
		out.Note = group(t.requests()) + " in " + count(max(1, t.elapsed.Minutes()), "minute", "minutes")
	}
	return out
}

func failedFigure(t totals) figure {
	out := figure{Label: "Failed requests", Value: none, Note: "Waiting for more data"}
	if !t.known {
		return out
	}
	out.Value, out.Unit = formatPercent(t.failed(), t.requests()), "%"
	if t.failed() > 0 {
		out.Class = failureClass(t)
	}
	out.Note = failureNote(t)
	return out
}

// failureClass marks failures of the model as errors. Rejected and canceled requests are a warning.
func failureClass(t totals) string {
	switch {
	case t.backend > 0:
		return "is-error"
	case t.failed() > 0:
		return "is-warning"
	default:
		return ""
	}
}

func failureNote(t totals) string {
	var parts []string
	for _, part := range []struct {
		n    float64
		text string
	}{
		{t.rejected, "rejected"}, {t.backend, "failed in the model"}, {t.canceled, "canceled"}, {t.other, "other"},
	} {
		if part.n > 0 {
			parts = append(parts, group(part.n)+" "+part.text)
		}
	}
	if len(parts) == 0 {
		return "None"
	}
	return strings.Join(parts, ", ")
}

func timeFigure(t totals) figure {
	out := figure{Label: "Time per request", Value: none, Note: "No finished requests"}
	if ms, known := t.perRequest(t.request); known {
		run, _ := t.perRequest(t.compute)
		wait, _ := t.perRequest(t.queue)
		out.Value, out.Unit = formatMS(ms), "ms"
		out.Note = formatMS(run) + " running, " + formatMS(wait) + " waiting"
	}
	return out
}

// mostShare is the share of requests that the pages give a time for.
const mostShare = 0.95

// most returns the time within which 95% of the requests that returned a result finished.
func (t totals) most() (string, bool) {
	if !t.known {
		return "", false
	}
	ms, over, known := t.times.quantile(mostShare)
	if !known {
		return "", false
	}
	if over {
		return ">" + formatMS(ms), true
	}
	return formatMS(ms), true
}

func mostFigure(t totals) figure {
	out := figure{Label: "95% finish within", Value: none, Note: "No finished requests"}
	if t.times.partial {
		out.Note = "An older engine does not report it"
	}
	if value, known := t.most(); known {
		out.Value, out.Unit, out.Note = value, "ms", "Requests with a result"
	}
	return out
}

func overviewFigures(engines []engineState) []figure {
	var sum totals
	conditions := map[condition]int{}
	serving := 0
	for _, eng := range engines {
		conditions[eng.condition]++
		if eng.Stale {
			continue
		}
		sum.add(eng.sum)
		if eng.Ready {
			serving++
		}
	}
	return []figure{
		{
			Label: "Engines ready", Value: group(float64(serving)), Unit: "of " + group(float64(len(engines))),
			Note: noteOf("All ready", []noteCount{
				{conditions[conditionNoData], "without data"},
				{conditions[conditionNotReady], "not ready"},
				{len(engines) - serving - conditions[conditionNoData] - conditions[conditionNotReady], "loading"},
			}),
		},
		modelsFigure(engines),
		rateFigure(sum),
		failedFigure(sum),
		timeFigure(sum),
		mostFigure(sum),
	}
}

func modelsFigure(engines []engineState) figure {
	groups := modelGroups(engines)
	counts := map[string]int{}
	for _, group := range groups {
		counts[group.state]++
	}
	out := figure{
		Label: "Models ready", Value: group(float64(counts[store.StateReady])), Unit: "of " + group(float64(len(groups))),
		Note: noteOf("All ready", []noteCount{
			{counts[store.StateUnavailable], "unavailable"},
			{counts[store.StateLoading], "loading"},
		}),
	}
	if len(groups) == 0 {
		out.Note = "No models"
	}
	return out
}

type noteCount struct {
	n    int
	text string
}

func noteOf(otherwise string, counts []noteCount) string {
	var parts []string
	for _, item := range counts {
		if item.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", item.n, item.text))
		}
	}
	if len(parts) == 0 {
		return otherwise
	}
	return strings.Join(parts, ", ")
}

func engineFigures(eng engineState, model string) []figure {
	sum := totalsOf(eng.steps, onlyModel(model))
	pending := waiting(eng.Models, onlyModel(model))
	queue := figure{Label: "Waiting now", Value: group(pending), Unit: "requests", Note: "The queue is empty"}
	if eng.QueueCapacity > 0 {
		queue.Note = "Room for " + group(float64(eng.QueueCapacity)) + " per model"
	}
	if pending > 0 {
		busy := map[string]bool{}
		for _, item := range eng.Models {
			if item.Pending > 0 && onlyModel(model).has(keyOf(item)) {
				busy[item.Name] = true
				queue.Note = "All for " + item.Name
			}
		}
		if len(busy) > 1 {
			queue.Note = fmt.Sprintf("For %d models", len(busy))
		}
	}
	for _, item := range eng.Models {
		if onlyModel(model).has(keyOf(item)) && nearlyFull(float64(item.Pending), eng.QueueCapacity) {
			queue.Class = "is-warning"
		}
	}
	return []figure{rateFigure(sum), failedFigure(sum), timeFigure(sum), mostFigure(sum), queue, bytesFigure(eng)}
}

// bytesFigure is for the whole engine, because all models share the room for request bytes.
func bytesFigure(eng engineState) figure {
	out := figure{Label: "Request memory", Value: none, Note: "This engine does not report it"}
	if eng.BytesLimit == 0 {
		return out
	}
	out.Value, out.Unit = formatPercent(float64(eng.Bytes), float64(eng.BytesLimit)), "%"
	out.Note = formatMiB(eng.Bytes) + " of " + formatMiB(eng.BytesLimit) + " MiB reserved"
	if nearlyFull(float64(eng.Bytes), eng.BytesLimit) {
		out.Class = "is-warning"
	}
	return out
}

// nearlyFull reports whether at least 80% of a limit is used. A limit of zero is not known.
func nearlyFull(used float64, limit uint64) bool {
	return limit > 0 && used >= 0.8*float64(limit)
}

// Tables

func failedCell(t totals) cell {
	if !t.known {
		return cell{Text: none}
	}
	return cell{Text: formatPercent(t.failed(), t.requests()) + "%", Class: failureClass(t)}
}

func rateText(t totals) string {
	if !t.known {
		return none
	}
	return formatRate(t.rate)
}

func timeOf(t totals, top float64) timeCell {
	ms, known := t.perRequest(t.request)
	if !known {
		return timeCell{}
	}
	run, _ := t.perRequest(t.compute)
	wait, _ := t.perRequest(t.queue)
	out := timeCell{Known: true, Value: formatMS(ms) + " ms", Bar: timeBar(run, wait, top)}
	if value, ok := t.most(); ok {
		out.Most = value + " ms"
	}
	return out
}

// longest returns the longest time per request, which is the full width of the bars in a table.
func longest(sums []totals) float64 {
	var top float64
	for _, t := range sums {
		if ms, known := t.perRequest(t.queue + t.compute); known {
			top = max(top, ms)
		}
	}
	return top
}

func tableOf(engines []engineState) engineTable {
	sums := make([]totals, len(engines))
	for i, eng := range engines {
		sums[i] = eng.sum
	}
	top := longest(sums)
	out := engineTable{Rows: make([]engineRow, 0, len(engines))}
	for _, eng := range engines {
		ready, all := eng.modelsReady()
		row := engineRow{
			Href:        enginePath(eng.ServerID, ""),
			Name:        eng.name(),
			Application: eng.ApplicationName,
			Node:        shortID(eng.NodeUID),
			NodeID:      eng.NodeUID,
			Badge:       eng.condition.badge(),
			Stale:       eng.Stale,
			Models:      fmt.Sprintf("%d of %d", ready, all),
			Rate:        rateText(eng.sum),
			Failed:      failedCell(eng.sum),
			Time:        timeOf(eng.sum, top),
		}
		if row.Node == "" {
			row.Node = none
		}
		if eng.Stale {
			row.Models, row.Rate, row.Failed = none, none, cell{Text: none}
			row.Since = clock(eng.LastAt)
		}
		out.Rows = append(out.Rows, row)
	}
	return out
}

// modelGroup is one model version on every live engine that has it.
type modelGroup struct {
	key     key
	state   string
	reason  string
	engines []engineState
	sum     totals
	waiting float64
}

func stateRank(state string) int {
	switch state {
	case store.StateUnavailable:
		return 2
	case store.StateLoading:
		return 1
	default:
		return 0
	}
}

// modelGroups returns each model version with its worst state. The worst state is first, then by name.
func modelGroups(engines []engineState) []modelGroup {
	at := map[key]int{}
	var out []modelGroup
	for _, eng := range engines {
		if eng.Stale {
			continue
		}
		for _, item := range eng.Models {
			k := keyOf(item)
			i, ok := at[k]
			if !ok {
				i = len(out)
				at[k] = i
				out = append(out, modelGroup{key: k, state: item.State, reason: item.Reason})
			}
			group := &out[i]
			if stateRank(item.State) > stateRank(group.state) || group.reason == "" && item.State == group.state {
				group.state, group.reason = item.State, item.Reason
			}
			group.engines = append(group.engines, eng)
			group.sum.add(eng.byModel[k])
			group.waiting += float64(item.Pending)
		}
	}
	slices.SortStableFunc(out, func(a, b modelGroup) int {
		if d := stateRank(b.state) - stateRank(a.state); d != 0 {
			return d
		}
		return compareKeys(a.key, b.key)
	})
	return out
}

func rowsOf(groups []modelGroup) []modelRow {
	sums := make([]totals, len(groups))
	for i, group := range groups {
		sums[i] = group.sum
	}
	top := longest(sums)
	out := make([]modelRow, 0, len(groups))
	for _, group := range groups {
		row := modelRowOf(group.key, group.state, group.reason, group.sum, group.waiting, top)
		for i, eng := range group.engines {
			if i == rowEngines {
				row.More = len(group.engines) - rowEngines
				break
			}
			row.Engines = append(row.Engines, modelEngine{
				Href: enginePath(eng.ServerID, group.key.name),
				Name: eng.name(),
				Node: shortID(eng.NodeUID),
			})
		}
		out = append(out, row)
	}
	return out
}

func modelRowOf(k key, state, reason string, sum totals, pending, top float64) modelRow {
	row := modelRow{
		Name:    k.name,
		Version: versionText(k.version),
		Badge:   stateBadge(state),
		Rate:    rateText(sum),
		Failed:  failedCell(sum),
		Waiting: cell{Text: group(pending)},
		Batch:   none,
		Load:    none,
		Time:    timeOf(sum, top),
	}
	if state != store.StateLoading {
		row.Reason = sentence(reason)
	}
	if pending > 0 && overloaded(sum) {
		row.Waiting.Class = "is-warning"
	}
	if sum.runs > 0 {
		row.Batch = formatRate(sum.inferences / sum.runs)
	}
	return row
}

// versionText puts a v before a version that is a number.
func versionText(version string) string {
	if version != "" && version[0] >= '0' && version[0] <= '9' {
		return "v" + version
	}
	return version
}

func engineModels(eng engineState, model string) []modelRow {
	var items []store.Model
	var sums []totals
	for _, item := range eng.Models {
		if onlyModel(model).has(keyOf(item)) {
			items = append(items, item)
			sums = append(sums, eng.byModel[keyOf(item)])
		}
	}
	top := longest(sums)
	out := make([]modelRow, 0, len(items))
	for i, item := range items {
		row := modelRowOf(keyOf(item), item.State, item.Reason, sums[i], float64(item.Pending), top)
		row.Href = enginePath(eng.ServerID, item.Name)
		if item.LoadTime > 0 {
			row.Load = formatSeconds(item.LoadTime)
		}
		if eng.QueueCapacity > 0 {
			row.Waiting.Text += " of " + group(float64(eng.QueueCapacity))
			if nearlyFull(float64(item.Pending), eng.QueueCapacity) {
				row.Waiting.Class = "is-warning"
			}
		}
		out = append(out, row)
	}
	return out
}

// Engine page

func detailsOf(eng engineState) []detail {
	ready, all := eng.modelsReady()
	out := []detail{
		{Label: "Node", Value: eng.NodeUID},
		{Label: "Application", Value: eng.ApplicationName},
		{Label: "Engine ID", Value: eng.ServerID, Mono: true},
		{Label: "Runs on", Value: providerText(eng.ExecutionProviders)},
		{Label: "ONNX Runtime", Value: eng.ORTVersion, Mono: true},
		{Label: "Models ready", Value: fmt.Sprintf("%d of %d", ready, all)},
	}
	for i := range out {
		if out[i].Value == "" {
			out[i].Value = "Unknown"
			out[i].Mono = false
		}
	}
	return out
}

// providerText names the hardware interfaces in the order the engine tries them.
func providerText(providers []string) string {
	names := make([]string, len(providers))
	for i, provider := range providers {
		names[i] = strings.TrimSuffix(provider, "ExecutionProvider")
	}
	return strings.Join(names, ", then ")
}

func engineNotice(eng engineState) *notice {
	if eng.Stale {
		return &notice{Title: "This engine sends no data", Since: clock(eng.LastAt), Text: "The engine stopped, or it lost its connection. The values below are from before that time."}
	}
	issues := issuesOf([]engineState{eng})
	if len(issues) == 0 {
		return nil
	}
	first := issues[0]
	out := &notice{Title: first.Title, Text: first.Text, Warning: !first.Error}
	if len(issues) > 1 {
		out.Text += " " + count(float64(len(issues)-1), "more model needs", "more models need") + " attention, see the table below."
	}
	return out
}

// Graphs

func stepsOfAll(engines []engineState) [][]step {
	out := make([][]step, 0, len(engines))
	for _, eng := range engines {
		out = append(out, eng.steps)
	}
	return out
}

func overviewCharts(engines []engineState) []chartView {
	points := buckets(stepsOfAll(engines), nil, newest(engines))
	end := newest(engines)
	rate := chart{kind: lines, title: "Requests", unit: "per second", end: end, format: formatRate, series: []series{
		{label: "All engines", class: lineClass(0), values: valuesOf(points, func(t totals) (float64, bool) { return t.rate, t.known })},
	}}
	return present([]chart{rate, timeChart(points, end)})
}

func valuesOf(points []totals, value func(totals) (float64, bool)) []float64 {
	out := make([]float64, len(points))
	for i, point := range points {
		v, ok := value(point)
		if !ok {
			v = math.NaN()
		}
		out[i] = v
	}
	return out
}

func timeChart(points []totals, end time.Time) chart {
	ms := func(v float64) string { return formatMS(v) + " ms" }
	return chart{kind: areas, title: "Time per request", unit: "milliseconds, average", end: end, format: ms, series: []series{
		{label: "Running the model", class: "run", values: valuesOf(points, func(t totals) (float64, bool) { return t.perRequest(t.compute) })},
		{label: "Waiting in the queue", class: "wait", values: valuesOf(points, func(t totals) (float64, bool) { return t.perRequest(t.queue) })},
	}}
}

func engineCharts(eng engineState, model string) []chartView {
	end := eng.LastAt
	m := onlyModel(model)
	all := buckets([][]step{eng.steps}, m, end)
	rate := chart{kind: lines, title: "Requests", unit: "per second", end: end, format: formatRate}
	queue := chart{kind: lines, title: "Waiting requests", unit: "largest number", end: end, format: group, whole: true}
	for _, line := range linesOf(eng, m) {
		points := buckets([][]step{eng.steps}, line.match, end)
		rate.series = append(rate.series, series{label: line.label, class: line.class,
			values: valuesOf(points, func(t totals) (float64, bool) { return t.rate, t.known })})
		queue.series = append(queue.series, series{label: line.label, class: line.class, values: waitingOver(eng.Samples, line.match, end)})
	}
	charts := []chart{rate, timeChart(all, end), failedChart(all, end), queue}
	if model != "" && len(engineModels(eng, model)) == 0 {
		for i := range charts {
			charts[i].empty = missingModel
		}
	}
	return present(charts)
}

// modelLine is one line of a graph that compares models.
type modelLine struct {
	label, class string
	match        match
}

// linesOf returns a line for each selected version. When the engine has more versions than there are colors,
// the busiest ones have their own line and the others share one.
// A model keeps its color when the page shows only that model.
func linesOf(eng engineState, m match) []modelLine {
	keys := keysOver(eng.Samples)
	named := keys
	if len(keys) > lineColors {
		named = slices.Clone(keys)
		slices.SortStableFunc(named, func(a, b key) int {
			return cmp.Compare(eng.byModel[b].requests(), eng.byModel[a].requests())
		})
		named = named[:lineColors]
		slices.SortFunc(named, compareKeys)
	}
	var out []modelLine
	own := make(map[key]bool, len(named))
	for i, k := range named {
		own[k] = true
		if m.has(k) {
			out = append(out, modelLine{label: labelOf(k), class: lineClass(i), match: onlyKey(k)})
		}
	}
	others := slices.DeleteFunc(slices.Clone(keys), func(k key) bool { return own[k] || !m.has(k) })
	if len(others) == 0 {
		return out
	}
	rest := modelLine{label: labelOf(others[0]), class: lineClass(lineColors), match: func(k key) bool { return !own[k] && m.has(k) }}
	if len(others) > 1 {
		rest.label = group(float64(len(others))) + " other models"
	}
	return append(out, rest)
}

func labelOf(k key) string {
	return strings.TrimSpace(k.name + " " + versionText(k.version))
}

func failedChart(points []totals, end time.Time) chart {
	out := chart{kind: bars, title: "Failed requests", unit: "every 20 seconds", end: end, format: group, whole: true, empty: "No failed requests."}
	for _, reason := range []struct {
		label, class string
		value        func(totals) float64
	}{
		{"Rejected: queue full or timeout", "fail-rejected", func(t totals) float64 { return t.rejected }},
		{"Failed in the model", "fail-backend", func(t totals) float64 { return t.backend }},
		{"Canceled by the caller", "fail-canceled", func(t totals) float64 { return t.canceled }},
		{"Other", "fail-other", func(t totals) float64 { return t.other }},
	} {
		item := series{label: reason.label, class: reason.class, values: valuesOf(points, func(t totals) (float64, bool) { return reason.value(t), t.known })}
		if slices.ContainsFunc(item.values, func(v float64) bool { return v > 0 }) {
			out.series = append(out.series, item)
			out.empty = ""
		}
	}
	if !slices.ContainsFunc(points, func(t totals) bool { return t.known }) {
		out.empty = "Waiting for the next snapshot."
	}
	return out
}

// present draws the graphs. A graph without a value says why.
func present(charts []chart) []chartView {
	out := make([]chartView, len(charts))
	for i, item := range charts {
		if item.empty == "" {
			has := func(s series) bool {
				return slices.ContainsFunc(s.values, func(v float64) bool { return !math.IsNaN(v) })
			}
			switch {
			case slices.ContainsFunc(item.series, has):
			case item.kind == areas:
				item.empty = "No finished requests in this window."
			default:
				item.empty = "Waiting for the next snapshot."
			}
		}
		out[i] = item.view()
	}
	return out
}

var views = template.Must(template.ParseFS(templates, "templates/*.html"))

func write(w io.Writer, name string, data any) error {
	if w == nil {
		return fmt.Errorf("render %s: nil writer", name)
	}
	if err := views.ExecuteTemplate(w, name, data); err != nil {
		return fmt.Errorf("render %s: %w", name, err)
	}
	return nil
}
