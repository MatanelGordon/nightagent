package main

// How the API shows a run: as it is saved, with what only this moment knows.

// What waits_for says about a step: that it could start now but for a free
// lane, that another step works in the folder of its project, or that it is at
// work and waits for its output folder to answer.
const (
	waitsForLane    = "lane"
	waitsForProject = "project"
	waitsForFolder  = "folder"
)

// stepWait is what a step waits for, when that is a lane, its project or its
// output folder. It is never saved, because it holds only at this moment.
type stepWait struct {
	WaitsFor string      `json:"waits_for,omitempty"`
	Behind   *folderStep `json:"behind,omitempty"` // only with waitsForProject
}

// folderStep is the step that has the folder another one waits for.
type folderStep struct {
	Run     string `json:"run"`
	Step    string `json:"step"`
	Label   string `json:"label"`   // its number and the letter of its chain, such as 1a; the file name without .md for a prompt that runs by its file name
	Project string `json:"project"` // the name of its own project
}

// stepView is a step of a run with what it waits for, and the line about its new
// files (output_line.go). Neither is saved.
type stepView struct {
	*step
	stepWait
	OutputLine string `json:"output_line,omitempty"`
}

// runWithViews is a run in which a step has more to say than run.json. Its Steps
// stand in place of those of the run.
type runWithViews struct {
	*run
	Steps []stepView `json:"steps"`
}

// viewOfRun is r for the API. The caller holds e.mu and encodes it under that lock.
func (e *engine) viewOfRun(r *run) any {
	waits := e.waitWords(r)
	view, more := runWithViews{run: r, Steps: make([]stepView, 0, len(r.Steps))}, len(waits) > 0
	for _, p := range r.Steps {
		line := p.outputLine()
		view.Steps, more = append(view.Steps, stepView{p, waits[p.Name], line}), more || line != ""
	}
	if !more {
		return r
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

// waitWords is what the steps of r wait for, by name. A step that waits for its
// folder says so in a paused run too: Pause does not end the wait. The caller
// holds e.mu.
func (e *engine) waitWords(r *run) map[string]stepWait {
	words := e.startWaits(r)
	for _, p := range r.Steps {
		if p.Status == "running" && e.folderWaits[job{r.ID, p.Name}] {
			words[p.Name] = stepWait{WaitsFor: waitsForFolder}
		}
	}
	return words
}
