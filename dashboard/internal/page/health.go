package page

import (
	"cmp"
	"html/template"
	"slices"
	"strings"

	"github.com/eclipse-iofog/ai-inference-onnx/dashboard/internal/store"
)

// slowWait is the average wait, in milliseconds, below which a queue is not reported.
// A short wait is normal: the engine waits for more requests to fill a batch.
const slowWait = 20

// condition is the state of an engine. A larger one needs attention first.
type condition int

const (
	conditionReady condition = iota
	conditionLoading
	conditionDegraded
	conditionOverloaded
	conditionNotReady
	conditionNoData
)

type badge struct {
	Label string
	Class string
}

func (c condition) badge() badge {
	switch c {
	case conditionNoData:
		return badge{Label: "No data", Class: "badge-error"}
	case conditionNotReady:
		return badge{Label: "Not ready", Class: "badge-error"}
	case conditionOverloaded:
		return badge{Label: "Overloaded", Class: "badge-warning"}
	case conditionDegraded:
		return badge{Label: "Degraded", Class: "badge-warning"}
	case conditionLoading:
		return badge{Label: "Loading", Class: "badge-info"}
	default:
		return badge{Label: "Ready", Class: "badge-success"}
	}
}

func (c condition) needsAttention() bool {
	return c > conditionLoading
}

func stateBadge(state string) badge {
	switch state {
	case store.StateReady:
		return badge{Label: "Ready", Class: "badge-success"}
	case store.StateLoading:
		return badge{Label: "Loading", Class: "badge-info"}
	default:
		return badge{Label: "Unavailable", Class: "badge-error"}
	}
}

// overloaded reports whether requests were rejected, or waited longer than they ran.
func overloaded(t totals) bool {
	if t.rejected > 0 {
		return true
	}
	return waitsLong(t)
}

func waitsLong(t totals) bool {
	wait, known := t.perRequest(t.queue)
	run, _ := t.perRequest(t.compute)
	return known && wait >= slowWait && wait > run
}

// engineState is one engine with the numbers that the pages show.
type engineState struct {
	store.Engine
	steps     []step
	sum       totals
	byModel   map[key]totals
	condition condition
}

func stateOf(eng store.Engine) engineState {
	out := engineState{Engine: eng, steps: stepsOf(eng.Samples)}
	out.sum = totalsOf(out.steps, nil)
	out.byModel = totalsByKey(out.steps)
	unavailable, loading, faults, busy := 0, 0, 0, false
	for _, item := range eng.Models {
		sum := out.byModel[keyOf(item)]
		busy = busy || overloaded(sum)
		if _, faulty := modelIssue(item, sum); faulty {
			faults++
		}
		switch item.State {
		case store.StateUnavailable:
			unavailable++
		case store.StateLoading:
			loading++
		}
	}
	switch {
	case eng.Stale:
		out.condition = conditionNoData
	case !eng.Ready && loading > 0 && unavailable == 0:
		out.condition = conditionLoading
	case !eng.Ready:
		out.condition = conditionNotReady
	case busy:
		out.condition = conditionOverloaded
	case faults > 0:
		out.condition = conditionDegraded
	case loading > 0:
		out.condition = conditionLoading
	}
	return out
}

func (e engineState) name() string {
	if e.MicroserviceName != "" {
		return e.MicroserviceName
	}
	return e.ServerID
}

// place names the engine and its node.
func (e engineState) place() string {
	if e.NodeUID == "" {
		return e.name()
	}
	return e.name() + " on " + shortID(e.NodeUID)
}

func (e engineState) modelsReady() (int, int) {
	ready := 0
	for _, item := range e.Models {
		if item.State == store.StateReady {
			ready++
		}
	}
	return ready, len(e.Models)
}

// statesOf returns every engine. The ones that need attention are first, then by name.
func statesOf(engines []store.Engine) []engineState {
	out := make([]engineState, 0, len(engines))
	for _, eng := range engines {
		out = append(out, stateOf(eng))
	}
	slices.SortStableFunc(out, func(a, b engineState) int {
		return cmp.Or(
			cmp.Compare(b.condition, a.condition),
			strings.Compare(a.name(), b.name()),
			strings.Compare(a.NodeUID, b.NodeUID),
		)
	})
	return out
}

// issue is one line of the attention list.
type issue struct {
	Error bool
	Title string
	Text  string
	// Since is the time of the newest data of an engine that is silent. It is empty on other lines.
	Since template.HTML
	Where string
	Href  string
}

// issuesOf lists what an operator should look at. Errors are first.
func issuesOf(engines []engineState) []issue {
	var errs, warnings []issue
	for _, eng := range engines {
		line := issue{Where: eng.place(), Href: enginePath(eng.ServerID, "")}
		if eng.Stale {
			line.Error = true
			line.Title = eng.name() + " sends no data"
			line.Since = clock(eng.LastAt)
			line.Text = "The engine stopped, or it lost its connection."
			errs = append(errs, line)
			continue
		}
		if !eng.Ready && len(eng.Models) == 0 {
			line.Error = true
			line.Title = eng.name() + " has no models"
			line.Text = "The engine found no model in its repository."
			errs = append(errs, line)
		}
		for _, item := range eng.Models {
			line.Href = enginePath(eng.ServerID, item.Name)
			if found, ok := modelIssue(item, eng.byModel[keyOf(item)]); ok {
				found.Where, found.Href = line.Where, line.Href
				if found.Error {
					errs = append(errs, found)
				} else {
					warnings = append(warnings, found)
				}
			}
		}
	}
	return append(errs, warnings...)
}

// modelIssue returns the most important fault of one model on one engine.
func modelIssue(item store.Model, sum totals) (issue, bool) {
	if item.State == store.StateUnavailable {
		return issue{
			Error: true,
			Title: item.Name + " is unavailable",
			Text:  strings.TrimSpace(sentence(item.Reason) + " Calls to this model are refused."),
		}, true
	}
	if sum.backend > 0 {
		return issue{
			Error: true,
			Title: item.Name + " fails",
			Text:  count(sum.backend, "request", "requests") + " failed while the model ran. The log of the engine has the cause.",
		}, true
	}
	if waitsLong(sum) {
		wait, _ := sum.perRequest(sum.queue)
		run, _ := sum.perRequest(sum.compute)
		text := formatMS(wait) + " ms in the queue, " + formatMS(run) + " ms running."
		if sum.rejected > 0 {
			text += " " + rejectedText(sum.rejected)
		}
		return issue{Title: item.Name + " waits longer than it runs", Text: text}, true
	}
	if sum.rejected > 0 {
		return issue{
			Title: item.Name + " rejects requests",
			Text:  rejectedText(sum.rejected) + " The queue was full, or the wait was too long.",
		}, true
	}
	if item.State == store.StateReady && item.Reason != "" {
		return issue{
			Title: item.Name + " was not updated",
			Text:  sentence(item.Reason) + " The model that was loaded before still serves.",
		}, true
	}
	return issue{}, false
}

func rejectedText(n float64) string {
	return count(n, "request was", "requests were") + " rejected."
}
