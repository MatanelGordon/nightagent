package main

import "net/http"

// sourcesAPI reserves the source routes for the Phase 2 API.
func (e *engine) sourcesAPI(w http.ResponseWriter, _ *http.Request, _ []string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	respond(w, map[string]string{"error": "Sources are not available in this build."})
}
