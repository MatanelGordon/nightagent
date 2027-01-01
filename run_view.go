package main

// How the API shows a run: as it is saved, with what only this moment knows.

// waitsForLane is what waits_for says about a step that could start now but
// for a free lane.
const waitsForLane = "lane"

// stepView is a step of a run with what it waits for, when nothing but a lane
// keeps it. That is never saved, because it changes with every other step.
type stepView struct {
	*step
	WaitsFor string `json:"waits_for,omitempty"`
}

// laneView is a run in which steps wait for a lane. Its Steps stand in place of
// those of the run.
type laneView struct {
	*run
	Steps []stepView `json:"steps"`
}

// viewOfRun is r for the API. The caller holds e.mu and encodes it under that lock.
func (e *engine) viewOfRun(r *run) any {
	waits := e.laneWaits(r)
	if len(waits) == 0 {
		return r
	}
	view := laneView{run: r, Steps: make([]stepView, 0, len(r.Steps))}
	for _, p := range r.Steps {
		view.Steps = append(view.Steps, stepView{p, waitWord(waits, p)})
	}
	return view
}

// viewsOfRuns are runs for the API, in their order. The caller holds e.mu.
func (e *engine) viewsOfRuns(runs []*run) []any {
	views := make([]any, 0, len(runs))
	for _, r := range runs {
		views = append(views, e.viewOfRun(r))
	}
	return views
}

// waitWord is waits_for of step p, by the laneWaits of its run.
func waitWord(waits map[string]bool, p *step) string {
	if waits[p.Name] {
		return waitsForLane
	}
	return ""
}
