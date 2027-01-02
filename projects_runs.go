package main

import (
	"net/http"
	"slices"
	"time"
)

// projectRunItem is a step that ran, or waits, in a project. It has what
// run.json says and nothing from the prompt copy, so a list of any length
// reads no file.
type projectRunItem struct {
	Run         string       `json:"run"`
	Step        string       `json:"step"`
	Chain       string       `json:"chain"`
	Trigger     string       `json:"trigger"`
	Schedule    string       `json:"schedule"`
	Status      string       `json:"status"`
	Attempts    int          `json:"attempts"`
	Started     *time.Time   `json:"started"`
	Finished    *time.Time   `json:"finished"`
	RunFinished *time.Time   `json:"run_finished"`
	Report      string       `json:"report"`
	Page        bool         `json:"page"`
	Links       pastLinks    `json:"links"`
	Project     *stepProject `json:"project"`
}

func projectRunItemOf(entry pastPrompt) projectRunItem {
	return projectRunItem{
		Run: entry.Run, Step: entry.Step, Chain: entry.Chain, Trigger: entry.Trigger, Schedule: entry.Schedule, Status: entry.Status,
		Attempts: entry.Attempts, Started: entry.Started, Finished: entry.Finished, RunFinished: entry.RunFinished,
		Report: entry.Report, Page: entry.Page, Links: entry.Links, Project: entry.Project,
	}
}

// projectRuns answers GET /api/projects/{id}/runs: every step that recorded
// this project, newest run first. It reads no file and does not ask the list
// of projects when a step has the ID, so it works for a removed project and
// while the list cannot be read.
func (e *engine) projectRuns(w http.ResponseWriter, req *http.Request, id string) {
	items, next, err := e.projectRunItems(id, req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	respond(w, map[string]any{"items": items, "next_cursor": next})
}

func (e *engine) projectRunItems(id string, req *http.Request) ([]projectRunItem, *string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	picks := e.pickSteps(func(_ *run, st *step) bool { return st.Project != nil && st.Project.ID == id })
	chosen, next, err := page(picks, func(p historyPick) string { return p.r.ID + "/" + p.st.Name }, req.URL.Query())
	if err == nil && len(picks) == 0 {
		err = e.projectListed(id)
	}
	if err != nil {
		return nil, nil, err
	}
	items := make([]projectRunItem, 0, len(chosen))
	for _, p := range chosen {
		items = append(items, projectRunItemOf(historyView(e.s, p.r, p.st, time.Time{}, false)))
	}
	return items, next, nil
}

// projectListed is nil when the list has the project in any state. The caller
// holds e.mu.
func (e *engine) projectListed(id string) error {
	if e.projectsFault != nil {
		return e.projectsFault
	}
	if !slices.ContainsFunc(e.projects.Projects, func(p project) bool { return p.ID == id }) {
		return projectNotFound()
	}
	return nil
}
