package main

import "net/http"

// queueAPI is implemented by p2-queue-api. The route exists in phase 1 so the
// shared server surface is fixed while that package is built.
func (e *engine) queueAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	respondError(w, r, newScheduleError(http.StatusNotImplemented, "not_implemented", "The queue API is not implemented in this build."))
}
