package main

import "net/http"

// historyRun answers POST /api/history/run, which runs past prompts again as
// a new run. Work package H3 replaces this stub; until then it answers 501.
func (e *engine) historyRun(w http.ResponseWriter, req *http.Request, _ historyRef) (any, error) {
	return nil, newScheduleError(http.StatusNotImplemented, "not_implemented", "Running a past prompt again is not built yet.")
}
