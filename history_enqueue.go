package main

import "net/http"

// historyEnqueue answers POST /api/history/enqueue, which puts past prompts
// back into their source for its next start. Work package H4 replaces this
// stub; until then it answers 501.
func (e *engine) historyEnqueue(w http.ResponseWriter, req *http.Request, _ historyRef) (any, error) {
	return nil, newScheduleError(http.StatusNotImplemented, "not_implemented", "Putting a past prompt back is not built yet.")
}
