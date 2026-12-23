package main

import (
	"net/http"
)

// filesAPI is the phase-one route boundary. Phase two replaces this response
// with the waiting, queue, and history file operations.
func (e *engine) filesAPI(w http.ResponseWriter, r *http.Request, kind string, parts []string) {
	respondError(w, r, newScheduleError(http.StatusNotImplemented, "not_implemented", "Prompt file routes are not implemented yet."))
}
