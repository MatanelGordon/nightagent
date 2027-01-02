package main

// How the API shows a run: as it is saved, with what only this moment knows.

// What waits_for says about a step: that it could start now but for a free
// lane, or that it is at work and waits for its output folder to answer.
const (
	waitsForLane   = "lane"
	waitsForFolder = "folder"
)

// stepView is a step of a run with what it waits for, when that is a lane or
// its output folder. That is never saved, because it holds only at this moment.
type stepView struct {
	*step
	WaitsFor string `json:"waits_for,omitempty"`
}

// waitView is a run in which steps wait for a lane or for their output folder.
// Its Steps stand in place of those of the run.
type waitView struct {
	*run
	Steps []stepView `json:"steps"`
}

// viewOfRun is r for the API. The caller holds e.mu and encodes it under that lock.
func (e *engine) viewOfRun(r *run) any {
	waits := e.waitWords(r)
	if len(waits) == 0 {
		return r
	}
	view := waitView{run: r, Steps: make([]stepView, 0, len(r.Steps))}
	for _, p := range r.Steps {
		view.Steps = append(view.Steps, stepView{p, waits[p.Name]})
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

// waitWords is waits_for of the steps of r, by name. A step that waits for its
// folder says so in a paused run too: Pause does not end the wait. The caller
// holds e.mu.
func (e *engine) waitWords(r *run) map[string]string {
	words := map[string]string{}
	for name := range e.laneWaits(r) {
		words[name] = waitsForLane
	}
	for _, p := range r.Steps {
		if p.Status == "running" && e.folderWaits[job{r.ID, p.Name}] {
			words[p.Name] = waitsForFolder
		}
	}
	return words
}
