package main

import (
	"errors"
	"net/http"
)

// sourcesAPI reserves the source routes for the Phase 2 API.
func (e *engine) sourcesAPI(w http.ResponseWriter, _ *http.Request, _ []string) {
	apiError(w, http.StatusNotFound, errors.New("Sources are not available in this build."))
}
